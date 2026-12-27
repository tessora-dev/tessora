// Command trigger-history renders a digest-checked, scoped
// psql transaction. It opens no database connection and needs no key bytes.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"github.com/gowebpki/jcs"
)

type record struct {
	Tenant      string        `json:"tenant"`
	Namespace   string        `json:"namespace"`
	Rule        store.Trigger `json:"rule"`
	Fingerprint string        `json:"fingerprint"`
	Reference   string        `json:"reference"`
}

func main() {
	if err := render(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "historical trigger record rejected")
		os.Exit(1)
	}
}

func render(in io.Reader, out io.Writer) error {
	const max = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(in, max+1))
	if err != nil || len(raw) > max {
		return errors.New("input")
	}
	if _, err = jcs.Transform(raw); err != nil {
		return err
	}
	var r record
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("record")
	}
	d := r.Rule
	if !d.Address(store.Principal{Tenant: r.Tenant, Namespace: r.Namespace}).Valid() ||
		d.Version < 0 || d.Kind != "jetstream" && d.Kind != "webhook" && d.Kind != "custom" ||
		!regexp.MustCompile("^[0-9a-f]{64}$").MatchString(r.Fingerprint) ||
		!regexp.MustCompile("^[A-Z][A-Z0-9]{1,15}-[0-9]{1,20}$").MatchString(r.Reference) {
		return errors.New("binding")
	}
	pin, err := registry.Digest([]any{"trigger/v1", d, r.Fingerprint})
	if err != nil {
		return err
	}
	// psql quotes the constrained variables. No workflow input is emitted.
	_, err = fmt.Fprintf(out, `\set ON_ERROR_STOP on
\set tenant %s
\set ns %s
\set rule %s
\set version %d
\set fingerprint %s
\set reference %s
\set pin %s
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL search_path=pg_catalog;
SET LOCAL wf.tenant=:'tenant';
SET LOCAL wf.ns=:'ns';
SELECT pg_advisory_xact_lock(hashtextextended(:'tenant'||'/'||:'ns'||'/trigger-budget',1));
WITH eligible AS (
SELECT tenant,ns,trigger_id,version FROM wf.trigger_version v
WHERE (tenant,ns,trigger_id,version,definition)=(:'tenant',:'ns',:'rule',:'version'::int,:'pin')
AND EXISTS (SELECT FROM wf.trigger_version newer
 WHERE (newer.tenant,newer.ns,newer.trigger_id)=(v.tenant,v.ns,v.trigger_id) AND newer.version>v.version)
AND EXISTS (SELECT FROM wf_security.binding b JOIN pg_roles u ON u.oid=b.login_oid
 WHERE b.login=session_user AND u.rolname=session_user AND current_user=session_user
 AND b.tenant=v.tenant AND b.ns=v.ns AND u.rolcanlogin AND NOT (u.rolsuper OR u.rolbypassrls OR u.rolcreaterole))
), added AS (
 INSERT INTO wf.trigger_keys(tenant,ns,trigger_id,version,generation,anchor,current_hash,previous_hash,phase,barrier,actor,reference)
 SELECT tenant,ns,trigger_id,version,0,:'fingerprint',:'fingerprint','','single',0,session_user,:'reference'
 FROM eligible ON CONFLICT DO NOTHING RETURNING anchor
)
-- gset requires exactly one result. A mismatch stops before COMMIT.
SELECT 'recorded' AS result FROM added
UNION ALL
SELECT 'already recorded' FROM eligible JOIN wf.trigger_keys USING(tenant,ns,trigger_id,version)
WHERE generation=0 AND anchor=:'fingerprint'
\gset
COMMIT;
\echo :result
`, r.Tenant, r.Namespace, d.ID, d.Version, r.Fingerprint, r.Reference, pin)
	return err
}
