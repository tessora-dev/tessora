"""Disposable K3s nodes on one host. Never use an existing kubeconfig."""

import contextlib
import json
import os
import secrets
import subprocess as sp
import tempfile
import time
from pathlib import Path

import drill as d
import yaml

IMAGE = "rancher/k3s@sha256:d7119ab9e0054692a86a8eda454f2d3370dafc1c3a96b3ace5c5599f0c1e9f15"  # v1.33.6-k3s1
ZONE = "topology.kubernetes.io/zone"


@contextlib.contextmanager
def cluster(tmp):
    if d.run("docker", "context", "show") != "orbstack":
        raise RuntimeError("requires local OrbStack")
    images = [d.NATS, "tessora-staging-control:drill", "tessora-staging-worker:drill"]
    for image in [*images, d.PG]:
        print(image, d.run("docker", "image", "inspect", "--format", "{{.Id}}", image))
    prefix = "tessora-" + secrets.token_hex(5)
    network = d.run("docker", "network", "create", prefix)
    ids = {}
    token = secrets.token_hex(32)
    previous = d.K
    try:
        for z in "cab":
            name = prefix + "-" + z
            args = [
                "docker",
                "run",
                "-d",
                "--privileged",
                "--network",
                network,
                "--hostname",
                name,
                "--name",
                name,
                "--tmpfs",
                "/run",
                "--tmpfs",
                "/var/run",
                "--tmpfs",
                "/var/lib/rancher/k3s/agent/containerd:exec,size=1500m",
                "-e",
                "K3S_TOKEN",
            ]
            if z == "c":
                args += [
                    "-p",
                    "127.0.0.1::6443",
                    IMAGE,
                    "server",
                    "--disable=traefik,servicelb,metrics-server",
                    "--disable-cloud-controller",
                ]
            else:
                args += [IMAGE, "agent", "--server", "https://" + prefix + "-c:6443"]
            args += ["--node-label=" + ZONE + "=" + z]
            ids[z] = sp.check_output(
                args, env={**os.environ, "K3S_TOKEN": token}, text=True, timeout=90
            ).strip()
        print("created", prefix, flush=True)
        cfg = Path(tmp) / "config"
        port = d.run("docker", "port", ids["c"], "6443/tcp").split(":")[-1]
        d.K = ["kubectl", "--kubeconfig=" + str(cfg), "--request-timeout=100s"]

        def connected():
            try:
                config = yaml.safe_load(
                    d.run(
                        "docker", "exec", ids["c"], "cat", "/etc/rancher/k3s/k3s.yaml"
                    )
                )
                config["clusters"][0]["cluster"]["server"] = "https://127.0.0.1:" + port
                cfg.write_text(yaml.safe_dump(config))
                return d.run(*d.K, "get", "--raw=/readyz") == "ok"
            except sp.CalledProcessError:
                return False

        d.wait("cluster API", connected, 70)

        def ready():
            nodes = json.loads(d.run(*d.K, "get", "nodes", "-ojson"))["items"]
            return len(nodes) == 3 and all(
                any(
                    c["type"] == "Ready" and c["status"] == "True"
                    for c in n["status"]["conditions"]
                )
                for n in nodes
            )

        d.wait("nodes ready", ready, 100)
        print(d.run(*d.K, "get", "nodes", "-L", ZONE))
        for z, cid in ids.items():
            selected = images if z == "c" else [*images, d.PG]
            with sp.Popen(["docker", "save", *selected], stdout=sp.PIPE) as archive:
                sp.run(
                    ["docker", "exec", "-i", cid, "ctr", "images", "import", "-"],
                    stdin=archive.stdout,
                    check=True,
                    timeout=120,
                    stdout=sp.DEVNULL,
                )
                if archive.wait(timeout=10):
                    raise RuntimeError("image export failed")
            print("loaded", z)
        yield prefix, ids
    except Exception:
        if d.K is not previous:
            sp.run([*d.K, "get", "pods", "-A", "-owide"], timeout=20, check=False)

        raise
    finally:
        d.K = previous
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(d.run, "docker", "network", "rm", network)
            for cid in ids.values():
                cleanup.callback(d.run, "docker", "rm", "-fv", cid)
        print("removed", prefix)


def placement(prefix):
    def nodes(ns, app):
        pods = json.loads(d.k(ns, "get", "pods", "-l", "app=" + app, "-ojson"))["items"]
        return sorted(
            p["spec"]["nodeName"]
            for p in pods
            if "deletionTimestamp" not in p["metadata"]
        )

    for app in ["api", "scheduler", "dispatcher", "nats"]:
        actual = nodes(d.D if app == "nats" else d.T, app)
        print(app, actual)
        assert actual == [
            prefix + "-" + z
            for z in ("abc" if app == "nats" else "bc" if app == "dispatcher" else "ab")
        ]
    for role, z in [("primary", "a"), ("standby", "b")]:
        assert (
            d.k(d.D, "get", "pod/" + role + "-0", "-ojsonpath={.spec.nodeName}")
            == prefix + "-" + z
        )


def stage(tmp, prefix, ids):
    for ns in [d.D, d.T]:
        d.run(*d.K, "create", "namespace", ns)
    for name in ["coredns", "local-path-provisioner"]:
        d.k(
            "kube-system",
            "patch",
            "deployment/" + name,
            "--type=merge",
            "-p",
            json.dumps({"spec": {"template": {"spec": {"nodeSelector": {ZONE: "c"}}}}}),
        )
        d.k("kube-system", "rollout", "status", "deployment/" + name, "--timeout=75s")
    docs = d.render(zones=True)
    for doc in docs:
        if doc["kind"] not in ["Deployment", "Job"]:
            continue
        pod = doc["spec"]["template"]["spec"]
        if doc["kind"] == "Job":
            pod["nodeSelector"] = {ZONE: "c"}
        else:
            values = list(
                "ab" if doc["metadata"]["name"] in ["api", "scheduler"] else "bc"
            )
            pod["affinity"] = {
                "nodeAffinity": {
                    "requiredDuringSchedulingIgnoredDuringExecution": {
                        "nodeSelectorTerms": [
                            {
                                "matchExpressions": [
                                    {"key": ZONE, "operator": "In", "values": values}
                                ]
                            }
                        ]
                    }
                }
            }
    d.credentials(
        tmp,
        [doc["metadata"]["name"] for doc in docs if doc["kind"] == "ServiceAccount"],
    )
    d.brokers(zones=True)
    d.database(zones=True)
    with d.admin(tmp) as cli:
        d.streams(cli, tmp)
    canary = d.deploy(docs)
    placement(prefix)

    def lose_node():
        # Fence the whole agent container and its pod processes before promotion.
        node = prefix + "-a"
        cid = ids["a"]
        assert (
            d.run("docker", "inspect", "--format", "{{.Config.Hostname}}", cid) == node
        )
        assert d.k(d.D, "get", "pod/primary-0", "-ojsonpath={.spec.nodeName}") == node
        print("killing primary node", node)
        d.run("docker", "kill", cid)
        state = json.loads(
            d.run("docker", "inspect", "--format", "{{json .State}}", cid)
        )
        if state["Running"] or state["Pid"] or state["Status"] != "exited":
            raise RuntimeError("old primary not fenced")
        # Explicit node removal models operator intervention. Endpoints converge asynchronously.
        d.run(*d.K, "delete", "node", node, "--wait=false")
        d.k(d.D, "scale", "statefulset/primary", "--replicas=0")
        print("agent fenced and removed")

    started = time.monotonic()
    d.exercise(tmp, canary, lose_node)
    assert (
        d.run("docker", "inspect", "--format", "{{.State.Status}}", ids["a"])
        == "exited"
    )

    def routed(ns, service, expected):
        slices = json.loads(
            d.k(
                ns,
                "get",
                "endpointslices",
                "-l",
                "kubernetes.io/service-name=" + service,
                "-ojson",
            )
        )["items"]
        nodes = sorted(
            ep["nodeName"]
            for item in slices
            for ep in item.get("endpoints", [])
            if ep["conditions"].get("ready")
        )
        return nodes == [prefix + "-" + z for z in expected]

    d.wait(
        "surviving service endpoints",
        lambda: (
            routed(d.T, "api", "b")
            and routed(d.D, "postgres", "b")
            and routed(d.D, "nats", "bc")
        ),
    )
    brokers = json.loads(d.k(d.D, "get", "pods", "-l", "app=nats", "-ojson"))["items"]
    peers = [
        pod["metadata"]["name"]
        for pod in brokers
        if pod["spec"].get("nodeName") in (prefix + "-b", prefix + "-c")
    ]
    assert len(peers) == 2
    with d.admin(tmp, peers[0]) as cli:
        for name in ["WORK", "RESULTS"]:
            info = json.loads(d.run(*cli, "stream", "info", name, "-j"))
            group = info["cluster"]
            assert group["leader"] in peers
            assert any(
                r["name"] in peers and r.get("current") for r in group["replicas"]
            )
            if name == "WORK":
                assert info["state"]["messages"] == 0
            print(name, "surviving quorum", group["leader"], peers)
    print("PASS zonal simulation", round(time.monotonic() - started, 3))


def main():
    if not __debug__:
        raise RuntimeError("assertions required")
    with tempfile.TemporaryDirectory() as tmp, cluster(tmp) as (prefix, ids):
        stage(tmp, prefix, ids)


if __name__ == "__main__":
    main()
