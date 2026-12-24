package packs

import (
	"testing"

	maintenance "example.com/tessora/examples/maintenance/pack"
	procurement "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/domainpack"
)

func TestLocalThirdPack(t *testing.T) {
	archive := func() (*domainpack.Pack, error) {
		return domainpack.New(domainpack.Declaration{ID: "archive", Version: "1.0.0", Title: "Archive", Suggestions: []domainpack.Suggestion{{Label: "Index", Instruction: "Index documents."}}}, nil, func(text string) (map[string]any, bool) {
			return map[string]any{"status": "INDEX"}, text == "index documents"
		}, nil, "")
	}
	c, err := domainpack.NewCatalog(procurement.New, maintenance.New, archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "procurement", "maintenance", "archive"} {
		p, err := c.Load(id)
		if err != nil || p.ID() != id || (p == nil) != (id == "") {
			t.Fatal(id, err)
		}
		if p == nil {
			continue
		}
		d := p.Studio()
		out, ok := p.Proposal(d.Suggestions[0].Instruction)
		if !ok || d.ID != id || id == "archive" && out["status"] != "INDEX" || id == "maintenance" && out["status"] != "CHECKLIST" {
			t.Fatal(id, d, out)
		}
	}
	for _, id := range []string{"archive", " maintenance", "Maintenance", "./maintenance"} {
		if p, err := Load(id); err == nil || p != nil {
			t.Fatalf("bundled host accepted %q", id)
		}
	}
	if p, err := Load(""); err != nil || p != nil {
		t.Fatal(p, err)
	}
}
