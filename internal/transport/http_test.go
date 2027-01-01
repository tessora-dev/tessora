package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
)

func TestT06(t *testing.T) {
	url := os.Getenv("TESSORA_TEST_DATABASE")
	if url == "" {
		t.Skip("requires migrated ephemeral PostgreSQL 16+")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := bpm.Install(store.Store{Pool: pool, ID: rand.Text})
	a := store.Principal{Tenant: "acme", Namespace: "lab", Actor: "alice"}
	b := a
	b.Tenant = "foreign"
	api := Handler(db, map[string]store.Principal{"a": a, "b": b})
	src, _ := os.ReadFile("../../examples/fork.yaml")
	plan, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := db.Publish(ctx, a, rand.Text(), src, plan.LockDigest())
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.Start(ctx, a, rand.Text(), rel.ID, "key", store.Object{"text": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token, path, body string
		status            int
	}{
		{"a", "", "", 200}, {"b", "", "", 404}, {"b", "/events", "", 404},
		{"b", "/actions", `{"action":"cancel","revision":1,"reason":"test"}`, 404},
		{"a", "/actions", `{"action":"cancel","revision":1,"reason":"test","actor":"bob"}`, 422},
		{"a", "/actions", `{"action":"cancel","action":"pause","revision":1,"reason":"test"}`, 422},
		{"a", "", "", 200},
	} {
		method := "GET"
		if tc.body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/v1/namespaces/lab/executions/"+run.ID+tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		req.Header.Set("Idempotency-Key", rand.Text())
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String())
		}
		if w.Code == 200 {
			var got store.Run
			if json.Unmarshal(w.Body.Bytes(), &got) != nil || got != run {
				t.Fatal(got)
			}
		}
	}
}
