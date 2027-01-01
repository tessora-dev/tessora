"""Rent one Hetzner Cloud server, run a test command on it, keep the logs, delete the server.

    python3 -B tests/cloud_run.py estimate [--types ...] [--locations ...] [--ttl-minutes N]
    python3 -B tests/cloud_run.py run --run-cap EUR --month-cap EUR [--out DIR] [-- COMMAND ...]
    python3 -B tests/cloud_run.py status
    python3 -B tests/cloud_run.py sweep [--all]

A server that is switched off is still billed, so every path here ends by
deleting it. Three things keep a server from being left behind:

1. `run` deletes the server, its SSH key and its addresses when the command
   ends, fails, times out or is interrupted, then asks the API that none is left.
2. Every server carries the label `tessora-expires`, the time after which it
   may not exist. The command is stopped before that time.
3. `sweep` deletes every labelled server that is past its time. Run it on a
   timer on a machine that stays on. It exits 3 when it had to delete one.

Money. Nothing is created unless the estimate, which is the hourly price with
VAT times the time limit rounded up to whole hours, fits under --run-cap, and
this month's recorded spending plus the estimate fits under --month-cap.
Neither has a default. The record is a file on this machine (--ledger). A
run writes its estimate there, under a lock, before it rents anything, so two
runs started together cannot both fit under the same cap. It is this
program's own count, not Hetzner's invoice, and Hetzner enforces no such
limit. Use a project that holds nothing but these servers.

The token is read from HCLOUD_TOKEN, or from the file named by
HCLOUD_TOKEN_FILE (default ~/.config/tessora/hcloud-token), which nobody else
may be able to read. It is never sent to the server and never printed.

The server gets no credentials at all. The commit under test reaches it as a
git bundle, so only committed work is tested. Its SSH host key is made here
and handed over through cloud-init, so the first connection is already
checked. tests/cloud_bootstrap.sh installs what tests/ci_local.py needs.

The default COMMAND is the whole suite. COMMAND runs in the checkout, as an
ordinary user that has sudo and Docker, as on a hosted runner, because Chrome
refuses to start as root. TESSORA_CLOUD_OUT names a directory that is copied
back to --out. Copying, installing and the command each get only the time
that is left before the deadline.
Its output is kept in --out/command.log and its exit code becomes this one's.
Exit 2 means refused before anything was created. Exit 70 means a server or
key may be left: read the message and run `sweep --all`.

Needs python3, git, ssh, scp and ssh-keygen here, a full clone, and outbound
SSH. A cloud session that reaches the internet only through an HTTPS proxy
can run `estimate`, `status` and `sweep`, not `run`.
"""
import argparse
import contextlib
from decimal import Decimal
import fcntl
import http.client
import json
import math
import os
from pathlib import Path
import secrets
import shlex
import signal
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
BASE = "https://api.hetzner.cloud/v1"
MARK, RUN, EXPIRES = "tessora-test", "tessora-run", "tessora-expires"
# Cheapest first. The first two are often sold out, the third costs about four times more.
TYPES = "cx43,cax31,cpx42"
LOCATIONS = "nbg1,hel1,fsn1"
IMAGE = "ubuntu-24.04"
USER, WORK, OUT = "tessora", "/srv/tessora", "/srv/out"  # On the server. Chrome refuses root.
DEFAULT_COMMAND = 'python3 -B tests/ci_local.py --logs "$TESSORA_CLOUD_OUT"'
# Codes of POST /servers that mean "not this type here, now". Anything else stops the run.
SOLD_OUT = {"resource_unavailable", "placement_error", "unavailable"}
# Seconds kept back from the time limit for copying logs and deleting.
MARGIN = 300


class Refused(Exception):
    """Nothing was created."""


class Leak(Exception):
    """Something that costs money may still exist."""


class APIError(Exception):
    def __init__(self, status, code, message):
        super().__init__(f"{status} {code}: {message}")
        self.status, self.code = status, code


class API:
    """The few calls needed, over the standard library. Follows the environment's proxy."""

    def __init__(self, token, base=BASE, opener=urllib.request.urlopen, pause=time.sleep, timeout=30):
        self.token, self.base, self.opener, self.pause, self.timeout = token, base, opener, pause, timeout

    def call(self, method, path, body=None, query=None):
        url = self.base + path + ("?" + urllib.parse.urlencode(query) if query else "")
        data = None if body is None else json.dumps(body).encode()
        headers = {"Authorization": "Bearer " + self.token, "Content-Type": "application/json"}
        for attempt in range(4):
            request = urllib.request.Request(url, data=data, method=method, headers=headers)
            try:
                with self.opener(request, timeout=self.timeout) as response:
                    text = response.read()
                    return json.loads(text) if text else {}
            except urllib.error.HTTPError as error:
                try:
                    detail = json.loads(error.read())["error"]
                except (ValueError, KeyError, TypeError):
                    detail = {"code": "unknown", "message": error.reason}
                # A create is sent once: a repeat could rent a second server.
                if method != "POST" and attempt < 3 and error.code in (429, 500, 502, 503, 504):
                    self.pause(2 ** attempt)
                    continue
                raise APIError(error.code, detail.get("code", "unknown"), detail.get("message", "")) from None
            except (OSError, http.client.HTTPException, ValueError) as error:
                # No connection, or a reply that stalled, broke off or is not JSON. A caller that is
                # deleting must get an APIError for each of these, or a server could stay unreported.
                if method != "POST" and attempt < 3:
                    self.pause(2 ** attempt)
                    continue
                raise APIError(0, "network", str(getattr(error, "reason", "") or error) or type(error).__name__) from None

    def every(self, path, key, query=None):
        found, page = [], 1
        while page:
            reply = self.call("GET", path, query=dict(query or {}, page=page, per_page=50))
            found += reply[key]
            page = reply.get("meta", {}).get("pagination", {}).get("next_page")
        return found


def token(env=os.environ):
    if env.get("HCLOUD_TOKEN"):
        return env["HCLOUD_TOKEN"].strip()
    path = Path(env.get("HCLOUD_TOKEN_FILE") or Path.home() / ".config/tessora/hcloud-token")
    if not path.is_file():
        raise Refused(f"no token: set HCLOUD_TOKEN or put it in {path}")
    if path.stat().st_mode & 0o077:
        raise Refused(f"{path} is readable by others, run: chmod 600 {path}")
    return path.read_text(encoding="utf-8").strip()


def offers(api, types, locations):
    """Every wanted (type, location) in order of preference, with its hourly price including VAT."""
    known = {t["name"]: t for t in api.every("/server_types", "server_types")}
    address = {}  # The public IPv4 address is billed beside the server.
    for kind in api.call("GET", "/pricing")["pricing"].get("primary_ips", []):
        if kind["type"] == "ipv4":
            address = {p["location"]: Decimal(p["price_hourly"]["gross"]) for p in kind["prices"]}
    found = []
    for name in types:
        if name not in known:
            found.append({"type": name, "location": "-", "available": False, "why": "no such type"})
            continue
        prices = {p["location"]: Decimal(p["price_hourly"]["gross"]) for p in known[name]["prices"]}
        places = {p["name"]: p for p in known[name].get("locations", [])}
        for location in locations:
            place = places.get(location)
            why = ("not offered here" if location not in prices or place is None else
                   "deprecated" if place.get("deprecation") else
                   "sold out" if place.get("available") is False else "")
            hourly = prices.get(location, Decimal(0)) + address.get(location, Decimal(0))
            found.append({"type": name, "location": location, "available": not why, "why": why,
                          "hourly": hourly, "arch": known[name].get("architecture", "?"),
                          "cores": known[name].get("cores"), "memory": known[name].get("memory")})
    return found


def estimate(hourly, minutes):
    return hourly * math.ceil(minutes / 60)


def table(found, minutes):
    lines = []
    for o in found:
        if "hourly" not in o or not o["available"]:
            lines.append(f"  {o['type']:7} {o['location']:5} {o['why']}")
        else:
            lines.append(f"  {o['type']:7} {o['location']:5} {o['arch']:4} {o['cores']} vCPU {o['memory']:g} GB  "
                         f"EUR {o['hourly']:.4f}/h  EUR {estimate(o['hourly'], minutes):.2f} for {minutes} min")
    return "\n".join(lines)


class Ledger:
    """What this program rented, on this machine. An open entry counts at its full time limit."""

    def __init__(self, path):
        self.path = Path(path)

    def read(self):
        return json.loads(self.path.read_text(encoding="utf-8")) if self.path.is_file() else []

    def write(self, entries):
        self.path.parent.mkdir(parents=True, exist_ok=True)
        tmp = self.path.with_suffix(".tmp")
        tmp.write_text(json.dumps(entries, indent=1) + "\n", encoding="utf-8")
        tmp.chmod(0o600)
        os.replace(tmp, self.path)

    @contextlib.contextmanager
    def locked(self):
        """One change at a time across every process that uses this file."""
        self.path.parent.mkdir(parents=True, exist_ok=True)
        with open(self.path.with_suffix(".lock"), "w") as handle:
            fcntl.flock(handle, fcntl.LOCK_EX)
            yield

    def reserve(self, run, hourly, now, minutes, cap):
        """Count a run that is about to rent, at its dearest price, unless the month cap forbids it."""
        with self.locked():
            spent, worst = self.month(now), estimate(hourly, minutes)
            if spent + worst > cap:
                raise Refused(f"EUR {spent:.2f} spent plus EUR {worst:.2f} is over the month cap EUR {cap:.2f}")
            self.write(self.read() + [{"run": run, "server": None, "type": None, "location": None,
                                       "hourly": str(hourly), "created": int(now), "minutes": minutes,
                                       "deleted": None, "cost": None}])

    def opened(self, run, server, offer, now):
        """The reserved run has its server, so count from now at that server's price."""
        with self.locked():
            entries = self.read()
            for e in entries:
                if e["run"] == run and e["deleted"] is None:
                    e.update(server=server, type=offer["type"], location=offer["location"],
                             hourly=str(offer["hourly"]), created=int(now))
            self.write(entries)

    def closed(self, run, now, used=True):
        """The run is over. `used` is False only when it is known that no server ever existed."""
        with self.locked():
            kept = []
            for e in self.read():
                if e["run"] == run and e["deleted"] is None:
                    if e["server"] is None and not used:
                        continue
                    # Counted by the started hour, so never less than an invoice by the hour.
                    hours = max(1, math.ceil((now - e["created"]) / 3600))
                    if e["server"] is None:  # Nothing is known of it, so its whole time limit counts.
                        hours = max(1, math.ceil(e["minutes"] / 60))
                    e["deleted"], e["cost"] = int(now), str(Decimal(e["hourly"]) * hours)
                kept.append(e)
            self.write(kept)

    def month(self, now):
        start = time.strftime("%Y-%m", time.gmtime(now))
        total = Decimal(0)
        for e in self.read():
            if time.strftime("%Y-%m", time.gmtime(e["created"])) == start:
                total += Decimal(e["cost"]) if e["cost"] is not None else estimate(Decimal(e["hourly"]), e["minutes"])
        return total


class Remote:
    """SSH to one server whose host key is already known."""

    def __init__(self, work):
        self.work = Path(work)
        self.key, self.host, self.known = self.work / "login", self.work / "host", self.work / "known_hosts"
        self.ip = None

    def keys(self):
        """Make both keys. Returns (login public key, cloud-init text, host public key)."""
        for path in (self.key, self.host):
            subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "tessora-test", "-f", str(path)], check=True)
        private = "".join("    " + line + "\n" for line in self.host.read_text().splitlines())
        public = self.host.with_suffix(".pub").read_text().strip()
        self.host.unlink()  # It lives on the server from here on.
        user_data = ("#cloud-config\nssh_deletekeys: true\nssh_genkeytypes: []\nssh_keys:\n"
                     f"  ed25519_private: |\n{private}  ed25519_public: {public}\n")
        return self.key.with_suffix(".pub").read_text().strip(), user_data, public

    def target(self, ip, host_public):
        self.ip = ip
        self.known.write_text(f"{ip} {' '.join(host_public.split()[:2])}\n")

    def options(self):
        return ["-i", str(self.key), "-o", f"UserKnownHostsFile={self.known}", "-o", "StrictHostKeyChecking=yes",
                "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ForwardAgent=no",
                "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=30", "-o", "LogLevel=ERROR"]

    def ssh(self, command, timeout, log=None):
        """Run one shell command. Returns its exit code, 124 when the time ran out here."""
        argv = ["ssh", *self.options(), f"root@{self.ip}", command]
        try:
            if log is None:
                return subprocess.run(argv, timeout=timeout, stdin=subprocess.DEVNULL,
                                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode
            with open(log, "ab") as out:
                return subprocess.run(argv, timeout=timeout, stdin=subprocess.DEVNULL,
                                      stdout=out, stderr=subprocess.STDOUT).returncode
        except subprocess.TimeoutExpired:
            return 124

    def wait(self, deadline, clock=time.time, pause=time.sleep):
        while clock() < deadline:
            if self.ssh("cloud-init status --wait >/dev/null 2>&1; true", min(120, max(1, int(deadline - clock())))) == 0:
                return True
            pause(5)
        return False

    def send(self, local, remote, timeout=300):
        try:
            return subprocess.run(["scp", "-q", *self.options(), str(local), f"root@{self.ip}:{remote}"],
                                  timeout=timeout, stdin=subprocess.DEVNULL).returncode == 0
        except subprocess.TimeoutExpired:
            return False

    def fetch(self, remote, local, timeout=300):
        """Copy the contents of a remote directory into a local one."""
        archive = self.work / "out.tar"
        try:
            with open(archive, "wb") as out:
                done = subprocess.run(["ssh", *self.options(), f"root@{self.ip}", f"tar -C {shlex.quote(remote)} -cf - ."],
                                      timeout=timeout, stdin=subprocess.DEVNULL, stdout=out).returncode == 0
            if done:
                with tarfile.open(archive) as tar:
                    # Nothing may land outside `local`, whatever the server put in the archive.
                    members = [m for m in tar.getmembers() if (m.isfile() or m.isdir())
                               and not m.name.startswith("/") and ".." not in Path(m.name).parts]
                    tar.extractall(local, members=members)
            return done
        except (subprocess.TimeoutExpired, tarfile.TarError, OSError):
            return False


def bundle(work):
    """The commit under test as one file. Returns (path, commit, whether the tree is dirty)."""
    if subprocess.check_output(["git", "rev-parse", "--is-shallow-repository"], cwd=ROOT, text=True).strip() == "true":
        # tests/parity.py reads an old commit, so the suite would fail after the server is paid for.
        raise Refused("this checkout is shallow, run: git fetch --unshallow")
    path = Path(work) / "tessora.bundle"
    subprocess.run(["git", "bundle", "create", "-q", str(path), "HEAD"], cwd=ROOT, check=True)
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    dirty = bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT, text=True).strip())
    return path, commit, dirty


def create(api, found, run, key_id, user_data, expires, say):
    """Rent the first offer that is really there. Returns (server, offer)."""
    labels = {MARK: "1", RUN: run, EXPIRES: str(int(expires))}
    for offer in found:
        if not offer["available"]:
            continue
        try:
            reply = api.call("POST", "/servers", {
                "name": f"tessora-test-{run}", "server_type": offer["type"], "location": offer["location"],
                "image": IMAGE, "ssh_keys": [key_id], "user_data": user_data, "labels": labels,
                "start_after_create": True, "public_net": {"enable_ipv4": True, "enable_ipv6": True}})
            return reply["server"], offer
        except APIError as error:
            if error.code not in SOLD_OUT:
                raise
            say(f"{offer['type']} in {offer['location']}: {error.code}, trying the next")
    raise Refused("none of the wanted server types could be created")


def remove(api, run, pause=time.sleep):
    """Delete everything of one run and prove it. Returns how many servers it had.
    Raises Leak when the proof fails."""
    problems = []
    addresses = []
    seen = api.every("/servers", "servers", {"label_selector": f"{RUN}=={run}"})
    for server in seen:
        for version in ("ipv4", "ipv6"):
            address = (server.get("public_net") or {}).get(version)
            if address and address.get("id"):
                addresses.append(address["id"])
        try:
            api.call("DELETE", f"/servers/{server['id']}")
        except APIError as error:
            if error.status != 404:
                problems.append(f"server {server['id']}: {error}")
    for _ in range(30):
        left = api.every("/servers", "servers", {"label_selector": f"{RUN}=={run}"})
        if not left:
            break
        pause(2)
    else:
        problems.append("still listed: " + ", ".join(f"server {s['id']} ({s['status']})" for s in left))
    # An address made with the server goes with it. One that stays is billed.
    for address in addresses:
        try:
            api.call("DELETE", f"/primary_ips/{address}")
        except APIError as error:
            if error.status != 404:
                problems.append(f"address {address}: {error}")
    for key in api.every("/ssh_keys", "ssh_keys", {"label_selector": f"{RUN}=={run}"}):
        try:
            api.call("DELETE", f"/ssh_keys/{key['id']}")
        except APIError as error:
            if error.status != 404:
                problems.append(f"key {key['id']}: {error}")
    if problems:
        raise Leak("; ".join(problems))
    return len(seen)


def run(args, api, ledger, remote, clock=time.time, pause=time.sleep, say=print, pack=bundle, shield=lambda: None):
    """The whole of one rented run. Returns the command's exit code."""
    types, locations = args.types.split(","), args.locations.split(",")
    found = offers(api, types, locations)
    say(table(found, args.ttl_minutes))
    best = next((o for o in found if o["available"]), None)
    if best is None:
        raise Refused("no wanted server type is available in the wanted locations")
    # The dearest one that could be picked, since the cheapest may fail at creation.
    dearest = max(o["hourly"] for o in found if o["available"])
    worst = estimate(dearest, args.ttl_minutes)
    spent = ledger.month(clock())
    say(f"estimate up to EUR {worst:.2f}, this month so far EUR {spent:.2f}, "
        f"caps EUR {args.run_cap:.2f} a run and EUR {args.month_cap:.2f} a month")
    if worst > args.run_cap:
        raise Refused(f"the estimate EUR {worst:.2f} is over the run cap EUR {args.run_cap:.2f}")
    if spent + worst > args.month_cap:
        raise Refused(f"EUR {spent:.2f} spent plus EUR {worst:.2f} is over the month cap EUR {args.month_cap:.2f}")
    path, commit, dirty = pack(remote.work)
    say(f"commit {commit}" + (", uncommitted changes are NOT tested" if dirty else ""))
    run_id = time.strftime("%Y%m%d-%H%M%S", time.gmtime(clock())) + "-" + secrets.token_hex(2)
    out = Path(args.out or tempfile.mkdtemp(prefix="tessora-cloud-")).resolve()
    out.mkdir(parents=True, exist_ok=True)
    login, user_data, host_public = remote.keys()
    expires = clock() + args.ttl_minutes * 60

    def left(most=None):
        """Seconds a step may take, so that nothing outlasts the deadline less the margin."""
        seconds = int(expires - MARGIN - clock())
        if seconds <= 0:
            raise Refused("no time left before the deadline")
        return seconds if most is None else min(most, seconds)
    # The check above can pass in two runs at once. This one cannot, and it counts the run from here on.
    ledger.reserve(run_id, dearest, clock(), args.ttl_minutes, args.month_cap)
    code, rented = 1, False
    try:
        key = api.call("POST", "/ssh_keys", {"name": f"tessora-test-{run_id}", "public_key": login,
                                             "labels": {MARK: "1", RUN: run_id, EXPIRES: str(int(expires))}})["ssh_key"]
        server, offer = create(api, found, run_id, key["id"], user_data, expires, say)
        rented = True
        ledger.opened(run_id, server["id"], offer, clock())
        say(f"run {run_id}: server {server['id']} {offer['type']} in {offer['location']}, "
            f"must be gone by {time.strftime('%Y-%m-%d %H:%M:%S UTC', time.gmtime(expires))}")
        while server["status"] != "running" or not (server.get("public_net") or {}).get("ipv4"):
            if clock() > expires - MARGIN:
                raise Refused("the server did not start in time")
            pause(5)
            server = api.call("GET", f"/servers/{server['id']}")["server"]
        remote.target(server["public_net"]["ipv4"]["ip"], host_public)
        if not remote.wait(expires - MARGIN):
            raise Refused("no SSH connection with the expected host key in time")
        steps = [
            (lambda: remote.send(path, "/root/tessora.bundle", left(300)), "copy the commit"),
            (lambda: remote.ssh(f"git clone -q /root/tessora.bundle {WORK} && mkdir -p {OUT}", left(300),
                                out / "bootstrap.log") == 0, "unpack the commit"),
            (lambda: remote.ssh(f"cd {WORK} && sh tests/cloud_bootstrap.sh {USER} && chown -R {USER}: {OUT}",
                                left(1800), out / "bootstrap.log") == 0, "install the tools (see bootstrap.log)"),
        ]
        for step, name in steps:
            if not step():
                raise Refused(f"could not {name}")
        seconds = left()
        command = " ".join(shlex.quote(part) for part in args.command) if args.command else DEFAULT_COMMAND
        say(f"running for at most {seconds // 60} min: {command}")
        inner = (f"cd {WORK} && export TESSORA_CLOUD_OUT={OUT} && "
                 f"exec timeout --signal=TERM --kill-after=30 {seconds} sh -c {shlex.quote(command)}")
        # A login shell of the test user, which has the tools on its PATH.
        code = remote.ssh(f"runuser -l {USER} -c {shlex.quote(inner)}", seconds + 60, out / "command.log")
        if not remote.fetch(OUT, out, max(30, min(300, int(expires - clock()) - 30))):
            say("the output directory could not be copied back")
    except (Refused, APIError) as error:
        say(f"FAIL: {error}")
    finally:
        # Reached on Ctrl-C and on a kill too, see main(). A second one must not stop the deleting.
        shield()
        try:
            had = remove(api, run_id, pause)
            ledger.closed(run_id, clock(), used=rented or had > 0)
            say(f"deleted, nothing of run {run_id} is left. Logs in {out}")
        except Exception as error:  # Whatever stopped the deleting, a server may be left.
            raise Leak(f"run {run_id}: {str(error) or type(error).__name__}") from None
    (out / "cloud.txt").write_text(f"run {run_id}\ncommit {commit}{' with uncommitted changes, not tested' if dirty else ''}\n"
                                   f"exit {code}\nthis month EUR {ledger.month(clock()):.2f}\n", encoding="utf-8")
    say(f"exit {code}, this month so far EUR {ledger.month(clock()):.2f}")
    return code


def labelled(api):
    return api.every("/servers", "servers", {"label_selector": MARK})


def overdue(resource, now):
    try:
        return int(resource["labels"][EXPIRES]) < now
    except (KeyError, ValueError):
        return True  # A labelled server without a readable time has no right to stay.


def sweep(api, ledger, everything=False, clock=time.time, pause=time.sleep, say=print):
    """Delete labelled servers past their time. Returns 3 when one was deleted, else 0."""
    now, hit = clock(), 0
    servers = labelled(api)
    for server in servers:
        if everything or overdue(server, now):
            hit += 1
            say(f"deleting server {server['id']} {server['name']} of run {server['labels'].get(RUN, '?')}")
            if server["labels"].get(RUN):
                remove(api, server["labels"][RUN], pause)
            else:
                api.call("DELETE", f"/servers/{server['id']}")
    alive = {s["labels"].get(RUN) for s in labelled(api)}
    for key in api.every("/ssh_keys", "ssh_keys", {"label_selector": MARK}):
        if key["labels"].get(RUN) not in alive and (everything or overdue(key, now)):
            api.call("DELETE", f"/ssh_keys/{key['id']}")
    for entry in ledger.read():
        # A run that has reserved its money and not rented yet is left alone until its time is up.
        waiting = entry["server"] is None and entry["created"] + entry["minutes"] * 60 > now
        if entry["deleted"] is None and entry["run"] not in alive and not waiting:
            ledger.closed(entry["run"], now)
    loose = [a for a in api.every("/primary_ips", "primary_ips") if a.get("assignee_id") is None]
    for address in loose:
        if everything:
            api.call("DELETE", f"/primary_ips/{address['id']}")
        else:
            say(f"unassigned address {address['id']} {address.get('ip')} is billed. `sweep --all` deletes it")
    say(f"{len(servers)} labelled, {hit} deleted, {len(labelled(api))} left, this month EUR {ledger.month(now):.2f}")
    return 3 if hit else 0


def status(api, ledger, clock=time.time, say=print):
    now = clock()
    for server in labelled(api):
        say(f"server {server['id']} {server['name']} {server['status']} "
            + ("OVERDUE, run sweep" if overdue(server, now) else
               f"{(int(server['labels'][EXPIRES]) - now) / 60:.0f} min left"))
    say(f"this month EUR {ledger.month(now):.2f} by {ledger.path}")
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter,
                                     epilog=f"COMMAND follows `--`. The default is: {DEFAULT_COMMAND}")
    parser.add_argument("action", choices=["estimate", "run", "status", "sweep"])
    parser.add_argument("--types", default=TYPES, help=f"in order of preference, default {TYPES}")
    parser.add_argument("--locations", default=LOCATIONS, help=f"in order of preference, default {LOCATIONS}")
    parser.add_argument("--ttl-minutes", type=int, default=60, help="the server is deleted by then, default 60")
    parser.add_argument("--run-cap", type=Decimal, help="EUR, required for run")
    parser.add_argument("--month-cap", type=Decimal, help="EUR, required for run")
    parser.add_argument("--ledger", type=Path, default=Path.home() / ".local/state/tessora/cloud-ledger.json")
    parser.add_argument("--out", type=Path, help="where the logs go, default a new temporary directory")
    parser.add_argument("--all", action="store_true", help="sweep: delete every labelled server, overdue or not")
    # Cut here and not by argparse, which before Python 3.13 refuses a command that follows options.
    argv = list(sys.argv[1:] if argv is None else argv)
    cut = argv.index("--") if "--" in argv else len(argv)
    args = parser.parse_args(argv[:cut])
    args.command = argv[cut + 1:]
    ledger = Ledger(args.ledger)
    try:
        if args.action == "run" and (args.run_cap is None or args.month_cap is None):
            raise Refused("run needs --run-cap and --month-cap, in EUR")
        if not 10 <= args.ttl_minutes <= 720:
            raise Refused("--ttl-minutes must be between 10 and 720")
        api = API(token())
        if args.action == "estimate":
            print(table(offers(api, args.types.split(","), args.locations.split(",")), args.ttl_minutes))
            print(f"this month so far EUR {ledger.month(time.time()):.2f}")
            return 0
        if args.action == "status":
            return status(api, ledger)
        if args.action == "sweep":
            return sweep(api, ledger, args.all)

        def stop(number, frame):
            raise KeyboardInterrupt
        caught = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
        for number in caught[1:]:
            signal.signal(number, stop)
        with tempfile.TemporaryDirectory(prefix="tessora-cloud-keys-") as work:
            return run(args, api, ledger, Remote(work),
                       shield=lambda: [signal.signal(number, signal.SIG_IGN) for number in caught])
    except Refused as error:
        print(f"REFUSED, nothing was created: {error}", file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        return 130
    except APIError as error:
        if args.action != "sweep":
            # Before anything was created. A failure after that is a Leak.
            print(f"FAIL: the API answered {error}", file=sys.stderr)
            return 1
        print(f"LEFT BEHIND? sweep stopped at {error}", file=sys.stderr)
        return 70
    except Leak as error:
        print(f"LEFT BEHIND? {error}\nCheck with `status`, delete with `sweep --all`.", file=sys.stderr)
        return 70


if __name__ == "__main__":
    sys.exit(main())
