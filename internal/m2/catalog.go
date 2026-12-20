package m2

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
	"github.com/jackc/pgx/v5"
)

type entry struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Body     string   `json:"body"`
	Requires []string `json:"requires"`
}
type bundle struct {
	Tenant, Namespace, Author, Publisher string
	Issued                               time.Time
	Roots                                []string
	Entries                              []entry
}
type mapping struct{ Binding, Kind, Target, Entry string }
type catalog struct {
	bundle
	id, evidence string
	bindings     map[string]mapping
}

// The fixture trust store is supplied independently of the signed submission.
// The resolver returns only current, authorized, immutable content and entry pins.
type resolver func(kind, digest string) (any, bool)

func inspect(raw, key, schema []byte, at time.Time, resolve resolver) (catalog, error) {
	var c catalog
	payload, ok := verify.SignedFixture(raw, key, "tessora-bundle-v1", at)
	if !ok || !verify.FixtureShape(raw, schema) || resolve == nil {
		return c, denied
	}
	b, err := native.Canonical(payload)
	if err != nil || json.Unmarshal(b, &c.bundle) != nil || c.Author == c.Publisher || at.Sub(c.Issued) > 5*time.Minute {
		return c, denied
	}
	c.id = native.Digest(payload)
	c.evidence = native.Digest(json.RawMessage(raw))
	if err = c.validate(resolve); err != nil {
		return catalog{}, err
	}
	return c, nil
}
func (c *catalog) validate(resolve resolver) error {
	c.bindings = map[string]mapping{}
	if len(c.Entries) == 0 || len(c.Entries) > 256 || len(c.Roots) == 0 {
		return denied
	}
	known := map[string]entry{}
	names := map[[2]string]bool{}
	bodies := map[string]obj{}
	depth := map[string]int{}
	referenced := map[string]bool{}
	for _, e := range c.Entries {
		id := native.Digest(e)
		name := [2]string{e.Kind, e.Name}
		if names[name] || len(e.Requires) > 64 {
			return denied
		}
		names[name] = true
		content, ok := resolve(e.Kind, e.Body)
		body, isObject := content.(obj)
		if !ok || !isObject || native.Digest(body) != e.Body {
			return denied
		}
		refs := map[[2]string]bool{}
		depth[id] = 1
		for i, k := range e.Requires {
			d, ok := known[k]
			if !ok || (i > 0 && e.Requires[i-1] >= k) {
				return denied
			}
			depth[id] = max(depth[id], 1+depth[k])
			if depth[id] > 16 {
				return denied
			}
			referenced[k] = true
			refs[[2]string{d.Kind, d.Body}] = true
		}
		need := func(kind string, key any) bool {
			s, _ := key.(string)
			return refs[[2]string{kind, s}]
		}
		switch e.Kind {
		case "schema":
			if len(e.Requires) != 0 {
				return denied
			}
		case "capability", "target":
			if len(e.Requires) != 2 || !need("schema", body["inputSchema"]) || !need("schema", body["outputSchema"]) {
				return denied
			}
		case "binding":
			if len(e.Requires) != 2 || !need("capability", body["capability"]) || !need("target", body["target"]) || body["kind"] != "external" {
				return denied
			}
			target := body["target"].(string)
			cap := bodies[body["capability"].(string)]
			adapter, _ := body["adapter"].(string)
			pin, ok := resolve("adapter", adapter)
			release, approved := resolve("entry", e.Body)
			entryID, _ := release.(string)
			if !ok || native.Digest(pin) != adapter || !approved || entryID == "" || cap["inputSchema"] != bodies[target]["inputSchema"] || cap["outputSchema"] != bodies[target]["outputSchema"] {
				return denied
			}
			c.bindings[e.Body] = mapping{e.Body, "external", target, entryID}
		case "exposure":
			if len(e.Requires) != 2 || !need("binding", body["binding"]) || !need("capability", body["capability"]) || bodies[body["binding"].(string)]["capability"] != body["capability"] {
				return denied
			}
		case "skill":
			suggestions, ok := body["suggested"].([]any)
			if !ok || len(suggestions) != len(e.Requires) {
				return denied
			}
			for _, s := range suggestions {
				if !need("capability", s) {
					return denied
				}
			}
			for _, field := range []string{"resources", "scripts"} {
				if a, ok := body[field].([]any); !ok || len(a) != 0 {
					return denied
				}
			}
			digest, _ := body["instructions"].(string)
			if text, ok := resolve("instructions", digest); !ok || native.Digest(text) != digest {
				return denied
			}
		default:
			return denied
		}
		known[id] = e
		bodies[e.Body] = body
	}
	for i, k := range c.Roots {
		if depth[k] == 0 || (i > 0 && c.Roots[i-1] >= k) {
			return denied
		}
		referenced[k] = true
	}
	if len(referenced) != len(known) {
		return denied
	}
	return nil
}

func (t *transaction) publish(c catalog, approve func(catalog) bool) error {
	if t.role != "catalog" || c.Tenant != t.tenant || c.Namespace != t.ns || c.id == "" || approve == nil {
		return denied
	}
	if err := t.lock(false, "m2.command", c.id); err != nil {
		return err
	}
	if err := t.lock(false, "m2.scope.barrier"); err != nil {
		return err
	}
	ordered := slices.Clone(c.Entries)
	slices.SortFunc(ordered, func(a, b entry) int { return strings.Compare(a.Kind+"\x00"+a.Name, b.Kind+"\x00"+b.Name) })
	for _, e := range ordered {
		if err := t.lock(false, "registry.name", e.Kind, e.Name); err != nil {
			return err
		}
	}
	if err := t.lock(false, "registry.stream", c.id); err != nil {
		return err
	}
	if !approve(c) {
		return denied
	}
	var old string
	err := t.row(`select command from tessora_registry.receipts where actor=$1 and operation='registry_publish' and target=$2 and key=$3`, c.Publisher, c.id, c.id[7:]).Scan(&old)
	if err == nil {
		if old != c.evidence {
			return denied
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	args := []any{t.tenant, t.ns, c.id, c.evidence}
	if err := t.exec(`insert into tessora_registry.records values($1,$2,$3,'bundle',$4)`, args...); err != nil {
		return err
	}
	for _, e := range c.Entries {
		id := native.Digest(e)
		tag, err := t.Exec(t.ctx, `insert into tessora_registry.version_names values($1,$2,$3,$4,$5)
 on conflict (tenant,ns,kind,name) do nothing`, t.tenant, t.ns, e.Kind, e.Name, e.Body)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var pinned string
			if err := t.row(`select body from tessora_registry.version_names where tenant=$1 and ns=$2 and kind=$3 and name=$4`, t.tenant, t.ns, e.Kind, e.Name).Scan(&pinned); err != nil {
				return err
			}
			if pinned != e.Body {
				return denied
			}
		}
		if err := t.exec(`insert into tessora_registry.members values($1,$2,$3,$4,$5,$6,$7)`, t.tenant, t.ns, c.id, id, e.Kind, e.Name, e.Body); err != nil {
			return err
		}
		for _, dep := range e.Requires {
			if err := t.exec(`insert into tessora_registry.dependencies values($1,$2,$3,$4,$5)`, t.tenant, t.ns, c.id, id, dep); err != nil {
				return err
			}
		}
	}
	var at time.Time
	if err = t.row("select clock_timestamp()").Scan(&at); err != nil {
		return err
	}
	digest := native.Digest([]any{t.tenant, t.ns, c.id, 1, 1, "PUBLISHED", c.Publisher, nil, c.evidence, at.UTC().Format("2006-01-02T15:04:05.000000Z")})
	if err = t.exec(`insert into tessora_registry.history values($1,$2,$3,1,1,'PUBLISHED',$4,null,$5,$6,$7)`, t.tenant, t.ns, c.id, c.Publisher, digest, c.evidence, at); err != nil {
		return err
	}
	if err = t.exec(`insert into tessora_registry.receipts values($1,$2,$3,'registry_publish',$4,$5,$6,$7)`, t.tenant, t.ns, c.Publisher, c.id, c.id[7:], c.evidence, digest); err != nil {
		return err
	}
	queueID := native.Digest([]any{t.tenant, t.ns, c.id, 1, "published"})
	if err = t.exec(`insert into tessora_registry.queue values($1,$2,$3,$4,1,'published',$5)`, t.tenant, t.ns, queueID, c.id, c.evidence); err != nil {
		return err
	}
	return t.exec(`select append_audit($1,$2,'registry_publish','published',$3,$4)`, digest, c.Publisher, c.id, c.evidence)
}

type visibility struct {
	Binding, Host, Enumerate bool
	Allowed                  []mapping
}

func (t *transaction) preflight(c catalog, binding string, access func() visibility) (string, error) {
	if t.role != "catalog" || access == nil || t.tenant != c.Tenant || t.ns != c.Namespace {
		return "invisible", nil
	}
	if err := t.lock(true, "m2.scope.barrier"); err != nil {
		return "", err
	}
	a := access()
	if !a.Binding || !a.Host {
		return "invisible", nil
	}
	var state string
	err := t.row(`select coalesce((select state from tessora_registry.history where stream=m.bundle order by seq desc limit 1),'')
 from tessora_registry.members m where bundle=$1 and kind='binding' and body=$2`, c.id, binding).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		if a.Enumerate {
			return "registry_missing", nil
		}
		return "invisible", nil
	}
	if err != nil {
		return "", err
	}
	pin, ok := c.bindings[binding]
	if state != "PUBLISHED" || !ok {
		return "invisible", nil
	}
	var revoked bool
	if err = t.row(`select exists(select from tessora_registry.members here join tessora_registry.members other using(tenant,ns,body)
 join tessora_registry.history h on h.stream=other.bundle where here.bundle=$1 and h.state='REVOKED')`, c.id).Scan(&revoked); err != nil {
		return "", err
	}
	if revoked {
		return "invisible", nil
	}
	if !slices.Contains(a.Allowed, pin) {
		return "host_not_allowed", nil
	}
	return "eligible", nil
}
