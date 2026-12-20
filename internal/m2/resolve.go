package m2

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/native"
	"github.com/jackc/pgx/v5"
)

// The isolated profile uses a private, scope-partitioned immutable object
// store. Only committed SQL references grant reachability. No paths or URLs
// are supplied by workflows.
type vault string

var digestPattern = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

func (v vault) put(value any) (string, error) {
	return v.putWithSync(value, (*os.File).Sync)
}

func (v vault) putWithSync(value any, syncDir func(*os.File) error) (string, error) {
	data, e := native.Canonical(value)
	if e != nil {
		return "", e
	}
	key := native.Digest(value)
	f, e := os.CreateTemp(string(v), ".staged-")
	if e != nil {
		return "", e
	}
	staged := f.Name()
	defer func() {
		if staged != "" {
			os.Remove(staged)
		}
	}()
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return "", e
	}
	if closeErr != nil {
		return "", closeErr
	}
	if e = os.Link(f.Name(), filepath.Join(string(v), key)); e != nil && !errors.Is(e, os.ErrExist) {
		return "", e
	}
	if e = os.Remove(staged); e != nil {
		return "", e
	}
	staged = ""
	if e = v.get(key, nil); e != nil {
		return "", e
	}
	// Link publishes the key, but the staged file sync does not persist
	// that directory entry. A previous link may have failed its sync,
	// so an existing key must pass this barrier too.
	dir, e := os.Open(string(v))
	if e != nil {
		return "", e
	}
	defer dir.Close()
	if e = syncDir(dir); e != nil {
		return "", e
	}
	return key, nil
}

var corrupt = errors.New("artifact integrity")

func (v vault) get(key string, out any) error {
	if !digestPattern.MatchString(key) {
		return corrupt
	}
	b, e := os.ReadFile(filepath.Join(string(v), key))
	if e != nil {
		return e
	}
	if !json.Valid(b) || native.Digest(json.RawMessage(b)) != key {
		return corrupt
	}
	if out != nil && json.Unmarshal(b, out) != nil {
		return corrupt
	}
	return nil
}

type typedPlanner struct {
	store
	graph     *dataflow.Graph
	objects   vault
	peer      string
	authorize func(run, node, purpose string, proof *dataflow.Proof) bool
}

func (p typedPlanner) locked(ctx context.Context, run, node string, gen int64, action string, fn func(*transaction, string) error) error {
	g := p.graph
	if p.role != "planner" || p.peer != dataflow.Language || p.authorize == nil || g == nil || g.Tenant != p.tenant || g.Namespace != p.ns || g.Nodes[node].ID == "" {
		return denied
	}
	var incident error
	err := p.with(ctx, func(t *transaction) error {
		if e := t.lock(true, "m2.scope.barrier"); e != nil {
			return e
		}
		if e := t.lock(false, "dynamic.run", run); e != nil {
			return e
		}
		ids := append(slices.Clone(g.Nodes[node].Needs), node)
		slices.Sort(ids)
		for _, id := range ids {
			if e := t.lock(false, "dynamic.node", run, id); e != nil {
				return e
			}
		}
		if !p.authorize(run, node, action, nil) {
			return denied
		}
		var stream, state string
		var generation int64
		if e := t.row(`select r.stream,h.generation,h.state from tessora_dynamic.runs r join tessora_dynamic.history h on h.stream=r.stream
 where r.id=$1 and r.plan=$2 and r.owner_id=$3 and not exists(select from tessora_dynamic.revocations where admission=r.admission)
 order by h.seq desc limit 1`, run, g.Digest, g.Owner).Scan(&stream, &generation, &state); e != nil {
			return e
		}
		if generation != gen {
			return errors.New("/generation")
		}
		if state != "RUNNING" && state != "ADMITTED" {
			return denied
		}
		e := fn(t, stream)
		if errors.Is(e, corrupt) {
			incident = e
			return t.advance(stream, g.Owner, "FAILED", native.Digest([]any{run, gen, node, "artifact_integrity"}), "quarantine")
		}
		return e
	})
	if err != nil {
		return err
	}
	return incident
}

func (p typedPlanner) commit(ctx context.Context, proof dataflow.Proof, value obj) error {
	return p.locked(ctx, proof.Run, proof.Node, proof.Generation, "commit", func(t *transaction, _ string) error {
		g := p.graph
		if proof.Tenant != t.tenant || proof.Namespace != t.ns || proof.Plan != g.Digest || proof.OutputSchema != g.Nodes[proof.Node].OutputSchema ||
			!digestPattern.MatchString(proof.Receipt) || !p.authorize(proof.Run, proof.Node, "produce", &proof) || native.Digest(value) != proof.Artifact || !dataflow.Valid(value, g.Contracts[proof.Node].Output) {
			return denied
		}
		if _, e := p.objects.put(value); e != nil {
			return e
		}
		evidence, e := p.objects.put(proof)
		if e != nil {
			return e
		}
		if e = t.exec(`insert into tessora_dynamic.outputs values($1,$2,$3,$4,$5,$6,$7,$8) on conflict do nothing`, t.tenant, t.ns, proof.Run, proof.Generation, proof.Node, proof.Artifact, proof.OutputSchema, evidence); e != nil {
			return e
		}
		var prior string
		if e = t.row("select evidence from tessora_dynamic.outputs where run=$1 and generation=$2 and node=$3", proof.Run, proof.Generation, proof.Node).Scan(&prior); e != nil {
			return e
		}
		if prior != evidence {
			return conflict
		}
		return nil
	})
}

var waiting = errors.New("waiting for predecessor")

func (p typedPlanner) resolve(ctx context.Context, r dataflow.Resolution) (obj, bool, error) {
	var result obj
	var replay bool
	err := p.locked(ctx, r.Run, r.Node, r.Generation, "resolve", func(t *transaction, stream string) error {
		if r.Plan != p.graph.Digest {
			return denied
		}
		input, proofs, e := p.graph.Project(r.Node, func(node string) (dataflow.Proof, obj, error) {
			var v obj
			var proof dataflow.Proof
			var artifact, shape, evidence string
			e := t.row("select artifact,shape,evidence from tessora_dynamic.outputs where run=$1 and generation=$2 and node=$3", r.Run, r.Generation, node).Scan(&artifact, &shape, &evidence)
			if errors.Is(e, pgx.ErrNoRows) {
				e = waiting
			}
			if e != nil {
				return proof, nil, e
			}
			if e = p.objects.get(evidence, &proof); e != nil {
				return proof, nil, e
			}
			if proof.Run != r.Run || proof.Generation != r.Generation || proof.Tenant != p.tenant || proof.Namespace != p.ns || proof.OutputSchema != shape || proof.Artifact != artifact {
				return proof, nil, corrupt
			}
			if !p.authorize(r.Run, node, "read", &proof) {
				return proof, nil, denied
			}
			if e = p.objects.get(artifact, &v); e != nil {
				return proof, nil, e
			}
			return proof, v, nil
		})
		if e != nil {
			return e
		}
		if !slices.Equal(proofs, r.Proofs) {
			return errors.New("/proofs")
		}
		if native.Digest(input) != r.Input {
			return errors.New("/input")
		}
		target := native.Digest([]any{r.Run, r.Generation, r.Node})
		cmd := native.Digest(r)
		var prior, ref string
		e = t.row("select command,response from tessora_dynamic.receipts where operation='resolve' and target=$1 and actor=$2", target, p.graph.Owner).Scan(&prior, &ref)
		if e == nil {
			if prior != cmd {
				return conflict
			}
			var committed struct {
				Input      obj
				Resolution dataflow.Resolution
			}
			if e = p.objects.get(ref, &committed); e != nil {
				return e
			}
			if native.Digest(committed.Resolution) != cmd || native.Digest(committed.Input) != r.Input {
				return corrupt
			}
			result = committed.Input
			replay = true
		} else if errors.Is(e, pgx.ErrNoRows) {
			ref, e = p.objects.put(obj{"input": input, "resolution": r})
			if e != nil {
				return e
			}
			result = input
		} else {
			return e
		}
		if !p.authorize(r.Run, r.Node, "dispatch", nil) {
			return denied
		}
		if replay {
			return nil
		}
		if e = t.record("resolve", p.graph.Owner, target, cmd, ref); e != nil {
			return e
		}
		return t.advance(stream, p.graph.Owner, "RUNNING", ref, "dispatch")
	})
	if err != nil {
		return nil, false, err
	}
	return result, replay, nil
}
