"""Build deterministic offline arm64 OCI layouts. No pull, push or deploy."""
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[2]
MEDIA = "application/vnd.oci.image."


def encode(value):
    return json.dumps(value, separators=(",", ":"), sort_keys=True).encode()


def put(base, kind, data):
    digest = hashlib.sha256(data).hexdigest()
    (base / "blobs" / "sha256" / digest).write_bytes(data)
    return {"mediaType": MEDIA + kind, "digest": "sha256:" + digest, "size": len(data)}


def build(base, name):
    (base / "blobs" / "sha256").mkdir(parents=True)
    entry = "worker-bin" if name == "worker" else "control"
    files = {}
    with tempfile.TemporaryDirectory() as tmp:
        for binary in ([name] if name == "worker" else [name, "demo"]):
            path = Path(tmp) / binary
            subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
                            "-o", path, "./cmd/" + binary], cwd=ROOT, check=True,
                           env=dict(os.environ, GOOS="linux", GOARCH="arm64",
                                    CGO_ENABLED="0", GOWORK="off", GOPROXY="off"))
            files[entry if binary == name else binary] = (path.read_bytes(), 0o555)
    if name == "control":
        for file in ("examples/fork.yaml", "migrations/010_operations.sql", "migrations/011_links.sql", "migrations/012_reader_retry.sql", "migrations/013_workflow_versions.sql", "migrations/014_pack_lifecycle.sql", "migrations/015_reliability.sql", "migrations/016_sweep_cleanup.sql", "migrations/017_retry_policy.sql", "migrations/018_incident_review.sql", "migrations/019_effect_series.sql", "migrations/020_effect_approval.sql", "migrations/021_pack_permit.sql", "migrations/022_pack_publisher.sql", "migrations/023_triggers.sql", "migrations/024_trigger_events.sql", "migrations/025_trigger_governance.sql", "migrations/026_distributed.sql", "migrations/027_handoff.sql", "migrations/028_dataflow.sql", "migrations/029_chain.sql", "migrations/030_dense.sql", "migrations/031_live.sql", "migrations/032_closed.sql", "migrations/033_upgrade.sql", "migrations/034_auto_upgrade.sql", "migrations/035_traffic.sql"):
            files[file.removeprefix("examples/")] = ((ROOT / file).read_bytes(), 0o444)
    layer = io.BytesIO()
    with tarfile.open(mode="w", fileobj=layer, format=tarfile.USTAR_FORMAT) as archive:
        for key, (data, mode) in sorted(files.items()):
            item = tarfile.TarInfo(key)
            item.mode, item.size = mode, len(data)
            archive.addfile(item, io.BytesIO(data))
    blob = put(base, "layer.v1.tar", layer.getvalue())
    config = put(base, "config.v1+json", encode({
        "architecture": "arm64", "os": "linux",
        "config": {"User": "65532", "Entrypoint": ["/" + entry]},
        "rootfs": {"type": "layers", "diff_ids": [blob["digest"]]},
    }))
    manifest = put(base, "manifest.v1+json", encode({
        "schemaVersion": 2, "mediaType": MEDIA + "manifest.v1+json",
        "config": config, "layers": [blob],
    }))
    (base / "oci-layout").write_bytes(encode({"imageLayoutVersion": "1.0.0"}))
    (base / "index.json").write_bytes(encode({"schemaVersion": 2, "manifests": [manifest]}))
    print(name, manifest["digest"], flush=True)
    return manifest["digest"]


if __name__ == "__main__":
    output = Path(sys.argv[1])
    output.mkdir(exist_ok=False)
    for component in ("control", "worker"):
        pin = build(output / component, component)
        if "--check" in sys.argv:
            manifest = Path(__file__).with_name("kustomization.yaml").read_text()
            if f"name: registry.invalid/tessora/{component}\n    digest: {pin}\n" not in manifest:
                raise SystemExit("overlay digest mismatch")
