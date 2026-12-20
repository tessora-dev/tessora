package verify

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// intervention is a reset-state projection of the two revision-3 test
// graphs. It has no access to the golden matrix, expected rows or services.
type intervention struct {
	inputs                                                         files
	keys                                                           map[string]object
	ids                                                            []any
	rows                                                           []object
	now                                                            time.Time
	run                                                            string
	tasks                                                          []string
	epoch                                                          map[string]int
	queue                                                          map[string]string
	done                                                           map[string]bool
	accepted                                                       map[any]bool
	output                                                         object
	retry, lease, deadline, sessionUntil                           time.Time
	lost, paused, expired                                          bool
	operation, policy                                              object
	receipt, providerOutput                                        string
	states                                                         []string
	denied, incident, reason, owner                                string
	resolved, killed                                               bool
	attempts, commits, lookups, automatic, adoptions, human, exits int
}

func (d *intervention) emit(k string, b object) {
	n := len(d.rows)
	require(n < len(d.ids), "allocator_exhausted")
	d.rows = append(d.rows, object{"tenant": "company", "namespace": "demo", "run": d.run, "seq": n + 1, "revision": 3, "at": d.now.Format(time.RFC3339Nano), "eventId": d.ids[n], "event": object{"kind": k, "body": b}})
}

func (d *intervention) edge(from, to string, content any) {
	d.emit("TokenEmitted", object{"source": from, "target": to, "generation": 1, "content": content})
}

func (d *intervention) ready(task string) {
	d.emit("TaskReady", object{"node": task, "task": task, "generation": 1})
}

func (d *intervention) enqueue(task, dispatch string) {
	d.queue[task] = dispatch
	d.emit("TaskQueued", object{"task": task, "dispatch": dispatch, "deadline": d.now.Add(5 * time.Minute)})
}

func (d *intervention) release() {
	for _, task := range d.tasks[1:] {
		d.ready(task)
	}
	for _, task := range d.tasks {
		dispatch := "d" + task
		if len(d.tasks) == 1 {
			dispatch = "dp"
		}
		d.enqueue(task, dispatch)
	}
}

func (d *intervention) start(p object) {
	require(d.run == "", "repeated_start")
	d.run = p["run"].(string)
	release := d.inputs.obj(p["release"].(string))
	require(detached(release, d.keys["fixture"], d.now), "release_signature")
	d.policy = d.inputs.obj(p["policy"].(string))
	name, ref, _ := strings.Cut(p["input"].(string), "#")
	input := pointer(d.inputs.get(name), ref)
	body := release["payload"].(object)
	d.emit("RunStarted", object{"release": hash(body), "input": hash(input)})
	for task := range body["capabilities"].(object) {
		d.tasks = append(d.tasks, task)
	}
	slices.Sort(d.tasks)
	if slices.Equal(d.tasks, []string{"count", "echo"}) {
		text := input.(object)["text"].(string)
		d.output = object{"count": object{"count": utf8.RuneCountInString(text)}, "echo": object{"text": text}}
	} else {
		require(slices.Equal(d.tasks, []string{"publish"}), "unsupported_graph")
	}
	for _, task := range d.tasks {
		d.edge("entry", task, hash(input))
	}
	// First ready action is synchronous. Dispatch may be interrupted by a
	// same-instant suspend before the remaining ready queue is drained.
	d.ready(d.tasks[0])
}

func (d *intervention) succeed(task, out string) {
	require(!d.done[task], "second_success")
	d.done[task] = true
	d.emit("TaskSucceeded", object{"task": task, "epoch": d.epoch[task], "output": out})
	if len(d.tasks) > 1 {
		d.edge(task, "join", out)
		if len(d.done) < len(d.tasks) {
			return
		}
		task = "join"
		out = hash(d.output)
		d.emit("JoinFired", object{"node": task, "generation": 1, "output": out})
	}
	d.edge(task, "exit", out)
	d.emit("RunCompleted", object{"output": out, "outcome": "SUCCEEDED"})
	d.exits++
}

func (d *intervention) incidentEvent(task, kind, state string, version int, evidence any) {
	b := object{"tenant": "company", "namespace": "demo", "run": d.run, "task": task, "incident": d.incident, "reason": d.reason, "state": state, "version": version}
	if version >= 2 {
		b["owner"] = d.owner
	}
	if version == 3 {
		b["decision"] = "resume"
		b["evidence"] = evidence
		d.resolved = true
	}
	d.emit(kind, b)
}

func (d *intervention) block(task, reason, loss string) {
	b := object{"task": task, "reason": reason}
	if loss != "" {
		b["loss"] = object{"epoch": d.epoch[task], "cause": loss}
	}
	d.emit("TaskBlocked", b)
	if d.incident == "" || d.resolved {
		d.incident = "inc" + strings.TrimPrefix(d.run, "run")
		if task == "publish" {
			d.incident = "inc1"
			if d.resolved {
				d.incident = "inc2"
			}
		}
		d.reason = reason
		d.owner = ""
		d.resolved = false
		d.incidentEvent(task, "IncidentOpened", "OPEN", 1, nil)
	}
	d.emit("RunWaiting", object{"reason": "incident"})
}

func (d *intervention) retryCount(reason string) {
	epoch := d.epoch["count"]
	kind, loss := "RetryScheduled", ""
	if reason == "lease_expired" {
		kind, loss = "AttemptLost", reason
	}
	if epoch >= 3 {
		d.block("count", "retry_exhausted", loss)
		return
	}
	d.retry = d.now.Add(time.Duration(epoch) * time.Second)
	d.emit(kind, object{"task": "count", "epoch": epoch, "reason": reason, "due": d.retry})
	d.emit("TimerArmed", object{"owner": "count", "timer": "retry", "generation": epoch, "due": d.retry})
	d.emit("RunWaiting", object{"reason": "timer"})
}

func (d *intervention) step(action string, p object) {
	task, _ := p["task"].(string)
	switch action {
	case "start":
		d.start(p)
	case "suspend":
		d.paused = true
		d.emit("SuspendRequested", object{"actor": "alice"})
		d.emit("RunSuspended", object{"actor": "alice"})
	case "resume":
		require(d.paused, "not_suspended")
		d.paused = false
		d.emit("RunResumed", object{"actor": "alice"})
		d.release()
	case "cancel":
		for _, t := range d.tasks {
			if !d.done[t] {
				d.emit("TaskCancelled", object{"task": t})
			}
		}
		d.emit("RunCancelled", object{"actor": "alice"})
	case "claim":
		d.epoch[task]++
		require(!d.paused && d.queue[task] == p["dispatch"] && p["epoch"] == float64(d.epoch[task]), "claim_epoch")
		delete(d.queue, task)
		d.lease = d.now.Add(time.Minute)
		d.sessionUntil = d.now.Add(45 * time.Second)
		d.deadline = d.now.Add(10 * time.Minute)
		d.emit("AttemptClaimed", object{"task": task, "epoch": p["epoch"], "dispatch": p["dispatch"], "session": p["session"], "leaseUntil": d.lease, "deadline": d.deadline})
	case "submit":
		require(d.now.Before(d.lease) && !d.expired && p["epoch"] == float64(d.epoch[task]) && !d.accepted[p["message"]], "stale_result")
		d.accepted[p["message"]] = true
		if task == "publish" {
			signed := d.inputs.obj(p["source"].(string))
			require(detached(signed, d.keys["test-result"], d.now) && hash(signed) == p["content"] && pointer(signed, "/payload/outputDigest") == d.providerOutput && d.commits == 1 && (d.incident == "" || d.resolved), "unconfirmed_result")
		}
		d.emit("ResultAccepted", object{"task": task, "epoch": p["epoch"], "message": p["message"], "content": p["content"]})
		switch p["outcome"] {
		case "success":
			if task == "publish" {
				d.succeed(task, d.providerOutput)
			} else {
				d.succeed(task, hash(d.output[task]))
			}
		case "transient":
			d.retryCount("transient")
		case "invalid_input":
			d.block(task, "invalid_input", "")
		default:
			require(false, "unsupported_result")
		}
	case "duplicate":
		require(d.accepted[p["message"]], "missing_original")
	case "staleProposal":
		require(d.expired || p["epoch"].(float64) < float64(d.epoch[task]), "stale_accepted")
	case "stopRenewals":
		require(p["epoch"] == float64(d.epoch[task]), "lease_owner")
		d.lost = true
	case "fireDue":
		switch p["cause"] {
		case "lease_expired":
			require(d.lost && d.now.Equal(d.lease), "early_loss")
			d.retryCount("lease_expired")
		case "timer":
			require(d.retry.Equal(d.now), "early_retry")
			epoch := d.epoch["count"]
			d.emit("RunAwakened", object{"reason": "timer"})
			d.emit("TimerFired", object{"owner": "count", "timer": "retry", "generation": epoch})
			d.emit("RetryDue", object{"task": "count", "epoch": epoch})
			d.enqueue("count", fmt.Sprintf("again%d", epoch))
		default:
			d.protected(action, p)
		}
	case "keepSession":
		require(d.now.Before(d.sessionUntil) && !d.killed, "session_expired")
		d.sessionUntil = d.now.Add(45 * time.Second)
	case "renew":
		require(!d.killed && d.now.Before(d.sessionUntil) && d.now.Before(d.lease) && p["epoch"] == float64(d.epoch[task]), "late_renewal")
		d.lease = d.now.Add(time.Minute)
	default:
		d.protected(action, p)
	}
}

func (d *intervention) drive(s object) {
	d.ids = s["eventIds"].([]any)
	d.epoch = map[string]int{}
	d.queue = map[string]string{}
	d.done = map[string]bool{}
	d.accepted = map[any]bool{}
	d.states = []string{}
	seen := map[any]bool{}
	for _, id := range d.ids {
		require(!seen[id], "duplicate_id")
		seen[id] = true
	}
	actors := map[string]string{"client": "start cancel suspend resume", "runtime": "claim submit duplicate staleProposal begin keepSession renew", "provider": "commitReply commitDropReply lookupReply", "human": "claimIncident resolve adopt", "issuer": "replaceResource revokeApprovalKey", "clock": "fireDue", "harness": "stopRenewals restart killRuntime"}
	steps := s["steps"].([]any)
	payloads := s["payloads"].(object)
	used := map[string]bool{}
	var last float64
	for n, item := range steps {
		step := item.(object)
		ms := step["atMs"].(float64)
		require(ms >= last && step["order"] == float64(n+1) && slices.Contains(strings.Fields(actors[step["actor"].(string)]), step["action"].(string)), "intervention_order")
		last = ms
		ref, ok := strings.CutPrefix(step["payloadRef"].(string), "#/payloads/")
		require(ok && payloads[ref] != nil, "intervention_ref")
		used[ref] = true
	}
	require(len(used) == len(payloads), "unused_payload")
	origin := timestamp(s["origin"])
	for n, item := range steps {
		step := item.(object)
		d.now = origin.Add(time.Duration(step["atMs"].(float64)) * time.Millisecond)
		action := step["action"].(string)
		d.step(action, payloads[strings.TrimPrefix(step["payloadRef"].(string), "#/payloads/")].(object))
		if action == "start" && (n+1 == len(steps) || steps[n+1].(object)["action"] != "suspend" || steps[n+1].(object)["atMs"] != step["atMs"]) {
			d.release()
		}
	}
	require(len(d.rows) == len(d.ids), "unused_event_id")
}

func interventionInputs(f files) files {
	out := files{}
	for name, v := range f {
		if strings.HasPrefix(name, frozen+"examples/") && !strings.Contains(name, "history") {
			out[strings.TrimPrefix(name, frozen)] = v
		}
	}
	return out
}
func (d *intervention) countersMatch(g object) bool {
	return g["rows"] == float64(len(d.rows)) && g["lastEvent"] == pointer(d.rows[len(d.rows)-1], "/event/kind") && hash(d.states) == hash(g["effectStates"]) && g["providerWrites"] == float64(d.attempts) && g["providerCommits"] == float64(d.commits) && g["lookups"] == float64(d.lookups) && g["advances"] == float64(d.exits) && g["automaticResolutions"] == float64(d.automatic) && g["adoptions"] == float64(d.adoptions) && g["humanCommands"] == float64(d.human)
}

func (d *intervention) observation(g object) object {
	result := object{"rows": len(d.rows), "digest": hash(d.rows), "tail": hash(d.rows[len(d.rows)-1]), "writes": d.attempts, "commits": d.commits, "lookups": d.lookups, "exits": d.exits, "states": d.states, "human": d.human, "adoptions": d.adoptions, "automatic": d.automatic}
	result["countersMatch"] = d.countersMatch(g)
	result["match"] = result["digest"] == g["digest"] && result["countersMatch"] == true
	return result
}

// Compare only after the independent input driver has finished. Record all
// failures. A mismatch takes precedence over another unavailable driver.
func replayInterventions(f files, ev object, correction string) bool {
	inputs, keys := interventionInputs(f), fixtureKeys(f)
	results := object{}
	seen := map[any]bool{}
	passed := true
	for _, v := range f.list(frozen + "acceptance/golden-matrix.json") {
		g := v.(object)
		name := g["file"].(string)
		d := intervention{inputs: inputs, keys: keys}
		d.drive(f.obj(frozen + g["schedule"].(string)))
		for _, id := range d.ids {
			require(!seen[id], "reused_event_id")
			seen[id] = true
		}
		result := d.observation(g)
		results[name] = result
		if result["match"] != true {
			result["expectedDigest"] = g["digest"]
			for n, row := range f.list(frozen + name) {
				if n >= len(d.rows) {
					break
				}
				if hash(row) != hash(d.rows[n]) {
					result["firstSequence"] = n + 1
					result["expectedKind"] = pointer(row, "/event/kind")
					result["observedKind"] = pointer(d.rows[n], "/event/kind")
					break
				}
			}
		}
		if correction != "" && name == "examples/history-publish-lost.json" {
			result = correctedReplay(f, g, result, ev, correction)
		}
		passed = passed && result["match"] == true
	}
	require(len(results) == 19, "intervention_coverage")
	require(correction == "" || ev["scheduleCorrection"] != nil, "correction_missing")
	ev["frozenSimulations"] = results
	return passed
}
