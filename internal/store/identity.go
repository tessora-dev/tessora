package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
)

func (db Store) now() time.Time {
	if db.Now != nil {
		return db.Now().UTC()
	}
	return time.Now().UTC()
}
func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

type Login struct{ Nonce, Verifier string }

func (db Store) BeginLogin(ctx context.Context, scope Principal, state string, l Login) error {
	return db.transaction(ctx, scope, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, scope, "restore", false); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO wf.login_state VALUES($1,$2,$3,$4,$5,$6)", scope.Tenant, scope.Namespace, hash(state), l.Nonce, l.Verifier, db.now().Add(5*time.Minute))
		return err
	})
}
func (db Store) ConsumeLogin(ctx context.Context, scope Principal, state string) (Login, error) {
	var l Login
	err := db.transaction(ctx, scope, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, scope, "restore", false); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "DELETE FROM wf.login_state WHERE tenant=$1 AND ns=$2 AND digest=$3 AND expires_at>$4 RETURNING nonce,verifier", scope.Tenant, scope.Namespace, hash(state), db.now()).Scan(&l.Nonce, &l.Verifier)
	})
	return l, err
}

type Session struct {
	Token, CSRF string
	Expiry      time.Time
}

// NewSession accepts only the verified OIDC issuer and subject. It never
// auto-provisions a user or imports role claims from an identity token.
func (db Store) NewSession(ctx context.Context, scope Principal, issuer, subject string, expiry time.Time) (Session, error) {
	s := Session{db.ID(), db.ID(), expiry.UTC()}
	now := db.now()
	if issuer == "" || subject == "" || !expiry.After(now) {
		return Session{}, ErrDenied
	}
	if s.Expiry.After(now.Add(time.Hour)) {
		s.Expiry = now.Add(time.Hour)
	}
	err := db.transaction(ctx, scope, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, scope, "restore", false); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO wf.auth_session(tenant,ns,digest,actor,issuer,subject,member_revision,csrf,expiry)
 SELECT tenant,ns,$5,actor,issuer,subject,revision,$6,$7 FROM wf.member
 WHERE tenant=$1 AND ns=$2 AND issuer=$3 AND subject=$4 AND active`, scope.Tenant, scope.Namespace, issuer, subject, hash(s.Token), hash(s.CSRF), s.Expiry)
		if err == nil && tag.RowsAffected() != 1 {
			return ErrDenied
		}
		return err
	})
	if err != nil {
		return Session{}, err
	}
	return s, nil
}

type Credentials struct {
	Token, CSRF string
	CookieWrite bool
}
type identity struct {
	pack *domainpack.Pack
	Principal
	ref, domain string
	revision    int64
	expiry      time.Time
}

func (i identity) allows(resource, action string) bool {
	return i.pack.Allows(i.Principal, i.domain, resource, action)
}

func (db Store) authenticate(ctx context.Context, tx pgx.Tx, p Principal, c Credentials) (identity, error) {
	i := identity{ref: hash(c.Token), pack: db.Pack}
	var csrf string
	err := tx.QueryRow(ctx, `SELECT m.tenant,m.ns,m.actor,m.role,m.revision,s.csrf,s.expiry
 FROM wf.auth_session s JOIN wf.member m USING(tenant,ns,actor,issuer,subject)
 WHERE s.tenant=$1 AND s.ns=$2 AND s.digest=$3 AND s.revoked_at IS NULL AND m.active AND m.revision=s.member_revision FOR SHARE`, p.Tenant, p.Namespace, i.ref).Scan(&i.Tenant, &i.Namespace, &i.Actor, &i.Role, &i.revision, &csrf, &i.expiry)
	if err == pgx.ErrNoRows {
		return i, ErrUnauthenticated
	}
	if err != nil {
		return i, err
	}
	if !db.now().Before(i.expiry) {
		return i, ErrUnauthenticated
	}
	if c.CookieWrite && subtle.ConstantTimeCompare([]byte(hash(c.CSRF)), []byte(csrf)) != 1 {
		return i, ErrDenied
	}
	i.domain = p.Tenant + "/" + p.Namespace
	return i, nil
}

var ErrUnauthenticated = errors.New("UNAUTHENTICATED")

// Access checks the session inside the same scoped transaction as resource
// authorization. Denials are committed without retaining request contents.
func (db Store) access(ctx context.Context, scope Principal, c Credentials, op, id string, fn func(pgx.Tx, identity) (any, error)) (any, error) {
	var out any
	var denied error
	err := db.transaction(ctx, scope, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, scope, "restore", false); err != nil {
			return err
		}
		denied = nil
		i, err := db.authenticate(ctx, tx, scope, c)
		if err != nil {
			return err
		}
		// Roll back the operation on denial, retaining only the audit row.
		err = pgx.BeginFunc(ctx, tx, func(work pgx.Tx) error {
			switch op {
			case "getPurchase", "changePurchase", "getCase", "getRun":
			default:
				if e := admit(ctx, work, scope); e != nil {
					return e
				}
			}
			var e error
			out, e = fn(work, i)
			return e
		})
		outcome := "allow"
		if ((op == "reviewIncidents" || op == "reviewEffects") && (err == ErrReused || err == kernel.ErrConflict)) || err == ErrHidden || err == ErrDenied || err == pgx.ErrNoRows || err == ErrEvidence {
			denied = err
			if denied == pgx.ErrNoRows {
				denied = ErrHidden
			}
			outcome = "deny"
		} else if err != nil {
			return err
		}
		var version string
		if op == "downloadBytes" {
			e := tx.QueryRow(ctx, `SELECT a.object_version FROM wf.download_grant g JOIN wf.artifacts a
 ON (a.tenant,a.ns,a.id)=(g.tenant,g.ns,g.artifact_id)
 WHERE g.tenant=$1 AND g.ns=$2 AND g.id=$3 AND g.auth_ref=$4`, i.Tenant, i.Namespace, id, i.ref).Scan(&version)
			if e != nil && e != pgx.ErrNoRows {
				return e
			}
		}
		event := db.ID()
		if denied == ErrEvidence {
			_, err = tx.Exec(ctx, `INSERT INTO wf.evidence_incident(tenant,ns,id,category,scope_ref,evidence_ref,opened_at)
 VALUES($1,$2,$3,'MISSING_EVIDENCE',$4,$5,$6) ON CONFLICT DO NOTHING`, i.Tenant, i.Namespace, event, op, hash(id), db.now())
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO wf.audit VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''))", i.Tenant, i.Namespace, event, i.Actor, op, hash(id), hash(op+"/"+id), outcome, "access/"+op, event, db.now(), version)
		return err
	})
	if err != nil {
		return nil, err
	}
	if denied != nil {
		return nil, denied
	}
	return out, nil
}
