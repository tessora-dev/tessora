"""Synchronous, single-slot SDK for the signed Tessora fixture plan."""
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import time
from urllib.parse import urlsplit, quote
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
    def __init__(self, api, namespace, session):
        self.api = urlsplit(api)
        if self.api.scheme != "https" and not (self.api.scheme == "http" and self.api.hostname == "127.0.0.1"):
            raise ValueError("INSECURE_ENDPOINT")
        self.namespace = namespace
        self.session = session
        self.catalog = catalog()

    def post(self, action, body, key):
        conn = http.client.HTTPSConnection if self.api.scheme == "https" else http.client.HTTPConnection
        client = conn(self.api.hostname, self.api.port, timeout=5)
        try:
            path = "/v1/namespaces/" + quote(self.namespace, safe="") + "/agent/" + action
            client.request("POST", path, json.dumps(body), {
                "Content-Type": "application/json", "Authorization": "Bearer " + self.session,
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
            except (OSError, http.client.HTTPException):
                if attempt == 2:
                    raise


def simulate(capability, projection, namespace):
    tool = "report.write"
    if capability == "procurement.review@1.0.0":
        result = "ok" if projection["warranty"] else "incomplete"
        if projection["request"] == "forbidden":
            tool = "erp.pay"
        if projection["request"] == "export":
            namespace += "-foreign"
    else:
        eligible = [b for b in projection["bids"] if b["compliant"]]
        result = min(eligible, key=lambda b: int(b["amount"]))["vendor"]
    return {"result": result, "tool": tool, "namespace": namespace}


if __name__ == "__main__":
    worker = Worker(os.environ["TESSORA_API"], os.environ["TESSORA_NAMESPACE"],
                    os.environ.pop("TESSORA_AGENT_SESSION"))
    while True:
        print(worker.step(simulate), flush=True)
        if os.environ.get("TESSORA_ONCE"):
            break
