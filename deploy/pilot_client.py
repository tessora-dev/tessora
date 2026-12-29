"""Admission for the single-host pilot launcher. The Docker daemon and
the operator supplying approved image IDs are trusted. No CLI secret args.
"""
import json
import re
import subprocess

DOCKER = ("docker", "--host=unix:///var/run/docker.sock")


def credential_input(cid, image, network, arguments, read_secret):
    """Resolve a login secret only after checking the exact created client."""
    if not re.fullmatch("[0-9a-f]{64}", cid) or not re.fullmatch("sha256:[0-9a-f]{64}", image):
        raise ValueError("expected immutable IDs")
    spec, = json.loads(subprocess.check_output([*DOCKER, "container", "inspect", cid], timeout=15))
    if spec["Id"] != cid or spec["Image"] != image:
        raise PermissionError("unapproved image")
    host = spec["HostConfig"]
    if (spec["Path"] != "/client" or spec["Args"] != arguments or spec["State"]["Status"] != "created"
            or spec["Mounts"] or not host["ReadonlyRootfs"] or spec["Config"]["User"] != "65534:65534"
            or host["Privileged"] or host["CapAdd"] or host["CapDrop"] != ["ALL"]
            or host["NetworkMode"] != network or host["PidMode"] or host["IpcMode"] not in ("private", "")
            or host["LogConfig"]["Type"] != "none" or host["SecurityOpt"] != ["no-new-privileges"]
            or any(s.startswith(("PG", "DOCKER", "TESSORA")) for s in spec["Config"]["Env"] or [])):
        raise PermissionError("unexpected container configuration")
    return read_secret().encode() + b"\n"
