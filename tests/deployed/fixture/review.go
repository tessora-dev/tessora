package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const operators = "https://api.tessora.svc:8444"

type member struct {
	name   string
	cookie *http.Cookie
	csrf   string
	client *http.Client
	ns     string
}

// signIn follows the browser's authorization code flow by hand, so that the
// test sees each redirect and cookie the control plane issues.
func signIn(client *http.Client, name, ns string) member {
	res, err := client.Get(operators + "/auth/login")
	must(err, "login")
	res.Body.Close()
	if res.StatusCode != 302 || len(res.Cookies()) != 1 {
		must(errors.New(res.Status), "login")
	}
	pending := res.Cookies()[0]
	res, err = client.Get(res.Header.Get("Location") + "&login_hint=" + url.QueryEscape(name))
	must(err, "issuer")
	res.Body.Close()
	if res.StatusCode != 302 || !strings.HasPrefix(res.Header.Get("Location"), operators+"/auth/callback?") {
		must(errors.New(res.Status), "issuer")
	}
	req, err := http.NewRequest("GET", res.Header.Get("Location"), nil)
	must(err, "callback")
	req.AddCookie(pending)
	res, err = client.Do(req)
	must(err, "callback")
	defer res.Body.Close()
	var out struct{ CSRFToken string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&out) != nil || out.CSRFToken == "" {
		must(errors.New(res.Status), "session for "+name)
	}
	for _, c := range res.Cookies() {
		if c.Name == "__Host-tessora" && c.Value != "" && c.Secure && c.HttpOnly && c.SameSite == http.SameSiteStrictMode {
			return member{name, c, out.CSRFToken, client, ns}
		}
	}
	must(errors.New("no session cookie"), name)
	return member{}
}

func (m member) post(path string, body map[string]any, want int) map[string]any {
	data, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", operators+"/v1/namespaces/"+m.ns+"/"+path, bytes.NewReader(data))
	must(err, path)
	req.AddCookie(m.cookie)
	req.Header.Set("X-CSRF-Token", m.csrf)
	req.Header.Set("Idempotency-Key", rand.Text())
	req.Header.Set("Content-Type", "application/json")
	res, err := m.client.Do(req)
	must(err, path)
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != want {
		must(fmt.Errorf("%s as %s: got %d, want %d: %s", body["action"], m.name, res.StatusCode, want, raw), path)
	}
	var out map[string]any
	if want == 200 {
		must(json.Unmarshal(raw, &out), path)
	}
	return out
}

// review is two operators and the independent reconciliation authority.
// The first operator proposes to close the failed run's incident with the
// authority's signed statement. A different operator approves.
func review(args []string) {
	if len(args) != 3 {
		os.Exit(2)
	}
	run, reference, evidence := args[0], args[1], args[2]
	ns := os.Getenv("TESSORA_NAMESPACE")
	pem, err := os.ReadFile("/authority/ca.crt")
	must(err, "authority")
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	seed, err := os.ReadFile("/reconciliation/key")
	must(err, "reconciliation key")
	raw, err := hex.DecodeString(strings.TrimSpace(string(seed)))
	must(err, "reconciliation key")
	authority := ed25519.NewKeyFromSeed(raw)

	// A new pod can start before its route to the service has converged.
	for attempt := 0; ; attempt++ {
		res, err := client.Get(operators + "/readyz")
		if err == nil {
			res.Body.Close()
			break
		}
		if attempt == 30 {
			must(err, "operator listener")
		}
		time.Sleep(time.Second)
	}
	// No session, no route. A workload route is not on this listener.
	anonymous := member{"nobody", &http.Cookie{Name: "__Host-tessora", Value: "forged"}, "forged", client, ns}
	anonymous.post("registry/incidents", map[string]any{"action": "list"}, 401)
	res, err := client.Get(operators + "/v1/namespaces/" + ns + "/executions/" + run)
	must(err, "execution route")
	res.Body.Close()
	if res.StatusCode != 404 {
		must(errors.New(res.Status), "the operator listener serves a workload route")
	}

	first, second := signIn(client, "ops", ns), signIn(client, "john", ns)
	listed, _ := json.Marshal(first.post("registry/incidents", map[string]any{"action": "list"}, 200))
	if !bytes.Contains(listed, []byte(run)) {
		must(errors.New(string(listed)), "incident not listed")
	}
	recovery := "registry/runs/" + run + "/recovery"
	if got := first.post(recovery, map[string]any{"action": "status"}, 200); got["status"] != "INCIDENT" {
		must(fmt.Errorf("%v", got), "status before review")
	}
	first.post(recovery, map[string]any{"action": "setTraffic", "job": "job", "revision": 0, "percent": 5}, 404)
	status := first.post("registry/incidents", map[string]any{"action": "inspect", "run": run}, 200)
	cmd := map[string]any{"action": "prepare", "run": run, "revision": status["revision"], "reference": reference, "evidence": evidence, "expires": time.Now().Add(5 * time.Minute).Unix()}
	prepared := first.post("registry/incidents", cmd, 200)
	statement, _ := prepared["statement"].(string)
	if statement == "" || fmt.Sprintf("%x", sha256.Sum256([]byte(statement))) != prepared["proposal"] || strings.Contains(statement, "unreadable") {
		must(errors.New("unexpected statement"), "prepare")
	}
	cmd["action"], cmd["signature"] = "propose", hex.EncodeToString(ed25519.Sign(authority, []byte(statement)))
	proposed := first.post("registry/incidents", cmd, 200)
	approve := map[string]any{"action": "approve", "run": run, "proposal": prepared["proposal"], "revision": proposed["revision"]}
	// The proposer cannot approve their own proposal.
	first.post("registry/incidents", approve, 403)
	if got := second.post("registry/incidents", approve, 200); got["status"] != "FAILED" {
		must(fmt.Errorf("%v", got), "approval")
	}
	if got := second.post(recovery, map[string]any{"action": "status"}, 200); got["status"] != "FAILED" {
		must(fmt.Errorf("%v", got), "status after review")
	}
	fmt.Println("reviewed", run, "FAILED", prepared["proposal"])
}
