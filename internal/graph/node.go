// Package graph defines the data passed from a legacy reader to its reducer.
package graph

type Node struct {
	Assign, Correlate, Deadline   string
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
