package trigger

import "encoding/json"

// DrainMessage is signed by the configured source only after durably switching
// versions and accounting for every outstanding old publish or HTTP request.
func DrainMessage(plan, challenge, producer string) []byte {
	b, _ := json.Marshal([]string{"tessora/producer-drain/v1", plan, challenge, producer})
	return b
}
