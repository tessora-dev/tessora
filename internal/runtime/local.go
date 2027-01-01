package runtime

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Local is the REST interface that a sidecar serves to the worker in its pod.
// contracts/runtime-local.openapi.json is its contract. The worker holds the
// token and nothing else.
type Local struct {
	Runtime *Runtime
	// Token returns the current bearer token. An empty token admits nobody.
	Token func() string
}

type localError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, code string) {
	answer(w, status, localError{Code: code, Message: http.StatusText(status)})
}

// read decodes an optional JSON object of at most 64 KiB into v. It answers
// the request itself when it returns false.
func read(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxMessage))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			refuse(w, 413, "LIMIT_EXCEEDED")
		} else {
			refuse(w, 400, "INVALID_REQUEST")
		}
		return false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return true
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.More() || bytes.TrimSpace(data)[0] != '{' {
		refuse(w, 400, "INVALID_REQUEST")
		return false
	}
	return true
}

// bearer admits a request that carries the current token.
func bearer(current func() string, serve http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, given := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		want := current()
		if !given || want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
			refuse(w, 401, "UNAUTHENTICATED")
			return
		}
		serve(w, r)
	}
}

func (l Local) Handler() http.Handler {
	mux := http.NewServeMux()
	route := func(pattern string, serve func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, bearer(l.Token, serve))
	}
	rt := l.Runtime
	route("POST /v1/tasks/next", func(w http.ResponseWriter, r *http.Request) {
		in := struct {
			Wait *int `json:"waitSeconds"`
		}{}
		if !read(w, r, &in) {
			return
		}
		wait := 30
		if in.Wait != nil {
			wait = *in.Wait
		}
		if wait < 0 || wait > 30 {
			refuse(w, 400, "INVALID_REQUEST")
			return
		}
		task, state := rt.Next(r.Context(), time.Duration(wait)*time.Second)
		if task == nil {
			w.Header().Set("Tessora-Runtime-State", state)
			w.WriteHeader(204)
			return
		}
		// A shell worker reads the handle from the header, without a parser.
		w.Header().Set("Tessora-Task-Id", task.ID)
		answer(w, 200, task)
	})
	finish := func(w http.ResponseWriter, delivered bool, err error) {
		switch {
		case errors.Is(err, ErrTaskLost), errors.Is(err, ErrKeyReused):
			refuse(w, 409, err.Error())
		case errors.Is(err, ErrLimit):
			refuse(w, 413, err.Error())
		case err != nil:
			refuse(w, 503, "UNAVAILABLE")
		case delivered:
			answer(w, 200, map[string]bool{"delivered": true})
		default:
			answer(w, 202, map[string]bool{"delivered": false})
		}
	}
	route("POST /v1/tasks/{id}/complete", func(w http.ResponseWriter, r *http.Request) {
		in := struct {
			Output *map[string]any `json:"output"`
		}{}
		if !read(w, r, &in) {
			return
		}
		if in.Output == nil || *in.Output == nil {
			refuse(w, 400, "INVALID_REQUEST")
			return
		}
		delivered, err := rt.Complete(r.Context(), r.PathValue("id"), *in.Output)
		finish(w, delivered, err)
	})
	route("POST /v1/tasks/{id}/fail", func(w http.ResponseWriter, r *http.Request) {
		// The message stays here: a wf/v1 result has no place for it, and it
		// is not logged, because it may quote the payload. Retryable goes
		// to the Controller, which decides whether an attempt is left.
		in := struct {
			Retryable bool   `json:"retryable"`
			Message   string `json:"message"`
		}{}
		if !read(w, r, &in) {
			return
		}
		if len(in.Message) > 1024 {
			refuse(w, 400, "INVALID_REQUEST")
			return
		}
		delivered, err := rt.Fail(r.Context(), r.PathValue("id"), in.Retryable)
		finish(w, delivered, err)
	})
	route("POST /v1/tasks/{id}/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		in := struct {
			Progress json.RawMessage `json:"progress"`
		}{}
		if !read(w, r, &in) {
			return
		}
		cancelled, reason := rt.Heartbeat(r.PathValue("id"))
		out := map[string]any{"cancelled": cancelled}
		if cancelled {
			out["reason"] = reason
		}
		answer(w, 200, out)
	})
	route("GET /v1/tasks/{id}/inputs/{port}", func(w http.ResponseWriter, r *http.Request) {
		data, err := rt.Input(r.Context(), r.PathValue("id"), r.PathValue("port"))
		switch {
		case errors.Is(err, ErrTaskLost):
			refuse(w, 409, err.Error())
		case errors.Is(err, ErrNoObject):
			refuse(w, 404, err.Error())
		case err != nil:
			refuse(w, 503, "UNAVAILABLE")
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(data)
		}
	})
	route("GET /v1/health", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, rt.Health()) })
	route("GET /v1/metadata", func(w http.ResponseWriter, r *http.Request) { answer(w, 200, rt.Metadata()) })
	route("POST /v1/drain", func(w http.ResponseWriter, r *http.Request) {
		answer(w, 202, map[string]time.Time{"cutoff": rt.Drain().UTC()})
	})
	return mux
}

// Probes serves the two answers that Kubernetes asks for. They need no
// token, carry no data, and listen on their own loopback address.
func (r *Runtime) Probes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if !r.Ready() {
			w.WriteHeader(503)
		}
	})
	return mux
}
