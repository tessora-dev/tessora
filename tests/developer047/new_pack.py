"""Initialize a new standalone pure-task Domain Pack inside an exported 0.36 kit."""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import shutil
import sys

ROOT = Path(__file__).resolve().parent
PACK_ID_RE = re.compile(r"^[a-z][a-z0-9_]{0,30}$")
RESERVED_IDS = frozenset(
    {
        "sdk",
        "text",
        "lab",
        "agent",
        "effect",
        "inspection",
        "classification",
        "maintenance",
        "procurement",
        "gateway",
        "accepted",
    }
)
TEMPLATE_MODULE = b"module developer.invalid/inspection"


def validate_pack_id(pack_id: str) -> None:
    if not isinstance(pack_id, str) or not PACK_ID_RE.fullmatch(pack_id):
        raise ValueError(f"invalid pack ID {pack_id!r}: must match ^[a-z][a-z0-9_]{{0,30}}$")
    if pack_id in RESERVED_IDS:
        raise ValueError(f"reserved pack ID: {pack_id!r}")


def _require_real_dir(path: Path, label: str) -> None:
    if path.is_symlink() or not path.is_dir():
        raise ValueError(f"{label} must be a real directory")


def _read_real_file(path: Path, label: str) -> bytes:
    if path.is_symlink() or not path.is_file():
        raise ValueError(f"{label} must be a real file")
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(path, flags)
    with os.fdopen(fd, "rb") as handle:
        return handle.read()


def _write_new_file(path: Path, data: bytes) -> None:
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(path, flags, 0o644)
    with os.fdopen(fd, "wb") as handle:
        handle.write(data)


def _derive_go_mod(template_mod: bytes, pack_id: str) -> bytes:
    has_lf = template_mod.startswith(TEMPLATE_MODULE + b"\n")
    has_crlf = template_mod.startswith(TEMPLATE_MODULE + b"\r\n")
    if (not has_lf and not has_crlf) or template_mod.count(TEMPLATE_MODULE) != 1:
        raise ValueError("inspection/go.mod must declare module developer.invalid/inspection")
    replacement = f"module developer.invalid/{pack_id}".encode("ascii")
    return template_mod.replace(TEMPLATE_MODULE, replacement, 1)


def _render_main_go(pack_id: str) -> bytes:
    source = (
        "package main\n"
        "\n"
        "import (\n"
        '\t"os"\n'
        "\n"
        '\t"example.com/tessora/sdk/go/pack"\n'
        '\t"example.com/tessora/sdk/go/pack/author"\n'
        ")\n"
        "\n"
        'var version = "1.0.0"\n'
        "\n"
        "func main() {\n"
        f'\tb := author.Pair("{pack_id}", "Custom pack {pack_id}", "evaluate", '
        'pack.Ports{"item": "string", "flagged": "boolean", "strict": "boolean"}, '
        'pack.Ports{"item": "string", "accepted": "boolean"})\n'
        f'\tif author.Serve(b, "{pack_id}.evaluate@"+version, os.Args[1:], os.Stdin, os.Stdout, handle) != nil {{\n'
        "\t\tos.Exit(1)\n"
        "\t}\n"
        "}\n"
        "func handle(in author.Object) (author.Object, error) {\n"
        '\taccepted := !in["flagged"].(bool) && !(version == "1.1.0" && in["strict"].(bool))\n'
        '\treturn author.Object{"item": in["item"], "accepted": accepted}, nil\n'
        "}\n"
    )
    return source.encode("utf-8")


def _render_workflow_yaml(pack_id: str) -> bytes:
    source = (
        "apiVersion: wf/v1\n"
        "kind: Workflow\n"
        "namespace: lab\n"
        f'name: "{pack_id}"\n'
        "version: 1.0.0\n"
        "start: run\n"
        "nodes:\n"
        "- id: run\n"
        "  kind: task\n"
        f"  uses: {pack_id}.evaluate@1.0.0\n"
        '  bind: {item: "$input.item", flagged: "$input.flagged", strict: "$input.strict"}\n'
        "  edges: {ok: done}\n"
        "- id: done\n"
        "  kind: end\n"
        "  outcome: COMPLETED\n"
        '  bind: {item: "$nodes.run.output.item", accepted: "$nodes.run.output.accepted"}\n'
        "  edges: {}\n"
    )
    return source.encode("utf-8")


def _render_vectors_json() -> bytes:
    payload = {
        "input": {
            "item": "sample-1",
            "flagged": False,
            "strict": True,
        },
        "1.0.0": {
            "item": "sample-1",
            "accepted": True,
        },
        "1.1.0": {
            "item": "sample-1",
            "accepted": False,
        },
    }
    return (json.dumps(payload, indent=2) + "\n").encode("utf-8")


def create_pack(pack_id: str, kit_root: Path = ROOT) -> Path:
    validate_pack_id(pack_id)
    _require_real_dir(kit_root, "kit root")

    sdk_dir = kit_root / "sdk"
    _require_real_dir(sdk_dir, "sdk")
    for filename in ("check.py", "Dockerfile", "SDK.sha256"):
        path = kit_root / filename
        if path.is_symlink() or not path.is_file():
            raise ValueError(f"missing or invalid kit file: {filename}")

    inspection_dir = kit_root / "inspection"
    _require_real_dir(inspection_dir, "inspection template")
    go_mod = _derive_go_mod(
        _read_real_file(inspection_dir / "go.mod", "inspection/go.mod"),
        pack_id,
    )
    go_sum = _read_real_file(inspection_dir / "go.sum", "inspection/go.sum")

    dest = kit_root / pack_id
    if dest.exists() or dest.is_symlink():
        raise ValueError(f"destination already exists: {pack_id}")

    files = {
        "go.mod": go_mod,
        "go.sum": go_sum,
        "main.go": _render_main_go(pack_id),
        "workflow.yaml": _render_workflow_yaml(pack_id),
        "vectors.json": _render_vectors_json(),
    }

    dest.mkdir(exist_ok=False)
    try:
        for name, content in files.items():
            _write_new_file(dest / name, content)
    except Exception:
        shutil.rmtree(dest, ignore_errors=True)
        raise
    return dest


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    if len(args) != 1:
        print("usage: python3 -B new_pack.py PACK_ID", file=sys.stderr)
        return 2
    try:
        dest = create_pack(args[0], ROOT)
    except (ValueError, OSError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    print(f"created {dest.name}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
