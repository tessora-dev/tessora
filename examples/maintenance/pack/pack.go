package pack

import "example.com/tessora/internal/domainpack"

func New() (*domainpack.Pack, error) {
	return domainpack.New(domainpack.Declaration{
		ID: "maintenance", Version: "1.0.0", Title: "Maintenance",
		Suggestions: []domainpack.Suggestion{{Label: "Inspect equipment", Instruction: "Suggest an equipment inspection checklist."}},
	}, [][]string{{"technician", "inspection", "read"}}, proposal, compile, "")
}

func proposal(text string) (map[string]any, bool) {
	if text != "suggest an equipment inspection checklist" {
		return nil, false
	}
	return map[string]any{"status": "CHECKLIST", "checklist": []string{"Verify equipment ID", "Record condition", "Flag defects for review"}, "operations": []map[string]any{}}, true
}
