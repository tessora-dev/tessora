package transport

import (
	"crypto/rand"
	"testing"

	"example.com/tessora/tests/layers"
)

// The gate of phase 3a needs a pair (ADR 008, "The phase 1 gate"): the same
// flow on the same case is accepted with the process management module and
// refused without it, because no handler is registered. A refusal alone
// would also be what a flow gets whose case has no evidence. The half that
// links no module at all is tests/layers/core.
func TestLayersHumanPair(t *testing.T) {
	l := evidenceLab(t)
	in := l.caseInput()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: 1.0.0\nnamespace: '" + l.scope.Namespace + "'\nstart: first\nnodes:\n" + layers.HumanFlow)
	plan, err := l.db.Pack.Compile(src)
	check(t, err)
	rel, err := l.db.Publish(t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
	check(t, err)
	owner := l.scope
	owner.Actor = "bob"
	core := l.db
	core.Operations, core.Waits, core.Cases, core.Incidents = nil, nil, nil, nil
	refused, err := core.Start(t.Context(), owner, rand.Text(), rel.ID, rand.Text(), in)
	check(t, err)
	if refused.Status != "INCIDENT" {
		t.Fatal(refused)
	}
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='INVALID_SCHEMA' AND run_id='"+refused.ID+"'", 1)
	l.count("human_task WHERE ns=$1", 0)
	accepted, err := l.db.Start(t.Context(), owner, rand.Text(), rel.ID, rand.Text(), in)
	check(t, err)
	if accepted.Status != "WAITING" {
		t.Fatal(accepted)
	}
	l.count("human_task WHERE ns=$1 AND run_id='"+accepted.ID+"' AND status='CLAIMED' AND assignee='john'", 1)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED'", 1)
}

// In a scope that requires two people, one person cannot close with the
// module either. TestProtectedScope of tests/layers/core is the same check
// on a composition that links no module.
func TestLayersProtectedScope(t *testing.T) {
	l, _ := incidentLab(t)
	_, f := l.failedRun("failure")
	l.recover("ops", f.Run, rand.Text(), l.closing(f.Run), 403)
	l.closed(0)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
}
