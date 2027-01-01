"""tests/cloud_run.py against a stand-in for the Hetzner API. No network, no token, no SSH."""
import argparse
from decimal import Decimal
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import io
import os
from pathlib import Path
import tarfile
import tempfile
import threading
import time
import unittest
import urllib.request

import yaml

import cloud_run as c


def server_type(name, arch, hourly, places):
    return {"name": name, "architecture": arch, "cores": 8, "memory": 16.0,
            "prices": [{"location": p, "price_hourly": {"net": hourly, "gross": hourly}} for p in places],
            "locations": [{"name": p, "available": ok, "deprecation": None} for p, ok in places.items()]}


class Cloud:
    """What the API keeps: servers, keys, addresses. `fail` maps (type, location) to an error code."""

    def __init__(self):
        self.servers, self.keys, self.addresses, self.calls, self.fail, self.stuck = {}, {}, {}, [], {}, False
        self.types = [server_type("cx43", "x86", "0.0264", {"nbg1": False, "hel1": False}),
                      server_type("cax31", "arm", "0.0344", {"nbg1": False, "hel1": True}),
                      server_type("cpx42", "x86", "0.0953", {"nbg1": True, "hel1": True})]
        self.next, self.keep_addresses, self.ghost = 100, False, False

    @staticmethod
    def match(item, query):
        selector = (query or {}).get("label_selector")
        if not selector:
            return True
        key, _, value = selector.partition("==")
        return key in item["labels"] and (not value or item["labels"][key] == value)

    def call(self, method, path, body=None, query=None):
        self.calls.append((method, path))
        parts = path.strip("/").split("/")
        if (method, path) == ("GET", "/server_types"):
            return {"server_types": self.types, "meta": {"pagination": {"next_page": None}}}
        if (method, path) == ("GET", "/pricing"):
            return {"pricing": {"primary_ips": [{"type": "ipv4", "prices": [
                {"location": p, "price_hourly": {"net": "0.0008", "gross": "0.0008"}} for p in ("nbg1", "hel1")]}]}}
        store = {"servers": self.servers, "ssh_keys": self.keys, "primary_ips": self.addresses}[parts[0]]
        if method == "GET" and len(parts) == 1:
            return {parts[0]: [v for v in store.values() if self.match(v, query)]}
        if method == "GET":
            return {"server": store[int(parts[1])]}
        if method == "DELETE":
            if int(parts[1]) not in store:
                raise c.APIError(404, "not_found", "")
            if self.stuck and parts[0] == "servers":
                return {}
            gone = store.pop(int(parts[1]))
            if parts[0] == "servers" and gone["public_net"]["ipv4"] and not self.keep_addresses:
                self.addresses.pop(gone["public_net"]["ipv4"]["id"], None)
            return {}
        self.next += 1
        if path == "/ssh_keys":
            self.keys[self.next] = dict(body, id=self.next)
            return {"ssh_key": self.keys[self.next]}
        code = self.fail.get((body["server_type"], body["location"]))
        if code:
            raise c.APIError(422, code, "no")
        self.addresses[self.next + 1000] = {"id": self.next + 1000, "ip": "192.0.2.7", "labels": {}, "assignee_id": self.next}
        self.servers[self.next] = {"id": self.next, "name": body["name"], "status": "running", "labels": body["labels"],
                                   "server_type": body["server_type"], "location": body["location"],
                                   "public_net": {"ipv4": {"id": self.next + 1000, "ip": "192.0.2.7"}, "ipv6": None}}
        if self.ghost:  # The server exists and the answer is lost.
            raise c.APIError(504, "timeout", "no answer")
        return {"server": self.servers[self.next]}

    def every(self, path, key, query=None):
        return self.call("GET", path, query=query)[key]


class Box:
    """Stands in for SSH. `code` is what the test command exits with. `boot` and `took` are how long
    the first connection and each later step take, and a command that `hangs` uses up its whole limit."""

    def __init__(self, work, code=0, boom=None, now=None, boot=0, took=0, hangs=False):
        self.work, self.code, self.boom, self.ran, self.ip = Path(work), code, boom, [], None
        self.now, self.boot, self.took, self.hangs, self.limits = now, boot, took, hangs, []

    def keys(self):
        return "ssh-ed25519 LOGIN", "#cloud-config\n", "ssh-ed25519 HOST"

    def target(self, ip, host_public):
        self.ip = ip

    def wait(self, deadline):
        if self.now:
            self.now[0] += self.boot
        return True

    def spend(self, timeout):
        self.limits.append(timeout)
        if self.now:
            self.now[0] += min(self.took, timeout)
        return self.took <= timeout

    def send(self, local, remote, timeout):
        return self.spend(timeout)

    def ssh(self, command, timeout, log=None):
        self.ran.append(command)
        if "timeout --signal" in command:
            self.limits.append(timeout)
            if self.boom:
                raise self.boom
            if self.hangs:
                self.now[0] += timeout
                return 124
            return self.code
        return 0 if self.spend(timeout) else 124

    def fetch(self, remote, local, timeout):
        self.limits.append(timeout)
        (Path(local) / "summary.txt").write_text("PASS\n")
        return True


class Case(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        self.cloud, self.now, self.said = Cloud(), [1_800_000_000.0], []
        self.ledger = c.Ledger(self.tmp / "state/ledger.json")

    def args(self, **changes):
        base = dict(types=c.TYPES, locations="nbg1,hel1", ttl_minutes=60, run_cap=Decimal("0.50"),
                    month_cap=Decimal("5"), out=self.tmp / "out", command=[])
        return argparse.Namespace(**dict(base, **changes))

    def run_once(self, box=None, pack=None, **changes):
        box = box or Box(self.tmp)
        code = c.run(self.args(**changes), self.cloud, self.ledger, box, clock=lambda: self.now[0],
                     pause=lambda s: None, say=self.said.append,
                     pack=pack or (lambda work: (self.tmp / "b", "abc123", False)))
        return code, box


class Offers(Case):
    def test_order_price_and_availability(self):
        found = c.offers(self.cloud, ["cx43", "cax31", "cpx42", "nope"], ["nbg1", "hel1", "fsn1"])
        best = next(o for o in found if o["available"])
        self.assertEqual((best["type"], best["location"], best["arch"]), ("cax31", "hel1", "arm"))
        self.assertEqual(best["hourly"], Decimal("0.0352"))  # The server and its IPv4 address.
        why = {(o["type"], o["location"]): o["why"] for o in found}
        self.assertEqual(why[("cx43", "nbg1")], "sold out")
        self.assertEqual(why[("cpx42", "fsn1")], "not offered here")
        self.assertEqual(why[("nope", "-")], "no such type")
        self.assertIn("sold out", c.table(found, 60))

    def test_estimate_rounds_up_to_whole_hours(self):
        self.assertEqual(c.estimate(Decimal("0.10"), 61), Decimal("0.20"))
        self.assertEqual(c.estimate(Decimal("0.10"), 60), Decimal("0.10"))


class Run(Case):
    def test_runs_and_leaves_nothing(self):
        code, box = self.run_once()
        self.assertEqual(code, 0)
        self.assertEqual((self.cloud.servers, self.cloud.keys, self.cloud.addresses), ({}, {}, {}))
        created = [call for call in self.cloud.calls if call == ("POST", "/servers")]
        self.assertEqual(len(created), 1)
        entry, = self.ledger.read()
        self.assertEqual((entry["type"], entry["location"], entry["cost"]), ("cax31", "hel1", "0.0352"))
        self.assertIsNotNone(entry["deleted"])
        self.assertIn(f"sh tests/cloud_bootstrap.sh {c.USER}", " ".join(box.ran))
        # The command gets the time limit less the margin, and the default is the whole suite.
        self.assertIn(f"timeout --signal=TERM --kill-after=30 {3600 - c.MARGIN} sh -c", box.ran[-1])
        self.assertIn("tests/ci_local.py", box.ran[-1])
        # Chrome refuses root, so the command runs in a login shell of the test user.
        self.assertTrue(box.ran[-1].startswith(f"runuser -l {c.USER} -c "))
        self.assertEqual((self.tmp / "out/summary.txt").read_text(), "PASS\n")
        self.assertIn("exit 0", (self.tmp / "out/cloud.txt").read_text())

    def test_the_server_carries_its_deadline_and_no_secret(self):
        seen = {}
        real = self.cloud.call

        def spy(method, path, body=None, query=None):
            if (method, path) == ("POST", "/servers"):
                seen.update(body)
            return real(method, path, body, query)
        self.cloud.call = spy
        os.environ["HCLOUD_TOKEN"] = "not-a-real-token"
        self.addCleanup(os.environ.pop, "HCLOUD_TOKEN")
        self.run_once()
        self.assertEqual(seen["labels"][c.EXPIRES], str(int(self.now[0] + 3600)))
        self.assertEqual(seen["labels"][c.MARK], "1")
        self.assertNotIn("not-a-real-token", json.dumps(seen))

    def test_an_address_that_outlives_its_server_is_deleted(self):
        self.cloud.keep_addresses = True
        self.run_once()
        self.assertEqual(self.cloud.addresses, {})

    def test_a_failing_command_still_deletes(self):
        code, _ = self.run_once(Box(self.tmp, code=7), command=["sh", "tests/phase_end.sh", "mixed"])
        self.assertEqual(code, 7)
        self.assertEqual((self.cloud.servers, self.cloud.keys), ({}, {}))

    def test_an_interrupt_still_deletes(self):
        with self.assertRaises(KeyboardInterrupt):
            self.run_once(Box(self.tmp, boom=KeyboardInterrupt()))
        self.assertEqual((self.cloud.servers, self.cloud.keys, self.cloud.addresses), ({}, {}, {}))
        self.assertIsNotNone(self.ledger.read()[0]["deleted"])

    def test_sold_out_at_creation_falls_through(self):
        self.cloud.fail[("cax31", "hel1")] = "resource_unavailable"
        code, _ = self.run_once()
        self.assertEqual(code, 0)
        self.assertEqual(self.ledger.read()[0]["type"], "cpx42")

    def test_another_creation_error_stops_and_cleans(self):
        self.cloud.fail[("cax31", "hel1")] = "resource_limit_exceeded"
        code, _ = self.run_once()
        self.assertEqual(code, 1)
        self.assertEqual((self.cloud.servers, self.cloud.keys, self.ledger.read()), ({}, {}, []))
        self.assertTrue([line for line in self.said if "resource_limit_exceeded" in line])

    def test_refused_over_the_run_cap(self):
        # The dearest offer that could be picked decides, here cpx42 with its address.
        with self.assertRaisesRegex(c.Refused, "run cap"):
            self.run_once(run_cap=Decimal("0.09"))
        self.assertEqual([call for call in self.cloud.calls if call[0] == "POST"], [])

    def test_refused_over_the_month_cap(self):
        self.run_once()
        self.now[0] += 7200
        with self.assertRaisesRegex(c.Refused, "month cap"):
            self.run_once(month_cap=Decimal("0.10"))
        self.assertEqual(len([call for call in self.cloud.calls if call == ("POST", "/servers")]), 1)

    def test_two_runs_at_once_cannot_both_fit_under_the_month_cap(self):
        # The other run reserves after this one's first check and before this one rents.
        def pack(work):
            self.ledger.reserve("other", Decimal("0.0961"), self.now[0], 60, Decimal("5"))
            return self.tmp / "b", "abc123", False
        with self.assertRaisesRegex(c.Refused, "month cap"):
            self.run_once(pack=pack, month_cap=Decimal("0.10"))
        self.assertEqual([call for call in self.cloud.calls if call[0] == "POST"], [])
        self.assertEqual([entry["run"] for entry in self.ledger.read()], ["other"])

    def test_the_reservation_is_one_at_a_time(self):
        slow = c.Ledger.month

        def month(ledger, now):  # Widens the gap between reading the total and writing the entry.
            total = slow(ledger, now)
            time.sleep(0.02)
            return total
        c.Ledger.month = month
        self.addCleanup(setattr, c.Ledger, "month", slow)
        refused = []

        def reserve(number):
            try:
                c.Ledger(self.ledger.path).reserve(f"run-{number}", Decimal("0.0961"), self.now[0], 60, Decimal("0.10"))
            except c.Refused:
                refused.append(number)
        threads = [threading.Thread(target=reserve, args=(number,)) for number in range(6)]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()
        self.assertEqual((len(self.ledger.read()), len(refused)), (1, 5))

    def test_a_reservation_counts_until_the_server_is_known(self):
        self.ledger.reserve("a", Decimal("0.0961"), self.now[0], 90, Decimal("5"))
        self.assertEqual(self.ledger.month(self.now[0]), Decimal("0.1922"))  # Two started hours at the dearest price.
        self.ledger.opened("a", 7, {"type": "cax31", "location": "hel1", "hourly": Decimal("0.0352")}, self.now[0] + 30)
        self.assertEqual(self.ledger.month(self.now[0]), Decimal("0.0704"))
        self.ledger.closed("a", self.now[0] + 600)
        self.assertEqual(self.ledger.month(self.now[0]), Decimal("0.0352"))

    def test_a_server_made_without_an_answer_is_deleted_and_counted(self):
        self.cloud.ghost = True
        code, _ = self.run_once()
        self.assertEqual((code, self.cloud.servers, self.cloud.keys), (1, {}, {}))
        entry, = self.ledger.read()
        self.assertEqual((entry["server"], entry["cost"]), (None, "0.0961"))

    def test_every_step_fits_in_the_time_that_is_left(self):
        # Ten minutes less the margin leaves five, so installing may not take its usual thirty.
        box = Box(self.tmp, now=self.now, boot=40, took=70)
        code, _ = self.run_once(box, ttl_minutes=10)
        self.assertEqual(code, 0)
        # Copy, unpack and install each get what is left. The command gets the last 50 seconds and a minute to report.
        self.assertEqual(box.limits[:4], [260, 190, 120, 110])
        self.assertIn("--kill-after=30 50 sh -c", box.ran[-1])

    def test_a_command_that_hangs_leaves_time_to_copy_back_and_delete(self):
        start = self.now[0]
        box = Box(self.tmp, now=self.now, boot=40, took=70, hangs=True)
        code, _ = self.run_once(box, ttl_minutes=10)
        self.assertEqual(code, 124)
        self.assertEqual(box.limits[4], 210)  # Less than the usual five minutes for copying back.
        self.assertLessEqual(self.now[0] + box.limits[4], start + 600)
        self.assertEqual((self.cloud.servers, self.cloud.keys), ({}, {}))

    def test_a_slow_install_stops_at_the_deadline_and_deletes(self):
        box = Box(self.tmp, now=self.now, took=250)
        code, _ = self.run_once(box, ttl_minutes=10)
        self.assertEqual(code, 1)
        self.assertEqual(box.limits, [300, 50])  # The copy took 250 of the 300 seconds, the next step got the rest.
        self.assertTrue([line for line in self.said if "unpack the commit" in line])
        self.assertEqual((self.cloud.servers, self.cloud.keys), ({}, {}))
        self.assertLessEqual(self.now[0], 1_800_000_000.0 + 600 - c.MARGIN)

    def test_deleting_that_stops_for_any_reason_is_reported_as_left_behind(self):
        real = self.cloud.call

        def call(method, path, body=None, query=None):
            if method == "DELETE":
                raise TimeoutError("timed out")
            return real(method, path, body, query)
        self.cloud.call = call
        with self.assertRaisesRegex(c.Leak, "timed out"):
            self.run_once()
        self.assertIsNone(self.ledger.read()[0]["deleted"])

    def test_refused_when_nothing_is_available(self):
        with self.assertRaisesRegex(c.Refused, "available"):
            self.run_once(types="cx43")

    def test_a_server_that_will_not_go_is_reported(self):
        self.cloud.stuck = True
        with self.assertRaisesRegex(c.Leak, "still listed"):
            self.run_once()
        self.assertIsNone(self.ledger.read()[0]["deleted"])  # Still counted at its full time limit.


class Sweep(Case):
    def plant(self, run, expires, mark=True):
        labels = {c.MARK: "1", c.RUN: run, c.EXPIRES: str(expires)} if mark else {}
        self.cloud.next += 1
        self.cloud.servers[self.cloud.next] = {"id": self.cloud.next, "name": run, "status": "running", "labels": labels,
                                               "public_net": {"ipv4": None, "ipv6": None}}
        if mark:
            self.cloud.keys[self.cloud.next + 500] = {"id": self.cloud.next + 500, "labels": labels}

    def sweep(self, everything=False):
        return c.sweep(self.cloud, self.ledger, everything, clock=lambda: self.now[0],
                       pause=lambda s: None, say=self.said.append)

    def test_deletes_only_what_is_overdue_and_ours(self):
        now = int(self.now[0])
        self.plant("old", now - 1)
        self.plant("fresh", now + 600)
        self.plant("someone-elses", 0, mark=False)
        self.ledger.reserve("old", Decimal("0.1"), now - 7000, 60, Decimal("5"))
        self.ledger.opened("old", 1, {"type": "cpx42", "location": "nbg1", "hourly": Decimal("0.1")}, now - 7000)
        self.ledger.reserve("about-to-rent", Decimal("0.1"), now - 60, 60, Decimal("5"))
        self.ledger.reserve("died-before-renting", Decimal("0.1"), now - 4000, 60, Decimal("5"))
        self.assertEqual(self.sweep(), 3)
        self.assertEqual(sorted(s["name"] for s in self.cloud.servers.values()), ["fresh", "someone-elses"])
        self.assertEqual([k["labels"][c.RUN] for k in self.cloud.keys.values()], ["fresh"])
        # Two started hours. A run still inside its time is left alone. One past it counts its whole limit.
        self.assertEqual([entry["cost"] for entry in self.ledger.read()], ["0.2", None, "0.1"])
        self.assertEqual(self.sweep(), 0)

    def test_all_deletes_every_labelled_one(self):
        self.plant("fresh", int(self.now[0]) + 600)
        self.plant("someone-elses", 0, mark=False)
        self.cloud.addresses[9] = {"id": 9, "ip": "192.0.2.9", "labels": {}, "assignee_id": None}
        self.assertEqual(self.sweep(everything=True), 3)
        self.assertEqual([s["name"] for s in self.cloud.servers.values()], ["someone-elses"])
        self.assertEqual((self.cloud.keys, self.cloud.addresses), ({}, {}))

    def test_a_label_without_a_time_is_overdue(self):
        self.assertTrue(c.overdue({"labels": {c.MARK: "1"}}, 0))
        self.assertTrue(c.overdue({"labels": {c.EXPIRES: "soon"}}, 0))


class Token(unittest.TestCase):
    def test_file_must_be_private(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "token"
            path.write_text("abc\n")
            path.chmod(0o644)
            with self.assertRaisesRegex(c.Refused, "chmod 600"):
                c.token({"HCLOUD_TOKEN_FILE": str(path)})
            path.chmod(0o600)
            self.assertEqual(c.token({"HCLOUD_TOKEN_FILE": str(path)}), "abc")
            with self.assertRaisesRegex(c.Refused, "no token"):
                c.token({"HCLOUD_TOKEN_FILE": str(path) + "-missing"})

    def test_run_without_caps_is_refused_before_the_token_is_read(self):
        self.assertEqual(c.main(["run"]), 2)

    def test_the_command_is_what_follows_the_two_dashes(self):
        seen, real = [], (c.run, c.API, c.token)
        c.run, c.API, c.token = (lambda args, *rest, **more: seen.append(args) or 0), (lambda token: None), (lambda: "t")
        self.addCleanup(lambda: setattr(c, "run", real[0]) or setattr(c, "API", real[1]) or setattr(c, "token", real[2]))
        with tempfile.TemporaryDirectory() as tmp:
            caps = ["--run-cap", "1", "--month-cap", "2", "--ledger", str(Path(tmp) / "ledger.json")]
            # Options before the command, a command with its own options, and no command at all.
            self.assertEqual(c.main(["run", *caps, "--", "sh", "tests/ci_suite.sh", "--", "load"]), 0)
            self.assertEqual(c.main(["run", *caps]), 0)
        self.assertEqual([args.command for args in seen], [["sh", "tests/ci_suite.sh", "--", "load"], []])
        self.assertEqual(seen[0].run_cap, Decimal("1"))


class Keys(unittest.TestCase):
    """The parts of Remote that need no server. ssh-keygen and ssh are replaced."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.remote = c.Remote(tmp.name)
        self.real = c.subprocess.run
        self.addCleanup(setattr, c.subprocess, "run", self.real)

    def test_the_host_key_goes_into_cloud_init_and_known_hosts(self):
        def keygen(argv, **options):
            path = Path(argv[argv.index("-f") + 1])
            path.write_text("-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaA==\n-----END OPENSSH PRIVATE KEY-----\n")
            path.with_suffix(".pub").write_text(f"ssh-ed25519 AAAA{path.name} tessora-test\n")
        c.subprocess.run = keygen
        login, user_data, host = self.remote.keys()
        self.assertEqual(login, "ssh-ed25519 AAAAlogin tessora-test")
        self.assertTrue(user_data.startswith("#cloud-config\n"))
        config = yaml.safe_load(user_data)
        self.assertEqual(config["ssh_keys"]["ed25519_public"], host)
        self.assertEqual(config["ssh_keys"]["ed25519_private"].splitlines()[1], "b3BlbnNzaA==")
        self.assertTrue(config["ssh_deletekeys"])
        self.assertLess(len(user_data), 32 * 1024)
        self.assertFalse(self.remote.host.exists())  # The host's private key is not kept here.
        self.remote.target("192.0.2.7", host)
        self.assertEqual(self.remote.known.read_text(), "192.0.2.7 ssh-ed25519 AAAAhost\n")
        options = " ".join(self.remote.options())
        self.assertIn("StrictHostKeyChecking=yes", options)
        self.assertIn("ForwardAgent=no", options)

    def test_fetch_keeps_files_inside_the_output_directory(self):
        def ssh(argv, stdout=None, **options):
            with tarfile.open(fileobj=stdout, mode="w") as tar:
                for name in ("./summary.txt", "../escaped.txt", "/tmp/tessora-escaped.txt"):
                    info = tarfile.TarInfo(name)
                    info.size = 2
                    tar.addfile(info, io.BytesIO(b"ok"))
            return c.subprocess.CompletedProcess(argv, 0)
        c.subprocess.run = ssh
        out = self.remote.work / "out"
        out.mkdir()
        self.remote.ip = "192.0.2.7"
        self.assertTrue(self.remote.fetch("/srv/out", out))
        self.assertEqual(sorted(p.name for p in self.remote.work.rglob("*.txt")), ["summary.txt"])
        self.assertFalse(Path("/tmp/tessora-escaped.txt").exists())


class Wire(unittest.TestCase):
    """The HTTP client against a local listener: header, pages, errors, and no repeated create."""

    def setUp(self):
        seen = self.seen = []

        class Handler(BaseHTTPRequestHandler):
            def reply(self, status, body):
                data = json.dumps(body).encode()
                self.send_response(status)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def do_GET(self):
                seen.append(("GET", self.path, self.headers["Authorization"]))
                stalls = len([s for s in seen if s[1] == self.path])
                if "/dead" in self.path or ("/stall" in self.path and stalls < 3) or "/cut" in self.path and stalls < 2:
                    # The headers arrive and the body does not: late for /stall and /dead, never for /cut.
                    self.send_response(200)
                    self.send_header("Content-Length", "20")
                    self.end_headers()
                    self.wfile.flush()
                    return None if "/cut" in self.path else time.sleep(0.5)
                if "/garbage" in self.path:
                    self.send_response(200)
                    self.send_header("Content-Length", "6")
                    self.end_headers()
                    return self.wfile.write(b"<html>")
                if "/flaky" in self.path and len(seen) < 3:
                    return self.reply(503, {"error": {"code": "unavailable", "message": "later"}})
                page = 2 if "page=2" in self.path else 1
                self.reply(200, {"servers": [{"id": page}],
                                 "meta": {"pagination": {"next_page": 2 if page == 1 else None}}})

            def do_POST(self):
                seen.append(("POST", self.path, json.loads(self.rfile.read(int(self.headers["Content-Length"])))))
                self.reply(503, {"error": {"code": "unavailable", "message": "later"}})

            def log_message(self, *args):
                pass
        self.http = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.http.serve_forever, daemon=True).start()
        self.addCleanup(self.http.server_close)
        self.addCleanup(self.http.shutdown)
        direct = urllib.request.build_opener(urllib.request.ProxyHandler({})).open
        self.api = c.API("secret", f"http://127.0.0.1:{self.http.server_port}", direct, pause=lambda s: None, timeout=0.15)

    def test_pages_and_header(self):
        self.assertEqual(self.api.every("/servers", "servers", {"label_selector": "a==b"}), [{"id": 1}, {"id": 2}])
        self.assertEqual(self.seen[0][2], "Bearer secret")
        self.assertIn("label_selector=a%3D%3Db", self.seen[0][1])

    def test_a_read_is_retried_and_a_create_is_not(self):
        self.assertEqual(self.api.call("GET", "/flaky")["servers"], [{"id": 1}])
        with self.assertRaises(c.APIError) as caught:
            self.api.call("POST", "/servers", {"name": "x"})
        self.assertEqual((caught.exception.status, caught.exception.code), (503, "unavailable"))
        self.assertEqual(len([s for s in self.seen if s[0] == "POST"]), 1)

    def test_a_reply_that_stalls_or_breaks_off_is_retried_and_then_an_api_error(self):
        self.assertEqual(self.api.call("GET", "/stall")["servers"], [{"id": 1}])
        self.assertEqual(self.api.call("GET", "/cut")["servers"], [{"id": 1}])
        for path in ("/dead", "/garbage"):
            with self.assertRaises(c.APIError) as caught:
                self.api.call("GET", path)
            self.assertEqual((caught.exception.status, caught.exception.code, len([s for s in self.seen if s[1] == path])),
                             (0, "network", 4))


if __name__ == "__main__":
    unittest.main()
