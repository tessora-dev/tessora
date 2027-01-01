package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

// Validate both bindings before command can return a cached lease or result.
func (db Store) agentBindings() (domainpack.AgentFlow, map[string]registry.Capability, error) {
	flow := db.Pack.AgentFlow()
	if !db.Agents || flow.OnDocument == "" {
		return domainpack.AgentFlow{}, nil, ErrDenied
	}
	digest, err := db.Pack.AgentDigest()
	if err != nil {
		return domainpack.AgentFlow{}, nil, ErrDenied
	}
	agents, err := db.Pack.Agents()
	if err != nil || agents[flow.OnDocument].Digest != digest || agents[flow.OnApproval].Digest != digest {
		return domainpack.AgentFlow{}, nil, ErrDenied
	}
	return flow, agents, nil
}

type AgentCommand struct {
	Manifest, ID, Lease string
	Output              Object
}

func reportKey(p Principal, child string) string {
	return "report-" + hash(p.Tenant+"\x00"+p.Namespace+"\x00"+child)
}

func AgentSubject(p Principal) string { return "agent.v1." + p.Tenant + "." + hash(p.Namespace) }

func (db Store) enqueueAgent(ctx context.Context, tx pgx.Tx, p Principal, id, stage string) error {
	msg := db.ID()
	_, err := tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, msg, AgentSubject(p), Object{"id": msg, "turn": id, "stage": stage})
	return err
}

// Only a small typed projection reaches the model. Document text never
// becomes a tool name, a target namespace, or a credential.
func (db Store) beginAgent(ctx context.Context, tx pgx.Tx, p Principal, id, capability, buyer string) error {
	if !db.Agents {
		return ErrDenied
	}
	project := db.Pack.LabAgent(capability)
	if project == nil {
		return kernel.ErrInput
	}
	flow, agents, err := db.agentBindings()
	if err != nil {
		return err
	}
	cap, ok := agents[capability]
	if !ok {
		return kernel.ErrInput
	}
	if err := requirePackage(ctx, tx, p, cap.Digest, true, false); err != nil {
		return err
	}
	var root string
	var version int64
	err = tx.QueryRow(ctx, "SELECT root_budget_id,revision FROM wf.case_record WHERE tenant=$1 AND ns=$2 AND id=$3 AND status='ACTIVE' FOR SHARE", p.Tenant, p.Namespace, id).Scan(&root, &version)
	if err != nil {
		return err
	}
	turn, call := db.ID(), db.ID()
	ref, err := document(ctx, tx, p, id, version)
	if err != nil {
		return err
	}
	var doc []byte
	index := version*2 - 1
	switch capability {
	case flow.OnDocument:
		doc, err = db.read(ctx, artifact{version: ref.ObjectVersion, digest: ref.Digest, size: ref.Size})
		if err != nil {
			return err
		}
	case flow.OnApproval:
		index++
	default:
		return kernel.ErrInput
	}
	input, err := project(doc)
	if err != nil {
		return err
	}
	if cap.Inputs.Validate(input) != nil {
		return kernel.ErrInput
	}
	projection, err := registry.Digest(input)
	if err != nil {
		return err
	}
	prompt, err := registry.Digest([]any{cap.Digest, capability, ref.Digest, projection, flow.Meter.Version})
	if err != nil {
		return err
	}
	state := "model"
	if version > 10 {
		state = "LOOP_LIMIT"
	} else if err = reserveUsage(ctx, tx, p, root, call, flow.Meter.Reserve, flow.Meter); err == ErrBudget {
		state = "BUDGET_EXHAUSTED"
	} else if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wf.agent_turn(tenant,ns,id,case_id,version,session_id,turn_index,capability,manifest,prompt_digest,projection_ref,projection,model,prompt_revision,budget_root,provider_call_id,state,deadline,assigned_buyer)
 VALUES($1,$2,$3,$4,$5,$4,$6,$7,$8,$9,$10,$11,$17,$18,$12,$13,$14,$15,NULLIF($16,''))`, p.Tenant, p.Namespace, turn, id, version, index, capability, cap.Digest, prompt, projection, input, root, call, state, db.now().Add(5*time.Minute), buyer, flow.Meter.Model, flow.Meter.Version)
	if err != nil {
		return err
	}
	if state != "model" {
		return db.agentAlert(ctx, tx, p, turn, state)
	}
	return db.enqueueAgent(ctx, tx, p, turn, state)
}

func (db Store) agentAlert(ctx context.Context, tx pgx.Tx, p Principal, turn, reason string) error {
	msg := db.ID()
	_, err := tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, msg, "notify.v1."+p.Tenant+".human", Object{"id": msg, "turn": turn, "kind": reason, "namespace": p.Namespace})
	return err
}

func (db Store) ClaimAgent(ctx context.Context, p Principal, key, id, stage string) (Object, error) {
	if p.Role != "agent" || p.Pool != "" || !db.Agents {
		return nil, ErrDenied
	}
	flow, agents, err := db.agentBindings()
	if err != nil {
		return nil, err
	}
	digest := agents[flow.OnDocument].Digest
	body := []any{db.Pack.ID(), db.Pack.Studio().Version, digest, flow.OnDocument, flow.OnApproval, stage}
	job, err := command(ctx, db, p, "agent.claim", id, key, body, func(tx pgx.Tx) (Object, error) {
		if err := requirePackage(ctx, tx, p, digest, true, true); err != nil {
			return nil, err
		}
		lease := db.ID()
		var cap, call string
		var input Object
		err := tx.QueryRow(ctx, `UPDATE wf.agent_turn a SET lease=$4,worker=$5,expiry=$6
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND state=$7 AND lease IS NULL AND manifest=$8 AND deadline>$9 AND capability IN ($10,$11)
 AND EXISTS(SELECT FROM wf.case_record c WHERE (c.tenant,c.ns,c.id,c.revision)=(a.tenant,a.ns,a.case_id,a.version) AND c.status='ACTIVE')
 RETURNING capability,CASE WHEN state='model' THEN provider_call_id ELSE child_id END,projection`,
			p.Tenant, p.Namespace, id, lease, p.Actor, db.now().Add(30*time.Second), stage, digest, db.now(), flow.OnDocument, flow.OnApproval).Scan(&cap, &call, &input)
		if err == pgx.ErrNoRows {
			return nil, ErrStale
		}
		if err != nil {
			return nil, err
		}
		if stage == "tool" {
			input = Object{}
		}
		return Object{"id": id, "stage": stage, "lease": lease, "manifest": digest, "callId": call, "capability": cap, "input": input}, nil
	})
	if err != nil {
		return nil, err
	}
	// command can return a stored projection without entering the claim callback.
	// Only release it while this worker still holds the live, authorized lease.
	if job["manifest"] != digest || job["id"] != id || job["stage"] != stage || (job["capability"] != flow.OnDocument && job["capability"] != flow.OnApproval) {
		return nil, ErrDenied
	}
	err = db.scoped(ctx, p, func(tx pgx.Tx) error {
		if err := requirePackage(ctx, tx, p, digest, true, true); err != nil {
			return err
		}
		var live bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.agent_turn a JOIN wf.case_record c
 ON (a.tenant,a.ns,a.case_id,a.version)=(c.tenant,c.ns,c.id,c.revision)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.id=$3 AND a.worker=$4 AND a.lease=$5 AND a.expiry>$6 AND a.deadline>$6
 AND a.manifest=$7 AND a.state=$8 AND a.capability=$9 AND c.status='ACTIVE')`, p.Tenant, p.Namespace, id, p.Actor, job["lease"], db.now(), digest, stage, job["capability"]).Scan(&live)
		if err != nil {
			return err
		}
		if !live {
			return ErrStale
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

func (db Store) CompleteAgent(ctx context.Context, p Principal, key string, c AgentCommand) (Object, error) {
	if p.Role != "agent" || p.Pool != "" || !db.Agents {
		return nil, ErrDenied
	}
	flow, agents, err := db.agentBindings()
	if err != nil {
		return nil, err
	}
	digest := agents[flow.OnDocument].Digest
	if c.Manifest != "" && c.Manifest != digest {
		return nil, ErrDenied
	}
	body := []any{db.Pack.ID(), db.Pack.Studio().Version, digest, flow.OnDocument, flow.OnApproval, c}
	return command(ctx, db, p, "agent.complete", c.ID, key, body, func(tx pgx.Tx) (Object, error) {
		if err := requirePackage(ctx, tx, p, digest, true, true); err != nil {
			return nil, err
		}
		var cap, call, stage, child, id string
		var version int64
		var response, input Object
		err := tx.QueryRow(ctx, `SELECT a.capability,a.provider_call_id,a.state,coalesce(a.child_id,''),a.case_id,a.version,a.response,a.projection FROM wf.agent_turn a JOIN wf.case_record r
 ON (a.tenant,a.ns,a.case_id,a.version)=(r.tenant,r.ns,r.id,r.revision)
 WHERE a.tenant=$1 AND a.ns=$2 AND a.id=$3 AND a.worker=$4 AND a.lease=$5 AND a.expiry>$6 AND a.deadline>$6 AND a.manifest=$7 AND a.model=$8 AND a.prompt_revision=$9 AND r.status='ACTIVE' FOR UPDATE OF a,r`, p.Tenant, p.Namespace, c.ID, p.Actor, c.Lease, db.now(), digest, flow.Meter.Model, flow.Meter.Version).Scan(&cap, &call, &stage, &child, &id, &version, &response, &input)
		if err == pgx.ErrNoRows {
			return nil, ErrStale
		}
		if err != nil {
			return nil, err
		}
		spec, ok := agents[cap]
		if !ok || cap != flow.OnDocument && cap != flow.OnApproval {
			return nil, ErrDenied
		}
		switch stage {
		case "model":
			if spec.Outputs.Validate(c.Output) != nil {
				return nil, kernel.ErrInput
			}
			// Simulated provider has deterministic metering and a single charge per call.
			if err = settleUsage(ctx, tx, p, call, flow.Meter.Provider+"-"+call, flow.Meter.Units, flow.Meter); err != nil {
				return nil, err
			}
			response = c.Output
			stage = "tool"
			if response["tool"] != "report.write" || response["namespace"] != p.Namespace || cap == flow.OnDocument && !flow.AllowReport(input) {
				stage = "ACCESS_DENIED"
			} else if !flow.ValidResult(cap, input, response) {
				stage = "INVALID_SCHEMA"
			}
			if stage == "tool" {
				child = db.ID()
				err = db.enqueueAgent(ctx, tx, p, c.ID, stage)
			} else {
				err = db.agentAlert(ctx, tx, p, c.ID, stage)
			}
		case "tool":
			if len(c.Output) != 0 || child == "" || response["tool"] != "report.write" || response["namespace"] != p.Namespace {
				return nil, ErrDenied
			}
			if db.Objects == nil {
				return nil, ErrStorage
			}
			raw, e := json.Marshal(response)
			if e != nil {
				return nil, e
			}
			object := reportKey(p, child)
			// child was committed with the checkpoint. Retries can publish only
			// those same bytes under that opaque ID.
			if e = db.Objects.Put(ctx, object, raw); e != nil {
				return nil, e
			}
			stored, e := db.Objects.Read(ctx, object)
			if e != nil || string(raw) != string(stored) {
				return nil, ErrEvidence
			}
			digest := hash(string(raw))
			_, err = tx.Exec(ctx, "INSERT INTO wf.agent_report VALUES($1,$2,$3,$4,$5,$6,$7)", p.Tenant, p.Namespace, c.ID, child, p.Actor, digest, response)
			if err != nil {
				return nil, err
			}
			stage = "DONE"
			if cap == flow.OnDocument {
				if flow.NeedsCorrection(response) {
					stage = "CORRECTION"
					err = db.agentAlert(ctx, tx, p, c.ID, stage)
				} else {
					err = db.reviewFlow(ctx, tx, p, id, version, flow.Workflow(p.Namespace))
				}
			}
		default:
			return nil, ErrStale
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.agent_turn SET state=$4,response=$5,child_id=NULLIF($6,''),lease=NULL,expiry=NULL WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, c.ID, stage, response, child)
		return Object{"state": stage}, err
	})
}

// Missing model outcomes keep the hold. Only the idempotent report child
// can be handed to a replacement after a lease expires.
func (db Store) RecoverAgent(ctx context.Context, p Principal) error {
	if !db.Agents || p.Pool != "" {
		return ErrDenied
	}
	flow, agents, err := db.agentBindings()
	if err != nil {
		return err
	}
	digest := agents[flow.OnDocument].Digest
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		var id, stage string
		var expired bool
		err := tx.QueryRow(ctx, `SELECT id,state,deadline<=$3 FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND manifest=$4 AND capability IN ($5,$6) AND state IN ('model','tool') AND (expiry<=$3 OR deadline<=$3) ORDER BY deadline LIMIT 1 FOR UPDATE SKIP LOCKED`, p.Tenant, p.Namespace, db.now(), digest, flow.OnDocument, flow.OnApproval).Scan(&id, &stage, &expired)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if stage == "model" || expired {
			stage = "INCIDENT"
			err = db.agentAlert(ctx, tx, p, id, stage)
		} else {
			err = db.enqueueAgent(ctx, tx, p, id, stage)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.agent_turn SET state=$4,lease=NULL,expiry=NULL WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id, stage)
		return err
	})
}

// agentReview is the state of the agent turn that a Pack starts on a case's
// document, when agent turns are on and one exists.
func (db Store) agentReview(ctx context.Context, tx pgx.Tx, p Principal, caseID string, version int64) (string, bool, error) {
	if !db.Agents {
		return "", false, nil
	}
	var state string
	err := tx.QueryRow(ctx, "SELECT state FROM wf.agent_turn WHERE tenant=$1 AND ns=$2 AND case_id=$3 AND version=$4 AND capability=$5", p.Tenant, p.Namespace, caseID, version, db.Pack.AgentFlow().OnDocument).Scan(&state)
	if err == pgx.ErrNoRows {
		return "", false, nil
	}
	return state, err == nil, err
}
