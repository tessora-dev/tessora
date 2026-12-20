package m2

import (
	"encoding/json"
	"io"
	"net/http"

	"example.com/tessora/internal/verify"
)

// inspectHandler is mounted only by the profile harness. Resolve the current
// issuer, subject, plan and signed Host pins independently of the payload.
func inspectHandler(route rule, schema []byte, c catalog, session func(*http.Request) store, resolve func(*http.Request, map[string]string) (authority, visibility)) http.Handler {
	mux := http.NewServeMux()
	if route.Operation != "engineering_inspect" || route.Method != "post" || route.Permission != "engineering.inspect" || session == nil || resolve == nil {
		return mux
	}
	mux.HandleFunc("POST "+route.Path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		reject := func(status int, reason string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(obj{"reason": reason, "pointer": ""})
		}
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
		var args map[string]string
		if e != nil || !verify.FixtureShape(data, schema) || json.Unmarshal(data, &args) != nil {
			reject(400, "malformed")
			return
		}
		s := session(r)
		if r.PathValue("tenant") != s.tenant || r.PathValue("namespace") != s.ns {
			reject(404, "invisible")
			return
		}
		var result string
		e = s.with(r.Context(), func(tx *transaction) error {
			var err error
			result, err = tx.preflight(c, args["binding"], func() visibility {
				a, v := resolve(r, args)
				if !route.permits(s, a, func() bool { return v.Binding && v.Host }) {
					return visibility{}
				}
				return v
			})
			return err
		})
		if e != nil {
			reject(503, "unavailable")
			return
		}
		if result == "invisible" {
			reject(404, result)
			return
		}
		json.NewEncoder(w).Encode(obj{"binding": args["binding"], "result": result})
	})
	return mux
}
