package store

import (
	"context"
	"encoding/json"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/studio"
	"github.com/jackc/pgx/v5"
)

type StudioCommand struct {
	Instruction, Seed                                                                    string
	Clock                                                                                time.Time
	MockBindings                                                                         Object
	ActionScript                                                                         []studio.MockAction
	Capability                                                                           string
	Candidate                                                                            Object
	Action, Digest, Provider, Recipient, Classification, Text, InputType, Format, Source string
	Graph, Layout                                                                        Object
	BaseRevision                                                                         int64
	Operations                                                                           []studio.Operation
	Preview                                                                              bool
}

func (db Store) Studio(ctx context.Context, p Principal, c Credentials, op, id, key string, cmd StudioCommand) (any, error) {
	return db.access(ctx, p, c, op, id, func(tx pgx.Tx, i identity) (any, error) {
		if !i.allows("draft", "edit") {
			return nil, ErrDenied
		}
		switch op {
		case "registry", "changePackage", "comparePackage":
			if !i.allows("package", "manage") {
				return nil, ErrDenied
			}
			if op == "registry" {
				return db.catalog(ctx, tx, i.Principal, true, cmd)
			}
			// A receipt cannot authorize a package absent from the current catalog.
			if _, err := db.packageAccess(cmd.Digest); err != nil {
				return nil, err
			}
		case "capabilities":
			out, err := db.catalog(ctx, tx, i.Principal, false, cmd)
			if err == nil && db.Pack != nil {
				out["domainPack"] = db.Pack.Studio()
			}
			if err == nil && db.PackCatalog != nil && i.allows("package", "manage") {
				out["packManagement"] = true
			}
			if err == nil && db.WorkflowVersions {
				out["workflowVersions"] = true
			}
			return out, err
		case "getDraft":
			return readDraft(ctx, tx, i.Principal, id)
		case "inspectRun":
			return inspectRun(ctx, tx, i.Principal, id)
		}
		if key == "" {
			return nil, kernel.ErrInput
		}
		src, _ := registry.Digest([]string{"studio", i.Actor, op, id})
		// Never return cached application results after a pack change. Keep
		// the inbox key stable so retries cannot run the previous mutation twice.
		digest, err := registry.Digest([]any{db.Pack.ID(), db.Pack.Studio().Version, cmd})
		if err != nil {
			return nil, kernel.ErrInput
		}
		tag, err := tx.Exec(ctx, "INSERT INTO wf.inbox(tenant,ns,source,id,digest,disposition) VALUES($1,$2,$3,$4,$5,'{}') ON CONFLICT DO NOTHING", i.Tenant, i.Namespace, src, key, digest)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			var old string
			var raw json.RawMessage
			err = tx.QueryRow(ctx, "SELECT digest,disposition FROM wf.inbox WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, src, key).Scan(&old, &raw)
			if err != nil {
				return nil, err
			}
			if old != digest {
				return nil, ErrReused
			}
			return raw, nil
		}
		var out Object
		switch op {
		case "comparePackage":
			out, err = db.comparePackage(cmd)
		case "changePackage":
			out, err = db.changePackage(ctx, tx, i.Principal, cmd)
		case "designDraft", "simulateDraft":
			out, err = db.design(ctx, tx, i.Principal, id, op, cmd)
		case "createDraft", "importDraft", "patchDraft":
			out, err = db.writeDraft(ctx, tx, i.Principal, op, id, cmd)
		default:
			return nil, ErrDenied
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.inbox SET disposition=$5 WHERE tenant=$1 AND ns=$2 AND source=$3 AND id=$4", i.Tenant, i.Namespace, src, key, out)
		return out, err
	})
}

func readDraft(ctx context.Context, tx pgx.Tx, p Principal, id string) (Object, error) {
	var graph, layout, evidence Object
	var rev int64
	var digest string
	err := tx.QueryRow(ctx, "SELECT revision,graph,digest,layout,evidence FROM wf.draft WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id).Scan(&rev, &graph, &digest, &layout, &evidence)
	if err != nil {
		return nil, err
	}
	return Object{"id": id, "revision": rev, "graph": graph, "digest": digest, "layout": layout, "evidence": evidence, "disabled": true}, nil
}

func (db Store) writeDraft(ctx context.Context, tx pgx.Tx, p Principal, op, id string, c StudioCommand) (Object, error) {
	graph, layout := c.Graph, c.Layout
	var evidence, diff Object
	var digest string
	rev := int64(1)
	if op == "patchDraft" {
		current, err := readDraft(ctx, tx, p, id)
		if err != nil {
			return nil, err
		}
		if current["revision"] != c.BaseRevision {
			return nil, kernel.ErrConflict
		}
		rev = c.BaseRevision + 1
		graph = current["graph"].(Object)
		if layout == nil {
			layout = current["layout"].(Object)
		}
		evidence, _ = current["evidence"].(Object)
		if evidence != nil && len(c.Operations) > 0 {
			return nil, ErrDenied
		}
		digest = current["digest"].(string)
	} else {
		id = db.ID()
	}
	if op == "importDraft" {
		graph, layout, evidence = studio.Import(c.Format, c.Source)
		digest = evidence["sourceDigest"].(string)
	}
	if layout == nil {
		layout = Object{}
	}
	if evidence == nil {
		if op == "patchDraft" && !studio.PreservesControls(graph, c.Operations) {
			return nil, ErrDenied
		}
		plan, delta, err := studio.CandidateWithCompiler(graph, c.Operations, db.Pack.Compile)
		if err != nil {
			return nil, err
		}
		if plan.Namespace() != p.Namespace {
			return nil, ErrHidden
		}
		if usesText(plan.Lock()) {
			if err = requireText(ctx, tx, p, false, false); err != nil {
				return nil, err
			}
		}
		digest, diff = plan.Digest(), delta
		if err = json.Unmarshal(plan.Graph(), &graph); err != nil {
			return nil, err
		}
	}
	out := Object{"id": id, "revision": rev, "digest": digest, "graph": graph, "layout": layout, "disabled": true, "diff": diff, "evidence": evidence, "preview": c.Preview, "diagnostics": []any{}}
	if evidence != nil {
		out["diagnostics"] = evidence["diagnostics"]
	}
	if c.Preview {
		return out, nil
	}
	if op == "patchDraft" {
		tag, err := tx.Exec(ctx, `UPDATE wf.draft SET revision=revision+1,graph=$5,digest=$6,layout=$7,author=$8,updated_at=$9
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND revision=$4`, p.Tenant, p.Namespace, id, c.BaseRevision, graph, digest, layout, p.Actor, db.now())
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, kernel.ErrConflict
		}
	} else {
		_, err := tx.Exec(ctx, "INSERT INTO wf.draft VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9)", p.Tenant, p.Namespace, id, graph, digest, layout, evidence, p.Actor, db.now())
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Restrict the explorer to namespace administrators. Never project payloads,
// documents, business keys or worker grants into the editor.
func inspectRun(ctx context.Context, tx pgx.Tx, p Principal, id string) (Object, error) {
	if p.Role != "admin" {
		return nil, ErrDenied
	}
	var release, state, digest string
	err := tx.QueryRow(ctx, `SELECT r.release_id,r.state,l.digest FROM wf.runs r JOIN wf.releases l
 ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id) WHERE r.tenant=$1 AND r.ns=$2 AND r.id=$3`, p.Tenant, p.Namespace, id).Scan(&release, &state, &digest)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT v.node,v.id,v.state,coalesce(t.epoch,0) FROM wf.visits v LEFT JOIN wf.tasks t ON
 (t.tenant,t.ns,t.run_id,t.visit_id)=(v.tenant,v.ns,v.run_id,v.id) WHERE v.tenant=$1 AND v.ns=$2 AND v.run_id=$3 ORDER BY v.node,v.ordinal`, p.Tenant, p.Namespace, id)
	if err != nil {
		return nil, err
	}
	visits, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Object, error) {
		var node, visit, status string
		var attempts int
		e := row.Scan(&node, &visit, &status, &attempts)
		return Object{"node": node, "visit": visit, "state": status, "attempts": attempts}, e
	})
	return Object{"release": release, "digest": digest, "state": state, "visits": visits}, err
}

// design returns a durable proposal receipt, never a new draft head. The
// authenticated patch endpoint independently enforces the same controls.
func (db Store) design(ctx context.Context, tx pgx.Tx, p Principal, id, op string, c StudioCommand) (Object, error) {
	var graph Object
	var version int64
	var imported bool
	err := tx.QueryRow(ctx, `SELECT revision,graph,coalesce(evidence<>'null'::jsonb,false)
 FROM wf.draft WHERE tenant=$1 AND ns=$2 AND id=$3 FOR SHARE`, p.Tenant, p.Namespace, id).Scan(&version, &graph, &imported)
	if err != nil {
		return nil, err
	}
	if version != c.BaseRevision {
		return nil, kernel.ErrConflict
	}
	if imported {
		return nil, ErrDenied
	}
	var result Object
	if op == "designDraft" {
		allowed := map[string]string{}
		cat, e := registry.Development()
		if e != nil {
			return nil, e
		}
		if e = requireText(ctx, tx, p, false, false); e == nil {
			for name, m := range cat.Providers {
				allowed[name] = m.Digest
			}
		} else if e != ErrDenied {
			return nil, e
		}
		var ok bool
		result, ok = studio.Proposal(studio.Project(graph), c.Instruction, allowed)
		if !ok {
			result, ok = db.Pack.Proposal(c.Instruction)
		}
		if !ok {
			return nil, ErrDenied
		}
		result["baseRevision"] = version
		result["turnId"] = db.ID()
		result["planner"] = studio.Designer
		result["costMicroUSD"] = 0
		if result["status"] != "PROPOSED" {
			return result, nil
		}
		raw, e := json.Marshal(result["operations"])
		if e != nil {
			return nil, e
		}
		if json.Unmarshal(raw, &c.Operations) != nil || len(c.Operations) != 1 {
			return nil, ErrDenied
		}
		proposed := c.Operations[0]
		uses, _ := proposed.Node["uses"].(string)
		if proposed.Op != "insertBefore" || proposed.Node["kind"] != "task" || allowed[uses] == "" {
			return nil, ErrDenied
		}
		c.Seed = "design"
		c.Clock = db.now()
		c.MockBindings = db.Pack.DesignMocks()
	}
	if !studio.PreservesControls(graph, c.Operations) {
		return nil, ErrDenied
	}
	plan, diff, err := studio.CandidateWithCompiler(graph, c.Operations, db.Pack.Compile)
	if err != nil {
		return nil, err
	}
	if plan.Namespace() != p.Namespace {
		return nil, ErrHidden
	}
	if usesText(plan.Lock()) {
		if err = requireText(ctx, tx, p, false, false); err != nil {
			return nil, err
		}
	}
	if op == "designDraft" && !plan.Extended() {
		c.MockBindings = Object{"text": "sample"}
	}
	sim, err := studio.Simulate(plan, c.Seed, c.Clock, c.MockBindings, c.ActionScript)
	if err != nil {
		return nil, err
	}
	sim["digest"] = plan.Digest()
	sim["baseRevision"] = version
	if op == "simulateDraft" {
		return sim, nil
	}
	result["simulation"] = sim
	result["diff"] = diff
	return result, nil
}
