package shadow

import (
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"
)

// Projection carries no live authority. On failure Through is the last
// verified sequence, and Offending names the first unverified event.
type Projection struct {
	Through           int
	Offending, Output string
	Joins             int
}

// ErrInvalidResult identifies a proposal that cannot match its fixture commitment.
var ErrInvalidResult = errors.New("invalid_result")

type forkResult struct{ Task, Content, Message string }

// The fixture's message hashes are synthetic, distinct from TaskSucceeded.output.
// Bridge simulations reuse the forward schedule with their own run identifiers.
func (p *Plan) forkResults(run string) (map[string]forkResult, error) {
	name := "fork-history"
	if run == "forkreverse" {
		name = "fork-history-reversed"
	}
	var schedule struct{ Payloads map[string]forkResult }
	if json.Unmarshal(p.files["acceptance/schedules/"+name+".json"], &schedule) != nil {
		return nil, errors.New("missing_inputs")
	}
	results := make(map[string]forkResult)
	for _, v := range schedule.Payloads {
		if v.Message == "" {
			continue
		}
		if _, duplicate := results[v.Task]; duplicate || v.Task == "" || v.Content == "" {
			return nil, ErrInvalidResult
		}
		results[v.Task] = v
	}
	return results, nil
}

// ReplayFork is the revision 3 reader for the two successful fork schedules.
// It takes the opaque authenticated proposal commitments from the intervention
// schedule, never from expected history. Claim and completion order are independent.
func (p *Plan) ReplayFork(run string, rows []map[string]any) (Projection, error) {
	var state Projection
	var inputs struct {
		Fork struct {
			Text string `json:"text"`
		}
	}
	results, err := p.forkResults(run)
	if err != nil {
		return state, err
	}
	if json.Unmarshal(p.files["examples/inputs.json"], &inputs) != nil {
		return state, errors.New("missing_inputs")
	}
	text := inputs.Fork.Text
	output := obj{"echo": obj{"text": text}, "count": obj{"count": utf8.RuneCountInString(text)}}
	input := hash(inputs.Fork)
	seen := map[string]bool{}
	claimed, completed := map[string]bool{}, map[string]bool{}
	var current string
	var start time.Time
	nodes := []string{"count", "echo"}
	for i, r := range rows {
		id, _ := r["eventId"].(string)
		state.Offending = id
		if r["revision"] != float64(3) {
			return state, errors.New("unsupported_revision")
		}
		if id == "" || seen[id] || r["seq"] != float64(i+1) || r["tenant"] != "company" || r["namespace"] != "demo" || r["run"] != run {
			return state, errors.New("invalid_envelope")
		}
		seen[id] = true
		stamp, _ := r["at"].(string)
		at, e := time.Parse(time.RFC3339Nano, stamp)
		if e != nil || at.Year() == 0 || at.Location() != time.UTC {
			return state, errors.New("invalid_time")
		}
		if i == 0 {
			start = at
		}
		if !at.Equal(start) {
			return state, errors.New("unexpected_time")
		}
		event, _ := r["event"].(obj)
		b, _ := event["body"].(obj)
		n, _ := b["task"].(string)
		kind := ""
		var body obj
		edge := func(source, target, digest string) {
			kind = "TokenEmitted"
			body = obj{"source": source, "target": target, "content": digest, "generation": 1}
		}
		switch i + 1 {
		case 1:
			kind = "RunStarted"
			body = obj{"release": p.Release, "input": input}
		case 2, 3:
			edge("entry", nodes[i-1], input)
		case 4, 5:
			node := nodes[i-3]
			kind = "TaskReady"
			body = obj{"task": node, "node": node, "generation": 1}
		case 6, 7:
			node := nodes[i-5]
			kind = "TaskQueued"
			body = obj{"task": node, "dispatch": "d" + node, "deadline": at.Add(5 * time.Minute)}
		case 8, 9:
			if claimed[n] || output[n] == nil {
				return state, errors.New("invalid_claim")
			}
			claimed[n] = true
			kind = "AttemptClaimed"
			body = obj{"task": n, "dispatch": "d" + n, "epoch": 1, "session": "s" + n, "leaseUntil": at.Add(time.Minute), "deadline": at.Add(10 * time.Minute)}
		case 10, 13:
			v, ok := results[n]
			if !claimed[n] || completed[n] || !ok {
				return state, ErrInvalidResult
			}
			current = n
			kind = "ResultAccepted"
			body = obj{"task": n, "epoch": 1, "message": v.Message, "content": v.Content}
		case 11, 14:
			kind = "TaskSucceeded"
			body = obj{"task": current, "epoch": 1, "output": hash(output[current])}
		case 12, 15:
			edge(current, "join", hash(output[current]))
			completed[current] = true
		case 16:
			kind = "JoinFired"
			body = obj{"node": "join", "generation": 1, "output": hash(output)}
		case 17:
			edge("join", "exit", hash(output))
		case 18:
			kind = "RunCompleted"
			body = obj{"outcome": "SUCCEEDED", "output": hash(output)}
		default:
			return state, errors.New("after_terminal")
		}
		if hash(event) != hash(obj{"kind": kind, "body": body}) {
			return state, errors.New("invalid_transition")
		}
		if kind == "JoinFired" {
			state.Joins++
		}
		if kind == "RunCompleted" {
			state.Output = hash(output)
		}
		state.Through++
		state.Offending = ""
	}
	if state.Through != 18 {
		return state, errors.New("incomplete")
	}
	return state, nil
}
