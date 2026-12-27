"""Reproducible API partitions. Never rewrite the two historical contracts."""
import argparse
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    source = json.loads(Path("profiles/legacy-supported-v2.openapi.json").read_bytes())
    groups = {
        "procurement": {"getPurchase", "changePurchase", "getBid"},
        "newchat": {"getChatCard", "openChatSession", "claimChatTask", "decideChatTask"},
    }
    paths = source.pop("paths")
    all_ops = {op["operationId"] for item in paths.values() for verb, op in item.items() if verb != "parameters"}
    groups["core"] = all_ops.difference(*groups.values())
    if len(groups["core"]) != 36 or sum(map(len, groups.values())) != 43:
        raise ValueError("unexpected operation inventory")
    for profile, ids in groups.items():
        part = {}
        found = set()
        for path, item in paths.items():
            for method, op in item.items():
                if method == "parameters":
                    continue
                name = op["operationId"]
                if name in ids:
                    if name in found:
                        raise ValueError(name)
                    found.add(name)
                    if profile == "core" and "parameters" in op:
                        params = []
                        for param in op["parameters"]:
                            if param.get("name") == "NewChat-Session":
                                if param["in"] != "header" or param["required"]:
                                    raise ValueError("required channel binding")
                            else:
                                params.append(param)
                        op = dict(op, parameters=params)
                    part.setdefault(path, {})[method] = op
                    if "parameters" in item:
                        part[path]["parameters"] = item["parameters"]
        if found != ids:
            raise ValueError(profile)
        contract = dict(source, paths=part, info={"version": "3.0.0", "title": "Tessora " + profile})
        contract["x-tessora-profile"] = profile + "-v3"
        file = Path("profiles", profile + "-v3.openapi.json")
        data = (json.dumps(contract, indent=2, sort_keys=True) + "\n").encode()
        if profile == "core" and any(term in data.lower() for term in
                                     (b"procurement", b"newchat", b"/rfqs/", b"vendor")):
            raise ValueError("domain dependency in core")
        if args.write:
            file.write_bytes(data)
        if file.read_bytes() != data:
            raise ValueError(str(file))
        print(profile, len(found))


if __name__ == "__main__":
    main()
