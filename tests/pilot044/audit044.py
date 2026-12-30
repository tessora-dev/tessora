"""Compare the pilot client's observations with the two scoped SQL censuses."""
import json
import sys
from pathlib import Path

from reconcile044 import REQUIRED_TENANTS, ReconciliationError, parse_json, reconcile


def audit(report, snapshots, batch, rounds):
    summary = reconcile(report)
    if set(snapshots) != REQUIRED_TENANTS:
        raise ReconciliationError("missing database snapshot")
    for tenant in sorted(REQUIRED_TENANTS):
        rows = report[tenant]
        observed = snapshots[tenant]
        expected = {r["root"]: {k: v for k, v in r.items() if k != "latency_ms"} for r in rows}
        if not isinstance(observed, list) or len(observed) != len(expected):
            raise ReconciliationError(f"{tenant}: database root count mismatch")
        for record in observed:
            if not isinstance(record, dict) or not isinstance(record.get("root"), str):
                raise ReconciliationError(f"{tenant}: invalid database record")
            original = expected.pop(record["root"], None)
            if json.dumps(record, sort_keys=True) != json.dumps(original, sort_keys=True):
                raise ReconciliationError(f"{tenant}: database evidence differs for {record['root']}")
        reviews = sum(r["kind"] == "review" for r in rows)
        if reviews != rounds or len(rows) - reviews != batch * rounds + 2:
            raise ReconciliationError(f"{tenant}: unexpected admission count")
        if not 2 <= sum(r["migrated"] for r in rows) <= batch:
            raise ReconciliationError(f"{tenant}: unexpected migration count")
        for r in rows:
            review = r["kind"] == "review"
            if (review and r["migrated"]) or r["results"] != (1 if review else 3):
                raise ReconciliationError(f"{tenant}: unexpected work for {r['root']}")
        summary["tenants"][tenant].update(
            attempts=sum(r["attempts"] for r in rows), outputs=sum(r["results"] for r in rows),
            receipts=sum(r["receipts"] for r in observed),
            completed=sum(r["status"] == "COMPLETED" for r in observed),
            in_flight=sum(r["status"] in ("RUNNING", "WAITING") for r in observed),
            incidents=sum(r["status"] == "INCIDENT" for r in observed),
            unmatched=len(expected))
    summary["database_verified"] = True
    return summary


def main(path, batch, rounds):
    report = parse_json(Path(path).read_text(encoding="utf-8"))
    snapshots = {t: parse_json(Path(f"{path}.{t}.json").read_text(encoding="utf-8"))
                 for t in REQUIRED_TENANTS}
    print(json.dumps(audit(report, snapshots, int(batch), int(rounds)), indent=2, sort_keys=True))


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except (OSError, ValueError, ReconciliationError) as exc:
        sys.exit(f"FAIL: {exc}")
