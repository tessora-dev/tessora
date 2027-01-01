package transport

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/bpm"
)

func evidenceLab(t *testing.T) *lab {
	l := accessLab(t)
	objects, err := blob.Open(t.Context(), os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
	check(t, err)
	l.db.Objects = objects
	l.api = AccessHandler(l.db, l.scope, nil)
	return l
}
func (l *lab) stage(text string) obj {
	grant := l.call("bob", "upload-grants", obj{}, 201)
	return l.call("bob", "artifacts/staging", obj{"grantId": grant["grantId"], "size": len(text), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(text))), "media": "text/plain"}, 201)
}
func (l *lab) raw(user, method, path, text string, status int) []byte {
	l.t.Helper()
	req := httptest.NewRequest(method, "/v1/namespaces/"+l.scope.Namespace+"/"+path, strings.NewReader(text))
	req.Header.Set("Authorization", "Bearer "+l.sessions[user].Token)
	req.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, req)
	if w.Code != status {
		l.t.Fatalf("%s %s returned %d expected %d", method, path, w.Code, status)
	}
	return w.Body.Bytes()
}
func (l *lab) verified(text string) string {
	l.t.Helper()
	s := l.stage(text)
	id := s["artifactId"].(string)
	path := "uploads/" + s["handle"].(string)
	l.raw("peter", "PUT", path, text, 404)
	l.raw("bob", "PUT", path, text, 200)
	l.call("bob", "artifacts/"+id+"/commit", obj{"objectVersion": s["objectVersion"], "digest": fmt.Sprintf("%x", sha256.Sum256([]byte(text))), "grantId": s["grantId"], "revision": 1}, 200)
	l.call("bob", "artifacts/"+id, nil, 404)
	return id
}
func (l *lab) review(id string) string {
	task, err := bpm.OpenHuman(l.t.Context(), l.db, l.scope, bpm.Assignment{CaseID: id, Kind: "manager", Unit: "sales", Currency: "TWD", Amount: "3000000", Run: l.db.ID(), Visit: l.db.ID()})
	check(l.t, err)
	return "human-tasks/" + task
}
func TestT17(t *testing.T) {
	l := evidenceLab(t)
	a := l.verified("original")
	id := l.call("bob", "cases", obj{"businessKey": "fixture", "initialDocumentId": a}, 201)["id"].(string)
	path := "cases/" + id
	l.call("peter", path, nil, 404)
	old := l.review(id)
	task := l.call("john", old, nil, 200)
	oldHandle := l.call("john", "artifacts/"+a, nil, 200)["handle"].(string)
	card := l.call("john", old+"/action-sessions", obj{"revision": 1, "action": "approve", "evidenceDigest": task["evidenceDigest"]}, 201)
	signed := l.review(id)
	l.call("john", signed+"/decisions", decision(l.call("john", signed, nil, 200)), 200)
	b := l.verified("corrected")
	change := obj{"kind": "request", "artifactId": b, "revision": 1}
	res := l.call("bob", path+"/documents", change, 201)
	if len(res["invalidatedDecisions"].([]any)) != 1 {
		t.Fatal(res)
	}
	l.call("bob", path+"/documents", change, 409)
	l.call("john", old+"/decisions", decision(task), 409, card["sessionId"].(string))
	l.raw("john", "GET", "downloads/"+oldHandle, "", 404)
	fresh := l.review(id)
	next := l.call("john", fresh, nil, 200)
	if next["evidenceDigest"] == task["evidenceDigest"] {
		t.Fatal("same digest")
	}
	l.call("john", fresh+"/decisions", decision(next), 403, card["sessionId"].(string))
	view := l.call("bob", path, nil, 200)
	for key, text := range map[string]string{"input": "original", "request": "corrected"} {
		ref := view[key].(obj)
		meta := l.call("bob", "artifacts/"+ref["artifactId"].(string), nil, 200)
		if !bytes.Equal(l.raw("bob", "GET", "downloads/"+meta["handle"].(string), "", 200), []byte(text)) {
			t.Fatal(key)
		}
	}
	l.count("lineage WHERE ns=$1", 1)
	l.count("decision WHERE ns=$1", 1)
}
func TestUploadChild(t *testing.T) {
	if os.Getenv("TESSORA_UPLOAD_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	req, err := http.NewRequest("PUT", os.Getenv("UPLOAD_URL"), strings.NewReader("orphan"))
	check(t, err)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("UPLOAD_SESSION"))
	req.Header.Set("Content-Type", "text/plain")
	res, err := http.DefaultClient.Do(req)
	check(t, err)
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	fmt.Println(res.StatusCode)
	time.Sleep(time.Minute)
}
func TestT18(t *testing.T) {
	l := evidenceLab(t)
	held := l.verified("held")
	l.call("bob", "cases", obj{"businessKey": "held", "initialDocumentId": held}, 201)
	l.exec("UPDATE wf.case_record SET hold=true WHERE ns=$1")
	handle := l.call("bob", "artifacts/"+held, nil, 200)["handle"].(string)
	l.raw("peter", "GET", "downloads/"+handle, "", 404)
	s := l.stage("orphan")
	server := httptest.NewServer(l.api)
	defer server.Close()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUploadChild$")
	child.Env = []string{"TESSORA_UPLOAD_CHILD=1", "UPLOAD_URL=" + server.URL + "/v1/namespaces/" + l.scope.Namespace + "/uploads/" + s["handle"].(string), "UPLOAD_SESSION=" + l.sessions["bob"].Token}
	out, err := child.StdoutPipe()
	check(t, err)
	check(t, child.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	check(t, err)
	check(t, child.Process.Kill())
	if child.Wait() == nil || line != "200\n" {
		t.Fatal(line)
	}
	version := s["objectVersion"].(string)
	exists := func(v string) bool { ok, e := l.db.Objects.Exists(t.Context(), v); check(t, e); return ok }
	if !exists(version) {
		t.Fatal("upload missing")
	}
	l.now = l.now.Add(61 * time.Second)
	l.raw("bob", "GET", "downloads/"+handle, "", 404)
	check(t, l.db.Sweep(t.Context(), l.scope))
	if !exists(version) {
		t.Fatal("early deletion")
	}
	l.now = l.now.Add(24 * time.Hour)
	check(t, l.db.Sweep(t.Context(), l.scope))
	if exists(version) {
		t.Fatal("orphan still present")
	}
	l.count("artifacts WHERE ns=$1 AND status='TOMBSTONE'", 1)
	l.sessions["bob"], err = l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "bob", l.now.Add(time.Hour))
	check(t, err)
	meta := l.call("bob", "artifacts/"+held, nil, 200)
	if string(l.raw("bob", "GET", "downloads/"+meta["handle"].(string), "", 200)) != "held" {
		t.Fatal("held bytes changed")
	}
}

func TestEvidenceIntegrity(t *testing.T) {
	l := evidenceLab(t)
	s := l.stage("clean")
	upload := "uploads/" + s["handle"].(string)
	l.raw("bob", "PUT", upload, "shorter", 422)
	l.raw("bob", "PUT", upload, "dirty", 422)
	l.raw("bob", "PUT", upload, "clean", 200)
	l.call("bob", "artifacts/"+s["artifactId"].(string)+"/commit", obj{"objectVersion": "substitute", "digest": fmt.Sprintf("%x", sha256.Sum256([]byte("clean"))), "grantId": s["grantId"], "revision": 1}, 409)
	l.call("bob", "cases", obj{"businessKey": "invalid", "initialDocumentId": s["artifactId"]}, 404)
	l.count("case_record WHERE ns=$1", 0)
	a := l.verified("signed")
	id := l.call("bob", "cases", obj{"businessKey": "lost", "initialDocumentId": a}, 201)["id"].(string)
	path := l.review(id)
	task := l.call("john", path, nil, 200)
	meta := l.call("john", "artifacts/"+a, nil, 200)
	download := "downloads/" + meta["handle"].(string)
	l.raw("john", "GET", download, "", 200)
	check(t, l.db.Objects.Delete(t.Context(), meta["objectVersion"].(string)))
	l.raw("john", "GET", download, "", 409)
	l.call("john", path+"/decisions", decision(task), 409)
	l.call("bob", "cases/"+id, nil, 409)
	l.count("evidence_incident WHERE ns=$1 AND category='MISSING_EVIDENCE' AND scope_ref='decide'", 1)
	l.count("decision WHERE ns=$1", 0)
	l.count("audit WHERE ns=$1 AND action='downloadBytes' AND outcome='allow' AND object_version IS NOT NULL", 1)
}
func TestEvidenceRetentionRoots(t *testing.T) {
	l := evidenceLab(t)
	a := l.verified("original")
	id := l.call("bob", "cases", obj{"businessKey": "closed", "initialDocumentId": a}, 201)["id"].(string)
	b := l.verified("derived")
	l.call("bob", "cases/"+id+"/documents", obj{"revision": 1, "kind": "request", "artifactId": b}, 201)
	l.exec("UPDATE wf.case_record SET status='CLOSED',closed_at=$2,retain_until=$3 WHERE ns=$1", l.now, l.now.Add(90*24*time.Hour))
	l.exec("INSERT INTO wf.artifact_root VALUES('acme',$1,$2,'investigation','fixture')", b)
	l.now = l.now.Add(91 * 24 * time.Hour)
	check(t, l.db.Sweep(t.Context(), l.scope))
	l.count("artifacts WHERE ns=$1 AND status='COMMITTED'", 2)
	l.exec("DELETE FROM wf.artifact_root WHERE ns=$1")
	check(t, l.db.Sweep(t.Context(), l.scope))
	l.count("artifacts WHERE ns=$1 AND status='TOMBSTONE'", 2)
	l.count("case_document WHERE ns=$1", 2)
}

func TestConcurrentCorrections(t *testing.T) {
	l := evidenceLab(t)
	id := l.call("bob", "cases", obj{"businessKey": "race", "initialDocumentId": l.verified("original")}, 201)["id"].(string)
	ready := make(chan struct{})
	results := make(chan int, 2)
	for _, artifact := range []string{l.verified("one"), l.verified("two")} {
		go func() {
			b, _ := json.Marshal(obj{"revision": 1, "artifactId": artifact, "kind": "request"})
			r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/cases/"+id+"/documents", bytes.NewReader(b))
			r.Header.Set("Authorization", "Bearer "+l.sessions["bob"].Token)
			r.Header.Set("Idempotency-Key", l.db.ID())
			w := httptest.NewRecorder()
			<-ready
			l.api.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	close(ready)
	x, y := <-results, <-results
	if !(x == 201 && y == 409 || x == 409 && y == 201) {
		t.Fatal(x, y)
	}
	l.count("case_document WHERE ns=$1", 2)
	l.count("artifacts WHERE ns=$1 AND status='VERIFIED'", 1)
	l.count("lineage WHERE ns=$1", 1)
}
