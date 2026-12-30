// Package kernel implements deterministic workflow transitions. The store supplies
// the locked snapshot, verified attempt facts, transaction time and ID source.
package kernel

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"example.com/tessora/internal/canonical"
	"example.com/tessora/internal/control"
	"example.com/tessora/internal/graph"
)

type Object = map[string]any

// Plan keeps the legacy reducer independent of application readers and tables.
type Plan interface {
	AcceptsStart(Object) bool
	AcceptsInput(string, Object) bool
	AcceptsOutput(string, Object) bool
	Digest() string
	Start() string
	Lock() map[string]string
	Step(string) graph.Node
	Visible(string, string) bool
	Evaluate(string, Object) (string, Object, error)
}

type Reducer struct {
	Plan Plan
	Now  time.Time
	ID   func() string
}

type Branch struct{ ForkVisit, Label string }
type Visit struct {
	Ordinal         int
	Spawned         int `json:",omitempty"`
	ID, Node, State string
	Scope           Branch
	Expected        []string
	Input           Object
}
type Token struct {
	ID, Source, Edge, Target string
	Consumed                 time.Time
}
type Task struct{ Node, Visit, Uses, State string }
type Event struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Sequence int    `json:"sequence"`
	Data     Object `json:"data"`
}

// Undo records a settled forward visit and its frozen summary, never a
// request to repeat an external write.
type Undo struct {
	Origin         string `json:",omitempty"`
	Node           string `json:",omitempty"`
	Ordinal        int    `json:",omitempty"`
	Visit, Handler string
	Input          Object
}

type State struct {
	Control   *ControlState `json:",omitempty"`
	Segment   *Segment      `json:",omitempty"`
	Service   string        `json:",omitempty"`
	Pending   string
	Undo      []Undo `json:",omitempty"`
	AfterUndo string `json:",omitempty"`
	// Opened is the transition delta to register before the SQL commit.
	Opened         []string `json:"-"`
	Digest, Status string
	Input, Summary Object
	Visits         map[string]Visit
	Tasks          map[string]Task
	Outputs        map[string]Object
	Tokens         []Token
	Arrivals       []Branch
	Events         []Event
}

var ErrConflict = errors.New("REVISION_CONFLICT")
var ErrInput = errors.New("INVALID_SCHEMA")

// Share immutable values, copying only the collections changed on a step.
func (s State) clone() State {
	s.Opened = nil
	s.Control = s.Control.clone()
	s.Undo = slices.Clip(s.Undo)
	s.Visits = maps.Clone(s.Visits)
	s.Tasks = maps.Clone(s.Tasks)
	s.Outputs = maps.Clone(s.Outputs)
	s.Events = slices.Clip(s.Events)
	s.Tokens = slices.Clip(s.Tokens)
	s.Arrivals = slices.Clip(s.Arrivals)
	return s
}

func (r Reducer) emit(s *State, kind string, data Object) {
	s.Events = append(s.Events, Event{r.ID(), kind, len(s.Events) + 1, data})
}

func (r Reducer) Start(input Object) (State, error) { return r.StartExecution(input, "") }
func (r Reducer) StartExecution(input Object, execution string) (State, error) {
	submitted := input
	if normalizer, ok := r.Plan.(interface{ NormalizeStart(Object) (Object, bool) }); ok {
		var valid bool
		input, valid = normalizer.NormalizeStart(input)
		if !valid {
			return State{}, ErrInput
		}
	}
	if input == nil || !r.Plan.AcceptsStart(input) {
		return State{}, ErrInput
	}
	s := State{Digest: r.Plan.Digest(), Status: "RUNNING", Input: maps.Clone(input), Visits: map[string]Visit{}, Tasks: map[string]Task{}, Outputs: map[string]Object{}}
	r.emit(&s, "RUN_STARTED", Object{})
	if provider, ok := r.Plan.(interface{ ControlVariables() Object }); ok {
		if vars := provider.ControlVariables(); vars != nil {
			if execution == "" {
				execution = r.ID()
			}
			c := &ControlState{Execution: execution, Present: map[string]bool{}, Frames: map[string]Frame{frameKey(Branch{}): {Vars: vars}}}
			for k := range submitted {
				c.Present[k] = true
			}
			s.Control = c
			if !r.recordControl(&s, Visit{}, "start") {
				return State{}, ErrInput
			}
		}
	}
	r.advance(&s, "", "start", r.Plan.Start(), Branch{})
	s.Settle()
	return s, nil
}

// Success is called only after lease fencing. A repeated identical fact
// consumes no IDs and emits no new events.
func (r Reducer) Success(prev State, id string, payload Object) (State, error) {
	t, ok := prev.Tasks[id]
	if !ok || prev.Digest != r.Plan.Digest() {
		return prev, ErrConflict
	}
	if t.State == "SUCCEEDED" {
		a, err := canonical.Digest(payload)
		// A later loop visit may already own the visible node output.
		if prev.Control != nil {
			for _, event := range prev.Events {
				if event.Type == "TASK_SUCCEEDED" && event.Data["taskId"] == id {
					if err == nil && event.Data["outputDigest"] == a {
						return prev, nil
					}
					break
				}
			}
			return prev, ErrConflict
		}
		b, _ := canonical.Digest(prev.Outputs[t.Node])
		if err == nil && a == b {
			return prev, nil
		}
		return prev, ErrConflict
	}
	if prev.Status != "RUNNING" || t.State != "QUEUED" {
		return prev, ErrConflict
	}
	if !r.Plan.AcceptsOutput(t.Uses, payload) {
		return r.Fail(prev, id, "INVALID_SCHEMA")
	}
	s := prev.clone()
	t.State = "SUCCEEDED"
	s.Tasks[id] = t
	v := s.Visits[t.Visit]
	v.State = t.State
	s.Visits[v.ID] = v
	s.Outputs[t.Node] = maps.Clone(payload)
	event := Object{"taskId": id, "node": t.Node}
	if s.Control != nil {
		digest, err := canonical.Digest(payload)
		if err != nil {
			return r.Fail(prev, id, "INVALID_SCHEMA")
		}
		event["outputDigest"] = digest
	}
	r.emit(&s, "TASK_SUCCEEDED", event)
	r.advance(&s, v.ID, "ok", r.Plan.Step(t.Node).Edges["ok"], v.Scope)
	s.Settle()
	return s, nil
}

func (r Reducer) Fail(prev State, id, code string) (State, error) {
	if prev.Status != "RUNNING" || prev.Tasks[id].State != "QUEUED" || prev.Digest != r.Plan.Digest() {
		return prev, ErrConflict
	}
	s := prev.clone()
	r.incident(&s, id, code)
	return s, nil
}

// ExhaustedWithoutPlan fences a final expired lease without consulting
// missing code or advancing a successor under a replacement release.
func (r Reducer) ExhaustedWithoutPlan(prev State, id string, brokenPin bool) (State, error) {
	if (prev.Status != "RUNNING" && prev.Status != "PAUSING") || prev.Tasks[id].State != "QUEUED" {
		return prev, ErrConflict
	}
	s := prev.clone()
	code := "ATTEMPTS_EXHAUSTED"
	if brokenPin {
		code = "PINNED_PLAN_UNAVAILABLE"
	}
	r.incident(&s, id, code)
	return s, nil
}

func (r Reducer) incident(s *State, id, code string) {
	s.Status = "INCIDENT"
	s.Pending = ""
	for k, t := range s.Tasks {
		if t.State != "QUEUED" {
			continue
		}
		t.State = "CANCELLED"
		if k == id {
			t.State = "FAILED"
		}
		s.Tasks[k] = t
		v := s.Visits[t.Visit]
		v.State = t.State
		s.Visits[v.ID] = v
	}
	for k, v := range s.Visits {
		if v.State == "OPEN" || v.State == "WAITING" {
			v.State = "CANCELLED"
			s.Visits[k] = v
		}
	}
	r.emit(s, "INCIDENT_OPENED", Object{"code": code, "taskId": id})
}

// Each call consumes exactly one token. Branch identity follows the token
// through every task and is restored from the fork on nested join release.
func (r Reducer) advance(s *State, from, edge, target string, scope Branch) {
	n := r.Plan.Step(target)
	if n.Control != (s.Control != nil) {
		r.incident(s, "", "MISSING_EVIDENCE")
		return
	}
	s.Tokens = append(s.Tokens, Token{r.ID(), from, edge, target, r.Now.UTC()})
	if n.Kind == "join" {
		fork := s.Visits[scope.ForkVisit]
		if fork.Node != n.Pair || fork.State != "OPEN" || !slices.Contains(fork.Expected, scope.Label) || slices.Contains(s.Arrivals, scope) {
			r.incident(s, "", "INVALID_ARRIVAL")
			return
		}
		s.Arrivals = append(s.Arrivals, scope)
		labels := s.winners(fork)
		need := n.Threshold
		if need == 0 {
			need = len(fork.Expected)
		}
		if len(labels) < need {
			return
		}
		if need < len(fork.Expected) {
			s.closeBranches(fork.ID)
		}
		if n.Control {
			before := s.Control.clone()
			if !s.mergeFrames(fork, n) {
				r.incident(s, "", "MISSING_EVIDENCE")
				return
			}
			if !r.recordControl(s, fork, "join") {
				s.Control = before
				return
			}
		} else if n.Threshold != 0 {
			s.Outputs[target] = Object{"branches": labels}
		}
		fork.State = "RELEASED"
		s.Visits[fork.ID] = fork
		scope = fork.Scope
		r.emit(s, "JOIN_RELEASED", Object{"forkVisit": fork.ID, "node": target})
	}
	ordinal := 1
	if s.Segment != nil {
		ordinal += s.Segment.Prior[target]
	}
	for _, prior := range s.Visits {
		if prior.Node == target {
			ordinal++
		}
	}
	if ordinal > max(1, n.MaxVisits) {
		r.incident(s, "", "LOOP_LIMIT")
		return
	}
	v := Visit{Ordinal: ordinal, ID: r.ID(), Node: target, State: "SUCCEEDED", Scope: scope}
	if n.Control && (n.Kind == "map" || n.Kind == "call") {
		var code string
		v.Input, code = s.projectChildren(n, scope)
		if code != "" {
			r.incident(s, "", code)
			return
		}
	} else {
		v.Input = s.project(n, scope)
	}
	if control.IsStep(n.Kind) {
		if !n.Control {
			r.incident(s, "", "MISSING_EVIDENCE")
			return
		}
		before := s.Control.clone()
		selected, failure := s.choose(n, v)
		if failure != "" {
			v.State = "FAILED"
			s.Visits[v.ID] = v
			r.incident(s, "", failure)
			return
		}
		s.Visits[v.ID] = v
		if !r.recordControl(s, v, selected) {
			s.Control = before
			return
		}
		r.advance(s, v.ID, selected, n.Edges[selected], scope)
		return
	}
	if n.Typed {
		if v.Input == nil {
			r.incident(s, "", "MISSING_EVIDENCE")
			return
		}
		if b, e := json.Marshal(v.Input); e != nil || len(b) > 64<<10 {
			r.incident(s, "", "LIMIT_EXCEEDED")
			return
		}
	}
	for _, ref := range n.Reads {
		if n.Typed {
			continue
		}
		if key, ok := strings.CutPrefix(ref, "$input."); ok && s.Input[key] == nil {
			r.incident(s, "", "MISSING_EVIDENCE")
			return
		}
	}
	switch n.Kind {
	case "decision", "agent":
		edge, out, err := r.Plan.Evaluate(n.Uses, v.Input)
		if err != nil {
			v.State = "FAILED"
			s.Visits[v.ID] = v
			r.incident(s, "", err.Error())
			return
		}
		s.Visits[v.ID] = v
		s.Outputs[target] = out
		kind := "DECISION_EVALUATED"
		if n.Kind == "agent" {
			kind = "AGENT_COMPLETED"
		}
		r.emit(s, kind, Object{"visit": v.ID, "table": n.Uses, "outcome": edge, "output": out})
		r.advance(s, v.ID, edge, n.Edges[edge], scope)
	case "wait", "human", "call", "map":
		v.State = "WAITING"
		s.Opened = append(s.Opened, v.ID)
		s.Visits[v.ID] = v
		opened := Object{"visit": v.ID, "node": target, "kind": n.Kind}
		if n.Control && (n.Kind == "map" || n.Kind == "call") {
			d, e := canonical.Digest(v.Input)
			if e != nil {
				r.incident(s, "", "MISSING_EVIDENCE")
				return
			}
			opened["inputDigest"] = d
			opened["release"] = n.Uses
		}
		r.emit(s, "WAIT_OPENED", opened)

	case "fork":
		v.Expected = slices.Sorted(maps.Keys(n.Edges))
		v.State = "OPEN"
		s.Visits[v.ID] = v
		if n.Control {
			before := s.Control.clone()
			if !s.openFrames(v) {
				r.incident(s, "", "MISSING_EVIDENCE")
				return
			}
			if !r.recordControl(s, v, "fork") {
				s.Control = before
				return
			}
		}
		r.emit(s, "FORK_OPENED", Object{"forkVisit": v.ID, "branches": v.Expected})
		for _, label := range v.Expected {
			r.advance(s, v.ID, label, n.Edges[label], Branch{v.ID, label})
			if s.Status != "RUNNING" || s.Visits[v.ID].State != "OPEN" {
				return
			}
		}
	case "join":
		s.Visits[v.ID] = v
		r.advance(s, v.ID, "ok", n.Edges["ok"], scope)
	case "task":
		if !r.Plan.AcceptsInput(n.Uses, v.Input) {
			r.incident(s, "", "INVALID_SCHEMA")
			return
		}
		v.State = "QUEUED"
		s.Visits[v.ID] = v
		id := r.ID()
		s.Tasks[id] = Task{target, v.ID, n.Uses, v.State}
		r.emit(s, "TASK_QUEUED", Object{"taskId": id, "node": target})
	case "end":
		s.Visits[v.ID] = v
		s.Status = n.Outcome
		s.Summary = v.Input
		kind := "RUN_COMPLETED"
		if s.Status != "COMPLETED" && len(s.Undo) > 0 {
			kind = "COMPENSATION_REQUIRED"
		}
		r.emit(s, kind, Object{"outcome": s.Status, "output": s.Summary})
	}
}

func (s State) project(n graph.Node, scope Branch) Object {
	if n.Control && (control.IsStep(n.Kind) || n.Kind == "join") {
		return Object{}
	}
	result := Object{}
	for key, v := range n.Bind {
		str, _ := v.(string)
		switch {
		case n.Control && strings.HasPrefix(str, "$") && !strings.HasPrefix(str, "$$"):
			var ok bool
			v, ok = s.controlLookup(scope, str)
			if !ok {
				return nil
			}
		case n.Typed && strings.HasPrefix(str, "$") && !strings.HasPrefix(str, "$$"):
			parts := strings.Split(str, ".")
			v = s.Input
			rest := parts[1:]
			if parts[0] == "$nodes" {
				out, exists := s.Outputs[parts[1]]
				if !exists {
					return nil
				}
				v = out
				rest = parts[3:]
			}
			for _, field := range rest {
				obj, ok := v.(Object)
				if !ok {
					return nil
				}
				v, ok = obj[field]
				if !ok {
					return nil
				}
			}
		case strings.HasPrefix(str, "$$"):
			v = str[1:]
		case str == "$input":
			v = s.Input
		case strings.HasPrefix(str, "$input."):
			v = s.Input[str[7:]]
		case strings.HasPrefix(str, "$nodes."):
			path := strings.Split(str, ".")
			output := s.Outputs[path[1]]
			v = output
			if len(path) == 4 {
				v = output[path[3]]
			}
		}
		result[key] = v
	}
	return result
}

// Cancel is immediate for the pure M1 catalog. No external effect can be in flight.
func Cancel(prev State) State {
	s := prev.clone()
	s.Status = "CANCELLED"
	s.Pending = ""
	for id, t := range s.Tasks {
		if t.State == "QUEUED" {
			t.State = s.Status
			s.Tasks[id] = t
		}
	}
	for id, v := range s.Visits {
		if v.State == "OPEN" || v.State == "QUEUED" || v.State == "WAITING" {
			v.State = s.Status
			s.Visits[id] = v
		}
	}
	return s
}

// Resume consumes only the generation that registered this durable wait.
func (r Reducer) Resume(prev State, visit, edge string, out Object) (State, error) {
	v := prev.Visits[visit]
	n := r.Plan.Step(v.Node)
	if prev.Digest != r.Plan.Digest() || !prev.Waiting(visit) || n.Edges[edge] == "" {
		return prev, ErrConflict
	}
	s := prev.clone()
	s.Pending = ""
	s.Status = "RUNNING"
	v.State = "SUCCEEDED"
	s.Visits[visit] = v
	s.Outputs[v.Node] = out
	r.emit(&s, "WAIT_CLOSED", Object{"visit": visit, "outcome": edge})
	r.advance(&s, visit, edge, n.Edges[edge], v.Scope)
	s.Settle()
	return s, nil
}
func (r Reducer) Block(prev State, code string) State {
	s := prev.clone()
	v := s.Visits[s.Pending]
	v.State = "FAILED"
	s.Visits[v.ID] = v
	s.Pending = ""
	r.incident(&s, "", code)
	return s
}
