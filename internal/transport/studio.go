package transport

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed studio/*
var assets embed.FS

func studioAssets(namespace string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if file == "" {
			file = "index.html"
		}
		if r.PathValue("namespace") != namespace || strings.Contains(file, "/") {
			http.NotFound(w, r)
			return
		}
		b, err := assets.ReadFile("studio/" + file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		switch file {
		case "index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case "studio.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case "studio.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		default:
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}
}
