package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// A missing binding must not redirect an invitation reader to ordinary downloads.
func (i identity) invitationHandle() (bool, error) {
	invited := i.pack.InvitationHandle(i.Role)
	if invited != i.allows("bid", "read") {
		return false, ErrHidden
	}
	return invited, nil
}

// Invitation handles are opaque references for a checked proxy. The bearer
// must still have the original session and invitation on every use.
func (db Store) Resource(ctx context.Context, p Principal, c Credentials, op, rfq, id string) (any, error) {
	return db.access(ctx, p, c, op, id, func(tx pgx.Tx, i identity) (any, error) {
		if op == "downloadBytes" {
			return db.download(ctx, tx, i, id, true)
		}
		if op == "getArtifactHandle" || op == "resolveHandle" {
			invited, err := i.invitationHandle()
			if err != nil {
				return nil, err
			}
			if !invited {
				if op == "resolveHandle" {
					return nil, ErrHidden
				}
				return db.download(ctx, tx, i, id, false)
			}
		}
		if op == "getBid" {
			if !i.allows("bid", "read") {
				return nil, ErrHidden
			}
		} else if !i.allows("artifact", "download") {
			return nil, ErrHidden
		}
		var artifact string
		resource := id
		var projection Object
		var closes time.Time
		var revision int64
		var grantRevision int64
		var expiry time.Time
		if op == "resolveHandle" {
			err := tx.QueryRow(ctx, `SELECT resource,expiry,invitation_revision FROM wf.grants
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND audience=$4 AND auth_ref=$5
 AND action='read' AND policy_revision=$6 AND revoked_at IS NULL FOR SHARE`, i.Tenant, i.Namespace, id, i.Actor, i.ref, i.revision).Scan(&resource, &expiry, &grantRevision)
			if err != nil {
				return nil, err
			}
		}
		err := tx.QueryRow(ctx, `SELECT b.artifact,b.projection,v.closes_at,v.revision
 FROM wf.bid_access b JOIN wf.invitation v USING(tenant,ns,rfq,vendor)
 WHERE b.tenant=$1 AND b.ns=$2 AND v.actor=$3 AND
 CASE WHEN $4 THEN b.rfq=$5 AND b.id=$6 ELSE b.artifact=$6 END FOR SHARE`, i.Tenant, i.Namespace, i.Actor, op == "getBid", rfq, resource).Scan(&artifact, &projection, &closes, &revision)
		if err != nil {
			return nil, err
		}
		now := db.now()
		if !now.Before(closes) || !now.Before(i.expiry) {
			return nil, ErrHidden
		}
		switch op {
		case "getBid":
			return Object{"id": id, "projection": projection}, nil
		case "resolveHandle":
			if grantRevision != revision || !now.Before(expiry) {
				return nil, ErrHidden
			}
			return Object{"id": artifact, "projection": projection}, nil
		case "getArtifactHandle":
			handle := db.ID()
			expiry = now.Add(time.Minute)
			if closes.Before(expiry) {
				expiry = closes
			}
			if i.expiry.Before(expiry) {
				expiry = i.expiry
			}
			_, err = tx.Exec(ctx, `INSERT INTO wf.grants(tenant,ns,id,audience,resource,action,expiry,policy_revision,auth_ref,invitation_revision)
 VALUES($1,$2,$3,$4,$5,'read',$6,$7,$8,$9)`, i.Tenant, i.Namespace, handle, i.Actor, artifact, expiry, i.revision, i.ref, revision)
			return Object{"id": artifact, "handle": handle, "expiresAt": expiry}, err
		}
		return nil, ErrHidden
	})
}

// The immutable attempt references the grant issued at claim. Workers never
// select a grant, audience or resource in a result envelope.
func workerGrant(ctx context.Context, tx pgx.Tx, p Principal, task, attempt string, epoch int) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT g.id FROM wf.grants g JOIN wf.attempts a
 ON (a.tenant,a.ns,a.grant_id,a.id,a.epoch,a.task_id,a.worker_id)=
 (g.tenant,g.ns,g.id,g.attempt,g.epoch,g.resource,g.audience)
 WHERE g.tenant=$1 AND g.ns=$2 AND g.audience=$3 AND g.resource=$4 AND g.attempt=$5
 AND g.epoch=$6 AND g.action='dispatch' AND g.policy_revision=1 AND g.revoked_at IS NULL
 AND g.expiry>clock_timestamp() FOR UPDATE OF g`, p.Tenant, p.Namespace, p.Actor, task, attempt, epoch).Scan(&id)
	if err == pgx.ErrNoRows {
		return ErrStale
	}
	return err
}
