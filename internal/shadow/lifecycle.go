package shadow

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func transition(op, state string) (string, string) {
	live := state == "ACTIVE" || state == "WAITING"
	switch {
	case op == "suspend" && live:
		return "SUSPENDING", "SuspendRequested"
	case op == "resume" && state == "SUSPENDED":
		return "ACTIVE", "RunResumed"
	case op == "cancel" && (live || state == "SUSPENDING" || state == "SUSPENDED"):
		return "CANCELLED", "RunCancelled"
	}
	return "", ""
}

// lifecycle requires the locked, owned, pure run. Leave provider evidence
// untouched. A cancelled dispatch cannot pass a later claim or completion.
func (t *transaction) lifecycle(run, next, event, actor string) error {
	j := journal{transaction: t, run: run}
	if e := t.row("select count(*) from history where run=$1", run).Scan(&j.seq); e != nil {
		return e
	}
	if next == "CANCELLED" {
		rows, e := t.Query(t.ctx, "select id from tasks where run=$1 and state not in ('SUCCEEDED','CANCELLED') order by id for update", run)
		if e != nil {
			return e
		}
		var tasks []string
		for rows.Next() {
			var id string
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return e
			}
			tasks = append(tasks, id)
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		for _, id := range tasks {
			for _, q := range []string{
				"update attempts set closed_at=$2 where task=$1 and closed_at is null",
				`with fenced as (update adapter_calls set phase='FENCED',version=version+1,fenced_at=$2 where task=$1 and phase not in ('CLOSED','FENCED') returning tenant,ns,task,epoch,version,phase)
 insert into adapter_events select *,$2 from fenced`,
				`with released as (update holds set released=$2 where released is null and ((kind='dispatch' and owner_id in(select id from dispatches where task=$1)) or (kind='execution' and owner_id=$1)) returning bucket,dimension,amount)
 update capacity c set used=used-r.n from(select bucket,dimension,sum(amount) n from released group by bucket,dimension)r where c.bucket=r.bucket and c.dimension=r.dimension`,
			} {
				if _, e = t.Exec(t.ctx, q, id, t.Now); e != nil {
					return e
				}
			}
			if _, e = t.Exec(t.ctx, "update dispatches set state='CLOSED' where task=$1 and state<>'CLOSED'", id); e != nil {
				return e
			}
			if e = t.one("update tasks set state='CANCELLED',holder=null,lease_until=null,due_at=null where id=$1", id); e != nil {
				return e
			}
			if e = j.emit("TaskCancelled", obj{"task": id}); e != nil {
				return e
			}
		}
	}
	if e := j.emit(event, obj{"actor": actor}); e != nil {
		return e
	}
	if e := t.one("update runs set state=$2,version=version+1 where id=$1", run, next); e != nil || next != "ACTIVE" {
		return e
	}
	// Successful attempts that drained during suspension have durable output
	// but no edge yet. Emit only those edges and use the ordinary join.
	var pending map[string]string
	if e := t.row(`select coalesce(jsonb_object_agg(t.node,o.content),'{}') from tasks t join outputs o on o.task=t.id
 where t.run=$1 and t.state='SUCCEEDED' and not exists(select from tokens where run=t.run and edge=t.node and target='join')`, run).Scan(&pending); e != nil {
		return e
	}
	for _, node := range []string{"count", "echo"} {
		if content, ok := pending[node]; ok {
			if e := j.edge(node, "join", content); e != nil {
				return e
			}
		}
	}
	return j.join()
}

// Drain is an internal kernel barrier. No external command supplies the actor.
func (s *Simulation) Drain(ctx context.Context, run string) error {
	return s.transact(ctx, func(t *transaction) error {
		var state string
		if e := t.row("select state from runs where id=$1 and release=$2 for update", run, s.Plan.Release).Scan(&state); e != nil {
			return e
		}
		var busy bool
		if e := t.row("select exists(select from tasks where run=$1 and state in ('RUNNING','RESULT_PENDING'))", run).Scan(&busy); e != nil {
			return e
		}
		if state != "SUSPENDING" || busy {
			return errors.New("invalid_transition")
		}
		return t.lifecycle(run, "SUSPENDED", "RunSuspended", "kernel")
	})
}

// Bridge is an opt-in fixture listener. The independent resolver checks the
// verified peer and bearer against the current assignment on every attempt.
// Supply a connection-scoped Simulation for each request.
func Bridge(plan *Plan, session func(*http.Request) *Simulation, resolve func(*http.Request, string) Assignment, observe func(string)) http.Handler {
	mux := http.NewServeMux()
	var routes []struct {
		Operation, Path string
		Errors          map[int][]string
	}
	if json.Unmarshal(plan.files["bridge/authority.json"], &routes) != nil || len(routes) != 6 {
		return mux
	}
	for _, route := range routes {
		mux.HandleFunc("POST "+route.Path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			reason := "authority_unavailable"
			var reply obj
			var outcome string
			data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
			switch {
			case e != nil:
				reason = "malformed"
			case r.TLS == nil || len(r.TLS.VerifiedChains) == 0:
				reason = "peer_required"
			case len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) == "":
				reason = "invalid_identity"
			case len(r.Header.Values("Idempotency-Key")) > 1:
				reason = "malformed"
			case r.PathValue("tenant") != "company" || r.PathValue("namespace") != "demo":
				reason = "invisible"
			default:
				if s := session(r); s != nil && s.Plan == plan && resolve != nil {
					reply, e = s.admit(r.Context(), route.Operation, r.Header.Get("Idempotency-Key"), r.PathValue("run"), data, func() Assignment { return resolve(r, route.Operation) }, &outcome)
					if e == nil {
						if observe != nil {
							observe(outcome)
						}
						json.NewEncoder(w).Encode(reply)
						return
					}
					reason = e.Error()
				}
			}
			status := 503
			public := "authority_unavailable"
			for code, reasons := range route.Errors {
				for _, candidate := range reasons {
					if candidate == reason {
						status = code
						public = reason
					}
				}
			}
			if observe != nil {
				observe(public)
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(obj{"reason": public, "trace": "t" + strings.ToLower(rand.Text())})
		})
	}
	return mux
}
