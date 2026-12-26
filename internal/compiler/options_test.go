package compiler

import (
	"strings"
	"testing"
)

func TestRecoveryBudget(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	header := "apiVersion: wf/v1\nkind: Workflow\nnamespace: lab\nname: recover\nversion: 1.0.0\nstart: first\nnodes:\n"
	end := "- {id: done, kind: end, edges: {}, outcome: COMPLETED}\n"
	call := "- {id: first, kind: call, uses: 'release:" + a + "', bind: {input: $input, compensate: 'release:" + b + "'}, edges: {ok: done}}\n"
	plan, e := Compile([]byte(header + call + end))
	if e != nil {
		t.Fatal(e)
	}
	if plan.VisitBudget() != 3 || plan.Dependencies()[a] != 1 || plan.Dependencies()[b] != 1 {
		t.Fatal(plan.VisitBudget(), plan.Dependencies())
	}
	fork := strings.Replace(header, "start: first", "start: fork", 1) + "- {id: fork, kind: fork, pair: merge, edges: {a: first, b: other}}\n"
	fork += strings.Replace(call, "ok: done", "ok: merge", 1) + "- {id: other, kind: task, uses: text.echo@1.0.0, bind: {text: test}, edges: {ok: merge}}\n- {id: merge, kind: join, pair: fork, edges: {ok: done}}\n" + end
	if _, e = Compile([]byte(fork)); e == nil || !strings.Contains(e.Error(), "compensate") {
		t.Fatalf("fork: %v", e)
	}
	for _, bad := range []string{a, "latest", strings.ToUpper(b)} {
		if _, e = Compile([]byte(header + strings.Replace(call, b, bad, 1) + end)); e == nil {
			t.Fatal(bad)
		}
	}
}
