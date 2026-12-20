// Package interaction defines a presentation boundary for human tasks.
package interaction

// View contains exactly the fields authorized by the human task reader.
type View struct {
	ID, Status string
	Revision   int64
	Digest     string
	Actions    []string
	Projection map[string]any
}

// Adapter receives no credentials, session token, signing capability, or
// authority to execute a command.
type Adapter func(View) map[string]any
