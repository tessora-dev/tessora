package m2

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

func (l *lab) explanation(v vault, event, allowed, hidden string) {
	t := l.t
	var rows []rule
	check(t, json.Unmarshal(l.f["engineering/contracts/authority.json"], &rows))
	var route rule
	for _, r := range rows {
		if r.Operation == "engineering_explain" {
			route = r
		}
	}
	a := authority{Issuer: "fixture", Subject: "reader", Actor: "reader", Principal: "human", Tenant: "company", Namespace: "demo", Member: true, Directory: 7, Scope: 1, Policy: 1, Permissions: map[string]bool{route.Permission: true}}
	visible := true
	h := explainHandler(route, func(*http.Request) store { return l.clients["audit"] }, func(*http.Request) access {
		return access{a, func(id string) bool { return id == event }, func(p proofRef) bool {
			if p.Digest == hidden {
				t.Fatal("foreign callback")
			}
			return visible && p.Digest == allowed
		}}
	}, v)
	probe := func(ns string, status int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/m2/v1/tenants/company/namespaces/"+ns+"/engineering/explanations/"+event, nil)
		req.Header.Set("Authorization", "Bearer secret-marker")
		req.Header.Set("X-Prompt", "private-prompt")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		body := w.Body.Bytes()
		if w.Code != status || bytes.Contains(body, []byte(hidden)) || bytes.Contains(body, []byte("secret-marker")) || bytes.Contains(body, []byte("private-prompt")) {
			t.Fatalf("projection HTTP %d", w.Code)
		}
		if status == 200 {
			if !verify.FixtureShape(body, l.f["engineering/contracts/explanation.schema.json"]) || native.Digest(json.RawMessage(body)) != native.Digest(json.RawMessage(l.f["engineering/fixtures/explanation.json"])) || w.Header().Get("Tessora-Authority-Version") != "1" {
				t.Fatal("explanation drift")
			}
		} else if bytes.Contains(body, []byte(allowed)) || w.Header().Get("Tessora-Authority-Version") != "" {
			t.Fatal("concealment")
		}
	}
	probe("demo", 200)
	probe("foreign", 404)
	var metrics bytes.Buffer
	check(t, l.clients["audit"].sendMetrics(l.ctx, &metrics))
	if !bytes.Contains(metrics.Bytes(), []byte(`outcome="fence"} 1`)) || bytes.Contains(metrics.Bytes(), []byte(allowed)) {
		t.Fatal("unbounded metric")
	}

	visible = false
	probe("demo", 404)
	visible = true
	a.Scope++
	probe("demo", 404)
	a.Scope--
	a.Permissions[route.Permission] = false
	probe("demo", 403)
	a.Permissions[route.Permission] = true
	a.Principal = "service"
	probe("demo", 401)
	a.Bound = true
	probe("demo", 200)
	t.Log("C434–435 fenced send, revoked, authority 1, one proof, hidden ancestor truncated, no raw fields, concealed empty set")
}

func TestRejectUnboundedAudit(t *testing.T) {
	if (auditDecision{Action: "prompt", Reason: "credential"}).valid() {
		t.Fatal("unknown audit vocabulary")
	}
}
