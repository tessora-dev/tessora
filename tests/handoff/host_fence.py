"""One-shot Docker management fence, independent of the data connections.

Only the disposable primary created with the controller's random label can
be targeted. No daemon restart, disk reuse or container-name matching.
"""

import json
import re
import subprocess
import sys


def docker(*args):
    return (
        subprocess.check_output(["docker", "--context", "orbstack", *args], timeout=12)
        .decode()
        .strip()
    )


def demand(ok):
    if not ok:
        raise RuntimeError("missing management proof")


def fence(target):
    cid, nonce, network = target["primary"], target["nonce"], target["network"]
    demand(
        re.fullmatch("[a-f0-9]{64}", cid)
        and re.fullmatch("[a-f0-9]{32}", nonce)
        and re.fullmatch("tessora-ha-[a-f0-9]{16}", network)
    )

    def inspect():
        info = json.loads(docker("inspect", "--type", "container", cid))[0]
        cfg = info["HostConfig"]
        labels = info["Config"]["Labels"]
        demand(
            info["Id"] == cid
            and labels.get("tessora.partition") == nonce
            and labels.get("tessora.drill") == network
            and cfg["NetworkMode"] == network
            and cfg["RestartPolicy"]["Name"] in ("no", "")
            and info["RestartCount"] == 0
            and "/var/lib/postgresql/data" in cfg["Tmpfs"]
        )
        return info["State"]

    before = inspect()
    demand(before["Running"] and before["Pid"] > 0)
    demand(
        docker(
            "exec",
            cid,
            "psql",
            "-XqAt",
            "-U",
            "postgres",
            "-d",
            "handoff",
            "-c",
            """SELECT count(*) FROM pg_stat_activity WHERE application_name='cut-probe' AND wait_event='SyncRep'
    AND NOT EXISTS(SELECT FROM pg_stat_replication)""",
        )
        == "1"
    )
    demand(docker("kill", cid) == cid)
    after = inspect()
    demand(
        after["Pid"] == 0
        and after["ExitCode"] == 137
        and after["Status"] == "exited"
        and not after["Running"]
    )
    demand(docker("rm", "-v", cid) == cid)
    demand(not docker("ps", "-aq", "--filter", "id=" + cid))
    return {**target, "removed": True, "exit": 137}


if __name__ == "__main__":
    print(json.dumps(fence(json.load(sys.stdin))))
