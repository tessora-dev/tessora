"""Synchronous, single-slot SDK for the signed Tessora fixture plan."""
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import time
from urllib.parse import urlsplit
import uuid

LOCK = "8c2d4d8f436c50ddeec111011eb98278bba8ff915ad5eec59381451e5eadac71"


def catalog():
    data = (Path(__file__).resolve().parents[2] / "examples/agents.json").read_bytes()
    if hashlib.sha256(data).hexdigest() != LOCK:
        raise ValueError("UNTRUSTED_MANIFEST")
    return {m["name"] + "@" + m["version"]: m for m in json.loads(data)}


def validate(schema, value):
    """Closed subset used by the two digest-pinned JSON schemas."""
    kind = schema["type"]
    if kind == "object":
        if type(value) is not dict or set(value) != set(schema["required"]):
            raise ValueError("INVALID_SCHEMA")
        for field, item in value.items():
            validate(schema["properties"][field], item)
    elif kind == "array":
        if type(value) is not list or not schema["minItems"] <= len(value) <= schema["maxItems"]:
            raise ValueError("INVALID_SCHEMA")
        for item in value:
            validate(schema["items"], item)
    elif kind == "string":
        if (type(value) is not str or not schema.get("minLength", 0) <= len(value) <= schema.get("maxLength", 65536)
                or value not in schema.get("enum", [value])
                or ("pattern" in schema and not re.fullmatch(schema["pattern"], value))):
            raise ValueError("INVALID_SCHEMA")
    elif kind != "boolean" or type(value) is not bool:
        raise ValueError("INVALID_SCHEMA")


class Worker:
    """Talks only to the Runtime sidecar in its own pod, which forwards the
    two commands to the Controller over NATS. The worker holds no broker
    credential and no Controller address."""

    def __init__(self, runtime, namespace, token):
        self.api = urlsplit(runtime)
        if self.api.scheme != "http" or self.api.hostname != "127.0.0.1" or self.api.path not in ("", "/"):
            raise ValueError("INSECURE_ENDPOINT")
        self.namespace = namespace
        # The sidecar writes a new token file each time it starts.
        self.token = Path(token)
        self.catalog = catalog()

    def post(self, action, body, key):
        client = http.client.HTTPConnection(self.api.hostname, self.api.port, timeout=5)
        try:
            client.request("POST", "/v1/agent/" + action, json.dumps(body), {
                "Content-Type": "application/json", "Authorization": "Bearer " + self.token.read_text().strip(),
                "Idempotency-Key": key})
            res = client.getresponse()
            if res.status != 200:
                raise RuntimeError("AGENT_HTTP_" + str(res.status))
            return json.loads(res.read(65536))
        finally:
            client.close()

    def step(self, handler):
        job = self.post("claim", {"manifest": LOCK}, uuid.uuid4().hex)
        if job.get("idle"):
            return "IDLE"
        if job["manifest"] != LOCK:
            raise ValueError("UNTRUSTED_MANIFEST")
        spec = self.catalog[job["capability"]]
        start = time.monotonic()
        if job["stage"] == "model":
            validate(spec["inputs"], job["input"])
            output = handler(job["capability"], job["input"], self.namespace)
            validate(spec["outputs"], output)
        elif job["stage"] == "tool" and job["input"] == {}:
            # Only the kernel can commit the previously authorized report.
            output = {}
        else:
            raise ValueError("INVALID_SCHEMA")
        body = {"id": job["id"], "lease": job["lease"], "output": output}
        for attempt in range(3):
            if time.monotonic() - start >= spec["timeoutSeconds"]:
                raise TimeoutError("STALE_LEASE")
            try:
                return self.post("complete", body, job["lease"])["state"]
            except (OSError, http.client.HTTPException, RuntimeError) as err:
                # The sidecar answers 503 when the Controller's reply did not
                # reach it. The lease is the key, so the same completion is
                # safe to send again. A refusal is final, and so is a claim.
                if attempt == 2 or isinstance(err, RuntimeError) and str(err) != "AGENT_HTTP_503":
                    raise


def simulate(capability, projection, namespace):
    """Compatibility entry point for the original isolated example worker."""
    from runpy import run_path

    source = Path(__file__).resolve().parents[2] / "examples/procurement/agent.py"
    return run_path(str(source))["simulate"](capability, projection, namespace)


if __name__ == "__main__":
    worker = Worker(os.environ.get("TESSORA_RUNTIME", "http://127.0.0.1:7410"), os.environ["TESSORA_NAMESPACE"],
                    os.environ.get("TESSORA_RUNTIME_TOKEN", "/var/run/tessora/token"))
    while True:
        print(worker.step(simulate), flush=True)
        if os.environ.get("TESSORA_ONCE"):
            break
