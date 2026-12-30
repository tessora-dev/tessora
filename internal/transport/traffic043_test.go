package transport

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func traffic043ReleaseID(t *testing.T, l *lab, runID string) string {
	t.Helper()
	var releaseID string
	check(t, l.admin.QueryRow(
		t.Context(),
		"SELECT release_id FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3",
		l.scope.Tenant, l.scope.Namespace, runID,
	).Scan(&releaseID))
	return releaseID
}

func traffic043Set(t *testing.T, l *lab, user, path, job string, rev int, pct any, status int) obj {
	t.Helper()
	res := l.call(user, path, obj{
		"action":   "setTraffic",
		"job":      job,
		"revision": rev,
		"percent":  pct,
	}, status)
	if status == 200 {
		upgrade042NoLeak(t, res)
	}
	return res
}

func traffic043Expect(t *testing.T, res obj, wantRev, wantPct int) {
	t.Helper()
	if res["revision"] != float64(wantRev) || res["percent"] != float64(wantPct) {
		t.Fatalf("setTraffic got revision=%v percent=%v want revision=%d percent=%d (%v)",
			res["revision"], res["percent"], wantRev, wantPct, res)
	}
}

func traffic043RunCountByRelease(t *testing.T, l *lab, releaseID string, want int) {
	t.Helper()
	var got int
	check(t, l.admin.QueryRow(
		t.Context(),
		"SELECT count(*) FROM wf.runs WHERE tenant=$1 AND ns=$2 AND release_id=$3",
		l.scope.Tenant, l.scope.Namespace, releaseID,
	).Scan(&got))
	if got != want {
		t.Fatalf("runs for tenant=%s release=%s got %d want %d", l.scope.Tenant, releaseID, got, want)
	}
}

func TestTraffic043Switch(t *testing.T) {
	l, v1, v2, _, path := upgrade042Setup(t, 3)
	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-43"}, 200)
	upgrade042NoLeak(t, planned)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	ctx := t.Context()
	owner := l.scope
	owner.Actor = "bob"

	// 0%: new routed starts land on source v1.
	traffic043Expect(t, traffic043Set(t, l, "ops", path, job, 0, 0, 200), 1, 0)
	key0, biz0 := rand.Text(), rand.Text()
	in0 := obj{"items": []any{"secret-r0"}}
	run0, err := l.db.StartRouted(ctx, owner, key0, job, biz0, in0)
	check(t, err)
	if got := traffic043ReleaseID(t, l, run0.ID); got != v1.ID {
		t.Fatalf("percent=0 routed to %s want %s", got, v1.ID)
	}

	// Switch 0 -> 100%: replaying key0 keeps v1, mutating input is rejected,
	// and a fresh start routes to destination v2.
	traffic043Expect(t, traffic043Set(t, l, "ops", path, job, 1, 100, 200), 2, 100)

	replay0, err := l.db.StartRouted(ctx, owner, key0, job, biz0, in0)
	check(t, err)
	if replay0.ID != run0.ID {
		t.Fatalf("replay0 returned run %s want %s", replay0.ID, run0.ID)
	}
	if got := traffic043ReleaseID(t, l, replay0.ID); got != v1.ID {
		t.Fatalf("replay0 switched release to %s want %s", got, v1.ID)
	}

	if _, err := l.db.StartRouted(ctx, owner, key0, job, biz0, obj{"items": []any{"secret-tampered"}}); !errors.Is(err, store.ErrReused) {
		t.Fatalf("same key with changed input got %v want ErrReused", err)
	}

	key100, biz100 := rand.Text(), rand.Text()
	in100 := obj{"items": []any{"secret-r100"}}
	run100, err := l.db.StartRouted(ctx, owner, key100, job, biz100, in100)
	check(t, err)
	if run100.ID == run0.ID {
		t.Fatalf("fresh routed start reused run %s", run0.ID)
	}
	if got := traffic043ReleaseID(t, l, run100.ID); got != v2.ID {
		t.Fatalf("percent=100 routed to %s want %s", got, v2.ID)
	}

	// Switch 100 -> 0%: replaying key100 keeps v2, mutating input is rejected,
	// and a fresh start routes back to source v1.
	traffic043Expect(t, traffic043Set(t, l, "ops", path, job, 2, 0, 200), 3, 0)

	replay100, err := l.db.StartRouted(ctx, owner, key100, job, biz100, in100)
	check(t, err)
	if replay100.ID != run100.ID {
		t.Fatalf("replay100 returned run %s want %s", replay100.ID, run100.ID)
	}
	if got := traffic043ReleaseID(t, l, replay100.ID); got != v2.ID {
		t.Fatalf("replay100 switched release to %s want %s", got, v2.ID)
	}

	if _, err := l.db.StartRouted(ctx, owner, key100, job, biz100, obj{"items": []any{"secret-changed"}}); !errors.Is(err, store.ErrReused) {
		t.Fatalf("same key100 with changed input got %v want ErrReused", err)
	}

	runBack, err := l.db.StartRouted(ctx, owner, rand.Text(), job, rand.Text(), obj{"items": []any{"secret-back"}})
	check(t, err)
	if runBack.ID == run0.ID || runBack.ID == run100.ID {
		t.Fatalf("fresh start after rollback reused run %s", runBack.ID)
	}
	if got := traffic043ReleaseID(t, l, runBack.ID); got != v1.ID {
		t.Fatalf("percent=0 rollback routed to %s want %s", got, v1.ID)
	}

	// Replays and rejected starts must not create extra runs.
	traffic043RunCountByRelease(t, l, v1.ID, 5)
	traffic043RunCountByRelease(t, l, v2.ID, 1)
}

func TestTraffic043Guards(t *testing.T) {
	l, v1, v2, _, path := upgrade042Setup(t, 3)
	planned := l.call("ops", path, obj{"action": "planUpgrade", "release": v2.ID, "reference": "OPS-43"}, 200)
	upgrade042NoLeak(t, planned)
	job, ok := planned["job"].(string)
	if !ok || job == "" {
		t.Fatalf("planUpgrade missing job: %v", planned)
	}

	// Non-operator denied.
	traffic043Set(t, l, "john", path, job, 0, 0, 403)

	// Invalid percentages rejected with 422 without advancing revision.
	for _, badPct := range []any{-1, 101, 1.5, "50"} {
		traffic043Set(t, l, "ops", path, job, 0, badPct, 422)
	}

	// First valid setTraffic moves revision 0 -> 1.
	traffic043Expect(t, traffic043Set(t, l, "ops", path, job, 0, 0, 200), 1, 0)
	traffic043Set(t, l, "john", path, job, 1, 100, 403)

	// Stale revision rejected with 409.
	traffic043Set(t, l, "ops", path, job, 0, 100, 409)

	// Advance revision 1 -> 2, then reject stale/future revisions.
	traffic043Expect(t, traffic043Set(t, l, "ops", path, job, 1, 100, 200), 2, 100)
	traffic043Set(t, l, "ops", path, job, 0, 50, 409)
	traffic043Set(t, l, "ops", path, job, 1, 50, 409)
	traffic043Set(t, l, "ops", path, job, 9, 50, 409)

	// Same-key replay on setTraffic succeeds without bumping revision; mutated payload returns 409.
	key := rand.Text()
	setBack := obj{"action": "setTraffic", "job": job, "revision": 2, "percent": 0}
	traffic043Expect(t, upgrade042CallKey(t, l, "ops", path, key, setBack, 200), 3, 0)
	traffic043Expect(t, upgrade042CallKey(t, l, "ops", path, key, setBack, 200), 3, 0)
	upgrade042CallKey(t, l, "ops", path, key, obj{"action": "setTraffic", "job": job, "revision": 2, "percent": 50}, 409)

	// Cross-tenant isolation in the same namespace: tenant beta cannot touch acme's job or route through it.
	ctx := t.Context()
	l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('beta',$1,'ops','https://test.invalid','ops','workflow-operator','sales')")
	betaSameScope := store.Principal{Tenant: "beta", Namespace: l.scope.Namespace, Actor: "kernel"}
	betaSess, err := l.db.NewSession(ctx, betaSameScope, "https://test.invalid", "ops", l.now.Add(time.Hour))
	check(t, err)
	betaSameNS := &lab{
		t:        t,
		db:       l.db,
		admin:    l.admin,
		scope:    betaSameScope,
		now:      l.now,
		sessions: map[string]store.Session{"ops": betaSess},
	}
	betaSameNS.api = AccessHandler(betaSameNS.db, betaSameNS.scope, nil)
	traffic043Set(t, betaSameNS, "ops", path, job, 3, 100, 404)

	betaOwner := betaSameScope
	betaOwner.Actor = "bob"
	if _, err := betaSameNS.db.StartRouted(ctx, betaOwner, rand.Text(), job, rand.Text(), obj{"items": []any{"secret-cross"}}); err == nil {
		t.Fatal("cross-tenant StartRouted unexpectedly succeeded")
	}
	var leaked int
	check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.runs WHERE tenant='beta' AND ns=$1", l.scope.Namespace).Scan(&leaked))
	if leaked != 0 {
		t.Fatalf("cross-tenant StartRouted created %d beta runs", leaked)
	}

	// Independent tenant beta configuring 100% on its own job must not affect acme's 0% routing.
	beta := operatorLab(t)
	beta.scope.Tenant = "beta"
	beta.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('beta',$1,'ops','https://test.invalid','ops','workflow-operator','sales')")
	s, err := beta.db.NewSession(ctx, beta.scope, "https://test.invalid", "ops", beta.now.Add(time.Hour))
	check(t, err)
	beta.sessions["ops"] = s
	beta.api = AccessHandler(beta.db, beta.scope, nil)
	betaV1, betaV2 := beta.upgradePair(map040(beta.mixedRelease(mixedForward).Digest))
	betaRoot := beta.mixedStart(betaV1, obj{"items": []any{"beta-1", "beta-2", "beta-3"}})
	betaPath := "registry/runs/" + betaRoot.ID + "/recovery"
	betaPlan := beta.call("ops", betaPath, obj{"action": "planUpgrade", "release": betaV2.ID, "reference": "OPS-43"}, 200)
	betaJob, ok := betaPlan["job"].(string)
	if !ok || betaJob == "" {
		t.Fatalf("beta planUpgrade missing job: %v", betaPlan)
	}
	traffic043Expect(t, traffic043Set(t, beta, "ops", betaPath, betaJob, 0, 100, 200), 1, 100)

	betaUser := beta.scope
	betaUser.Actor = "bob"
	betaRun, err := beta.db.StartRouted(ctx, betaUser, rand.Text(), betaJob, rand.Text(), obj{"items": []any{"beta-new"}})
	check(t, err)
	if got := traffic043ReleaseID(t, beta, betaRun.ID); got != betaV2.ID {
		t.Fatalf("beta percent=100 routed to %s want %s", got, betaV2.ID)
	}

	acmeUser := l.scope
	acmeUser.Actor = "bob"
	acmeRun, err := l.db.StartRouted(ctx, acmeUser, rand.Text(), job, rand.Text(), obj{"items": []any{"secret-acme"}})
	check(t, err)
	if got := traffic043ReleaseID(t, l, acmeRun.ID); got != v1.ID {
		t.Fatalf("acme percent=0 affected by beta: routed to %s want %s", got, v1.ID)
	}
}
