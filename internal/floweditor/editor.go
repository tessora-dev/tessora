// Package floweditor serves a local, stateless dataflow editor. It has no
// release, identity, network provider or dispatch capabilities.
package floweditor

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"example.com/tessora/internal/dataflow"
)

//go:embed web/*
var assets embed.FS

func Handler(p dataflow.Profile, sample []byte) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sample", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(sample)
	})
	mux.HandleFunc("POST /compile", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req struct {
			Source string
			Layout json.RawMessage
		}
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if e != nil || r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid input", 400)
			return
		}
		doc := p.Open([]byte(req.Source), req.Layout)
		if doc.Diagnostic != nil {
			json.NewEncoder(w).Encode(map[string]any{"diagnostic": doc.Diagnostic.Error()})
			return
		}
		source, layout, e := doc.Export()
		if e != nil {
			json.NewEncoder(w).Encode(map[string]any{"diagnostic": e.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"source": string(source), "layout": json.RawMessage(layout), "review": doc.Graph.Review(), "target": doc.Graph.Target()})
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		mime := map[string]string{"index.html": "text/html; charset=utf-8", "editor.js": "text/javascript", "style.css": "text/css"}[name]
		if mime == "" {
			http.NotFound(w, r)
			return
		}
		data, e := assets.ReadFile("web/" + name)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mime)
		w.Write(data)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
