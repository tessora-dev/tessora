package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

var ErrVersionReader = errors.New("VERSION_REQUIRES_NEW_DRAFT")

// VersionCommand is separate from StudioCommand to preserve existing receipt digests.
type VersionCommand struct {
	Action                                string
	BaseRevision, Parent, Version, Before int64
}

type versionInfo struct {
	Number     int64     `json:"version"`
	Parent     *int64    `json:"parent"`
	Revision   int64     `json:"revision"`
	Author     string    `json:"author"`
	Saved      time.Time `json:"savedAt"`
	Digest     string    `json:"digest"`
	LockDigest string    `json:"lockDigest"`
	Content    string    `json:"contentDigest"`
}

const versionColumns = "version_no,parent,revision,author,saved_at,digest,lock_digest,content_digest"

func (db Store) Versions(ctx context.Context, p Principal, c Credentials, id, key string, cmd VersionCommand) (any, error) {
	if !db.WorkflowVersions {
		return nil, ErrHidden
	}
	return db.access(ctx, p, c, "workflowVersions", id, func(tx pgx.Tx, i identity) (any, error) {
		if !i.allows("draft", "edit") {
			return nil, ErrDenied
		}
		if key == "" || id == "" {
			return nil, kernel.ErrInput
		}
		p := i.Principal
		pack, v := db.Pack.ID(), db.Pack.Studio().Version
		// Lock the same row updated by patchDraft. In READ COMMITTED the next
		// statement sees the winning writer even when the draft revision did not change.
		var revision int64
		var native bool
		err := tx.QueryRow(ctx, `SELECT revision,evidence IS NULL FROM wf.draft WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE`, p.Tenant, p.Namespace, id).Scan(&revision, &native)
		if err != nil {
			return nil, err
		}
		if !native {
			return nil, ErrDenied
		}
		var head int64
		var old, owner, edition string
		err = tx.QueryRow(ctx, `SELECT version_no,content_digest,pack_id,pack_version FROM wf.workflow_version
 WHERE tenant=$1 AND ns=$2 AND draft_id=$3 ORDER BY version_no DESC LIMIT 1`, p.Tenant, p.Namespace, id).Scan(&head, &old, &owner, &edition)
		if err != nil && err != pgx.ErrNoRows {
			return nil, err
		}
		if head == 0 {
			edition = v
		}
		if head > 0 && owner != pack {
			return nil, ErrHidden
		}
		// An upgrade may only consume old snapshots by revalidating the
		// exact graph and locks. Continue editing in a new, disabled draft.
		if cmd.Action == "save" && edition != v {
			return nil, ErrVersionReader
		}
		switch cmd.Action {
		case "list":
			rows, e := tx.Query(ctx, "SELECT "+versionColumns+` FROM wf.workflow_version
 WHERE tenant=$1 AND ns=$2 AND draft_id=$3 AND pack_id=$4 AND pack_version=$5 AND ($6::bigint=0 OR version_no<$6)
 ORDER BY version_no DESC LIMIT 20`, p.Tenant, p.Namespace, id, pack, edition, cmd.Before)
			if e != nil {
				return nil, e
			}
			history, e := pgx.CollectRows(rows, pgx.RowToStructByPos[versionInfo])
			if e != nil {
				return nil, e
			}
			return Object{"draftId": id, "head": head, "revision": revision, "versions": history, "pack": pack, "packVersion": edition, "restoreOnly": edition != v}, nil
		case "read":
			if cmd.Version < 1 {
				return nil, kernel.ErrInput
			}
			return db.versionSnapshot(ctx, tx, p, id, cmd.Version, edition)
		case "save", "restore", "copy":
		default:
			return nil, kernel.ErrInput
		}
		src, _ := registry.Digest([]string{"workflowVersions", p.Actor, id})
		digest, e := registry.Digest([]any{pack, v, cmd})
		if e != nil {
			return nil, kernel.ErrInput
		}
		var previous string
		var raw json.RawMessage
		e = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", p.Tenant, p.Namespace, src, key).Scan(&previous, &raw)
		if e == nil {
			if previous != digest {
				return nil, ErrReused
			}
			// Restore receipts include the disabled draft. Never return its
			// graph after the source becomes unreadable or a package is revoked.
			if cmd.Action == "restore" {
				if _, err := db.versionSnapshot(ctx, tx, p, id, cmd.Version, edition); err != nil {
					return nil, err
				}
			}
			if cmd.Action == "copy" {
				if revision != cmd.BaseRevision || head != cmd.Parent || edition == v {
					return nil, kernel.ErrConflict
				}
				if _, err := db.versionSnapshot(ctx, tx, p, id, 0, v); err != nil {
					return nil, err
				}
			}
			return raw, nil
		}
		if e != pgx.ErrNoRows {
			return nil, e
		}
		var out Object
		switch cmd.Action {
		case "save", "copy":
			if revision != cmd.BaseRevision || cmd.Parent != head {
				return nil, kernel.ErrConflict
			}
			snap, e := db.versionSnapshot(ctx, tx, p, id, 0, v)
			if e != nil {
				return nil, e
			}
			// Copy the latest applied revision even if it is newer than the last
			// snapshot. Keep the old lineage and return only the new draft ID.
			if cmd.Action == "copy" {
				if edition == v {
					return nil, kernel.ErrConflict
				}
				clone, e := db.writeDraft(ctx, tx, p, "createDraft", "", StudioCommand{Graph: snap["graph"].(Object), Layout: snap["layout"].(Object)})
				if e != nil {
					return nil, e
				}
				out = Object{"id": clone["id"], "disabled": true, "copiedFrom": Object{"draftId": id, "revision": revision, "parent": head, "contentDigest": snap["contentDigest"]}}
				break
			}
			if snap["contentDigest"] != old {
				_, e = tx.Exec(ctx, `INSERT INTO wf.workflow_version
 (tenant,ns,draft_id,version_no,parent,revision,author,saved_at,schema_version,pack_id,pack_version,graph,layout,lockfile,digest,lock_digest,content_digest)
 VALUES($1,$2,$3,$4,NULLIF($5::bigint,0),$6,$7,$8,'wf/v1',$9,$10,$11,$12,$13,$14,$15,$16)`,
					p.Tenant, p.Namespace, id, head+1, head, revision, p.Actor, db.now(), pack, v, snap["graph"], snap["layout"], snap["lock"], snap["digest"], snap["lockDigest"], snap["contentDigest"])
				if e != nil {
					return nil, e
				}
				head++
			}
			out = Object{"draftId": id, "version": head, "revision": revision, "contentDigest": snap["contentDigest"], "digest": snap["digest"], "created": snap["contentDigest"] != old}
		case "restore":
			if cmd.Version < 1 {
				return nil, kernel.ErrInput
			}
			snap, e := db.versionSnapshot(ctx, tx, p, id, cmd.Version, edition)
			if e != nil {
				return nil, e
			}
			out, e = db.writeDraft(ctx, tx, p, "createDraft", "", StudioCommand{Graph: snap["graph"].(Object), Layout: snap["layout"].(Object)})
			if e != nil {
				return nil, e
			}
			out["restoredFrom"] = Object{"draftId": id, "version": cmd.Version, "contentDigest": snap["contentDigest"]}
		}
		_, e = tx.Exec(ctx, `INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,$6)`, p.Tenant, p.Namespace, src, key, digest, out)
		return out, e
	})
}

// Bind saved content to the original pack ID and version. Recompile and
// check the dependency set before returning it or creating a working copy.
func (db Store) versionSnapshot(ctx context.Context, tx pgx.Tx, p Principal, id string, n int64, v string) (Object, error) {
	var graph, layout Object
	var digest, expected, lockDigest string
	var lock map[string]string
	var err error
	pack := db.Pack.ID()
	if n == 0 {
		err = tx.QueryRow(ctx, "SELECT graph,layout,digest FROM wf.draft WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id).Scan(&graph, &layout, &digest)
	} else {
		err = tx.QueryRow(ctx, `SELECT graph,layout,digest,lockfile,lock_digest,content_digest FROM wf.workflow_version
 WHERE tenant=$1 AND ns=$2 AND draft_id=$3 AND version_no=$4 AND pack_id=$5 AND pack_version=$6`, p.Tenant, p.Namespace, id, n, pack, v).Scan(&graph, &layout, &digest, &lock, &lockDigest, &expected)
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(graph)
	if err != nil {
		return nil, err
	}
	plan, err := db.Pack.Compile(raw)
	if err != nil || plan.Namespace() != p.Namespace || plan.Digest() != digest || graph["apiVersion"] != "wf/v1" {
		return nil, kernel.ErrConflict
	}
	if usesText(plan.Lock()) {
		if err = requireText(ctx, tx, p, false, false); err != nil {
			return nil, err
		}
	}
	content, err := registry.Digest([]any{"workflow-version/v1", pack, v, graph, layout, digest, plan.LockDigest()})
	if err != nil {
		return nil, err
	}
	if n != 0 && (content != expected || !maps.Equal(lock, plan.Lock()) || lockDigest != plan.LockDigest()) {
		return nil, kernel.ErrConflict
	}
	return Object{"draftId": id, "version": n, "pack": pack, "packVersion": v, "graph": graph, "layout": layout, "digest": digest, "lock": plan.Lock(), "lockDigest": plan.LockDigest(), "contentDigest": content}, nil
}
