package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"example.com/tessora/internal/workload"
)

// What the phase 3a gate needs on the cluster, for the control plane built
// with the core alone (ADR 008): a flow whose wait an outside system
// answers, a flow with a human node, the outside system itself and one
// operator who closes an incident.

// waiting stops at a wait that the outside system "ticket" answers. It needs
// no case, no member and no module.
const waiting = `apiVersion: wf/v1
kind: Workflow
namespace: %s
name: ticket
version: 1.0.0
start: ask
control:
  version: 1
  vars: {}
data:
  asset: {type: string, minLength: 1}
nodes:
- id: ask
  kind: wait
  deadline: PT1H
  reply:
    roles: {ticket: [approved, rejected]}
    output: {ticket: string}
  edges: {approved: done, rejected: stop, timeout: stop}
- id: done
  kind: end
  outcome: COMPLETED
  bind: {ticket: "$nodes.ask.output.ticket"}
  edges: {}
- id: stop
  kind: end
  outcome: REJECTED
  bind: {ticket: "$input.asset"}
  edges: {}
`

// approval is a flow with a human node, as JSON so that no compiler of
// this program reads it first. The cell's own compiler decides.
var approval = map[string]any{
	"apiVersion": "wf/v1", "kind": "Workflow", "name": "approval", "version": "1.0.0", "start": "first",
	"nodes": []any{
		map[string]any{"id": "first", "kind": "human", "assign": "managerOfRequester", "bind": map[string]any{"amount": "$input.amount", "currency": "$input.currency"}, "edges": map[string]any{"approve": "done", "return": "first"}, "maxVisits": 2},
		map[string]any{"id": "done", "kind": "end", "outcome": "COMPLETED", "edges": map[string]any{}},
	},
}

// refused must be a refusal with this status.
func refused(err error, status, what string) {
	if err == nil || !strings.HasPrefix(err.Error(), status+" ") {
		must(fmt.Errorf("%v", err), what)
	}
}

// wait publishes the flow that waits for the outside system, starts one
// run and reports the visit that is open. The canary is a workload of the
// cell and not that system, so its own answer is refused.
func wait(args []string) {
	if len(args) != 1 {
		os.Exit(2)
	}
	c := enter()
	var run struct{ ID, Status string }
	key := rand.Text()
	must(c.call("executions", key, map[string]any{"releaseId": c.publish(waiting), "businessKey": key, "input": map[string]any{"asset": args[0]}}, &run), "start")
	for range 60 {
		var events []event
		must(c.call("executions/"+run.ID+"/events", "", nil, &events), "history")
		for _, e := range events {
			if visit, _ := e.Data["visit"].(string); e.Type == "WAIT_OPENED" && visit != "" {
				var none map[string]any
				answer := map[string]any{"visit": visit, "outcome": "approved", "output": map[string]any{"ticket": "FORGED"}}
				refused(c.call("executions/"+run.ID+"/replies", rand.Text(), answer, &none), "401", "the canary answered a wait")
				fmt.Println("waiting", run.ID, visit)
				return
			}
		}
		time.Sleep(time.Second)
	}
	must(errors.New("the wait did not open"), "run "+run.ID)
}

// reply is the outside system "ticket". It holds a certificate of the cell
// whose role is reply-ticket and nothing else, and it reaches one entry.
func reply(args []string) {
	if len(args) != 2 {
		os.Exit(2)
	}
	run, visit := args[0], args[1]
	scope, err := workload.FromEnv()
	must(err, "cell scope")
	cfg, err := scope.Identity("reply-ticket")
	must(err, "identity of the outside system")
	client := workloadClient(cfg)
	var none []event
	// A new pod can start before its route to the service has converged.
	for attempt := 0; ; attempt++ {
		err = request(client, scope.Namespace, "executions/"+run+"/events", "", nil, &none)
		if err != nil && strings.HasPrefix(err.Error(), "401 ") || attempt == 30 {
			break
		}
		time.Sleep(2 * time.Second)
	}
	refused(err, "401", "the outside system read a run")
	var answered struct{ ID, Status string }
	body := map[string]any{"visit": visit, "outcome": "approved", "output": map[string]any{"ticket": "T-1"}}
	refused(request(client, scope.Namespace, "executions/"+run+"/replies", rand.Text(), map[string]any{"visit": visit, "outcome": "escalated", "output": map[string]any{}}, &answered), "403", "an outcome that the flow does not give this system")
	must(request(client, scope.Namespace, "executions/"+run+"/replies", rand.Text(), body, &answered), "reply")
	fmt.Println("replied", answered.ID, answered.Status)
}

// human offers the cell a flow with a human node. A deployed cell compiles
// with its signed Pack, and a signed Pack declares no assignment, so the
// cell refuses the flow when it is published, in either build.
func human(args []string) {
	if len(args) != 0 {
		os.Exit(2)
	}
	c := enter()
	graph := map[string]any{"namespace": c.ns}
	for k, v := range approval {
		graph[k] = v
	}
	var release struct{ ID string }
	var err error
	for attempt := 0; ; attempt++ {
		err = c.call("releases", rand.Text(), map[string]any{"graph": graph, "lockDigest": strings.Repeat("0", 64)}, &release)
		if err != nil && strings.HasPrefix(err.Error(), "4") || attempt == 30 {
			break
		}
		time.Sleep(2 * time.Second)
	}
	refused(err, "422", "a flow with a human node")
	if !strings.Contains(err.Error(), "INVALID_SCHEMA") {
		must(err, "the refusal of a human node")
	}
	fmt.Println("refused", "human", "INVALID_SCHEMA")
}

// closeAlone is one signed-in operator and the incident of one run.
//
// With "alone" the cell is the core alone. It has no entry for a review by
// two people, it tells the operator which event a close names, and the
// operator closes the incident as failed.
//
// With "refused" the cell has the process management module, where closing
// takes two people. The status names no event to close, and the command of
// one operator is refused.
func closeAlone(args []string) {
	if len(args) != 2 || args[1] != "alone" && args[1] != "refused" {
		os.Exit(2)
	}
	run, ns := args[0], os.Getenv("TESSORA_NAMESPACE")
	ops := signIn(gateway(), "ops", ns)
	recovery := "registry/runs/" + run + "/recovery"
	status := ops.post(recovery, map[string]any{"action": "status"}, 200)
	if status["status"] != "INCIDENT" {
		must(fmt.Errorf("%v", status), "status before the close")
	}
	cmd := map[string]any{"action": "close", "target": status["closeTarget"], "revision": status["revision"], "reason": "unrecoverable", "reference": "OPS-7"}
	if args[1] == "refused" {
		if status["closeTarget"] != nil {
			must(fmt.Errorf("%v", status), "a close by one operator is offered")
		}
		cmd["target"] = run
		ops.post(recovery, cmd, 403)
		if got := ops.post(recovery, map[string]any{"action": "status"}, 200); got["status"] != "INCIDENT" {
			must(fmt.Errorf("%v", got), "status after the refusal")
		}
		fmt.Println("refused", run, "INCIDENT")
		return
	}
	ops.post("registry/incidents", map[string]any{"action": "list"}, 404)
	if target, _ := status["closeTarget"].(string); target == "" {
		must(fmt.Errorf("%v", status), "no event to close")
	}
	// The command names the event that opened the incident, and no other.
	ops.post(recovery, map[string]any{"action": "close", "target": run, "revision": status["revision"], "reason": "unrecoverable", "reference": "OPS-7"}, 409)
	if got := ops.post(recovery, cmd, 200); got["status"] != "FAILED" {
		must(fmt.Errorf("%v", got), "close")
	}
	if got := ops.post(recovery, map[string]any{"action": "status"}, 200); got["status"] != "FAILED" {
		must(fmt.Errorf("%v", got), "status after the close")
	}
	fmt.Println("closed", run, "FAILED")
}
