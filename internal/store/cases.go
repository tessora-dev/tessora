package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

type DocumentRef struct {
	ID            string `json:"documentId"`
	Artifact      string `json:"artifactId"`
	ObjectVersion string `json:"objectVersion"`
	Digest        string `json:"digest"`
	Version       int64  `json:"version"`
	Size          int64  `json:"size"`
}

func document(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64) (DocumentRef, error) {
	var d DocumentRef
	var status string
	err := tx.QueryRow(ctx, `SELECT d.id,d.artifact_id,a.object_version,d.digest,d.version,a.size,a.status
 FROM wf.case_document d JOIN wf.artifacts a ON (a.tenant,a.ns,a.id,a.digest)=(d.tenant,d.ns,d.artifact_id,d.digest)
 WHERE d.tenant=$1 AND d.ns=$2 AND d.case_id=$3 AND d.kind='request' AND d.version=$4 FOR SHARE OF a`, p.Tenant, p.Namespace, id, version).Scan(&d.ID, &d.Artifact, &d.ObjectVersion, &d.Digest, &d.Version, &d.Size, &status)
	if err == pgx.ErrNoRows || err == nil && status != "COMMITTED" {
		return d, ErrEvidence
	}
	return d, err
}

// The first document is the immutable $input. Only the case projection
// follows the versioned head. Neither scope exposes sibling task outputs.
func (db Store) caseView(ctx context.Context, tx pgx.Tx, i identity, id string) (Object, error) {
	var head int64
	err := tx.QueryRow(ctx, "SELECT revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 FOR SHARE", i.Tenant, i.Namespace, id, i.Actor).Scan(&head)
	if err != nil {
		return nil, err
	}
	input, err := document(ctx, tx, i.Principal, id, 1)
	if err != nil {
		return nil, err
	}
	current, err := document(ctx, tx, i.Principal, id, head)
	if err != nil {
		return nil, err
	}
	for _, ref := range []DocumentRef{input, current} {
		if _, err := db.read(ctx, artifact{version: ref.ObjectVersion, digest: ref.Digest, size: ref.Size}); err != nil {
			return nil, err
		}
		if head == 1 {
			break
		}
	}
	out := Object{"input": input, "request": current, "revision": head}
	if db.Agents {
		var state string
		err = tx.QueryRow(ctx, "SELECT state FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND case_id=$3 AND version=$4 AND capability=$5", i.Tenant, i.Namespace, id, head, db.Pack.AgentFlow().OnDocument).Scan(&state)
		if err == nil {
			out["review"] = state
		} else if err != pgx.ErrNoRows {
			return nil, err
		}
	}
	return out, nil
}

// attach is the publication boundary for requester submissions. The new
// head, immutable version, ancestry and decision invalidations commit together.
func (db Store) attach(ctx context.Context, tx pgx.Tx, i identity, id string, cmd EvidenceCommand) (Object, error) {
	t, n := i.Tenant, i.Namespace
	create := id == ""
	resource := cmd.ArtifactID
	var previous DocumentRef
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
		previous, err = document(ctx, tx, i.Principal, id, head)
		if err != nil {
			return nil, err
		}
	}
	var a artifact
	err := tx.QueryRow(ctx, `SELECT a.object_version,a.digest,a.size FROM wf.artifacts a JOIN wf.upload_grant g
 ON (a.tenant,a.ns,a.owner_attempt)=(g.tenant,g.ns,g.id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.id=$3 AND a.owner_id=$4 AND a.status='VERIFIED'
 AND g.auth_ref=$5 AND g.revoked_at IS NULL AND a.expires_at>$6 FOR UPDATE`, t, n, resource, i.Actor, i.ref, db.now()).Scan(&a.version, &a.digest, &a.size)
	if err != nil {
		return nil, err
	}
	if _, err = db.read(ctx, a); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE wf.artifacts SET status='COMMITTED' WHERE tenant=$1 AND ns=$2 AND id=$3", t, n, resource)
	if err != nil {
		return nil, err
	}
	doc := db.ID()
	version := cmd.Revision + 1
	_, err = tx.Exec(ctx, "INSERT INTO wf.case_document VALUES($1,$2,$3,$4,'request',$5,$6,$7,$8,$9)", t, n, doc, id, version, resource, a.digest, i.Actor, db.now())
	if err != nil {
		return nil, err
	}
	if create {
		return Object{"id": id, "revision": version}, nil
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
 SELECT decision_id FROM changed ORDER BY decision_id`, t, n, id, previous.ID, doc, db.now())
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
	return Object{"id": doc, "version": version, "digest": a.digest, "invalidatedDecisions": ids}, nil
}

func bindCase(ctx context.Context, tx pgx.Tx, p Principal, a *Assignment) error {
	var head int64
	err := tx.QueryRow(ctx, "SELECT owner_id,revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND status='ACTIVE' FOR SHARE", p.Tenant, p.Namespace, a.CaseID).Scan(&a.Requester, &head)
	if err != nil {
		return err
	}
	ref, err := document(ctx, tx, p, a.CaseID, head)
	if err != nil {
		return err
	}
	if a.Document != "" && a.Document != ref.ID {
		return kernel.ErrConflict
	}
	a.Document, a.Source = ref.ID, &ref
	return nil
}

func (db Store) canReview(ctx context.Context, tx pgx.Tx, i identity, caseID, artifactID string) error {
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
		if _, err = db.qualify(ctx, tx, i, h); err == nil {
			return nil
		} else if err != ErrDenied && err != kernel.ErrConflict {
			return err
		}
	}
	return ErrHidden
}
