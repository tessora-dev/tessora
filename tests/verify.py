"""Offline checks on the design fixtures. No workflow runtime is invoked."""
from pathlib import Path
import json
import yaml
from jsonschema import Draft202012Validator as Validator

root = Path(__file__).resolve().parents[1]

def read(path):
    data = (root / path).read_text(encoding="utf-8")
    return yaml.safe_load(data) if path.endswith(".yaml") else json.loads(data)

def check(condition, detail):
    if not condition:
        raise ValueError(detail)

validators = {}
for name in ("workflow", "message", "capability"):
    schema = read("contracts/" + name + ".schema.json")
    Validator.check_schema(schema)
    validators[name] = Validator(schema)

def graph(name):
    data = read("examples/" + name + ".yaml")
    validators["workflow"].validate(data)
    nodes = {node["id"]: node for node in data["nodes"]}
    check(len(nodes) == len(data["nodes"]), "Duplicate ID")
    pending = [data["start"]]
    visited = set()
    while pending:
        key = pending.pop()
        if key in visited:
            continue
        node = nodes[key]
        visited.add(key)
        check(bool(node["edges"]) == (node["kind"] != "end"), key)
        if node["kind"] in ("fork", "join"):
            check(nodes[node["pair"]]["pair"] == key, key)
        pending.extend(node["edges"].values())
    check(set(nodes) == visited, "Unreachable node")
    for key, node in nodes.items():
        for path in node.get("bind", {}).values():
            if path.startswith("$nodes."):
                check(path.split(".")[1] in nodes, key)
    return nodes

fork = graph("fork")
for branch, port in (("count", "length"), ("echo", "text")):
    capability = read("examples/" + ("length" if branch == "count" else "echo") + ".json")
    validators["capability"].validate(capability)
    for schema in ("inputs", "outputs"):
        Validator.check_schema(capability[schema])
    check(capability["name"] + "@" + capability["version"] == fork[branch]["uses"], branch)
    check(port in capability["outputs"]["properties"], port)
    check(fork[branch]["edges"]["ok"] == "both", branch)

cmd = read("examples/dispatch.json")
res = read("examples/result.json")
for envelope in (cmd, res):
    validators["message"].validate(envelope)
for key in ("tenant", "namespace", "taskId", "executionId", "dispatchId", "pool"):
    check(cmd[key] == res[key], key)
length = read("examples/length.json")
Validator(length["inputs"]).validate(cmd["input"])
Validator(length["outputs"]).validate(res["payload"])
check(len(cmd["input"]["text"]) == res["payload"]["length"], "length")
check(not validators["message"].is_valid(dict(res, epoch=0)), "reject epoch zero")
check(not Validator(length["inputs"]).is_valid({"text": None}), "reject null")

nodes = graph("procurement")
vectors = read("tests/paths.json")
for vector in vectors:
    cursor = "review"
    for visit in vector["steps"]:
        key, outcome = visit.split(".")
        check(key == cursor, visit)
        node = nodes[key]
        if outcome == "*":
            check(node["kind"] == "fork", key)
            for child in node["edges"].values():
                check(set(nodes[child]["edges"].values()) == {node["pair"]}, child)
            cursor = node["pair"]
        else:
            cursor = node["edges"][outcome]
    check(nodes[cursor]["outcome"] == vector["expected"], vector["case"])

rules = read("examples/award.json")["rules"]

def decide(amount):
    matches = [r["role"] for r in rules if amount >= r["minInclusive"] and
               (r["maxExclusive"] is None or amount < r["maxExclusive"])]
    check(len(matches) == 1, amount)
    return matches[0]

for amount, role in [(0,"none"),(49999,"none"),(50000,"head"),(999999,"head"),(1000000,"executive")]:
    check(decide(amount) == role, amount)
case = read("examples/case.json")
selected = next(b for b in case["bids"] if b["vendor"] == case["selected"])
check(decide(int(selected["amount"])) == case["expectedRole"], "award")

api = read("contracts/openapi.json")
operations = [op for methods in api["paths"].values() for op in methods.values()]
check(len({op["operationId"] for op in operations}) == len(operations), "Duplicate API operation")
for path, methods in api["paths"].items():
    for method, operation in methods.items():
        params = operation["parameters"]
        check(all("{" + p["name"] + "}" in path for p in params if p["in"] == "path"), path)
        if method == "post":
            check(any(p["name"] == "Idempotency-Key" for p in params), path)
            Validator.check_schema(operation["requestBody"]["content"]["application/json"]["schema"])
        if method == "put":
            check(operation["operationId"] == "uploadBytes", path)
            Validator.check_schema(operation["requestBody"]["content"]["text/plain"]["schema"])
        for status, response in operation["responses"].items():
            media = "application/json"
            if operation["operationId"] == "downloadBytes" and status == "200":
                media = "text/plain"
            Validator.check_schema(response["content"][media]["schema"])
print(f"PASS: 3 schemas, 2 manifests, 2 graphs, {len(vectors)} routes, 6 award vectors, "
      f"message pair, 2 negative checks and {len(operations)} API operation shapes")

