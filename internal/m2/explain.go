package m2

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

// Scope and ACLs are resolved by the service. All correlation fields are
// commitments, never application strings, bearer data or model output.
type correlation struct {
	Case, Run, Activation, Operation, Attempt, Trace, Receipt string
	Generation, Authority                                     int64
}
type proofRef struct{ Tenant, Namespace, Digest string }
type auditDecision struct {
	Correlation                     correlation
	Policy, Action, Outcome, Reason string
	Evidence                        []proofRef
}

func (d auditDecision) valid() bool {
	c := d.Correlation
	for _, id := range []string{c.Case, c.Run, c.Activation, c.Operation, c.Attempt, c.Trace, c.Receipt, d.Policy} {
		if !digestPattern.MatchString(id) {
			return false
		}
	}
	if c.Authority <= 0 || c.Generation <= 0 || len(d.Evidence) == 0 || len(d.Evidence) > 64 ||
		!slices.Contains([]string{"proposal", "prepare", "admit", "lease", "invoke", "vote", "send", "meter", "reconcile"}, d.Action) ||
		!slices.Contains([]string{"allow", "deny", "fence", "review"}, d.Outcome) ||
		!slices.Contains([]string{"authorized", "revoked", "expired", "quota", "stale", "unknown", "conflict"}, d.Reason) {
		return false
	}
	seen := map[string]bool{}
	for _, p := range d.Evidence {
		if p.Tenant == "" || p.Namespace == "" || !digestPattern.MatchString(p.Digest) || seen[p.Digest] {
			return false
		}
		seen[p.Digest] = true
	}
	return true
}

// Caller commits the decision and the privileged change together. A staged
// vault object is unreachable unless its scoped audit pointer also commits.
func (t *transaction) decision(v vault, actor string, d auditDecision) (string, error) {
	if !d.valid() || v == "" || actor == "" {
		return "", denied
	}
	ref, e := v.put(d)
	if e != nil {
		return "", e
	}
	id := native.Digest([]string{t.tenant, t.ns, actor, ref})
	q := `insert into audit values($1,$2,$3,clock_timestamp(),$4,$5,$6,$7,$8)`
	// The sole unique key binds the entire scoped decision. Re-observing a
	// fence remains a denial. An allow must always insert its own record.
	if d.Outcome == "fence" {
		q += " on conflict do nothing"
	}
	e = t.exec(q, t.tenant, t.ns, id, actor, d.Action, d.Correlation.Operation, d.Outcome, ref)
	return id, e
}

type access struct {
	identity authority
	visible  func(string) bool
	proof    func(proofRef) bool
}
type explanation struct {
	Action    string   `json:"action"`
	Decision  string   `json:"decision"`
	Policy    string   `json:"policy"`
	Reason    string   `json:"reason"`
	Evidence  []string `json:"evidence"`
	Truncated bool     `json:"truncated"`
}

func explainHandler(r rule, session func(*http.Request) store, resolve func(*http.Request) access, v vault) http.Handler {
	mux := http.NewServeMux()
	const path = "/m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/explanations/{digest}"
	if r.Path != path || r.Operation != "engineering_explain" || r.Principal != "both" || r.Permission != "engineering.explain" || r.Method != "get" || session == nil || resolve == nil {
		return mux
	}
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		reject := func(status int, reason string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(obj{"reason": reason, "pointer": ""})
		}
		s, a := session(req), resolve(req)
		who := a.identity
		if who.Issuer == "" || who.Subject == "" || who.Actor == "" || who.Principal == "service" && !who.Bound {
			reject(401, "unauthenticated")
			return
		}
		if s.role != "audit" || req.PathValue("tenant") != s.tenant || req.PathValue("namespace") != s.ns || who.Tenant != s.tenant || who.Namespace != s.ns {
			reject(404, "invisible")
			return
		}
		if !r.permits(s, who, func() bool { return true }) {
			reject(403, "denied")
			return
		}
		id := req.PathValue("digest")
		if !digestPattern.MatchString(id) || req.URL.RawPath != "" || req.URL.RawQuery != "" {
			reject(400, "malformed")
			return
		}
		var out explanation
		var version int64
		err := s.with(req.Context(), func(t *transaction) error {
			if e := t.lock(true, "m2.scope.barrier"); e != nil {
				return e
			}
			b := resolve(req)
			live := b.identity
			if live.Actor != who.Actor || live.Subject != who.Subject || live.Issuer != who.Issuer || live.Principal != who.Principal || live.Directory != who.Directory || live.Scope != who.Scope || live.Policy != who.Policy || live.Policy <= 0 || !r.permits(s, live, func() bool { return b.visible != nil && b.proof != nil && b.visible(id) }) {
				return denied
			}
			var ref, actor, verb, op, outcome string
			e := t.row(`select evidence,actor,action,target,outcome from audit where id=$1
 and exists(select from scope_heads where tenant=$2 and ns=$3 and state='ACTIVE' and generation=$4)`, id, s.tenant, s.ns, live.Scope).Scan(&ref, &actor, &verb, &op, &outcome)
			if e != nil {
				return e
			}
			var d auditDecision
			if v.get(ref, &d) != nil || !d.valid() || native.Digest([]string{s.tenant, s.ns, actor, ref}) != id || d.Action != verb || d.Correlation.Operation != op || d.Outcome != outcome {
				return corrupt
			}
			out = explanation{Action: d.Action, Decision: d.Outcome, Policy: d.Policy, Reason: d.Reason}
			version = d.Correlation.Authority
			for _, p := range d.Evidence {
				if p.Tenant != s.tenant || p.Namespace != s.ns || !b.proof(p) {
					out.Truncated = true
					continue
				}
				out.Evidence = append(out.Evidence, p.Digest)
			}
			if len(out.Evidence) == 0 {
				return denied
			}
			return nil
		})
		if errors.Is(err, denied) || errors.Is(err, pgx.ErrNoRows) {
			reject(404, "invisible")
			return
		}
		if err != nil {
			reject(503, "unavailable")
			return
		}
		w.Header().Set("Tessora-Authority-Version", strconv.FormatInt(version, 10))
		json.NewEncoder(w).Encode(out)
	})
	return mux
}
