// Package driver describes optional, fixture-only review profiles. The
// CLI composes concrete drivers. Reducers do not depend on applications.
package driver

import "time"

type Object = map[string]any

type Inputs struct {
	Get    func(string) any
	Verify func(Object, string, time.Time) bool
	Emit   func(string, string, string, Object)
	Counts map[string]int
}

type Machine interface {
	Apply(at time.Time, actor, subject, action string, args Object) string
	Status() string
}

type Profile struct {
	Name, Directory string
	Reset           func(Inputs) (caseID string, m Machine)
}
