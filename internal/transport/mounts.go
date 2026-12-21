package transport

import "net/http"

// apiMux records method-qualified patterns as the standard mux accepts them.
// The registration list is immutable once the handler is served.
type apiMux struct {
	mux      http.ServeMux
	patterns []string
}

func (m *apiMux) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.mux.ServeHTTP(w, r) }
func (m *apiMux) Handle(pattern string, h http.Handler) {
	m.mux.Handle(pattern, h)
	m.patterns = append(m.patterns, pattern)
}
func (m *apiMux) HandleFunc(pattern string, h http.HandlerFunc) { m.Handle(pattern, h) }

// MountAPI composes the optional server layers in the same order for probes
// and the loopback server. Nil disables a layer.
func MountAPI(core, workers, access, shipment http.Handler) http.Handler {
	handler := core
	if workers != nil {
		agents := http.NewServeMux()
		agents.Handle("/v1/namespaces/{namespace}/agent/", workers)
		agents.Handle("/", handler)
		handler = agents
	}
	if access != nil {
		routes := http.NewServeMux()
		routes.Handle("/auth/", access)
		for _, prefix := range []string{"newchat/", "human-tasks", "human-tasks/", "rfqs/", "artifacts/", "read-handles/", "upload-grants", "uploads/", "downloads/", "cases", "cases/", "registry", "registry/", "capabilities", "drafts", "drafts/", "studio/"} {
			routes.Handle("/v1/namespaces/{namespace}/"+prefix, access)
		}
		routes.Handle("/", handler)
		handler = routes
	}
	if shipment != nil {
		mux := new(apiMux)
		mux.Handle("POST /v1/namespaces/{namespace}/signals", shipment)
		mux.Handle("/", handler)
		handler = mux
	}
	return handler
}
