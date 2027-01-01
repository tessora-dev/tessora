package bpm

import (
	"context"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

// cases owns cases and their documents for the evidence entry of the core.
type cases struct{}

// The first document is the immutable $input. Only the case projection
// follows the versioned head. Neither scope exposes sibling task outputs.
func (cases) View(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, id string) (store.Object, error) {
	var head int64
	err := tx.QueryRow(ctx, "SELECT revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 FOR SHARE", i.Tenant, i.Namespace, id, i.Actor).Scan(&head)
	if err != nil {
		return nil, err
	}
	input, err := store.Document(ctx, tx, i.Principal, id, 1)
	if err != nil {
		return nil, err
	}
	current, err := store.Document(ctx, tx, i.Principal, id, head)
	if err != nil {
		return nil, err
	}
	for _, ref := range []store.DocumentRef{input, current} {
		if _, err := db.ReadObject(ctx, ref.ObjectVersion, ref.Digest, ref.Size); err != nil {
			return nil, err
		}
		if head == 1 {
			break
		}
	}
	out := store.Object{"input": input, "request": current, "revision": head}
	// The state of the agent's review of the current document, when one runs.
	state, found, err := db.AgentReview(ctx, tx, i.Principal, id, head)
	if err != nil {
		return nil, err
	}
	if found {
		out["review"] = state
	}
	return out, nil
}

// attach is the publication boundary for requester submissions. The new
// head, immutable version, ancestry and decision invalidations commit together.
func (cases) Attach(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, id string, cmd store.EvidenceCommand) (store.Object, error) {
	t, n := i.Tenant, i.Namespace
	create := id == ""
	resource := cmd.ArtifactID
	var previous store.DocumentRef
	if create {
		id, resource = db.ID(), cmd.InitialDocumentID
		tag, err := tx.Exec(ctx, `INSERT INTO wf.case_record(tenant,ns,id,business_key,status,owner_id,revision,root_budget_id)
 VALUES($1,$2,$3,$4,'ACTIVE',$5,1,$6) ON CONFLICT DO NOTHING`, t, n, id, cmd.BusinessKey, i.Actor, db.ID())
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, kernel.ErrConflict
		}
	} else {
		var head int64
		err := tx.QueryRow(ctx, `SELECT revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 AND status='ACTIVE' FOR UPDATE`, t, n, id, i.Actor).Scan(&head)
		if err != nil {
			return nil, err
		}
		if cmd.Revision != head {
			return nil, kernel.ErrConflict
		}
		// A queued or externally visible write owns its evidence until
		// settlement or confirmed compensation. A correction cannot replace it.
		var frozen bool
		err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM wf.effects WHERE tenant=$1 AND ns=$2 AND case_id=$3)", t, n, id).Scan(&frozen)
		if err != nil {
			return nil, err
		}
		if frozen {
			return nil, kernel.ErrConflict
		}
		previous, err = store.Document(ctx, tx, i.Principal, id, head)
		if err != nil {
			return nil, err
		}
	}
	var a struct {
		version, digest string
		size            int64
	}
	err := tx.QueryRow(ctx, `SELECT a.object_version,a.digest,a.size FROM wf.artifacts a JOIN wf.upload_grant g
 ON (a.tenant,a.ns,a.owner_attempt)=(g.tenant,g.ns,g.id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.id=$3 AND a.owner_id=$4 AND a.status='VERIFIED'
 AND g.auth_ref=$5 AND g.revoked_at IS NULL AND a.expires_at>$6 FOR UPDATE`, t, n, resource, i.Actor, i.Ref(), db.Clock()).Scan(&a.version, &a.digest, &a.size)
	if err != nil {
		return nil, err
	}
	if _, err = db.ReadObject(ctx, a.version, a.digest, a.size); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE wf.artifacts SET status='COMMITTED' WHERE tenant=$1 AND ns=$2 AND id=$3", t, n, resource)
	if err != nil {
		return nil, err
	}
	doc := db.ID()
	version := cmd.Revision + 1
	_, err = tx.Exec(ctx, "INSERT INTO wf.case_document VALUES($1,$2,$3,$4,'request',$5,$6,$7,$8,$9)", t, n, doc, id, version, resource, a.digest, i.Actor, db.Clock())
	if err != nil {
		return nil, err
	}
	if create {
		return store.Object{"id": id, "revision": version}, nil
	}
	_, err = tx.Exec(ctx, "INSERT INTO wf.lineage VALUES($1,$2,$3,$4,$5,'request',0)", t, n, previous.Artifact, resource, doc)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `WITH changed AS (
 INSERT INTO wf.invalidation SELECT d.tenant,d.ns,d.id,$5,$6 FROM wf.decision d
 JOIN wf.human_task h ON (h.tenant,h.ns,h.id)=(d.tenant,d.ns,d.task_id)
 WHERE d.tenant=$1 AND d.ns=$2 AND h.evidence->>'CaseID'=$3 AND h.evidence->>'Document'=$4
 ON CONFLICT DO NOTHING RETURNING decision_id)
 SELECT decision_id FROM changed ORDER BY decision_id`, t, n, id, previous.ID, doc, db.Clock())
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, "UPDATE wf.case_record SET revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3 AND revision=$4", t, n, id, cmd.Revision)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, kernel.ErrConflict
	}
	return store.Object{"id": doc, "version": version, "digest": a.digest, "invalidatedDecisions": ids}, nil
}

func bindCase(ctx context.Context, tx pgx.Tx, p store.Principal, a *Assignment) error {
	var head int64
	err := tx.QueryRow(ctx, "SELECT owner_id,revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND status='ACTIVE' FOR SHARE", p.Tenant, p.Namespace, a.CaseID).Scan(&a.Requester, &head)
	if err != nil {
		return err
	}
	ref, err := store.Document(ctx, tx, p, a.CaseID, head)
	if err != nil {
		return err
	}
	if a.Document != "" && a.Document != ref.ID {
		return kernel.ErrConflict
	}
	a.Document, a.Source = ref.ID, &ref
	return nil
}

func (cases) CanReview(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, caseID, artifactID string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND evidence->>'CaseID'=$3
 AND evidence->'Source'->>'artifactId'=$4 AND status IN ('PENDING','CLAIMED') ORDER BY id`, i.Tenant, i.Namespace, caseID, artifactID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		h, err := loadHuman(ctx, tx, i, id, false)
		if err == kernel.ErrConflict {
			continue
		}
		if err != nil {
			return err
		}
		if h.Status != "PENDING" && h.Status != "CLAIMED" {
			continue
		}
		if _, err = qualify(ctx, db, tx, i, h); err == nil {
			return nil
		} else if err != store.ErrDenied && err != kernel.ErrConflict {
			return err
		}
	}
	return store.ErrHidden
}
