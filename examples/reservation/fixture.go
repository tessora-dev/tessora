// Package reservation is an offline example of a versioned external
// provider. Its immutable records live outside the workflow database.
// Use a dedicated private directory and synthetic material only.
package reservation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"example.com/tessora/sdk/go/effect"
)

const Version = "reservation@1.0.0"

type Fixture struct{ Directory string }

var key = regexp.MustCompile(`^[0-9a-f]{64}$`)
var invalid = errors.New("reservation evidence unavailable")

func (f Fixture) Prepare(ctx context.Context, q effect.Request) error {
	if !filepath.IsAbs(f.Directory) || !key.MatchString(q.Key) || !q.Action.Valid() || q.Action.Provider != Version {
		return invalid
	}
	if q.Reverse {
		if q.Action.Name != "release" || !key.MatchString(q.OriginalReceipt) {
			return invalid
		}
		b, err := os.ReadFile(filepath.Join(f.Directory, q.OriginalReceipt))
		var prior effect.Fact
		if err != nil || json.Unmarshal(b, &prior) != nil || !prior.Matches(prior.Request) || prior.Outcome != effect.Confirmed ||
			prior.Request.Key != q.OriginalReceipt || prior.Receipt != q.OriginalReceipt || prior.Request.Reverse ||
			prior.Request.Tenant != q.Tenant || prior.Request.Namespace != q.Namespace || prior.Request.Run != q.Run ||
			prior.Request.Position != q.Position || prior.Request.Plan != q.Plan || prior.Request.Release != q.Release {
			return invalid
		}
	} else if q.OriginalReceipt != "" || (q.Action.Name != "reserve" && q.Action.Name != "refuse") {
		return invalid
	}
	return ctx.Err()
}

func (f Fixture) Submit(ctx context.Context, q effect.Request) (effect.Fact, error) {
	return f.record(ctx, q, false)
}

// Seal competes for the same immutable pathname as Submit. Only the
// winner may install a fact. The loser reads that winner, even on retry.
func (f Fixture) Seal(ctx context.Context, q effect.Request) (effect.Fact, error) {
	return f.record(ctx, q, true)
}
func (f Fixture) record(ctx context.Context, q effect.Request, seal bool) (effect.Fact, error) {
	var empty effect.Fact
	if err := f.Prepare(ctx, q); err != nil {
		return empty, err
	}
	fact := effect.Fact{Request: q, Receipt: q.Key, Outcome: effect.Confirmed}
	if seal || q.Action.Name == "refuse" {
		fact.Outcome = effect.NotExecuted
	}
	tmp, err := os.CreateTemp(f.Directory, ".pending-")
	if err != nil {
		return empty, err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(fact)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil || closeErr != nil || ctx.Err() != nil {
		return empty, invalid
	}
	if err = os.Link(tmp.Name(), filepath.Join(f.Directory, q.Key)); err != nil && !os.IsExist(err) {
		return empty, err
	}
	dir, err := os.Open(f.Directory)
	if err != nil {
		return empty, err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return empty, err
	}
	return f.Lookup(ctx, q)
}
func (f Fixture) Lookup(ctx context.Context, q effect.Request) (effect.Fact, error) {
	var fact effect.Fact
	if err := f.Prepare(ctx, q); err != nil {
		return fact, err
	}
	b, err := os.ReadFile(filepath.Join(f.Directory, q.Key))
	if err != nil || json.Unmarshal(b, &fact) != nil || !fact.Matches(q) || fact.Receipt != q.Key {
		return effect.Fact{}, invalid
	}
	return fact, nil
}
