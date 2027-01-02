package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/sdk/go/pack"
)

// signedRelease writes a publisher-signed release for one scope and returns
// the settings an operator would put in the cell's configuration.
func signedRelease(t *testing.T, tenant, namespace string) (map[string]string, pack.Task) {
	t.Helper()
	dir := t.TempDir()
	task := pack.Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: pack.Ports{"asset": "string"}, Outputs: pack.Ports{"asset": "string"}}
	raw, err := (pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "inspection", Title: "Inspection", Version: "1.0.0"}, Tasks: []pack.Task{task}}}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	release := pack.Release{API: pack.ReleaseVersion, Publisher: pack.Pin(pk), Tenant: tenant, Namespace: namespace, BundleSHA256: pack.Pin(raw), Images: map[string]string{task.Uses: "sha256:" + strings.Repeat("a", 64)}, NotBefore: now - 5, Expires: now + 300}
	message, err := release.Message()
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := (pack.Envelope{Release: release, Signature: hex.EncodeToString(ed25519.Sign(sk, message))}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"pack.json": raw, "release.json": envelope} {
		if err = os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return map[string]string{
		"TESSORA_TENANT": tenant, "TESSORA_NAMESPACE": namespace, "TESSORA_DOMAIN_PACK": "inspection@1.0.0",
		"TESSORA_PACK_FILE": filepath.Join(dir, "pack.json"), "TESSORA_PACK_SHA256": pack.Pin(raw),
		"TESSORA_PACK_RELEASE": filepath.Join(dir, "release.json"), "TESSORA_PACK_PUBLISHER": hex.EncodeToString(pk),
	}, task
}

// Tenant, namespace, worker pools and Domain Pack are deployment
// configuration. Nothing is built in, and a partial setting fails startup.
func TestDeploymentConfiguration(t *testing.T) {
	now := time.Now()
	load := func(env map[string]string) (deployment, error) {
		return configure(func(k string) string { return env[k] }, now)
	}
	if _, err := load(nil); err == nil {
		t.Fatal("started without a tenant and namespace")
	}
	d, err := load(map[string]string{"TESSORA_TENANT": "northwind", "TESSORA_NAMESPACE": "pilot"})
	if err != nil || d.cell.Tenant != "northwind" || d.cell.Namespace != "pilot" || d.pack != nil || d.recovery || d.oidc != nil {
		t.Fatal(d, err)
	}
	if pools := d.store(store.Store{}).Pack.Pools(); len(pools) != 2 {
		t.Fatal("pools without a pack", pools)
	}
	env, task := signedRelease(t, "northwind", "pilot")
	d, err = load(env)
	if err != nil || d.pack.Selector() != "inspection@1.0.0" || d.catalog == nil || d.pack.Permit().Tenant != "northwind" {
		t.Fatal(err)
	}
	pool := d.pack.Pool(task.Uses)
	if pools := d.pack.Pools(); len(pools) != 3 || pools[2] != pool || !strings.HasPrefix(pool, "dp_") || pool == task.Pool() {
		t.Fatal("custom pool is not the signed binding", pools)
	}
	change := func(k, v string) map[string]string {
		c := maps.Clone(env)
		if v == "" {
			delete(c, k)
		} else {
			c[k] = v
		}
		return c
	}
	other, _ := signedRelease(t, "northwind", "pilot")
	for name, bad := range map[string]map[string]string{
		"another tenant":     change("TESSORA_TENANT", "acme"),
		"another namespace":  change("TESSORA_NAMESPACE", "staging"),
		"unsigned bundle":    change("TESSORA_PACK_RELEASE", ""),
		"missing publisher":  change("TESSORA_PACK_PUBLISHER", ""),
		"wrong publisher":    change("TESSORA_PACK_PUBLISHER", other["TESSORA_PACK_PUBLISHER"]),
		"wrong pin":          change("TESSORA_PACK_SHA256", strings.Repeat("0", 64)),
		"missing selector":   change("TESSORA_DOMAIN_PACK", ""),
		"unknown edition":    change("TESSORA_DOMAIN_PACK", "inspection@9.9.9"),
		"inexact selector":   change("TESSORA_DOMAIN_PACK", "inspection"),
		"proof alone":        change("TESSORA_PACK_PROOF", "/missing"),
		"builder alone":      change("TESSORA_PACK_BUILDER", strings.Repeat("0", 64)),
		"missing file":       change("TESSORA_PACK_FILE", "/missing"),
		"selector alone":     {"TESSORA_TENANT": "northwind", "TESSORA_NAMESPACE": "pilot", "TESSORA_DOMAIN_PACK": "inspection@1.0.0"},
		"recovery no login":  change("TESSORA_WORKFLOW_RECOVERY", "1"),
		"recovery flag":      change("TESSORA_WORKFLOW_RECOVERY", "yes"),
		"partial login":      change("TESSORA_OIDC_ISSUER", "https://issuer.example"),
		"review no recovery": change("TESSORA_RECONCILIATION_KEY", env["TESSORA_PACK_PUBLISHER"]),
		"own no recovery":    change("TESSORA_RECOVER_OWN_RUN", "1"),
		"own flag":           change("TESSORA_RECOVER_OWN_RUN", "yes"),
		"sidecar pool name":  change("TESSORA_SIDECAR_ONLY_POOLS", "echo, length"),
		"sidecar pool empty": change("TESSORA_SIDECAR_ONLY_POOLS", "echo,"),
		"sidecar pool twice": change("TESSORA_SIDECAR_ONLY_POOLS", "echo,echo"),
		"reply role name":    change("TESSORA_REPLY_ROLES", "ticket-system, auditor"),
		"reply role empty":   change("TESSORA_REPLY_ROLES", "ticket-system,"),
		"reply role twice":   change("TESSORA_REPLY_ROLES", "auditor,auditor"),
		"reply role case":    change("TESSORA_REPLY_ROLES", "Auditor"),
		"limits not json":    change("TESSORA_POOL_LIMITS", "echo=120"),
		"limits unknown":     change("TESSORA_POOL_LIMITS", `{"echo":{"slots":2,"lease":120}}`),
		"limits short lease": change("TESSORA_POOL_LIMITS", `{"echo":{"leaseSeconds":5}}`),
		"limits empty entry": change("TESSORA_POOL_LIMITS", `{"echo":{}}`),
		"limits pool twice":  change("TESSORA_POOL_LIMITS", `{"echo":{"slots":2},"echo":{"slots":4}}`),
	} {
		if _, err := load(bad); err == nil {
			t.Fatal("accepted", name)
		}
	}
	expired := func(k string) string { return env[k] }
	if _, err := configure(expired, now.Add(time.Hour)); err == nil {
		t.Fatal("accepted an expired release")
	}
	for k, v := range map[string]string{"TESSORA_OIDC_ISSUER": "https://issuer.example", "TESSORA_OIDC_CLIENT_ID": "tessora", "TESSORA_OIDC_REDIRECT_URL": "https://operators.example/auth/callback", "TESSORA_WORKFLOW_RECOVERY": "1"} {
		env[k] = v
	}
	d, err = load(env)
	if err != nil || !d.recovery || d.oidc.Issuer != "https://issuer.example" || d.reconciliation != "" {
		t.Fatal(err)
	}
	// One operator closes an incident only in the build without the review.
	if rules := compose(d.store(store.Store{})).IncidentRules(); !rules.Operator("workflow-operator") || rules.Own() || rules.Alone(store.IncidentClose) == reviews || !rules.Alone(store.IncidentWaive) {
		t.Fatal("the default incident policy changed")
	}
	env["TESSORA_RECOVER_OWN_RUN"] = "1"
	if d, err = load(env); err != nil || !compose(d.store(store.Store{})).IncidentRules().Own() {
		t.Fatal("recovering one's own run", err)
	}
	delete(env, "TESSORA_RECOVER_OWN_RUN")
	env["TESSORA_SIDECAR_ONLY_POOLS"] = "echo,length"
	if d, err = load(env); err != nil || !slices.Equal(d.sidecarOnly, []string{"echo", "length"}) {
		t.Fatal("sidecar-only pools", d.sidecarOnly, err)
	}
	if len(d.replyRoles) != 0 {
		t.Fatal("a reply role without configuration", d.replyRoles)
	}
	env["TESSORA_REPLY_ROLES"] = "ticket-system,auditor"
	if d, err = load(env); err != nil || !slices.Equal(d.replyRoles, []string{"ticket-system", "auditor"}) {
		t.Fatal("reply roles", d.replyRoles, err)
	}
	env["TESSORA_POOL_LIMITS"] = `{"echo":{"leaseSeconds":120,"taskSeconds":600,"slots":8}}`
	if d, err = load(env); err != nil {
		t.Fatal("pool limits", err)
	}
	if db := d.store(store.Store{}); db.Lease("echo") != 2*time.Minute || db.TaskTime("echo") != 10*time.Minute || db.PoolSlots("echo") != 8 ||
		db.Lease("length") != store.LeaseTime || db.TaskTime("length") != store.TaskLimit || db.PoolSlots("length") != 1 {
		t.Fatal("pool limits not applied", db.PoolLimits)
	}
	env["TESSORA_RECONCILIATION_KEY"] = "not a key"
	if _, err = load(env); err == nil {
		t.Fatal("accepted an invalid reconciliation key")
	}
	env["TESSORA_RECONCILIATION_KEY"] = env["TESSORA_PACK_PUBLISHER"]
	d, err = load(env)
	if !reviews {
		// The core alone has no review for the key to turn on.
		if err == nil {
			t.Fatal("a build without the review accepted a reconciliation key")
		}
		delete(env, "TESSORA_RECONCILIATION_KEY")
		d, err = load(env)
	}
	configured := d.store(store.Store{})
	if err != nil || (configured.ReconciliationKey == "") == reviews || !configured.WorkflowRecovery || configured.PackCatalog == nil || configured.Pack != d.pack {
		t.Fatal(err)
	}
	// The files that only the api role mounts.
	if _, err = d.login(); err != nil {
		t.Fatal(err)
	}
	d.oidcSecret = filepath.Join(t.TempDir(), "missing")
	if _, err = d.login(); err == nil {
		t.Fatal("started without the configured client secret")
	}
	d.oidcSecret, d.oidcRoots = "", env["TESSORA_PACK_FILE"]
	if _, err = d.login(); err == nil {
		t.Fatal("accepted a trust bundle without a certificate")
	}
}
