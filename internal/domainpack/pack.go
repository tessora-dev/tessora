// Package domainpack binds trusted application code at process startup.
package domainpack

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/policy"
	"example.com/tessora/sdk/go/pack"
)

type Suggestion struct {
	Label       string `json:"label"`
	Instruction string `json:"instruction"`
}

// Declaration is the entire public Studio projection.
type Declaration struct {
	ID          string            `json:"id"`
	Version     string            `json:"version"`
	Title       string            `json:"title"`
	Readers     map[string]string `json:"-"`
	Suggestions []Suggestion      `json:"suggestions"`
}

// Native declarations share the public identity contract. Privileged
// callbacks stay private to explicitly compiled trusted adapters.
func Native(identity pack.Identity, readers map[string]string, suggestions []Suggestion) Declaration {
	if !identity.Valid() {
		return Declaration{}
	}
	return Declaration{ID: identity.ID, Version: identity.Version, Title: identity.Title, Readers: readers, Suggestions: suggestions}
}

type Planner func(string) (map[string]any, bool)
type Compiler func([]byte) (*compiler.Plan, error)

// Extensions are explicit application bindings. Neither metadata nor client
// requests can grant a feature or bypass per-request authorization.
type Extensions map[string]bool

func (e Extensions) Has(name string) bool { return e[name] }

type Pack struct {
	permit       pack.Permit
	build        pack.Build
	pools        map[string]string
	agents       AgentLoader
	runtime      Runtime
	extensions   Extensions
	routes       []Route
	studio       Declaration
	readable     map[string]bool
	roles        policy.Access
	plan         Planner
	compile      Compiler
	signalSource string
}

func New(d Declaration, grants [][]string, plan Planner, compile Compiler, signalSource string) (*Pack, error) {
	if d.ID == "" || d.Version == "" || d.Title == "" || len(d.Suggestions) == 0 || plan == nil {
		return nil, errors.New("invalid domain pack")
	}
	roles, err := policy.NewDomainRoles(grants)
	if err != nil {
		return nil, err
	}
	d.Readers = maps.Clone(d.Readers)
	d.Suggestions = slices.Clone(d.Suggestions)
	readable := map[string]bool{}
	for _, g := range grants {
		if g[2] == "read" {
			readable[g[1]] = true
		}
	}
	return &Pack{studio: d, readable: readable, roles: roles, plan: plan, compile: compile, signalSource: signalSource}, nil
}

func (p *Pack) ID() string {
	if p == nil {
		return ""
	}
	return p.studio.ID
}

func (p *Pack) Studio() Declaration {
	if p == nil {
		return Declaration{}
	}
	d := p.studio
	d.Readers = maps.Clone(d.Readers)
	d.Suggestions = slices.Clone(d.Suggestions)
	return d
}

func (p *Pack) Allows(principal policy.Principal, domain, resource, action string) bool {
	if p == nil {
		return policy.DomainRoles{}.Allows(principal, domain, resource, action)
	}
	return p.roles != nil && p.roles.Allows(principal, domain, resource, action)
}

func (p *Pack) Compile(src []byte) (*compiler.Plan, error) {
	if p == nil || p.compile == nil {
		return compiler.Compile(src)
	}
	return p.compile(src)
}

func (p *Pack) Proposal(instruction string) (map[string]any, bool) {
	if p == nil || p.plan == nil {
		return nil, false
	}
	text := strings.ToLower(strings.Join(strings.Fields(instruction), " "))
	return p.plan(strings.TrimSuffix(text, "."))
}

// HasReaders checks whether the configured application supports reminders
// for this resource. Individual readers still require current membership.
func (p *Pack) HasReaders(resource string) bool {
	return p != nil && p.readable[resource]
}

// SignalSource limits unmatched-event alerts to the configured application.
func (p *Pack) SignalSource() string {
	if p == nil {
		return ""
	}
	return p.signalSource
}

func (p *Pack) WithExtensions(ext Extensions) *Pack {
	configured := *p
	configured.extensions = maps.Clone(ext)
	return &configured
}

func (p *Pack) Extensions() Extensions {
	if p == nil {
		return Extensions{}
	}
	return maps.Clone(p.extensions)
}
