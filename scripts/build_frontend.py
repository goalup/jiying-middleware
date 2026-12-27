#!/usr/bin/env python3
"""Build frontend/console source chunks into runtime assets deterministically."""
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = ROOT / "frontend/console/build.json"
HEADER = "/* GENERATED — DO NOT EDIT. Source: frontend/console; build: python3 scripts/build_frontend.py */\n"


def render(output):
    value = output.get("type")
    if value not in ("js", "css"):
        raise ValueError(f"unsupported output type: {value!r}")
    chunks = output.get("chunks")
    if not isinstance(chunks, list) or not chunks:
        raise ValueError("chunks must be a non-empty list")
    if len(chunks) != len(set(chunks)):
        raise ValueError(f"duplicate chunk in {output.get('output')}")
    body = []
    for chunk in chunks:
        path = ROOT / "frontend/console" / chunk
        if not path.is_file():
            raise FileNotFoundError(f"missing chunk: {chunk}")
        body.append(path.read_text(encoding="utf-8"))
    suffix = output.get("suffix", "")
    prefix = output.get("prefix", "")
    return HEADER + prefix + "".join(body) + suffix


def main():
    check = "--check" in sys.argv[1:]
    try:
        manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
        outputs = manifest.get("outputs")
        if not isinstance(outputs, list):
            raise ValueError("manifest outputs must be a list")
        seen = set()
        pending = []
        for output in outputs:
            target = output.get("output")
            if not target or target in seen:
                raise ValueError(f"invalid or duplicate output: {target!r}")
            seen.add(target)
            pending.append((ROOT / target, render(output)))
        if check:
            drifted = [str(path.relative_to(ROOT)) for path, expected in pending
                       if not path.is_file() or path.read_text(encoding="utf-8") != expected]
            if drifted:
                print("frontend drift: " + ", ".join(drifted), file=sys.stderr)
                return 1
            print(f"frontend check ok ({len(pending)} outputs)")
            return 0
        for path, text in pending:
            path.parent.mkdir(parents=True, exist_ok=True)
            temp = path.with_suffix(path.suffix + ".tmp")
            temp.write_text(text, encoding="utf-8")
            temp.replace(path)
        print(f"frontend built ({len(pending)} outputs)")
        return 0
    except (OSError, ValueError, json.JSONDecodeError) as exc:
        print(f"frontend error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
