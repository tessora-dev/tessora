package pack

import (
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/domainpack"
	public "example.com/tessora/sdk/go/pack"
)

func New() (*domainpack.Pack, error) {
	return build("1.0.0", false)
}
func NewV11() (*domainpack.Pack, error) { return build("1.1.0", true) }
func NewV12() (*domainpack.Pack, error) { return build("1.2.0", true) }
func build(version string, current bool) (*domainpack.Pack, error) {
	readers := map[string]string{}
	p := profile(current, version == "1.2.0")
	for _, set := range []map[string]compiler.Decision{p.Decisions, p.Agents} {
		for name, d := range set {
			digest, err := d.Lock()
			if err != nil {
				return nil, err
			}
			readers[name] = digest
		}
	}
	compile := func(src []byte) (*compiler.Plan, error) { return compiler.CompileWithProfile(src, p) }
	return domainpack.New(domainpack.Native(public.Identity{ID: "maintenance", Version: version, Title: "Maintenance"}, readers, []domainpack.Suggestion{{Label: "Inspect equipment", Instruction: "Suggest an equipment inspection checklist."}}), [][]string{{"technician", "inspection", "read"}}, proposal, compile, "")
}

func proposal(text string) (map[string]any, bool) {
	if text != "suggest an equipment inspection checklist" {
		return nil, false
	}
	return map[string]any{"status": "CHECKLIST", "checklist": []string{"Verify equipment ID", "Record condition", "Flag defects for review"}, "operations": []map[string]any{}}, true
}
