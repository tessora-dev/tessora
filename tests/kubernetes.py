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
# Tenant and namespace come from one object. No workload carries its own copy.
cell = resources["ConfigMap", "cell"]["data"]
assert {"TESSORA_TENANT", "TESSORA_NAMESPACE"} <= set(cell)
assert all(k.startswith("TESSORA_") and isinstance(v, str) and v for k, v in cell.items())
optional = {"api": {"pack": "configMap", "oidc": "secret"}, "scheduler": {"pack": "configMap"}, "dispatcher": {"pack": "configMap"}}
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
    assert spec["volumes"][0]["secret"]["secretName"] == sa + "-identity"
    # A Pack release and the OIDC client are optional, and only on control roles.
    extra = {v["name"]: v for v in spec["volumes"][1:]}
    assert len(extra) == len(spec["volumes"]) - 1 and set(extra) == set(optional.get(sa, {}))
    for volume, source in optional.get(sa, {}).items():
        assert set(extra[volume]) == {"name", source} and extra[volume][source]["optional"] is True
    (container,) = spec["containers"]
    assert container["envFrom"] == [{"configMapRef": {"name": "cell"}}]
    assert not any(e["name"].startswith("TESSORA_") for e in container.get("env", []))
    assert [m["name"] for m in container["volumeMounts"]] == [v["name"] for v in spec["volumes"]]
    assert all(m["readOnly"] is True for m in container["volumeMounts"])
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
assert {p["name"]: p["port"] for p in resources["Service", "api"]["spec"]["ports"]} == {"https": 8443, "operator": 8444}
# Workloads reach 8443 with a certificate. Only the gateway reaches the member listener.
assert resources["NetworkPolicy", "api"]["spec"]["ingress"] == [{"from": [{"podSelector": {"matchLabels": {"api-client": "allowed"}}}], "ports": [{"port": 8443}]}]
# A worker reaches the Controller over NATS alone, so no worker pod is admitted to the API.
assert not [name for (kind, name), o in resources.items() if kind == "Deployment" and name.startswith("worker-")
            and "api-client" in o["spec"]["template"]["metadata"]["labels"]]
assert sum(kind == "Deployment" and name.startswith("worker-") for kind, name in resources) == 2
assert resources["NetworkPolicy", "operator"]["spec"]["ingress"] == [{"from": [{"podSelector": {"matchLabels": {"operator-gateway": "allowed"}}}], "ports": [{"port": 8444}]}]
if len(sys.argv) == 3:
    print(raw, end="")
else:
    print(f"verified {len(objects)} staging resources and {len(accounts)} separate identities offline")
