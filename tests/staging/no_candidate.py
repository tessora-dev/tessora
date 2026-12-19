"""Lose both up-to-date guests and challenge the remaining write paths."""

import argparse
import http.client
import json
import re
import socket
import ssl
import subprocess as sp
import time
from pathlib import Path

import drill as d
import partition as p
import receipt
from domains import Domains, placement, query, restart_guest, stop_guest
from lag import DB, HISTORY, other


def api_pods():
    pods = d.k(d.T, "get", "pods", "-l", "app=api", "-oname").splitlines()
    assert len(pods) == 2
    return sorted(pods)


def start(tmp, pod, release, key):
    # Target the live listener even when readiness withdraws its endpoint.
    host = "api.tessora.svc"
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    tls.load_verify_locations(tmp + "/ca.crt")
    tls.load_cert_chain(tmp + "/canary.crt", tmp + "/canary.key")
    with sp.Popen(
        [*d.K, "-n", d.T, "port-forward", "--address=127.0.0.1", pod, ":8443"],
        text=True,
        stdout=sp.PIPE,
    ) as forward:
        client = http.client.HTTPSConnection(host, 8443, context=tls, timeout=10)
        try:
            port = int(re.search(r"127.0.0.1:(\d+)", forward.stdout.readline())[1])
            with socket.create_connection(("127.0.0.1", port), timeout=10) as sock:
                client.sock = tls.wrap_socket(sock, server_hostname=host)
                client.request(
                    "POST",
                    "/v1/namespaces/staging/executions",
                    json.dumps(
                        {
                            "releaseId": release,
                            "businessKey": key,
                            "input": {"text": "hello"},
                        }
                    ),
                    {"Content-Type": "application/json", "Idempotency-Key": key},
                )
                response = client.getresponse()
                body = json.load(response)
                print(pod, key, response.status)
                return response.status, body
        finally:
            client.close()
            forward.terminate()


def assert_closed(response):
    status, body = response
    assert status == 503 and body.get("code") == "UNAVAILABLE" and "id" not in body


class Outage:
    def __init__(self, immediate, election=None):
        self.election = election
        self.immediate = immediate

    def prepare(self, tmp, baseline):
        self.pods = api_pods()
        self.release = query(
            DB + "SELECT release_id FROM wf.runs WHERE id='" + baseline + "'"
        )
        assert self.release
        self.stale = other(HISTORY)
        with d.admin(tmp, "js-1") as cli:
            cfg = Path(tmp) / "check.json"
            cfg.write_text(
                json.dumps(
                    {
                        "name": "CHECK",
                        "subjects": ["probe.write"],
                        "storage": "file",
                        "num_replicas": 3,
                    }
                )
            )
            d.run(*cli, "stream", "add", "CHECK", "--config", cfg, "--defaults")
            p.probe(cli, "before-loss", True)

        if self.election:
            self.election.prepare(tmp)

    def interrupt(self, cell, tmp, barrier):
        cell.check_streams(tmp, False, 0, markers=1)
        prior = query("SELECT pg_last_wal_receive_lsn()")
        assert receipt.position(prior) >= receipt.position(barrier.flush)
        assert query(HISTORY) == barrier.history
        if self.election:
            self.election.arm(tmp)
        pid = stop_guest("js-0")
        began = time.monotonic()
        for attempt in range(3):
            if self.election:
                self.election.attempt(tmp, attempt)
            assert receipt.route() == "primary" and other(receipt.READ_ONLY) == "t"
            assert receipt.promote(other, barrier, quorum=False) == "missing WAL"
            # A zero-row UPDATE tests actual write admission without changing
            # any rows even if the server unexpectedly accepts it.
            state = other(
                DB
                + r"""\set ON_ERROR_STOP off
BEGIN;
UPDATE wf.runs SET state=state WHERE false;
\echo :SQLSTATE
ROLLBACK;
"""
            )
            assert state == "25006", state
            print("stale database refused UPDATE", state)
            for i, pod in enumerate(self.pods):
                assert_closed(start(tmp, pod, self.release, f"closed-{attempt}-{i}"))
            if self.immediate:
                with d.admin(tmp, "js-1") as cli:
                    p.probe(cli, f"no-quorum-{attempt}", False)
            if attempt < 2:
                time.sleep(5)
        if not self.immediate and not self.election:
            # A lone former leader may append an unacknowledged publish and
            # later commit it. Keep raw publishers idle during that window.
            time.sleep(max(0, began + 20 - time.monotonic()))
            with d.admin(tmp, "js-1") as cli:
                for i in range(3):
                    p.probe(cli, f"settled-{i}", False, unrouted=True)
        assert other(HISTORY) == self.stale and receipt.route() == "primary"
        print(
            "no eligible candidate, closed interval seconds",
            round(time.monotonic() - began, 3),
        )
        restart_guest("js-0", pid)
        assert placement() == cell.volumes
        cell.check_streams(tmp, False, 0)
        with d.admin(tmp, "js-1") as cli:
            state = json.loads(d.run(*cli, "stream", "info", "CHECK", "-j"))["state"]
            print("CHECK messages after quorum restoration", state["messages"])
            if state["messages"] != 1:
                raise RuntimeError(
                    "unexpected broker writes after quorum restoration, promotion blocked"
                )
        cell.check_streams(tmp, False, 0, markers=1)
        assert receipt.route() == "primary" and query(receipt.READ_ONLY) == "t"
        if self.election:
            self.election.check(tmp, outage=self, barrier=barrier, prior=prior)
        # Quorum alone must not reopen database writes.
        for i, pod in enumerate(self.pods):
            assert_closed(start(tmp, pod, self.release, f"closed-quorum-{i}"))
        return prior

    def verify(self, tmp):
        assert api_pods() == self.pods
        assert (
            query(
                DB + "SELECT count(*) FROM wf.runs WHERE business_key LIKE 'closed-%'"
            )
            == "0"
        )
        with d.admin(tmp, "js-1") as cli:
            p.probe(cli, "after-recovery", True)
        print("all declined keys absent")


def exercise(cell, tmp, job, *, immediate=False, election=None):
    receipt.exercise(cell, tmp, job, outage=Outage(immediate, election))
    cell.check_streams(tmp, True, 0, markers=2)
    print("PASS no eligible survivor, writes closed through verified recovery")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--immediate",
        action="store_true",
        help="Challenge the raw broker during election. Late commits fail the drill.",
    )
    args = parser.parse_args()
    p.run_drill(
        Domains,
        lambda cell, tmp, job: exercise(cell, tmp, job, immediate=args.immediate),
        standbys=Domains.start_guests,
    )
