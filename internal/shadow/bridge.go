package shadow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
)

// Assignment is the simulated independent policy decision for the pure fork.
// No external credential or client-supplied identity is accepted here.
type Assignment struct {
	Peer, Subject, Permission, Origin, Release string
	Revoked, Protected                         bool
}

func (s *Simulation) Admit(ctx context.Context, operation, key string, raw []byte, current func() Assignment) (obj, error) {
	return s.admit(ctx, operation, key, "", raw, current, nil)
}
func (s *Simulation) admit(ctx context.Context, operation, key, pathRun string, raw []byte, current func() Assignment, outcome *string) (obj, error) {
	shape, permission := "CreateAuthorization", "tessora.bridge.case.create"
	switch operation {
	case "create":
	case "start":
		shape, permission = "StartAuthorization", "tessora.bridge.run.start"
	case "read", "suspend", "resume", "cancel":
		shape = strings.ToUpper(operation[:1]) + operation[1:] + "Authorization"
		permission = "tessora.bridge.run." + operation
	default:
		return nil, errors.New("profile")
	}
	if !verify.FixtureShape(raw, s.Plan.files["bridge/"+shape+".schema.json"]) {
		if envelope := decode(raw); envelope != nil {
			if payload, ok := envelope["payload"].(obj); ok && payload["audience"] != nil && payload["audience"] != "kernel-bridge" {
				return nil, errors.New("invalid_identity")
			}
		}
		return nil, errors.New("malformed")
	}
	// Check the signature before disclosing the time disposition.
	var envelope struct {
		Payload struct{ Issued, Expires time.Time }
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return nil, errors.New("malformed")
	}
	p, ok := verify.SignedFixture(raw, s.Plan.files["bridge/public-key.json"], "tessora-bridge-v1", envelope.Payload.Issued)
	if !ok || p["issuer"] != "issuer1" || p["audience"] != "kernel-bridge" || p["operation"] != operation || p["service"] != "bridge1" || p["tenant"] != "company" || p["namespace"] != "demo" {
		return nil, errors.New("invalid_identity")
	}
	if s.Now.Before(envelope.Payload.Issued) || !s.Now.Before(envelope.Payload.Expires) {
		return nil, errors.New("expired")
	}
	origin := p["origin"].(obj)
	request := p["request"].(obj)
	source := origin["caseId"].(string)
	stable := obj{}
	for _, k := range []string{"tenant", "namespace", "service", "operation", "origin", "request"} {
		stable[k] = p[k]
	}
	digest := hash(stable)
	proof := hash(json.RawMessage(raw))
	originHash := hash(origin)
	header := "sha256:" + key
	if operation == "read" {
		header = digest
	}
	if header != p["key"] {
		return nil, errors.New("origin_mismatch")
	}
	authorize := func() error {
		if current == nil {
			return errors.New("authority_unavailable")
		}
		a := current()
		if a.Revoked {
			return errors.New("revoked")
		}
		if operation == "start" && (a.Protected || origin["approval"] != nil) {
			return errors.New("invalid_approval")
		}
		if a.Peer != "bridge1" || a.Subject != a.Peer || a.Permission != permission || a.Origin != originHash || a.Release != s.Plan.Release || origin["approval"] != nil {
			return errors.New("denied")
		}
		return nil
	}
	if current == nil {
		return nil, errors.New("authority_unavailable")
	}
	identity := current()
	if identity.Peer == "" {
		return nil, errors.New("peer_required")
	}
	if identity.Peer != "bridge1" || identity.Subject != identity.Peer {
		return nil, errors.New("denied")
	}
	var reply obj
	var rejection error
	e := s.transact(ctx, func(t *transaction) error {
		for _, l := range []struct {
			domain string
			v      any
		}{{"bridge_command", header}, {"bridge_nonce", p["nonce"]}, {"bridge_source", source}} {
			if e := t.lock(l.domain, "company", "demo", l.v); e != nil {
				return e
			}
		}
		audit := func(result string) error {
			if outcome != nil {
				*outcome = result
			}
			return t.one("insert into bridge_audit values('company','demo',$1,'bridge1',$2,$3,$4,$5,$6,$7)", hash(t.id("audit", "")), t.Now, operation, header, originHash, proof, result)
		}
		deny := func(code string) error { rejection = errors.New(code); return audit(code) }
		if e := authorize(); e != nil {
			return deny(e.Error())
		}
		if pathRun != "" && pathRun != request["run"] {
			return deny("invisible")
		}
		var prior string
		err := t.row("select proof_hash from bridge_nonces where issuer='issuer1' and nonce=$1", p["nonce"]).Scan(&prior)
		if err == nil && prior != proof {
			return deny("nonce_reuse")
		}
		if errors.Is(err, pgx.ErrNoRows) {
			if e := t.one("insert into bridge_nonces values('company','demo','issuer1',$1,$2,$3,$4)", p["nonce"], proof, header, p["expires"]); e != nil {
				return e
			}
		} else if err != nil {
			return err
		}
		err = t.row("select request_hash,result from bridge_commands where service='bridge1' and key_hash=$1", header).Scan(&prior, &reply)
		if err == nil {
			if prior != digest {
				return deny("key_reuse")
			}
			return audit("replay")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if digest != header {
			return deny("origin_mismatch")
		}
		var caseID string
		err = t.row("select core_case from bridge_cases where service='bridge1' and source_case=$1", source).Scan(&caseID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if operation != "create" && operation != "start" {
			if err != nil {
				return deny("invisible")
			}
			run := request["run"].(string)
			var version int
			var state string
			var terminal *string
			err = t.row(`select r.state,r.version,r.outcome from runs r join bridge_runs b on b.run=r.id and b.core_case=r.case_id and b.release=r.release
 where b.service='bridge1' and b.source_case=$1 and b.core_case=$2 and b.run=$3 and b.origin_hash=$4 and b.release=$5 for update of r`, source, caseID, run, originHash, t.Plan.Release).Scan(&state, &version, &terminal)
			if errors.Is(err, pgx.ErrNoRows) {
				return deny("invisible")
			}
			if err != nil {
				return err
			}
			reply = obj{"caseId": caseID, "run": run, "version": version, "state": state, "key": header}
			if operation == "read" {
				view := obj{"caseId": caseID, "run": run, "version": version, "state": state, "outcome": terminal, "outputs": []obj{}}
				reply["view"] = view
				return audit("read")
			}
			if request["expectedVersion"] != float64(version) {
				return deny("stale_version")
			}
			next, event := transition(operation, state)
			if next == "" {
				return deny("invalid_transition")
			}
			if e := t.lifecycle(run, next, event, p["service"].(string)); e != nil {
				return e
			}
			if next == "ACTIVE" {
				if e := t.row("select state from runs where id=$1", run).Scan(&next); e != nil {
					return e
				}
			}
			reply["state"] = next
			reply["version"] = version + 1
		} else if operation == "create" {
			if err == nil {
				return deny("binding_conflict")
			}
			if origin["node"] != "entry" || origin["generation"] != float64(1) || origin["item"] != "single" {
				return deny("origin_mismatch")
			}
			caseID = t.id("case", "")
			business := strings.TrimPrefix(hash([]string{"company", "demo", "bridge1", source}), "sha256:")
			if e := t.one("insert into cases(tenant,ns,id,business_key) values('company','demo',$1,$2)", caseID, business); e != nil {
				return e
			}
			if e := t.one("insert into case_events values('company','demo',$1,1,'case_created',$2)", caseID, obj{"caseId": caseID}); e != nil {
				return e
			}
			if e := t.one("insert into bridge_cases values('company','demo','bridge1',$1,$2,$3)", source, caseID, originHash); e != nil {
				return e
			}
			reply = obj{"caseId": caseID, "run": nil, "version": 1, "state": "CREATED", "key": header}
		} else {
			if err != nil || caseID != request["caseId"] {
				return deny("invisible")
			}
			if request["release"] != s.Plan.Release {
				return deny("invalid_release")
			}
			var exists bool
			if e := t.row("select exists(select from bridge_runs where service='bridge1' and source_case=$1 and node=$2 and generation=$3 and item=$4)", source, origin["node"], origin["generation"], origin["item"]).Scan(&exists); e != nil {
				return e
			}
			if exists {
				return deny("binding_conflict")
			}
			run := t.id("run", "")
			input, ok := request["inputs"].(obj)
			if !ok {
				return deny("origin_mismatch")
			}
			if e := t.start(caseID, run, input); e != nil {
				return e
			}
			if e := t.one("insert into bridge_runs values('company','demo','bridge1',$1,$2,$3,$4,$5,$6,$7,$8,$9)", source, origin["node"], origin["generation"], origin["item"], caseID, run, originHash, s.Plan.Release, hash(input)); e != nil {
				return e
			}
			reply = obj{"caseId": caseID, "run": run, "version": 1, "state": "ACTIVE", "key": header}
		}
		if e := t.one("insert into bridge_commands values('company','demo','bridge1',$1,$2,$3,$4,$5,$6)", header, operation, source, originHash, digest, reply); e != nil {
			return e
		}
		return audit(map[string]string{"create": "created", "start": "started", "suspend": "suspending", "resume": "resumed", "cancel": "cancelled"}[operation])
	})
	if e != nil {
		return nil, e
	}
	if rejection != nil {
		return nil, rejection
	}
	return reply, nil
}
