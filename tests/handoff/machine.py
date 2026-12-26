"""One disposable QEMU host. stdin and stdout form a private control channel."""

import asyncio
import base64
import ipaddress
import json
import os
import re
import subprocess as sp
import sys

from fixture import DOCKER, TAILNET, run, send, serve

IMAGE = "tessora-r03-vm:w39"


def demand(ok):
    if not ok:
        raise RuntimeError("guest control refused")


def sql(cid, stmt, db="handoff", check=True):
    result = sp.run(
        [
            *DOCKER,
            "exec",
            "-i",
            "-e",
            "PGSSLMODE=verify-full",
            "-e",
            "PGSSLROOTCERT=/work/identity/roots",
            "-e",
            "PGPASSFILE=/work/admin.pass",
            "-e",
            "PGCONNECT_TIMEOUT=3",
            cid,
            "psql",
            "-XqAt",
            "-h",
            "127.0.0.1",
            "-U",
            "postgres",
            "-d",
            db,
            "-v",
            "ON_ERROR_STOP=1",
        ],
        input=stmt.encode(),
        capture_output=True,
        check=False,
        timeout=55,
    )
    if result.returncode:
        if not check:
            return ""
        # A failed CREATE ROLE may echo a secret. Only classify the error.
        reason = result.stderr.decode(errors="replace").lower()
        raise RuntimeError(
            "guest SQL failed "
            + str(
                [
                    k
                    for k in (
                        "connection",
                        "certificate",
                        "authentication",
                        "denied",
                        "syntax",
                        "already exists",
                        "timeout",
                        "does not exist",
                        "replication",
                        "read-only",
                    )
                    if k in reason
                ]
            )
        )
    return result.stdout.decode().strip()


def link(cid, local, remote):
    addr, port = remote
    demand(
        ipaddress.ip_address(addr) in TAILNET and type(port) is int and 0 < port < 65536
    )
    run(
        *DOCKER,
        "exec",
        "-d",
        cid,
        "socat",
        f"TCP4-LISTEN:{local},bind=127.0.0.1,reuseaddr,fork",
        f"TCP4:{addr}:{port},connect-timeout=3",
    )


def boot_ids(cid):
    r = sp.run([*DOCKER, "logs", cid], capture_output=True, timeout=8, check=True)
    return re.findall(
        r"^boot ([ABC]) ([a-f0-9-]{36})\s*$",
        r.stdout.decode(errors="replace"),
        re.MULTILINE,
    )


def status(cid, nonce, slot):
    info = json.loads(run(*DOCKER, "inspect", cid))[0]
    demand(
        info["Id"] == cid
        and info["Config"]["Labels"]["tessora.vm"] == nonce
        and info["State"]["Running"]
        and info["RestartCount"] == 0
    )
    ids = boot_ids(cid)
    demand(ids and all(name == slot for name, _ in ids))
    pid = run(*DOCKER, "exec", cid, "cat", "/work/initial.pid")
    demand(pid.isdigit() and int(pid) > 1)
    return {
        "guest": slot,
        "nonce": nonce,
        "cid": cid,
        "pid": pid,
        "boots": [b for _, b in ids],
    }


def execute(cid, nonce, slot, job):
    action = job["action"]
    if action == "start":
        for i, route in enumerate(job["routes"]):
            link(cid, 7200 + i, route)
        run(
            *DOCKER,
            "exec",
            "-i",
            cid,
            "tar",
            "-xf",
            "-",
            "-C",
            "/work",
            data=base64.b64decode(job["archive"], validate=True),
        )
        run(*DOCKER, "exec", cid, "touch", "/work/configured")
    elif action == "follow":
        link(cid, 7444, job["target"])
    elif action == "ready":
        return sql(cid, "SELECT 1", "postgres", False) == "1"
    elif action == "sql":
        return sql(cid, job["stmt"], job["db"])
    elif action == "identity":
        return status(cid, nonce, slot)
    elif action == "crash":
        current = status(cid, nonce, slot)
        demand(current == job["expected"] and len(current["boots"]) == 1)
        pid = current["pid"]
        demand(
            run(*DOCKER, "exec", cid, "readlink", "/proc/" + pid + "/exe").endswith(
                "/qemu-system-aarch64"
            )
        )
        run(*DOCKER, "exec", cid, "/bin/kill", "-KILL", pid)
    elif action == "observe":
        current = status(cid, nonce, slot)
        pid = current["pid"]
        data = sp.run(
            [*DOCKER, "exec", cid, "cat", "/work/stopped"],
            check=False,
            capture_output=True,
            timeout=6,
        )
        if data.returncode:
            return None
        demand(
            data.stdout.decode().strip() == pid + " 137" and len(current["boots"]) == 1
        )
        run(*DOCKER, "exec", cid, "test", "!", "-e", "/proc/" + pid)
        return dict(current, exit=137)
    elif action == "rejoin":
        run(*DOCKER, "exec", cid, "touch", "/work/return")
    elif action == "meta":
        logs = sp.run(
            [*DOCKER, "logs", cid], capture_output=True, check=True, timeout=6
        )
        events = re.findall(
            rb"new metadata leader: (js[123])/drill|(Self is new JetStream cluster metadata leader)",
            logs.stdout,
        )
        return (events[-1][0].decode() or "self") if events else None
    elif action == "diagnosis":
        r = sp.run([*DOCKER, "logs", cid], capture_output=True, timeout=5, check=True)
        t = (r.stdout + r.stderr).decode(errors="replace").lower()
        return [
            k
            for k in (
                "boot ",
                "kernel panic",
                "not found",
                "permission denied",
                "no such file",
                "error",
                "invalid",
                "failed",
                "fatal",
                "initdb",
                "ready to accept",
                "server is ready",
                "timeout",
                "mounted",
                "connection refused",
                "authentication",
                "ssl",
                "pg_basebackup",
                "no space",
                "could not",
                "not permitted",
                "cannot",
                "segfault",
            )
            if k in t
        ]
    else:
        raise RuntimeError("invalid operation")
    return True


async def host():
    addr = run("tailscale", "ip", "-4")
    if "SSH_CONNECTION" in os.environ:
        addr = os.environ["SSH_CONNECTION"].split()[2]
    demand(ipaddress.ip_address(addr) in TAILNET)
    initial = json.loads(sys.stdin.readline())
    nonce, slot = initial["nonce"], initial["slot"]
    demand(re.fullmatch("[a-f0-9]{32}", nonce) and slot in ("A", "B", "C"))
    allow = set(initial["access"])
    demand(all(ipaddress.ip_address(x) in TAILNET for x in allow))
    image = initial["image"]
    demand(re.fullmatch(r"sha256:[0-9a-f]{64}", image))
    cid = run(
        *DOCKER,
        "run",
        "--pull=never",
        "-d",
        "--label",
        "tessora.vm=" + nonce,
        "--label",
        "tessora.drill=" + nonce,
        "--tmpfs",
        "/work:rw,uid=1000,gid=1000,mode=0700,size=420m",
        "--memory=1600m",
        "--cap-drop=ALL",
        "--security-opt=no-new-privileges",
        "-p",
        "127.0.0.1::4222",
        "-p",
        "127.0.0.1::6222",
        "-p",
        "127.0.0.1::5432",
        image,
    )
    servers = []

    async def incoming(reader, writer, target):
        src = writer.get_extra_info("peername")[0]
        if src not in allow:
            writer.close()
            return
        await serve(src, target, reader, writer, 420)

    probe = None
    try:
        ports = {}
        for name, port in (("js", 4222), ("route", 6222), ("pg", 5432)):
            bound = run(*DOCKER, "port", cid, str(port))
            demand(bound.startswith("127.0.0.1:"))
            target = int(bound.split(":")[1])
            server = await asyncio.start_server(
                lambda r, w, p=target: incoming(r, w, p), addr, 0
            )
            servers.append(server)
            ports[name] = server.sockets[0].getsockname()[1]
        send(
            addr=addr,
            ports=ports,
            cid=cid,
            image=run(*DOCKER, "inspect", "-f", "{{.Image}}", cid),
        )
        while line := await asyncio.to_thread(sys.stdin.readline):
            cmd = json.loads(line)
            if cmd["action"] == "stop":
                break
            if cmd["action"] == "probe":
                demand(probe is None)
                probe = asyncio.create_task(
                    asyncio.to_thread(
                        sql,
                        cid,
                        "SET ROLE runner; SET application_name='cut-probe'; INSERT INTO public.sentinel VALUES ('proof')",
                    )
                )
                result = True
            elif cmd["action"] == "pending":
                result = not probe.done()
            elif cmd["action"] == "finish":
                await asyncio.wait_for(probe, 10)
                result = True
            else:
                result = await asyncio.to_thread(execute, cid, nonce, slot, cmd)
            send(result=result)
    finally:
        for s in servers:
            s.close()
        run(*DOCKER, "rm", "-fv", cid)
    send(clean=True)


if __name__ == "__main__":
    asyncio.run(host())
