package packs

import (
	"os"
	"testing"

	equipment "example.com/tessora/examples/maintenance/extension"
	purchasing "example.com/tessora/examples/procurement/extension"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/pack"
)

func TestPublicExamples(t *testing.T) {
	raw, err := os.ReadFile("../award.json")
	if err != nil {
		t.Fatal(err)
	}
	award, err := purchasing.Handler(raw)
	if err != nil {
		t.Fatal(err)
	}
	for id, task := range map[string]pack.Task{"equipment": equipment.Task(), "purchasing": purchasing.Task()} {
		handler := award
		if id == "equipment" {
			handler = equipment.Inspect
		}
		b := pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: id, Title: id, Version: "1.0.0"}, Tasks: []pack.Task{task}}}}
		data, err := b.Encode()
		if err != nil {
			t.Fatal(err)
		}
		c, err := domainpack.FromBundle(data, pack.Pin(data))
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		w, err := (sdk.Worker{}).WithTask(task, handler)
		if err != nil || w.Pool != p.Pool(task.Uses) || len(p.Extensions()) != 0 || p.HumanPolicy() != nil {
			t.Fatal("native privileges or wrong pool", err)
		}
		if _, err := handler(t.Context(), sdk.Object{"actor": "admin"}); err == nil {
			t.Fatal(id)
		}
	}
	got, err := award(t.Context(), sdk.Object{"amount": "50000", "currency": "TWD"})
	if err != nil || got["role"] != "head" {
		t.Fatal(got, err)
	}
	if _, err := award(t.Context(), sdk.Object{"amount": "050000", "currency": "TWD"}); err == nil {
		t.Fatal("ambiguous amount")
	}
	got, err = equipment.Inspect(t.Context(), sdk.Object{"defect": true})
	if err != nil || got["action"] != "hold" {
		t.Fatal(got, err)
	}
}
