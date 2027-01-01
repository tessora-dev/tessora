package compiler

import (
	"strings"
	"testing"
)

const replyFlow = `apiVersion: wf/v1
kind: Workflow
name: confirm
version: 1.0.0
namespace: lab
start: ask
control:
  version: 1
  vars: {}
data:
  text: {type: string, minLength: 1}
nodes:
- id: ask
  kind: wait
  deadline: PT1H
  reply:
    roles: {ticket-system: [approved, rejected], auditor: [rejected]}
    output: {ticket: string, amount: integer}
  edges: {approved: echo, rejected: stop, timeout: stop}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: $nodes.ask.output.ticket}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {text: $nodes.echo.output.text}, edges: {}}
- {id: stop, kind: end, outcome: REJECTED, bind: {text: $input.text}, edges: {}}
`

// ADR 008, section 8: a wait that an outside system answers needs no case.
// The flow names who may answer, with which outcomes and with what data.
func TestReplyWait(t *testing.T) {
	p, err := Compile([]byte(replyFlow))
	if err != nil {
		t.Fatal(err)
	}
	n := p.Node("ask")
	if n.Reply == nil || !p.Segmentable() || n.Timeout().Hours() != 1 {
		t.Fatal("declaration lost")
	}
	good := map[string]any{"ticket": "T-1", "amount": float64(3)}
	if out, issue := n.AcceptsReply("ticket-system", "approved", good); issue != "" || out["ticket"] != "T-1" {
		t.Fatal("refused a fitting answer", issue)
	}
	for name, c := range map[string]struct {
		role, outcome string
		out           map[string]any
		issue         string
	}{
		"another role":      {"clerk", "approved", good, "role"},
		"no role":           {"", "approved", good, "role"},
		"outcome of others": {"auditor", "approved", good, "role"},
		"the deadline's":    {"ticket-system", "timeout", good, "role"},
		"unknown outcome":   {"ticket-system", "later", good, "role"},
		"missing field":     {"ticket-system", "approved", map[string]any{"ticket": "T-1"}, "contract"},
		"extra field":       {"ticket-system", "approved", map[string]any{"ticket": "T-1", "amount": float64(3), "note": "x"}, "contract"},
		"wrong type":        {"ticket-system", "approved", map[string]any{"ticket": "T-1", "amount": "3"}, "contract"},
		"empty string":      {"ticket-system", "approved", map[string]any{"ticket": "", "amount": float64(3)}, "contract"},
		"fraction":          {"ticket-system", "approved", map[string]any{"ticket": "T-1", "amount": 1.5}, "contract"},
	} {
		if _, issue := n.AcceptsReply(c.role, c.outcome, c.out); issue != c.issue {
			t.Fatalf("%s: got %q, want %q", name, issue, c.issue)
		}
	}
	if _, issue := p.Node("echo").AcceptsReply("ticket-system", "ok", good); issue != "node" {
		t.Fatal("a task took an answer")
	}
	for name, pair := range map[string][2]string{
		"timeout as an answer":   {"auditor: [rejected]", "auditor: [timeout]"},
		"outcome with no edge":   {"auditor: [rejected]", "auditor: [escalated]"},
		"edge nobody may answer": {"rejected: stop, timeout", "rejected: stop, later: stop, timeout"},
		"no timeout edge":        {", timeout: stop}", "}"},
		"outcome twice":          {"auditor: [rejected]", "auditor: [rejected, rejected]"},
		"no role":                {"roles: {ticket-system: [approved, rejected], auditor: [rejected]}", "roles: {}"},
		"artifact output":        {"amount: integer", "amount: artifact"},
		"unknown port type":      {"amount: integer", "amount: money"},
		"with a correlation":     {"  deadline: PT1H", "  deadline: PT1H\n  correlate: poId"},
		"with an input":          {"  deadline: PT1H", "  deadline: PT1H\n  bind: {text: $input.text}"},
		"no deadline":            {"  deadline: PT1H\n", ""},
		"on a task":              {"uses: text.echo@1.0.0,", "uses: text.echo@1.0.0, reply: {roles: {a: [ok]}, output: {}},"},
		"without control":        {"control:\n  version: 1\n  vars: {}\n", ""},
		"unknown output read":    {"output.ticket}", "output.missing}"},
	} {
		src := strings.Replace(replyFlow, pair[0], pair[1], 1)
		if src == replyFlow {
			t.Fatal("no edit: " + name)
		}
		if _, err := Compile([]byte(src)); err == nil {
			t.Fatal("compiled: " + name)
		}
	}
	// A wait on a correlation keeps its rule: it is matched by a case.
	legacy := strings.Replace(replyFlow, "reply:\n    roles: {ticket-system: [approved, rejected], auditor: [rejected]}\n    output: {ticket: string, amount: integer}", "correlate: poId", 1)
	if _, err := Compile([]byte(legacy)); err == nil {
		t.Fatal("a correlation compiled without its profile")
	}
}
