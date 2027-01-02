//go:build core

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

// The build with -tags core is the core alone: no handler for a human
// node, no operation of a module, and the core's own incident policy, under
// which one operator closes. It refuses the key of the review it lacks.
func TestComposedCoreAlone(t *testing.T) {
	db := compose(store.Store{})
	if composition != "core" || len(db.Waits) != 0 || len(db.Operations) != 0 || db.Cases != nil || db.Incidents != nil {
		t.Fatal("the core alone has something of a module", composition, db.Waits, db.Operations)
	}
	if rules := db.IncidentRules(); !rules.Alone(store.IncidentClose) || !rules.Operator("workflow-operator") || rules.Own() {
		t.Fatal("the core's incident policy changed")
	}
	env := map[string]string{
		"TESSORA_TENANT": "northwind", "TESSORA_NAMESPACE": "pilot", "TESSORA_OIDC_ISSUER": "https://issuer.example",
		"TESSORA_OIDC_CLIENT_ID": "tessora", "TESSORA_OIDC_REDIRECT_URL": "https://operators.example/auth/callback",
		"TESSORA_WORKFLOW_RECOVERY": "1",
	}
	load := func() (deployment, error) { return configure(func(k string) string { return env[k] }, time.Now()) }
	if d, err := load(); err != nil || !d.recovery {
		t.Fatal("recovery without the review", err)
	}
	key, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	env["TESSORA_RECONCILIATION_KEY"] = hex.EncodeToString(key)
	if !store.ValidReconciliationKey(env["TESSORA_RECONCILIATION_KEY"]) {
		t.Fatal("the key of this test is not a key")
	}
	if _, err := load(); err == nil {
		t.Fatal("the core alone accepted a reconciliation key")
	}
}
