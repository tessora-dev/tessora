"""Offline invariants on the rendered staging resources. No cluster access."""
import re
import subprocess
import sys
import yaml

raw = subprocess.check_output(["kubectl", "kustomize", "deploy/kubernetes"]).decode()
if len(sys.argv) == 3:
    for role, image in zip(("control", "worker"), sys.argv[1:]):
        if not re.fullmatch(r"[a-z0-9][a-z0-9./:_-]*/[a-z0-9._-]+@sha256:[a-f0-9]{64}", image):
            sys.exit("expected a registry path and immutable SHA256 digest")
        raw = raw.replace("registry.invalid/tessora/" + role + ":unbound", image)
    if "registry.invalid" in raw:
        sys.exit("unbound release")
elif len(sys.argv) != 1:
    sys.exit("provide both control and worker digests, or neither for offline tests")
objects = list(yaml.safe_load_all(raw))
resources = {(o["kind"], o["metadata"]["name"]): o for o in objects}
assert len(objects) == len(resources)
assert all(o["metadata"]["namespace"] == "tessora" and o["kind"] != "Secret" for o in objects)
accounts = set()
for (kind, name), o in resources.items():
    if kind not in {"Job", "Deployment"}:
        continue
    pod = o["spec"]["template"]
    spec = pod["spec"]
    sa = spec["serviceAccountName"]
    assert sa not in accounts
    accounts.add(sa)
    assert resources["ServiceAccount", sa]["automountServiceAccountToken"] is False
    assert spec["automountServiceAccountToken"] is False
    assert spec["securityContext"]["runAsNonRoot"]
    assert len(spec["volumes"]) == 1
    assert spec["volumes"][0]["secret"]["secretName"] == sa + "-identity"
    (container,) = spec["containers"]
    assert container["securityContext"]["capabilities"]["drop"] == ["ALL"]
    assert container["securityContext"]["readOnlyRootFilesystem"]
    assert container["securityContext"]["allowPrivilegeEscalation"] is False
    assert container["volumeMounts"][0]["readOnly"]
    assert set(container["resources"]) == {"requests", "limits"}
    if kind == "Job":
        assert container["args"] == [sa]
        if sa == "canary":
            assert o["spec"]["suspend"] is True
            assert "database" not in pod["metadata"]["labels"]
        continue
    assert name == sa
    assert spec["topologySpreadConstraints"][0]["minDomains"] >= 2
    assert spec["terminationGracePeriodSeconds"] >= 50
    for probe, action in [("readinessProbe", "ready"), ("livenessProbe", "live")]:
        assert container[probe]["exec"]["command"][-1] == action
    if name.startswith("worker-"):
        assert "database" not in pod["metadata"]["labels"]
        assert "postgres" not in str(spec).lower()
        assert resources["ScaledObject", name]["spec"]["maxReplicaCount"] == 2
    else:
        assert o["spec"]["replicas"] == 2
        assert resources["PodDisruptionBudget", name]["spec"]["minAvailable"] == 1
assert accounts == {"api", "canary", "scheduler", "dispatcher", "migration", "worker-echo", "worker-length"}
assert resources["NetworkPolicy", "default-deny"]["spec"]["podSelector"] == {}
assert resources["Service", "api"]["spec"].get("type", "ClusterIP") == "ClusterIP"
if len(sys.argv) == 3:
    print(raw, end="")
else:
    print(f"verified {len(objects)} staging resources and {len(accounts)} separate identities offline")
