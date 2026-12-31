package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"unicode/utf8"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/sdk/go/pack"
	"github.com/jackc/pgx/v5"
)

func descriptor(id, media string, data []byte) Object {
	return Object{"id": id, "media": media, "size": float64(len(data)), "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
}

// PutFlowObject issues opaque metadata only. The command receipt never
// contains object bytes. The caller cannot choose a storage key or an owner.
func (db Store) PutFlowObject(ctx context.Context, p Principal, key, media string, data []byte) (Object, error) {
	if p.Pool != "" {
		return nil, ErrDenied
	}
	if !pack.Media(media) || len(data) == 0 || len(data) > 1<<20 || media != "application/octet-stream" && !utf8.Valid(data) || media == "application/json" && !json.Valid(data) {
		return nil, kernel.ErrInput
	}
	meta := descriptor("", media, data)
	return command(ctx, db, p, "putFlowObject", "", key, meta, func(tx pgx.Tx) (Object, error) {
		id := db.ID()
		_, err := tx.Exec(ctx, `INSERT INTO wf.flow_object(tenant,ns,id,owner_id,media,payload,digest) VALUES ($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Namespace, id, p.Actor, media, data, meta["sha256"])
		if err != nil {
			return nil, err
		}
		return descriptor(id, media, data), nil
	})
}

// The original owner can attach fresh objects. Successors inherit exactly
// their predecessor's pins even after the staging window has closed.
func pinInputs(ctx context.Context, tx pgx.Tx, p Principal, plan *compiler.Plan, run, previous, owner string, input Object) error {
	for _, field := range plan.Artifacts() {
		m, ok := input[field].(Object)
		if !ok {
			return ErrEvidence
		}
		tag, err := tx.Exec(ctx, `INSERT INTO wf.flow_pin(tenant,ns,run_id,field,object_id)
 SELECT tenant,ns,$3,$4,id FROM wf.flow_object o
 WHERE tenant=$1 AND ns=$2 AND id=$5 AND owner_id=$6 AND media=$7 AND octet_length(payload)=$8 AND digest=$9
 AND digest=encode(sha256(payload),'hex')
 AND CASE WHEN $10::text='' THEN created_at>clock_timestamp()-interval '24 hours'
 ELSE EXISTS(SELECT FROM wf.flow_pin f WHERE (f.tenant,f.ns,f.run_id,f.field,f.object_id)=(o.tenant,o.ns,$10,$4,o.id)) END`,
			p.Tenant, p.Namespace, run, field, m["id"], owner, m["media"], m["size"], m["sha256"], previous)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			if previous == "" {
				return ErrHidden
			}
			return ErrEvidence
		}
	}
	return nil
}

// RuntimeInput resolves one named task port, never an arbitrary object ID,
// for a Runtime session. Check the current grant under the same run lock as
// completion and renewal. The session must be open and must be the one that
// claimed the attempt: every Runtime of a pool has the same broker identity.
// A paused pool or a draining session still reads, as it still renews, and a
// disabled pool does not. The whole object is returned. offset is where the
// caller's piece starts: a read that starts outside the object is refused
// and is not recorded as a read.
func (db Store) RuntimeInput(ctx context.Context, p Principal, session RuntimeRef, task, attempt string, epoch int, port string, offset int) ([]byte, error) {
	if p.Pool == "" || port == "" || attempt == "" || epoch <= 0 {
		return nil, ErrDenied
	}
	var data []byte
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		if err := admitRenew(ctx, tx, p, &session); err != nil {
			return err
		}
		var run string
		if err := tx.QueryRow(ctx, "SELECT run_id FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND id=$3 AND pool=$4", p.Tenant, p.Namespace, task, p.Pool).Scan(&run); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// A task of another pool reads as absent.
				return ErrHidden
			}
			return err
		}
		r, err := lockRun(ctx, tx, p, run)
		if err != nil {
			return err
		}
		if r.state.Status != "RUNNING" {
			return ErrStale
		}
		if err = db.checkWindow(ctx, tx, p, run); err != nil {
			return err
		}
		plan, err := db.readPlan(ctx, tx, p, r.release, r.state.Digest)
		if err != nil {
			return err
		}
		t := r.state.Tasks[task]
		field := plan.ArtifactInput(t.Node, port)
		if field == "" || db.Pack.Pool(t.Uses) != p.Pool {
			return ErrDenied
		}
		if err = held(ctx, tx, p, &session, task, epoch); err != nil {
			return err
		}
		if err = workerGrant(ctx, tx, p, task, attempt, epoch); err != nil {
			return err
		}
		var id, media, digest string
		err = tx.QueryRow(ctx, `SELECT o.id,o.media,o.digest,o.payload FROM wf.flow_pin f
 JOIN wf.flow_object o ON (o.tenant,o.ns,o.id)=(f.tenant,f.ns,f.object_id)
 JOIN wf.tasks t ON (t.tenant,t.ns,t.run_id)=(f.tenant,f.ns,f.run_id)
 WHERE f.tenant=$1 AND f.ns=$2 AND f.run_id=$3 AND f.field=$4
 AND t.id=$5 AND t.visit_id=$6 AND t.state='RUNNING' AND t.epoch=$7 AND t.due_at>clock_timestamp()`,
			p.Tenant, p.Namespace, run, field, task, t.Visit, epoch).Scan(&id, &media, &digest, &data)
		if errors.Is(err, pgx.ErrNoRows) {
			// The lease ended between the grant and the read.
			return ErrStale
		}
		if err != nil {
			return err
		}
		meta := descriptor(id, media, data)
		if meta["sha256"] != digest || !reflect.DeepEqual(meta, r.state.Visits[t.Visit].Input[port]) || !reflect.DeepEqual(meta, r.state.Input[field]) {
			return ErrEvidence
		}
		if offset < 0 || offset >= len(data) {
			return kernel.ErrInput
		}
		event := db.ID()
		_, err = tx.Exec(ctx, "INSERT INTO wf.audit VALUES($1,$2,$3,$4,'readFlowObject',$5,$6,'allow','workflow/task-input',$3,$7,$8)", p.Tenant, p.Namespace, event, p.Actor, hash(task), digest, db.now(), id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}
