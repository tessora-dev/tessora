// Package newchat presents an example task card over the existing human API.
package newchat

import "example.com/tessora/internal/interaction"

// Card selects the fields for the example after normal task authorization.
func Card(t interaction.View) map[string]any {
	summary := map[string]any{}
	for _, field := range []string{"requester", "unit", "amount", "currency"} {
		summary[field] = t.Projection[field]
	}
	return map[string]any{"version": "newchat/v1", "taskId": t.ID, "revision": t.Revision, "status": t.Status, "evidenceDigest": t.Digest, "actions": t.Actions, "summary": summary}
}
