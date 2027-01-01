// Package graph defines the data passed from a legacy reader to its reducer.
package graph

type Node struct {
	Project                       map[string]string `json:"-"`
	InheritCase                   bool              `json:"-"`
	Control                       bool              `json:"-"`
	Typed                         bool              `json:"-"`
	Assign, Correlate, Deadline   string
	Reply                         *Reply `json:",omitempty"`
	MaxVisits                     int
	Window, Limit                 int    `json:"-"`
	Restarts                      int    `json:"-"`
	Compensate                    string `json:"-"`
	Threshold                     int    `json:"-"`
	ID, Kind, Uses, Pair, Outcome string
	Edges                         map[string]string
	Bind                          map[string]any
	Path                          string
	Reads                         []string
}

// Reply declares a wait that an outside system answers (ADR 008, section 8).
// Roles maps an identity's role to the outcomes it may answer with. Output is
// the contract of the answer's data, in the port types of a Pack's task.
type Reply struct {
	Roles  map[string][]string
	Output map[string]string
}
