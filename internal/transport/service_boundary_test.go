package transport

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"example.com/tessora/internal/native"
)

func TestAuthorityRotation(t *testing.T) {
	l := accessLab(t)
	path := l.task("buyer")
	l.call("may", path+"/claim", obj{"revision": 1}, 200)
	card := "newchat/cards/" + strings.TrimPrefix(path, "human-tasks/")
	view := l.call("may", card, nil, 200)
	ticket := l.call("may", card+"/action-sessions", obj{"revision": view["revision"], "action": "approve", "evidenceDigest": view["evidenceDigest"]}, 201)
	body := decision(view)
	l.exec("update wf.member set revision=revision+1 where ns=$1 and actor='may'")
	l.call("may", path+"/decisions", body, 401)
	l.call("may", card+"/decisions", body, 401, ticket["sessionId"].(string))
	l.count("decision where ns=$1", 0)
}
func TestServiceCannotReadHumanTask(t *testing.T) {
	l := accessLab(t)
	path := l.task("manager")
	_, key, e := ed25519.GenerateKey(nil)
	check(t, e)
	proof, e := (native.Signer{ID: "worker", Key: key}).Sign("runtime-rpc", obj{"worker": "worker", "actor": "bob"})
	check(t, e)
	correlation := regexp.MustCompile("^[A-Z2-7]{26}$")
	for _, target := range []string{path, "human-tasks/unknown"} {
		r := httptest.NewRequest("GET", "/v1/namespaces/"+l.scope.Namespace+"/"+target, nil)
		r.Header.Set("Authorization", "Bearer "+string(proof))
		r.Header.Set("X-Actor", "bob")
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		var denial map[string]string
		check(t, json.Unmarshal(w.Body.Bytes(), &denial))
		if w.Code != 401 || len(denial) != 3 || denial["code"] != "UNAUTHENTICATED" || denial["message"] != "Unauthorized" || !correlation.MatchString(denial["correlationId"]) {
			t.Fatal("worker revealed human object")
		}

	}
}

func TestOptionalInteraction(t *testing.T) {
	l := accessLab(t)
	l.api = AccessWithAdapter(l.db, l.scope, nil, nil)
	path := l.task("manager")
	l.call("john", path, nil, 200)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/v1/namespaces/"+l.scope.Namespace+"/newchat/cards/unknown", nil)
	l.api.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("disabled adapter route %d", w.Code)
	}
}
