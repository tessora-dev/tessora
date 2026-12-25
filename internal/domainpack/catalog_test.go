package domainpack

import (
	"errors"
	"testing"
)

func TestCatalogRejectsInvalidAssembly(t *testing.T) {
	valid := func() (*Pack, error) {
		return New(Declaration{ID: "lab", Version: "1", Title: "Lab", Suggestions: []Suggestion{{Label: "Run", Instruction: "Run check"}}}, nil, func(string) (map[string]any, bool) { return nil, false }, nil, "")
	}
	broken := func(edit func(*Declaration)) Factory {
		return func() (*Pack, error) {
			p, err := valid()
			if err != nil {
				return nil, err
			}
			edit(&p.studio)
			return p, nil
		}
	}
	if _, err := NewCatalog(valid); err != nil {
		t.Fatal(err)
	}
	if c, err := NewEditions(nil, valid); c != nil || err == nil {
		t.Fatal("missing default")
	}
	if c, err := NewEditions([]Factory{valid}, valid); c != nil || err == nil {
		t.Fatal("duplicate selector")
	}
	for name, f := range map[string]Factory{
		"reader":        broken(func(d *Declaration) { d.ID = "other"; d.Readers = map[string]string{"step": "invalid"} }),
		"reserved":      broken(func(d *Declaration) { d.ID = "other@1" }),
		"duplicate":     valid,
		"nil factory":   nil,
		"factory error": func() (*Pack, error) { return nil, errors.New("failed") },
		"nil pack":      func() (*Pack, error) { return nil, nil },
		"zero pack":     func() (*Pack, error) { return &Pack{}, nil },
		"empty id":      broken(func(d *Declaration) { d.ID = "" }),
		"space id":      broken(func(d *Declaration) { d.ID = " " }),
		"title":         broken(func(d *Declaration) { d.ID = "other"; d.Title = " " }),
		"version":       broken(func(d *Declaration) { d.ID = "other"; d.Version = "" }),
		"suggestions":   broken(func(d *Declaration) { d.ID = "other"; d.Suggestions = nil }),
		"label":         broken(func(d *Declaration) { d.ID = "other"; d.Suggestions[0].Label = " " }),
		"instruction":   broken(func(d *Declaration) { d.ID = "other"; d.Suggestions[0].Instruction = "" }),
	} {
		if c, err := NewCatalog(valid, f); err == nil || c != nil {
			t.Errorf("accepted %s", name)
		}
	}
}
