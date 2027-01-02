# Tessora Studio and the curated registry

For visual implementation, see the [Studio authoring handoff](studio/README.md) and [v0.4 AI changes and simulation](studio/v0.4.md).

Apply migration 009 after 008. Enable the B01 OIDC deployment for the target namespace. Provision the directory role `designer` for editing or `admin` for editing, registry management and the redacted run explorer. Existing business and vendor roles have no Studio grants. Sign in again after changing membership. The default M1 Compose stack has OIDC disabled.

Open `/v1/namespaces/{namespace}/studio/` on the HTTPS origin. Sign in and enter the callback's CSRF token in Studio. The browser sends the existing HttpOnly session cookie. Use **Registry** to review the signed text package and install it before creating the starter fork. **Connect** refreshes the installed palette. Save the returned draft ID to reopen it.

## Registry

The following paths use the same namespace prefix. All POSTs need a fresh Idempotency-Key per intent and cookie writes require X-CSRF-Token. Bearer sessions work for API clients. Identity and scope come from the session.

* GET `registry` lists the two pinned bundles, their digests, review state, contracts, resource requests and installation status. POST `registry/compare` takes digest, capability (name@version) and candidate. Changes to either port schema, name, effect, permissions, resources, timeout or errors block compatibility. The comparison never installs a candidate.
* POST `registry` with action and digest. Actions are install, export, deprecate, retire and revoke. A new install selects a verified built-in package. No client image or code is loaded. The Go and Python fixtures still use their original deployment mechanisms. The legacy lab release and case services have preapproved built-ins. Revocation applies to them too.
* To share the pure text bundle, install in the owner namespace and export with recipient and classification `public`. In the receiving namespace install the same digest with provider set to the owner's namespace and classification `public`. Billing stays with the consumer. The grant shares a package binding within a tenant. Workers run locally and no source documents or worker sessions are shared. Rebinding an existing local release to a remote provider is denied.
* GET `capabilities?text=echo&inputType=object` filters the installed palette. Procurement agents are inspection-only in Studio. Deprecation remains visible. Retirement stops new starts and preserves existing locked work. Revocation blocks new claims. The admin registry derives PACKAGE_REVOKED incident references from the persisted revocation and affected locks or pending agent turns.

## Drafts

POST `drafts` with a native graph object and optional layout. GET `drafts/{id}` to read the revision and canonical graph. Select a destination node and a text capability to stage an insertion. Review the incoming list and edit the ordered JSON operations as needed. The inspector also stages bindings and control edge redirects. Arrow keys move focused nodes. Zoom and coordinates belong to layout and never determine routing.

For example, POST this body to `drafts/{id}/patch` on a new starter fork.

```json
{
  "baseRevision": 1,
  "preview": true,
  "operations": [{
    "op": "insertBefore",
    "id": "echo",
    "incoming": [{"source":"split","outcome":"right"}],
    "node": {"id":"pre","kind":"task","uses":"text.echo@1.0.0",
             "bind":{"text":"$input.text"},"edges":{"ok":"echo"}}
  }]
}
```

Preview compiles and round-trips the candidate. Apply with preview false and a new key against the same revision. A 409 requires rereading the draft. Invalid targets and wires return diagnostics with 422. A candidate with several problems in the `bind` of its nodes returns all of them in one answer, up to 100, in the compiler's order, then the problem of another kind that ended the check, if one did. Studio marks each on its node and on the field it names, says which staged value it is about, and keeps the marks while fixes are staged, until the next preview. A node with problems that exists only in the staged operations is drawn under the draft's nodes, dashed and named staged, and is not part of the draft or of its layout. The other operations are addNode, removeNode, setBinding and redirectEdge. A layout-only patch uses an empty operations list. The inspector can overlay a run with a matching release digest. GET `studio/runs/{id}` exposes only state, release, digest, visits and attempts.

POST `drafts/import` with format `n8n` or `bpmn` and a UTF-8 source string. Requests including the JSON wrapper are limited to 64 KiB. Source fingerprints, structural fragments, source IDs, diagnostics and recognized positions are retained. The n8n adapter recognizes Webhook, HTTP Request, IF, simple references and explicit connections. No HTTP destination or trigger is preapproved. The BPMN adapter inventories unsupported elements. Embedded credentials, script bodies and arbitrary values are excluded. Imported drafts stay disabled and accept only layout changes. No equivalence certification, promotion or live connector is provided.
