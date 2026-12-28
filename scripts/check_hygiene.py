#!/usr/bin/env python3
"""Check repository size, file-header, and generated-asset hygiene gates."""
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
REQUIRED = ["AGENTS.md", "docs/architecture.md", "docs/README.md", "frontend/console/build.json", "scripts/build_frontend.py"]
# CSP script-src 'self' 会拦截内联事件与 javascript: URL；控制台模板必须走 data-rl-* 事件委托。
INLINE_EVENT_RE = re.compile(r"""\bon(?:click|change|input|submit|keydown|keyup|focus|blur|error|load|mouseover|mouseout|dblclick)\s*=\s*["']""")
JS_URL_RE = re.compile(r"""href\s*=\s*["']javascript:""")


def line_count(path):
    return len(path.read_text(encoding="utf-8").splitlines())


def has_header(path):
    lines = path.read_text(encoding="utf-8").splitlines()
    package_at = next((i for i, line in enumerate(lines) if line.startswith("package ")), None)
    if package_at is None:
        return False
    for line in lines[:package_at]:
        stripped = line.strip()
        if stripped.startswith("//") and not stripped.startswith("//go:build") and stripped != "//":
            return True
    return False


def main():
    errors = []
    stats = []
    for path in sorted(ROOT.rglob("*.go")):
        if ".git" in path.parts:
            continue
        n = line_count(path)
        stats.append((n, path))
        if n > 800:
            errors.append(f"{path.relative_to(ROOT)}: {n} lines (> 800)")
        if not path.name.endswith("_test.go") and not has_header(path):
            errors.append(f"{path.relative_to(ROOT)}: missing file responsibility header")
    frontend_stats = []
    for path in sorted((ROOT / "frontend/console").rglob("*")):
        if path.suffix not in (".js", ".css") or not path.is_file():
            continue
        n = line_count(path)
        frontend_stats.append((n, path))
        if n > 600:
            errors.append(f"{path.relative_to(ROOT)}: {n} lines (> 600)")
        if path.suffix == ".js":
            text = path.read_text(encoding="utf-8")
            if INLINE_EVENT_RE.search(text):
                errors.append(f"{path.relative_to(ROOT)}: inline event handler would be blocked by CSP script-src 'self'")
            if JS_URL_RE.search(text):
                errors.append(f"{path.relative_to(ROOT)}: javascript: URL would be blocked by CSP script-src 'self'")
    for asset in (ROOT / "views2-patch/assets/relay.js", ROOT / "views2-patch/assets/relay.css"):
        if not asset.is_file() or "GENERATED" not in asset.read_text(encoding="utf-8")[:300] or "DO NOT EDIT" not in asset.read_text(encoding="utf-8")[:300]:
            errors.append(f"{asset.relative_to(ROOT)}: missing GENERATED/DO NOT EDIT marker")
    for required in REQUIRED:
        if not (ROOT / required).is_file():
            errors.append(f"missing required file: {required}")
    if errors:
        print("\n".join(errors), file=sys.stderr)
        return 1
    max_go = max(stats) if stats else (0, None)
    max_js = max(frontend_stats) if frontend_stats else (0, None)
    print(f"hygiene ok: {len(stats)} Go files, max {max_go[0]} lines ({max_go[1].relative_to(ROOT)}); "
          f"{len(frontend_stats)} frontend chunks, max {max_js[0]} lines ({max_js[1].relative_to(ROOT)})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
