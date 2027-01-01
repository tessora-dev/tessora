package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

var ErrEvidence = errors.New("MISSING_EVIDENCE")
var ErrStorage = errors.New("STORAGE_UNAVAILABLE")

type EvidenceCommand struct {
	BusinessKey, InitialDocumentID, Kind, ArtifactID, GrantID, ObjectVersion, Digest, Media, SHA256 string
	Size, Revision                                                                                  int64
}
type artifact struct {
	id, version, digest, status string
	size                        int64
}

func (a artifact) valid(data []byte) bool {
	if int64(len(data)) != a.size || !utf8.Valid(data) || fmt.Sprintf("%x", sha256.Sum256(data)) != a.digest {
		return false
	}
	for _, c := range data {
		if c < 32 && c != '\n' && c != '\t' && c != '\r' {
			return false
		}
	}
	return true
}
func (db Store) read(ctx context.Context, a artifact) ([]byte, error) {
	if db.Objects == nil {
		return nil, ErrStorage
	}
	data, err := db.Objects.Read(ctx, a.version)
	if err != nil || !a.valid(data) {
		return nil, ErrEvidence
	}
	return data, nil
}

// A requester upload is a single-use attempt bound to one authenticated
// session. M1 dispatch grants carry no storage privileges.
func (db Store) Evidence(ctx context.Context, p Principal, c Credentials, op, id, key string, cmd EvidenceCommand) (any, error) {
	return db.access(ctx, p, c, op, id, func(tx pgx.Tx, i identity) (any, error) {
		if !i.allows("case", "write") {
			if id != "" {
				return nil, ErrHidden
			}
			return nil, ErrDenied
		}
		if db.Objects == nil {
			return nil, ErrStorage
		}
		if op == "resolveCase" {
			if db.Cases == nil {
				return nil, ErrHidden
			}
			return db.Cases.View(ctx, db, tx, i, id)
		}
		if key == "" {
			return nil, kernel.ErrInput
		}
		source, _ := registry.Digest([]string{"evidence", i.ref, op, id})
		digest, err := registry.Digest(cmd)
		if err != nil {
			return nil, kernel.ErrInput
		}
		tag, err := tx.Exec(ctx, `INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition)
 VALUES($1,$2,$3,$4,$5,'{}') ON CONFLICT DO NOTHING`, i.Tenant, i.Namespace, source, key, digest)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			var old string
			var receipt json.RawMessage
			err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, source, key).Scan(&old, &receipt)
			if err != nil {
				return nil, err
			}
			if old != digest {
				return nil, ErrReused
			}
			return receipt, nil
		}
		var out Object
		switch op {
		case "uploadGrant":
			grant := db.ID()
			expiry := db.now().Add(10 * time.Minute)
			if i.expiry.Before(expiry) {
				expiry = i.expiry
			}
			_, err = tx.Exec(ctx, "INSERT INTO wf.upload_grant(tenant,ns,id,auth_ref,expiry) VALUES($1,$2,$3,$4,$5)", i.Tenant, i.Namespace, grant, i.ref, expiry)
			out = Object{"grantId": grant, "expiresAt": expiry}
		case "stageArtifact":
			out, err = db.stage(ctx, tx, i, cmd)
		case "verifyArtifact":
			out, err = db.verify(ctx, tx, i, id, cmd)
		case "createCase", "replaceDocument":
			if db.Cases == nil {
				return nil, ErrDenied
			}
			out, err = db.Cases.Attach(ctx, db, tx, i, id, cmd)
			if err == nil && db.Agents {
				caseID := id
				if op == "createCase" {
					caseID = out["id"].(string)
				}
				err = db.beginAgent(ctx, tx, i.Principal, caseID, db.Pack.AgentFlow().OnDocument, "")
			}
		default:
			return nil, ErrDenied
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.inbox SET disposition=$5 WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, source, key, out)
		return out, err
	})
}

func (db Store) stage(ctx context.Context, tx pgx.Tx, i identity, cmd EvidenceCommand) (Object, error) {
	var expiry time.Time
	err := tx.QueryRow(ctx, `SELECT expiry FROM wf.upload_grant WHERE tenant=$1 AND ns=$2 AND id=$3 AND auth_ref=$4 AND revoked_at IS NULL FOR UPDATE`, i.Tenant, i.Namespace, cmd.GrantID, i.ref).Scan(&expiry)
	if err != nil {
		return nil, err
	}
	if !db.now().Before(expiry) {
		return nil, ErrDenied
	}
	id, version, handle := db.ID(), db.ID(), db.ID()
	tag, err := tx.Exec(ctx, `INSERT INTO wf.artifacts(tenant,ns,id,object_version,media,size,digest,owner_attempt,owner_id,classification,expires_at,status,upload_handle)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'case',$10,'STAGED',$11) ON CONFLICT DO NOTHING`,
		i.Tenant, i.Namespace, id, version, cmd.Media, cmd.Size, cmd.SHA256, cmd.GrantID, i.Actor, db.now().Add(24*time.Hour), handle)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, kernel.ErrConflict
	}
	return Object{"artifactId": id, "objectVersion": version, "handle": handle, "grantId": cmd.GrantID, "expiresAt": expiry}, nil
}

func (db Store) staged(ctx context.Context, tx pgx.Tx, i identity, id, handle, grant string) (artifact, error) {
	var a artifact
	var expiry time.Time
	err := tx.QueryRow(ctx, `SELECT a.id,a.object_version,a.digest,a.size,a.status,g.expiry FROM wf.artifacts a
 JOIN wf.upload_grant g ON (a.tenant,a.ns,a.owner_attempt)=(g.tenant,g.ns,g.id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.owner_id=$3 AND g.auth_ref=$4 AND g.revoked_at IS NULL
 AND CASE WHEN $5<>'' THEN a.upload_handle=$5 ELSE a.id=$6 AND g.id=$7 END FOR UPDATE`, i.Tenant, i.Namespace, i.Actor, i.ref, handle, id, grant).Scan(&a.id, &a.version, &a.digest, &a.size, &a.status, &expiry)
	if err != nil {
		return a, err
	}
	if !db.now().Before(expiry) || a.status != "STAGED" {
		return a, ErrHidden
	}
	return a, nil
}

func (db Store) Upload(ctx context.Context, p Principal, c Credentials, handle string, data []byte) (any, error) {
	if db.Objects == nil {
		return nil, ErrStorage
	}
	return db.access(ctx, p, c, "uploadBytes", handle, func(tx pgx.Tx, i identity) (any, error) {
		if !i.allows("case", "write") {
			return nil, ErrHidden
		}
		a, err := db.staged(ctx, tx, i, "", handle, "")
		if err != nil {
			return nil, err
		}
		if !a.valid(data) {
			return nil, kernel.ErrInput
		}
		// The random version key is durable before any bytes leave the server.
		// A lost response can retry only the identical content.
		exists, err := db.Objects.Exists(ctx, a.version)
		if err != nil {
			return nil, err
		}
		if !exists {
			err = db.Objects.Put(ctx, a.version, data)
		} else {
			_, err = db.read(ctx, a)
		}
		return Object{"objectVersion": a.version}, err
	})
}

func (db Store) verify(ctx context.Context, tx pgx.Tx, i identity, id string, cmd EvidenceCommand) (Object, error) {
	a, err := db.staged(ctx, tx, i, id, "", cmd.GrantID)
	if err != nil {
		return nil, err
	}
	if cmd.Revision != 1 || cmd.ObjectVersion != a.version || cmd.Digest != a.digest {
		return nil, kernel.ErrConflict
	}
	if _, err = db.read(ctx, a); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE wf.artifacts SET status='VERIFIED' WHERE tenant=$1 AND ns=$2 AND id=$3", i.Tenant, i.Namespace, id)
	return Object{"id": id, "status": "VERIFIED", "revision": 2}, err
}

func (db Store) download(ctx context.Context, tx pgx.Tx, i identity, id string, redeem bool) (any, error) {
	resource := id
	expiry := i.expiry
	if redeem {
		err := tx.QueryRow(ctx, `SELECT artifact_id,expiry FROM wf.download_grant WHERE tenant=$1 AND ns=$2 AND id=$3 AND auth_ref=$4 AND revoked_at IS NULL FOR SHARE`, i.Tenant, i.Namespace, id, i.ref).Scan(&resource, &expiry)
		if err != nil {
			return nil, err
		}
	}
	var a artifact
	var owner, caseID string
	err := tx.QueryRow(ctx, `SELECT a.object_version,a.digest,a.size,a.status,a.owner_id,d.case_id
 FROM wf.artifacts a JOIN wf.case_document d ON (a.tenant,a.ns,a.id)=(d.tenant,d.ns,d.artifact_id)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.id=$3 FOR SHARE OF a`, i.Tenant, i.Namespace, resource).Scan(&a.version, &a.digest, &a.size, &a.status, &owner, &caseID)
	if err != nil {
		return nil, err
	}
	if owner != i.Actor || !i.allows("case", "write") {
		if db.Cases == nil {
			return nil, ErrHidden
		}
		if err = db.Cases.CanReview(ctx, db, tx, i, caseID, resource); err != nil {
			return nil, err
		}
	}
	if !db.now().Before(expiry) {
		return nil, ErrHidden
	}
	if a.status != "COMMITTED" {
		return nil, ErrEvidence
	}
	if redeem {
		return db.read(ctx, a)
	}
	handle := db.ID()
	if limit := db.now().Add(time.Minute); expiry.After(limit) {
		expiry = limit
	}
	_, err = tx.Exec(ctx, "INSERT INTO wf.download_grant(tenant,ns,id,auth_ref,artifact_id,expiry) VALUES($1,$2,$3,$4,$5,$6)", i.Tenant, i.Namespace, handle, i.ref, resource, expiry)
	return Object{"id": resource, "objectVersion": a.version, "digest": a.digest, "size": a.size, "media": "text/plain", "handle": handle, "expiresAt": expiry}, err
}
