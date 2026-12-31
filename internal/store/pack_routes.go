package store

import (
	"context"
	"encoding/json"

	"example.com/tessora/internal/domainpack"
	"github.com/jackc/pgx/v5"
)

// RouteApplication is trusted host code that serves the routes its Pack
// declares. It runs inside the member's scoped transaction, after the
// session, restore fence and reader checks. It must authorize the subject.
type RouteApplication interface {
	ServeRoute(ctx context.Context, tx pgx.Tx, s Subject, r domainpack.Route, id, key string, body json.RawMessage) (any, error)
}

// PackRoute serves one declared route. An undeclared route, a route of
// another Pack and a host without the application are all hidden.
func (db Store) PackRoute(ctx context.Context, scope Principal, c Credentials, r domainpack.Route, id, key string, body json.RawMessage) (any, error) {
	declared := false
	for _, known := range db.Pack.Routes() {
		declared = declared || known == r
	}
	if !declared || db.Routes == nil {
		return nil, ErrHidden
	}
	// The audited name is prefixed, so no declaration can take the name,
	// or the special handling, of a platform operation.
	return db.access(ctx, scope, c, "pack."+db.Pack.ID()+"."+r.Operation, id, func(tx pgx.Tx, i identity) (any, error) {
		return db.Routes.ServeRoute(ctx, tx, Subject{i.Principal, i.ref}, r, id, key, body)
	})
}
