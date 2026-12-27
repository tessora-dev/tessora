"""Synthetic two-host failover. Only the disposable remote namespace is writable."""

import base64
import contextlib
import ipaddress
import json
import re
import secrets
import shlex
import socket
import subprocess as sp
import tempfile
from pathlib import Path

import drill as d

SSH = ["ssh", "-oBatchMode=yes", "-oConnectTimeout=10", "friday"]
SOCAT = "alpine/socat@sha256:2443f596b9f49110a2c7de7d55cf64f5398caa1943b9552ff11469afab3137ed"


class Friday:
    def __init__(self, stack):
        self.ns = "tessora-drill-" + secrets.token_hex(6)
        self.stack = stack
        self.tunnels = []

    def cmd(self, *args):
        return [
            *SSH,
            shlex.join(
                [
                    "kubectl",
                    "--context=default",
                    "--request-timeout=110s",
                    "-n",
                    self.ns,
                    *args,
                ]
            ),
        ]

    def k(self, *args, data=None):
        return d.run(*self.cmd(*args), data=data)

    def create(self, obj):
        self.k("create", "-f", "-", data=json.dumps(obj))

    def ready(self):
        node = json.loads(self.k("get", "node", "friday", "-ojson"))
        status = {c["type"]: c["status"] for c in node["status"]["conditions"]}
        if status["Ready"] != "True" or status["DiskPressure"] != "False":
            raise RuntimeError("friday is not ready for staging")

    def open(self, tmp):
        self.ready()
        uid = self.k("create", "namespace", self.ns, "-ojsonpath={.metadata.uid}")
        print("created", self.ns, uid)
        self.stack.callback(self.cleanup, uid)
        self.create(
            {
                "apiVersion": "networking.k8s.io/v1",
                "kind": "NetworkPolicy",
                "metadata": {"name": "isolated"},
                "spec": {"podSelector": {}, "policyTypes": ["Ingress", "Egress"]},
            }
        )
        for role in ["postgres", "broker"]:
            files = {
                "ca.crt": "ca.crt",
                "tls.crt": role + ".crt",
                "tls.key": role + ".key",
            }
            self.create(
                {
                    "apiVersion": "v1",
                    "kind": "Secret",
                    "metadata": {"name": role + "-identity"},
                    "data": {
                        k: base64.b64encode((Path(tmp) / v).read_bytes()).decode()
                        for k, v in files.items()
                    },
                }
            )

    def cleanup(self, uid):
        if uid and self.k("get", "ns", self.ns, "-ojsonpath={.metadata.uid}") == uid:
            print(self.k("delete", "ns", self.ns, "--timeout=90s"))

    def submit(self, ns, obj):
        spec = obj["spec"]
        spec["replicas"] = 1
        pod = spec["template"]["spec"]
        for c in pod["containers"] + pod.get("initContainers", []):
            c["imagePullPolicy"] = "IfNotPresent"
        self.create(obj)
        name = obj["metadata"]["name"]
        print(self.k("rollout", "status", "sts/" + name, "--timeout=105s"))
        print(
            self.k(
                "get",
                "pod",
                name + "-0",
                '-ojsonpath={.spec.nodeName}{" "}{.status.containerStatuses[0].imageID}',
            )
        )

    def sql(self, stmt):
        return d.sql(stmt, execute=lambda ns, *a, **kw: self.k(*a, **kw))

    @staticmethod
    def close(proc):
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(5)
            except sp.TimeoutExpired:
                proc.kill()
                proc.wait()

    def forward(self, pod, port):
        remote = ipaddress.IPv4Address(
            self.k("get", "pod", pod, "-ojsonpath={.status.podIP}")
        )
        if not remote.is_private or remote.is_loopback:
            raise RuntimeError("expected a private friday pod address")
        return self.tunnel(remote, port)

    def tunnel(self, remote, port, local=0):
        if not local:
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                local = sock.getsockname()[1]
        tunnel = sp.Popen(
            [
                *SSH[:-1],
                "-S",
                "none",
                "-oExitOnForwardFailure=yes",
                "-N",
                "-L",
                f"127.0.0.1:{local}:{remote}:{port}",
                SSH[-1],
            ]
        )
        self.stack.callback(self.close, tunnel)
        self.tunnels.append(tunnel)
        return local

    def start_primary(self, args):
        hba = "local all all trust\nhostssl replication replica all cert\nhostssl tessora migration,api,scheduler,dispatcher all cert\n"
        self.create(
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "pg"},
                "data": {"hba": hba},
            }
        )
        d.stateful(
            "primary",
            "postgres",
            args,
            "postgres",
            "pg",
            ["initdb", "--auth-local=trust", "--auth-host=reject", "-D", "/store/db"],
            submit=self.submit,
        )
        conf = (d.HERE / "nats.conf").read_text()
        # Include the local route for JetStream bootstrap. Both OrbStack
        # peers initiate their mutual TLS routes through the SSH tunnel.
        passive = re.sub(
            r"routes: \[.*?\]", "routes: [nats://127.0.0.1:6222]", conf, flags=re.DOTALL
        )
        self.create(
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "nats"},
                "data": {"nats.conf": passive},
            }
        )
        args = ["nats-server", "-c", "/config/nats.conf"]
        d.stateful("west", "nats", args, "broker", "nats", submit=self.submit)
        self.connect_cell(conf)

    def connect_cell(self, conf):
        args = ["nats-server", "-c", "/config/nats.conf"]
        containers = []
        for name, pod, port in [
            ("postgres", "primary-0", 5432),
            ("route", "west-0", 6222),
        ]:
            local = self.forward(pod, port)
            containers.append(
                {
                    "name": name,
                    "image": SOCAT,
                    "imagePullPolicy": "Never",
                    "args": [
                        f"TCP4-LISTEN:{port},reuseaddr,fork",
                        f"TCP4:host.docker.internal:{local},connect-timeout=5",
                    ],
                    "securityContext": {
                        "allowPrivilegeEscalation": False,
                        "capabilities": {"drop": ["ALL"]},
                        "readOnlyRootFilesystem": True,
                    },
                }
            )
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "Pod",
                "metadata": {
                    "name": "bridge",
                    "labels": {
                        "app": "postgres",
                        "instance": "primary",
                        "relay": "true",
                    },
                },
                "spec": {
                    "automountServiceAccountToken": False,
                    "containers": containers,
                    "securityContext": {
                        "runAsUser": 65532,
                        "runAsNonRoot": True,
                        "seccompProfile": {"type": "RuntimeDefault"},
                    },
                },
            },
        )
        d.k(d.D, "wait", "--for=condition=Ready", "pod/bridge", "--timeout=30s")
        d.service("bridge", {"relay": "true"}, 6222)
        d.service("peers", {"app": "nats"}, 6222, True)
        d.service("nats", {"app": "nats"}, 4222)
        self.local_brokers(conf, args)

    def local_brokers(self, conf, args):
        localconf = conf.replace("js-2.peers.data.svc", "bridge.data.svc")
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "nats"},
                "data": {"nats.conf": localconf},
            },
        )

        def local_pair(ns, obj):
            obj["spec"]["replicas"] = 2
            d.create(ns, obj)

        d.stateful("js", "nats", args, "broker", "nats", submit=local_pair)
        d.k(d.D, "rollout", "status", "sts/js", "--timeout=65s")

    def fence(self):
        self.ready()
        self.k("scale", "sts/primary", "sts/west", "--replicas=0")
        d.wait(
            "friday test pods stopped", lambda: not self.k("get", "pod", "-oname"), 45
        )
        self.ready()
        for proc in self.tunnels:
            self.close(proc)
        print("remote primary and broker stopped, tunnels closed")

    def check_streams(
        self, tmp, before, messages=2, *, markers=None, survivors=None, pod="js-0"
    ):
        with d.admin(tmp, pod) as cli:
            streams = {"WORK": messages, "RESULTS": None}
            if markers is not None:
                streams["CHECK"] = markers
            for name, count in streams.items():

                def healthy(name=name, count=count):
                    try:
                        info = json.loads(d.run(*cli, "stream", "info", name, "-j"))
                    except sp.CalledProcessError:
                        return False
                    group = info.get("cluster", {})
                    leader = group.get("leader")
                    current = {
                        r["name"]
                        for r in group.get("replicas", [])
                        if r.get("current") and not r.get("offline")
                    }
                    expected = survivors or (
                        {"js-0", "js-1", "west-0"} if before else {"js-0", "js-1"}
                    )
                    if (
                        leader in expected
                        and expected.issubset(current | {leader})
                        and (count is None or info["state"]["messages"] == count)
                    ):
                        print(name, "leader", leader, "followers", sorted(current))
                        return True

                d.wait(name + " quorum", healthy, 30)


def main():
    if not __debug__:
        raise RuntimeError("assertions required")
    docs = d.render()
    with (
        d.isolated(),
        tempfile.TemporaryDirectory() as tmp,
        contextlib.ExitStack() as stack,
    ):
        remote = Friday(stack)
        d.credentials(
            tmp, [o["metadata"]["name"] for o in docs if o["kind"] == "ServiceAccount"]
        )
        remote.open(tmp)
        d.database(remote=remote)
        with d.admin(tmp) as cli:
            d.streams(cli, tmp)
        canary = d.deploy(docs, primary_sql=remote.sql)
        d.exercise(tmp, canary, remote=remote)


if __name__ == "__main__":
    main()
