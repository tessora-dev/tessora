package sdk

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"example.com/tessora/internal/runtime"
)

func TestDataflowIntegrity(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Redirect(w, r, "/unexpected", 302)
		case 2:
			w.Write([]byte("changed"))
		default:
			w.Write([]byte("original"))
		}
	}))
	defer srv.Close()
	worker := Worker{API: srv.URL, Namespace: "lab"}
	meta := Object{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("original")))}
	ctx := worker.inputContext(t.Context(), "task", Object{"file": meta}, runtime.Held{AttemptID: "a", Epoch: 1})
	meta["sha256"] = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
	for _, port := range []string{"missing", "file", "file"} {
		if b, err := ReadInput(ctx, port); err == nil || b != nil {
			t.Fatal(port, "unexpected read")
		}
	}
	if b, err := ReadInput(ctx, "file"); err != nil || string(b) != "original" || calls.Load() != 3 {
		t.Fatal("unexpected response", err)
	}
}
