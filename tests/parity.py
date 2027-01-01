"""Snapshot the reviewed Git source and compare explicit fixture registrations."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess

BASE = "d06cdbba0b289d38a408caab6b28cdc68ec47cb6"
OUT = Path("design/phase1")
PREFIX = "/v1/namespaces/{namespace}/"
SUPPORTED = "legacy-supported-v4"
# History since ADR 007. Its document is proved from the route snapshot.
HISTORICAL = "legacy-supported-v2"
PROFILE = Path("profiles") / (SUPPORTED + ".json")
CLIENT = PROFILE.with_suffix(".openapi.json")
MISSING = ("POST", PREFIX + "incidents/{id}/resolve", "resolveIncident")
# The worker HTTP binding, retired by ADR 007. These are in the snapshot and
# in no current registration. Workers reach the Controller through a Runtime.
RETIRED = (
    ("POST", PREFIX + "tasks/{id}/claim", "claimWorkerTask"),
    ("POST", PREFIX + "tasks/{id}/renew", "renewWorkerTask"),
    ("POST", PREFIX + "agent/claim", "claimAgent"),
    ("POST", PREFIX + "agent/complete", "completeAgent"),
)
KEYS = ("method", "path", "operation")


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def fingerprint(obj):
    return sha(json.dumps(obj, sort_keys=True, separators=(",", ":")).encode())


def compare(declared, actual, retired=()):
    if (
        len(set(declared)) != len(declared)
        or len(set(actual)) != len(actual)
        or set(declared) - set(actual) != {MISSING} | set(retired)
        or set(actual) - set(declared)
    ):
        raise ValueError("route drift or stale incident exception")


def restored(current, historical):
    """Put the retired rows back as the snapshot has them.

    A retired operation that is registered again fails here. Every other
    difference from the snapshot still fails in the caller's comparison.
    """
    old = {tuple(r[k] for k in KEYS): r for r in historical["operations"]}
    rows = []
    for row in current["operations"]:
        key = tuple(row[k] for k in KEYS)
        if key in RETIRED:
            if row["group"] != "absent" or row["success"] != "" or key not in old:
                raise ValueError("retired operation is registered: " + key[2])
            row = dict(row, group=old[key]["group"], success=old[key]["success"])
        rows.append(row)
    return dict(current, operations=rows)


def mount_sources(root=Path(".")):
    # Include new registration files, even when they use a different helper
    # or syntax than the operation metadata extractor below.
    for package in ("cmd/server", "cmd/control", "internal/transport", "internal/workload"):
        for path in (root / package).glob("*.go"):
            if not path.name.endswith("_test.go"):
                yield path.relative_to(root).as_posix()


def route_calls(text):
    calls = re.findall(r'route\("(\w+)", "([^"]+)", "(\w+)"(?:, (\d+))?\)', text)
    # Every helper reference must be its definition or a parsed literal
    # call. An alias would hide registrations even after refreshing pins.
    references = re.findall(r"\broute\b(?!\s*:=\s*func\b)", text)
    if len(calls) != len(references):
        raise ValueError("review required: nonliteral or unrecognized route registration")
    return calls


def inventory():
    api = json.loads(Path("contracts/openapi.json").read_bytes())
    server = Path("internal/transport/mounts.go").read_text()
    prefixes = json.loads(
        "[" + re.search(r"for _, prefix := range \[\]string\{(.*?)\}", server)[1] + "]"
    )
    routes = []
    for src, group in [
        ("http", "execution"),
        ("access", "identity"),
        ("agents", "agent"),
        ("signals", "shipment"),
    ]:
        text = Path(
            "examples/shipment/handler.go" if group == "shipment"
            else f"internal/transport/{src}.go"
        ).read_text()
        for verb, path, op, status in route_calls(text):
            if not status:
                created = re.search(r"case ([^\n]+):\s+w.WriteHeader\(201\)", text)[1]
                status = "201" if '"' + op + '"' in created else "200"
            routes.append((verb, PREFIX + path, op, group, status))
        if group == "agent":
            # ADR 007 retired the agent routes. A handler that comes back is
            # found here and then fails the comparison below.
            mounted = re.search(r"for path, op := range map\[string\]string\{(.*?)\}", text)
            for path, op in re.findall(r'"(\w+)": "(\w+)"', mounted[1] if mounted else ""):
                routes.append(("POST", PREFIX + "agent/" + path, op, group, "200"))
        if group == "shipment":
            path = re.search(
                r'mux.Handle\("POST (.*?)", shipment', server
            )[1]
            routes.append(
                (
                    "POST",
                    path,
                    re.search(r'registry.Decode\("(\w+)"', text)[1],
                    group,
                    re.search(r"WriteHeader\((\d+)\)", text)[1],
                )
            )
    # This opt-in extension has a separate wire contract. Require exactly
    # one registration before checking the immutable legacy inventory.
    versions = ("POST", PREFIX + "drafts/{id}/versions", "workflowVersions", "identity", "200")
    if routes.count(versions) != 1:
        raise ValueError("workflowVersions registration drift")
    routes.remove(versions)
    packs = ("POST", PREFIX + "registry/packs", "managePacks", "identity", "200")
    if routes.count(packs) != 1:
        raise ValueError("managePacks registration drift")
    routes.remove(packs)
    recovery = ("POST", PREFIX + "registry/runs/{id}/recovery", "recoverWorkflow", "identity", "200")
    if routes.count(recovery) != 1:
        raise ValueError("recoverWorkflow registration drift")
    routes.remove(recovery)
    incidents = ("POST", PREFIX + "registry/incidents", "reviewIncidents", "identity", "200")
    if routes.count(incidents) != 1:
        raise ValueError("reviewIncidents registration drift")
    routes.remove(incidents)
    effects = ("POST", PREFIX + "registry/effects", "reviewEffects", "identity", "200")
    if routes.count(effects) != 1:
        raise ValueError("reviewEffects registration drift")
    routes.remove(effects)
    rows = []
    for path, item in sorted(api["paths"].items()):
        for method, op in sorted(item.items()):
            if method == "parameters":
                continue
            key = (method.upper(), path, op["operationId"])
            group, status = next(
                (r[3:] for r in routes if r[:3] == key), ("absent", "")
            )
            headers = [
                x["name"]
                for x in op.get("parameters", [])
                if x.get("in") == "header" and x.get("required")
            ]
            if status and (
                status not in op["responses"]
                or (method == "post") != ("Idempotency-Key" in headers)
            ):
                raise ValueError(key)
            rows.append(
                dict(
                    method=key[0],
                    path=path,
                    operation=key[2],
                    group=group,
                    security=op.get("security", api["security"]),
                    headers=headers,
                    request=fingerprint(op["requestBody"])
                    if "requestBody" in op
                    else None,
                    responses={k: fingerprint(v) for k, v in op["responses"].items()},
                    error="default" if "default" in op["responses"] else "undocumented",
                    success=status,
                )
            )
    compare(
        [(r["method"], r["path"], r["operation"]) for r in rows],
        [r[:3] for r in routes],
        RETIRED,
    )
    sources = [
        "design/phase2/routes.json",
        "examples/shipment/handler.go",
        "examples/newchat/card.go",
        "examples/erp/fixture.go",
        "examples/procurement/purchase.go",
        "examples/procurement/recommend.go",
        "internal/registry/wire.go",
        "contracts/workflow-versions.schema.json",
        "contracts/pack-lifecycle.schema.json",
        "contracts/workflow-recovery.schema.json",
        "internal/compiler/continuity.go",
        "internal/kernel/continuity.go",
        "internal/kernel/reducer.go",
        "internal/store/continuity.go",
        "internal/store/chain.go",
        "internal/store/frame.go",
        "internal/store/frame_hash.go",
        "internal/store/pages.go",
        "internal/store/dense.go",
        "internal/store/live.go",
        "internal/store/stream.go",
        "internal/store/workflow.go",
        "internal/store/actions.go",
        "internal/retention/job.go",
        "cmd/chain-maintainer/main.go",
        "internal/store/recovery.go",
        "internal/store/review_flow.go",
        "internal/store/batches.go",
        "internal/store/operator.go",
        "internal/store/upgrade.go",
        "internal/store/auto_upgrade.go",
        "internal/transport/upgrade_runner.go",
        "internal/store/lifecycle.go",
        "internal/store/compensation.go",
        "internal/store/stack.go",
        "internal/compiler/parallel.go",
        "internal/store/leases.go",
        "internal/store/signals.go",
        "internal/store/timers.go",
        "contracts/workflow-incidents.schema.json",
        "contracts/workflow-effects.schema.json",
        "contracts/workflow-dataflow.schema.json",
        "contracts/workflow-control.schema.json",
        "internal/compiler/composition.go",
        "internal/kernel/composition.go",
        "internal/store/composition.go",
        "internal/store/barrier.go",
        "internal/store/children.go",
        "internal/store/restart.go",
        "internal/compiler/control.go",
        "internal/control/expression.go",
        "internal/kernel/control.go",
        "internal/store/persist.go",
        "internal/store/effect_series.go",
        "internal/bpm/effect_review.go",
        "sdk/go/effect/provider.go",
        "examples/reservation/fixture.go",
        "examples/reservation/cmd/main.go",
        "migrations/019_effect_series.sql",
        "migrations/020_effect_approval.sql",
        "migrations/021_pack_permit.sql",
        "migrations/022_pack_publisher.sql",
        "migrations/023_triggers.sql",
        "migrations/024_trigger_events.sql",
        "migrations/025_trigger_governance.sql",
        "migrations/026_distributed.sql",
        "migrations/027_handoff.sql",
        "migrations/028_dataflow.sql",
        "migrations/029_chain.sql",
        "migrations/030_dense.sql",
        "migrations/031_live.sql",
        "migrations/032_closed.sql",
        "migrations/033_upgrade.sql",
        "migrations/034_auto_upgrade.sql",
        "migrations/035_traffic.sql",
        "migrations/036_ledger.sql",
        "migrations/037_runtime_sessions.sql",
        "migrations/038_runtime_takeover.sql",
        "migrations/039_wait_reply.sql",
        "migrations/040_incident_close.sql",
        "internal/store/runtime.go",
        "contracts/traffic-start.schema.json",
        "internal/compiler/pair043.go",
        "internal/compiler/suffix043.go",
        "internal/store/traffic.go",
        "internal/transport/traffic.go",
        "internal/compiler/dataflow.go",
        "internal/compiler/extended.go",
        "internal/graph/node.go",
        "internal/store/dataflow.go",
        "internal/transport/dataflow.go",
        "deploy/flow-object-gc.sql",
        "internal/registry/extension.go",
        "internal/registry/catalog.go",
        "sdk/go/pack/shape.go",
        "sdk/go/pack/pack.go",
        "sdk/go/dataflow.go",
        "sdk/go/worker.go",
        "deploy/recovery-witness.sql",
        "internal/store/witness.go",
        "internal/store/operations.go",
        "internal/store/identity.go",
        "internal/store/pack_lifecycle.go",
        "internal/blob/s3.go",
        "internal/store/inventory.go",
        "internal/transport/inventory.go",
        "cmd/checkpoint/main.go",
        "internal/store/trigger_governance.go",
        "internal/transport/trigger_keys.go",
        "internal/store/trigger_control.go",
        "internal/store/dependencies.go",
        "internal/store/scheduler_binding.go",
        "internal/store/triggers.go",
        "internal/store/fleet.go",
        "internal/store/checkpoint.go",
        "sdk/go/trigger/drain.go",
        "internal/store/trigger_schedule.go",
        "internal/store/store.go",
        "internal/compiler/compiler.go",
        "sdk/go/trigger/event.go",
        "deploy/pack-publisher.sql",
        "deploy/pack-registrar.sql",
        "sdk/go/pack/build.go",
        "sdk/go/pack/release.go",
        "internal/packrunner/docker.go",
        "internal/store/pack_permit.go",
        "internal/domainpack/bundle.go",
        "cmd/pack-worker/main.go",
        "cmd/pack-worker/supervise.go",
        "deploy/pack-permit.sql",
        "deploy/effect-custodian.sql",
        "deploy/effect-evidence.sql",
        "internal/bpm/incidents.go",
        "internal/bpm/reconciliation.go",
        "internal/bpm/bpm.go",
        "internal/store/module.go",
        "internal/store/replies.go",
        "internal/transport/replies.go",
        "internal/compiler/reply.go",
        "contracts/workflow-reply.schema.json",
        "internal/store/reconciliation.go",
        "internal/store/purchase.go",
        "examples/procurement/storage/adapter.go",
        "examples/procurement/storage/agent_case.go",
        "examples/procurement/storage/effect_task.go",
        "examples/procurement/storage/effects.go",
        "examples/procurement/storage/purchase.go",
        "examples/procurement/storage/recovery.go",
        "examples/procurement/pack/agents.go",
        "internal/domainpack/agents.go",
        "internal/registry/agents.go",
        "contracts/openapi.json",
    ] + list(mount_sources())
    return dict(
        status="FAIL",
        prefixes=prefixes,
        operations=rows,
        reviewed={p: sha(Path(p).read_bytes()) for p in sources},
    )


def supported_api(source, profile, rows):
    """Derive a client document without changing the legacy reader or its inputs.

    rows are the registrations that the document must match: the current
    tree for the supported profile, the route snapshot for the historical one.
    """
    name = profile.get("profile")
    version, retired = {SUPPORTED: ("4.0.0", RETIRED), HISTORICAL: ("2.0.0", ())}.get(name, ("", ()))
    if (
        not version
        or profile["version"] != version
        or profile["sourceSHA256"] != sha(source)
        or profile["deprecated"] != [dict(zip(KEYS, MISSING))]
        or profile.get("retired", []) != [dict(zip(KEYS, r)) for r in retired]
    ):
        raise ValueError("unsupported profile or stale deprecation")

    api = json.loads(source)
    for method, path, operation in (MISSING, *retired):
        item = api["paths"].get(path, {})
        if list(item) != [method.lower()] or item[method.lower()]["operationId"] != operation:
            raise ValueError("stale deprecation")
        del api["paths"][path]
    api["info"]["version"] = profile["version"]
    api["info"]["title"] += " (supported legacy fixture)"
    api["x-tessora-profile"] = name
    # The legacy document omits the namespace parameter on templated paths.
    # Declare it in the derived document without changing operation bodies.
    declared = []
    for path, item in api["paths"].items():
        for method, op in item.items():
            declared.append((method.upper(), path, op["operationId"]))
        item["parameters"] = [
            {
                "name": "namespace",
                "in": "path",
                "required": True,
                "schema": {"type": "string", "minLength": 1},
            }
        ]

    registered = [r for r in rows if r["group"] != "absent"]
    actual = [(r["method"], r["path"], r["operation"]) for r in registered]
    groups = {
        group: sorted(r["operation"] for r in registered if r["group"] == group)
        for group in {r["group"] for r in registered}
    }
    if (
        len(declared) != 43 - len(retired)
        or len({op for _, _, op in declared}) != len(declared)
        or sorted(actual) != sorted(declared)
        or groups != profile["groups"]
    ):
        raise ValueError("supported route or composition drift")
    return json.dumps(api, indent=2, sort_keys=True) + "\n"


def verified_client(rows, name=SUPPORTED):
    source = Path("contracts/openapi.json").read_bytes()
    if name not in (SUPPORTED, HISTORICAL):
        raise ValueError("unsupported profile or stale deprecation")
    path, client = PROFILE, CLIENT
    if name != SUPPORTED:
        path = Path("profiles") / (name + ".json")
        client = path.with_suffix(".openapi.json")
    profile = json.loads(path.read_bytes())
    if profile.get("profile") != name:
        raise ValueError("unsupported profile or stale deprecation")
    expected = supported_api(source, profile, rows).encode()
    try:
        actual = client.read_bytes()
    except FileNotFoundError as exc:
        raise ValueError(f"missing supported client document: {client}") from exc
    if actual != expected:
        raise ValueError(f"supported client document drift: {client}")
    return expected


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--write", action="store_true")
    parser.add_argument("--known", action="store_true")
    parser.add_argument("--profile", choices=[SUPPORTED, HISTORICAL])
    parser.add_argument("--export-openapi", type=Path, metavar="NEW_FILE")
    args = parser.parse_args()
    if args.profile and (args.known or args.write):
        parser.error("profile verification cannot use a historical exception or refresh pins")
    if args.export_openapi and not args.profile:
        parser.error("--export-openapi requires an explicit profile")
    files = subprocess.check_output(
        ["git", "ls-tree", "-r", "--name-only", BASE], text=True
    ).splitlines()
    # Preserve the original reviewed file hashes alongside its route contract.
    # Compare current source pins independently after moving example adapters.
    current = inventory()
    reviewed = current.pop("reviewed")
    raw = (OUT / "routes.json").read_bytes()
    if sha(raw) != "ede84da58a7baa26ad732512016aa78f3bb24f0ebf56c8b9ccc618a1739149a5":
        raise ValueError("historical route snapshot changed")
    historical = json.loads(raw)
    historical.pop("reviewed")
    if restored(current, historical) != historical:
        raise ValueError("review required: route contract changed")
    pins = Path("design/phase2/reviewed.json")
    content = json.dumps(reviewed, indent=2, sort_keys=True) + "\n"
    if args.write:
        pins.write_text(content)
    elif pins.read_text() != content:
        raise ValueError("review required: " + str(pins))
    reports = {}
    for kind in ("source", "contracts"):
        reports[kind + ".sha256"] = "".join(
            sha(subprocess.check_output(["git", "show", BASE + ":" + p]))
            + "  "
            + p
            + "\n"
            for p in files
            if kind == "source" or p.startswith("contracts/")
        )
    for name, content in reports.items():
        if args.write:
            (OUT / name).write_text(content)
        elif (OUT / name).read_text() != content:
            raise ValueError("review required: " + name)
    if args.profile:
        past = args.profile == HISTORICAL
        document = verified_client((historical if past else current)["operations"], args.profile)
        if args.export_openapi:
            try:
                with args.export_openapi.open("xb") as out:
                    out.write(document)
            except FileExistsError:
                parser.error("refusing to overwrite an existing OpenAPI document")
        if past:
            print("PASS", HISTORICAL, "43/43 in the historical route snapshot, OpenAPI SHA-256",
                  sha(document))
            print("History only. The current tree mounts 39 of these operations. See ADR 007.")
            return 0
        print("PASS", SUPPORTED, "39/39 registered in full fixture, OpenAPI SHA-256",
              sha(document))
        print("Legacy 1.0.0 remains 39/44. resolveIncident deprecated, four worker operations retired, none mounted.")
        return 0
    print(
        "FAIL resolveIncident absent. See routes.json for security and error exceptions."
    )
    return 0 if args.known else 1


if __name__ == "__main__":
    raise SystemExit(main())
