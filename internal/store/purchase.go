package store

import (
	"context"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// PurchaseCommand preserves the legacy HTTP wire shape. The registered
// application owns its interpretation, ledger and provider protocol.
type PurchaseCommand struct {
	Action, Vendor, Digest, Reason, SealedDigest string
	Revision                                     int64
}

// EffectApplication is trusted host code. Bind must reject unknown pack
// identities or versions, even if a pack declares similar capabilities.
type EffectApplication interface {
	Bind(EffectHost) EffectSession
}
type EffectSession interface {
	Execute(context.Context, pgx.Tx, Subject, string, string, string, PurchaseCommand) (any, error)
	ProcessEffect(context.Context) error
	Quarantine(context.Context, pgx.Tx) error
	VerifyLedger(context.Context, pgx.Tx) error
}
type Subject struct {
	Principal
	SessionRef string
}

// EffectHost is constructed only after admission. Keep the database pool
// private. All new work uses the same scoped principal and restore fence.
type EffectHost struct {
	db    Store
	scope Principal
}

func (h EffectHost) Scope() Principal       { return h.scope }
func (h EffectHost) Pack() *domainpack.Pack { return h.db.Pack }
func (h EffectHost) AgentsEnabled() bool    { return h.db.Agents }
func (h EffectHost) ID() string             { return h.db.ID() }
func (h EffectHost) Now() time.Time         { return h.db.now() }
func (h EffectHost) Scoped(ctx context.Context, fn func(pgx.Tx) error) error {
	return h.db.scoped(ctx, h.scope, fn)
}
func (h EffectHost) Admit(ctx context.Context, tx pgx.Tx) error { return admit(ctx, tx, h.scope) }
func (h EffectHost) Document(ctx context.Context, tx pgx.Tx, id string, rev int64) (DocumentRef, error) {
	return document(ctx, tx, h.scope, id, rev)
}
func (h EffectHost) CheckDocument(ctx context.Context, ref DocumentRef) error {
	_, err := h.db.read(ctx, artifact{version: ref.ObjectVersion, size: ref.Size, digest: ref.Digest})
	return err
}
func (h EffectHost) CheckReport(ctx context.Context, child, digest string) error {
	if h.db.Objects == nil {
		return ErrStorage
	}
	raw, err := h.db.Objects.Read(ctx, reportKey(h.scope, child))
	if err != nil || hash(string(raw)) != digest {
		return ErrEvidence
	}
	return nil
}
func (h EffectHost) Correlate(ctx context.Context, tx pgx.Tx, source, key, id string, rev int64, ref string) (string, error) {
	return correlate(ctx, tx, h.scope, source, key, id, rev, ref)
}
func (h EffectHost) Event(s *kernel.State, kind string, data Object) { h.db.event(s, kind, data) }
func (h EffectHost) LockRun(ctx context.Context, tx pgx.Tx, id string) (kernel.State, error) {
	r, err := lockRun(ctx, tx, h.scope, id)
	return r.state, err
}
func (h EffectHost) Persist(ctx context.Context, tx pgx.Tx, id string, old, next kernel.State) error {
	return h.db.persist(ctx, tx, h.scope, id, old, next)
}
func (db Store) effects(p Principal) EffectSession {
	if db.Application == nil || !db.Pack.Extensions().Has("procurement.purchase") {
		return nil
	}
	return db.Application.Bind(EffectHost{db, p})
}
func (db Store) Purchase(ctx context.Context, scope Principal, c Credentials, op, id, key string, cmd PurchaseCommand) (any, error) {
	if db.Application == nil || !db.Pack.Extensions().Has("procurement.purchase") {
		return nil, ErrHidden
	}
	return db.access(ctx, scope, c, op, id, func(tx pgx.Tx, i identity) (any, error) {
		app := db.effects(i.Principal)
		if app == nil {
			return nil, ErrHidden
		}
		return app.Execute(ctx, tx, Subject{i.Principal, i.ref}, op, id, key, cmd)
	})
}
func (db Store) ProcessEffect(ctx context.Context, p Principal) error {
	if p.Pool != "" || p.Role != "" || !p.Valid() {
		return ErrDenied
	}
	app := db.effects(p)
	if app == nil {
		return ErrDenied
	}
	return app.ProcessEffect(ctx)
}
