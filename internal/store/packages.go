package store

import (
	"context"
	"strings"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"github.com/jackc/pgx/v5"
)

// Serialize owner revocation with every consumer's admission, including
// the first install where no row exists yet. No execution data crosses scopes.
func packageLock(ctx context.Context, tx pgx.Tx, p Principal, digest string, write bool) error {
	q := "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,0))"
	if write {
		q = "SELECT pg_advisory_xact_lock(hashtextextended($1,0))"
	}
	_, err := tx.Exec(ctx, q, p.Tenant+"/"+digest)
	return err
}

func exportStatus(ctx context.Context, tx pgx.Tx, p Principal, digest, owner string) (string, error) {
	var state string
	err := tx.QueryRow(ctx, `SELECT status FROM wf.package_export WHERE tenant=$1 AND ns=$2 AND digest=$3 AND recipient=$4 AND classification='public'`, p.Tenant, owner, digest, p.Namespace).Scan(&state)
	if err == pgx.ErrNoRows {
		return "REVOKED", nil
	}
	return state, err
}

func binding(ctx context.Context, tx pgx.Tx, p Principal, digest string) (string, string, error) {
	var state, owner string
	err := tx.QueryRow(ctx, "SELECT status,provider FROM wf.package_binding WHERE tenant=$1 AND ns=$2 AND digest=$3", p.Tenant, p.Namespace, digest).Scan(&state, &owner)
	if err == pgx.ErrNoRows {
		return "PUBLISHED", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if owner != p.Namespace {
		grant, err := exportStatus(ctx, tx, p, digest, owner)
		if err != nil {
			return "", "", err
		}
		// A consumer may restrict an installation further than its owner.
		if state != "REVOKED" && (grant == "REVOKED" || grant == "RETIRED" || state == "ACTIVE") {
			state = grant
		}
	}
	return state, owner, nil
}

// The existing lab release and fixture services carry their built-in signed
// locks. Studio always requires an explicit installation, even in the lab.
func requirePackage(ctx context.Context, tx pgx.Tx, p Principal, digest string, lab, locked bool) error {
	if err := packageLock(ctx, tx, p, digest, false); err != nil {
		return err
	}
	state, _, err := binding(ctx, tx, p, digest)
	if err != nil {
		return err
	}
	if state == "ACTIVE" || state == "DEPRECATED" || locked && state == "RETIRED" || lab && state == "PUBLISHED" {
		return nil
	}
	return ErrDenied
}
func requireText(ctx context.Context, tx pgx.Tx, p Principal, lab, locked bool) error {
	digest, err := registry.TextDigest()
	if err != nil {
		return err
	}
	return requirePackage(ctx, tx, p, digest, lab, locked)
}

// Only the built-in text package is transferable between namespaces.
func (db Store) packageAccess(digest string) (transferable bool, err error) {
	text, err := registry.TextDigest()
	if err != nil {
		return false, err
	}
	if digest == text {
		return true, nil
	}
	agent, err := db.Pack.AgentDigest()
	if err != nil || digest != agent {
		return false, ErrDenied
	}
	return false, nil
}

func (db Store) changePackage(ctx context.Context, tx pgx.Tx, p Principal, c StudioCommand) (Object, error) {
	transferable, err := db.packageAccess(c.Digest)
	if err != nil {
		return nil, err
	}
	if err = packageLock(ctx, tx, p, c.Digest, true); err != nil {
		return nil, err
	}
	state, owner, err := binding(ctx, tx, p, c.Digest)
	if err != nil {
		return nil, err
	}
	if state == "REVOKED" {
		return nil, ErrDenied
	}
	t, n, d := p.Tenant, p.Namespace, c.Digest
	switch c.Action {
	case "export":
		if state != "ACTIVE" || owner != n || c.Recipient == n || !transferable || c.Classification != "public" {
			return nil, ErrDenied
		}
		_, err = tx.Exec(ctx, "INSERT INTO wf.package_export(tenant,ns,digest,recipient,classification) VALUES($1,$2,$3,$4,'public') ON CONFLICT DO NOTHING", t, n, d, c.Recipient)
		return Object{"recipient": c.Recipient, "digest": d, "classification": "public"}, err
	case "install":
		if state != "PUBLISHED" {
			return nil, kernel.ErrConflict
		}
		owner = n
		if c.Provider != "" && c.Provider != n {
			if c.Classification != "public" || !transferable {
				return nil, ErrDenied
			}
			grant, e := exportStatus(ctx, tx, p, d, c.Provider)
			if e != nil {
				return nil, e
			}
			if grant != "ACTIVE" {
				return nil, ErrDenied
			}
			// A previously locked local release cannot silently change providers.
			var used bool
			if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.releases WHERE tenant=$1 AND ns=$2 AND lockfile ?| ARRAY['text.length@1.0.0','text.echo@1.0.0','lab.echo@1.0.0','lab.length@1.0.0'])", t, n).Scan(&used); e != nil {
				return nil, e
			}
			if used {
				return nil, kernel.ErrConflict
			}
			owner = c.Provider
		}
		state = "ACTIVE"
	case "deprecate":
		if state != "ACTIVE" {
			return nil, kernel.ErrConflict
		}
		state = "DEPRECATED"
	case "retire":
		if state != "DEPRECATED" {
			return nil, kernel.ErrConflict
		}
		state = "RETIRED"
	case "revoke":
		if owner == "" {
			owner = n
		}
		state = "REVOKED"
	default:
		return nil, kernel.ErrInput
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.package_binding VALUES($1,$2,$3,$4,$2,$5,$6,$7)
 ON CONFLICT(tenant,ns,digest) DO UPDATE SET status=excluded.status,actor=excluded.actor,changed_at=excluded.changed_at`, t, n, d, owner, state, p.Actor, db.now())
	if err != nil {
		return nil, err
	}
	if owner == n && state != "ACTIVE" {
		_, err = tx.Exec(ctx, "UPDATE wf.package_export SET status=$4 WHERE tenant=$1 AND ns=$2 AND digest=$3", t, n, d, state)
	}
	return Object{"digest": d, "status": state, "provider": owner, "billing": n}, err
}

func (db Store) catalog(ctx context.Context, tx pgx.Tx, p Principal, admin bool, c StudioCommand) (Object, error) {
	pkgs, err := db.Pack.Packages()
	if err != nil {
		return nil, err
	}
	items := []Object{}
	for _, pkg := range pkgs {
		transferable, err := db.packageAccess(pkg.Digest)
		if err != nil {
			return nil, err
		}
		if err = packageLock(ctx, tx, p, pkg.Digest, false); err != nil {
			return nil, err
		}
		state, owner, e := binding(ctx, tx, p, pkg.Digest)
		if e != nil {
			return nil, e
		}
		if !admin && state != "ACTIVE" && state != "DEPRECATED" {
			continue
		}
		item := Object{"package": pkg, "status": state, "provider": owner, "billing": p.Namespace, "execution": p.Namespace}
		if admin && state == "REVOKED" {
			// Immutable locks plus the durable revocation form the open incident
			// set, including releases in a recipient namespace.
			q := "SELECT id FROM wf.releases WHERE tenant=$1 AND ns=$2 AND lockfile ?| ARRAY['text.length@1.0.0','text.echo@1.0.0','lab.echo@1.0.0','lab.length@1.0.0'] ORDER BY id"
			args := []any{p.Tenant, p.Namespace}
			if !transferable {
				args = append(args, pkg.Digest)
				q = "SELECT id FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND manifest=$3 AND state IN ('model','tool') ORDER BY id"
			}
			rows, e := tx.Query(ctx, q, args...)
			if e != nil {
				return nil, e
			}
			ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
			if e != nil {
				return nil, e
			}
			item["incidents"] = Object{"code": "PACKAGE_REVOKED", "affected": ids}
		}
		var filtered []Object
		for _, m := range pkg.Manifests {
			if !strings.Contains(m["name"].(string), c.Text) {
				continue
			}
			if c.InputType != "" && m["inputs"].(Object)["type"] != c.InputType {
				continue
			}
			filtered = append(filtered, m)
		}
		if len(filtered) > 0 {
			pkg.Manifests = filtered
			item["package"] = pkg
			items = append(items, item)
		}
	}
	return Object{"items": items}, nil
}

func usesText(lock map[string]string) bool {
	for k := range lock {
		if strings.HasPrefix(k, "text.") || strings.HasPrefix(k, "lab.") {
			return true
		}
	}
	return false
}

func (db Store) comparePackage(c StudioCommand) (Object, error) {
	pkgs, err := db.Pack.Packages()
	if err != nil {
		return nil, err
	}
	for _, pkg := range pkgs {
		if pkg.Digest != c.Digest {
			continue
		}
		for _, m := range pkg.Manifests {
			if c.Capability != m["name"].(string)+"@"+m["version"].(string) {
				continue
			}
			changes := registry.Compare(m, c.Candidate)
			return Object{"incompatible": changes, "compatible": len(changes) == 0, "installable": false}, nil
		}
	}
	return nil, ErrHidden
}
