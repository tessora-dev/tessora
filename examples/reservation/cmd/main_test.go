package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Synthetic completed root in a private copy of the bound lab database.
// The transport suite exercises actual workflow execution.
func TestReservationHost(t *testing.T) {
	if os.Getenv("TESSORA_TEST_PG_CONTAINER") == "" {
		t.Skip("requires tests/integration.sh")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	adminURL, e := url.Parse(os.Getenv("TESSORA_TEST_ADMIN"))
	must(e)
	service, e := url.Parse(os.Getenv("TESSORA_TEST_DATABASE"))
	must(e)
	if service.Hostname() != "127.0.0.1" || service.Host != adminURL.Host || service.User.Username() != "scheduler" {
		t.Fatal("requires disposable lab")
	}
	service.Path = "/reservation_cell"
	adminURL.Path = service.Path
	admin, e := pgxpool.New(ctx, adminURL.String())
	must(e)
	defer admin.Close()
	pub, _, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	pin := hex.EncodeToString(pub)
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(e)
	must(os.Chmod(dir, 0700))
	t.Setenv("TESSORA_RESERVATION_DATABASE", service.String())
	t.Setenv("TESSORA_TENANT", "acme")
	t.Setenv("TESSORA_NAMESPACE", "lab")
	t.Setenv("TESSORA_RECONCILIATION_KEY", pin)
	t.Setenv("TESSORA_RESERVATION_DIR", dir)
	plan := `[{"Forward":{"Provider":"reservation@1.0.0","Name":"reserve","Digest":"1111111111111111111111111111111111111111111111111111111111111111","Deadline":4102444800},"Undo":null}]`
	do := func(args ...string) (any, error) { return run(ctx, args, strings.NewReader(plan)) }
	for _, bad := range []string{strings.Replace(plan, "reserve\",", "reserve\",\"Name\":\"reserve\",", 1), strings.Replace(plan, "\"Undo\"", "\"extra\":true,\"Undo\"", 1)} {
		if _, err := run(ctx, []string{"digest"}, strings.NewReader(bad)); err == nil {
			t.Fatal("ambiguous plan")
		}
	}
	digest, e := do("digest")
	must(e)
	exec := func(query string, args ...any) { t.Helper(); _, e := admin.Exec(ctx, query, args...); must(e) }
	exec("INSERT INTO wf_security.binding VALUES('scheduler','scheduler'::regrole,'acme','lab')")
	exec("INSERT INTO wf.incident_policy VALUES('acme','lab',$1)", pin)
	exec("INSERT INTO wf.releases VALUES('acme','lab','rel','release','{}','{}')")
	exec("INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot) VALUES('acme','lab','root','rel','business','{}','COMPLETED','{\"Status\":\"COMPLETED\",\"Digest\":\"release\"}')")
	exec("INSERT INTO wf.history VALUES('acme','lab','root',1,'e','RUN_STARTED','bob','{}')")
	if _, e = do("prepare", "root"); e != store.ErrDenied {
		t.Fatal("approval missing", e)
	}
	exec("INSERT INTO wf.effect_approval VALUES('acme','lab','root','scheduler','scheduler'::regrole,'release',$1,now()+interval '1 hour')", digest)
	_, e = do("prepare", "root")
	must(e)
	exec("UPDATE wf.effect_approval SET expires_at=now()-interval '1 hour'")
	if _, e = do("advance", "root", "1"); e != store.ErrDenied {
		t.Fatal("expired approval", e)
	}
	files, e := os.ReadDir(dir)
	must(e)
	if len(files) != 0 {
		t.Fatal("sent without approval")
	}
	exec("UPDATE wf.effect_approval SET expires_at=now()+interval '1 hour'")
	_, e = do("advance", "root", "1")
	must(e)
	s, e := do("status", "root")
	must(e)
	if s.(store.EffectStatus).State != "SETTLED" {
		t.Fatal(s)
	}
	files, e = os.ReadDir(dir)
	must(e)
	if len(files) != 1 {
		t.Fatal("receipt missing")
	}
}
