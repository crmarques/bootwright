"""Choose and run the local or CI integration checks for a Git comparison."""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
import coverage_floors
import focus

ROOT = Path(__file__).resolve().parents[2]
# Reviewed, private presentation code. Widening this set is a full-gate change.
PRESENTATION = {
    "internal/cli/display.go", "internal/cli/display_test.go",
    "internal/cli/display_style_test.go", "internal/cli/unified.go", "internal/cli/unified_test.go",
}


def document(path: str) -> bool:
    return path.endswith(".md") and (path == "README.md" or
                                      path.startswith(("docs/", "specs/", ".agents/knowledge/")))


def scope(root: Path, base: str, paths: list[str], safety: bool) -> str:
    if not base or not paths or safety:
        return "full"
    if any((root / path).is_symlink() or (not document(path) and not (root / path).is_file()) for path in paths):
        return "full"
    if all(document(path) for path in paths):
        return "docs"
    if all(document(path) or path in PRESENTATION for path in paths):
        return "presentation"
    return "full"


def commands(root: Path, base: str, paths: list[str], tier: str, profile: str) -> list[list[str]]:
    if tier == "full":
        return [["make", "check"]]
    result = [["git", "diff", "--check", base, "--"], ["make", "wheels"]]
    docs = [path for path in paths if document(path)]
    if docs:
        result.extend(focus.documentation_checks(docs))
    if tier == "presentation":
        changed = [path for path in paths if path in PRESENTATION and (root / path).exists()]
        if changed:
            result.append(["sh", "-c", focus.GOFMT, "gofmt", *changed])
        result.extend([["sh", "-c", focus.VET], ["./scripts/go", "test", "-coverprofile=" + profile, "./internal/cli"]])
    return result


def check_presentation_floor(root: Path, profile: Path) -> None:
    package = "internal/cli"
    counts = coverage_floors.go_packages(profile.read_text(), coverage_floors.module_path(root))
    measured = {name: coverage_floors.tenths(*count) for name, count in counts.items()}
    floors = json.loads((root / "scripts/tools/coverage-floors.json").read_text())["go"]
    problems = coverage_floors.violations(measured, {package: floors[package]}, "go")
    if problems:
        raise SystemExit("\n".join(problems))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--classify", action="store_true")
    parser.add_argument("--explain", action="store_true")
    parser.add_argument("--shadow", action="store_true", help="also run the standard gate after a focused code pass")
    args = parser.parse_args()
    base, paths = focus.changed_files(ROOT)
    tier = scope(ROOT, base, paths, os.environ.get("BOOTWRIGHT_SAFETY") == "1")
    if args.classify:
        print(tier)
        return 0
    print(f"verify: {tier}, {len(paths)} changed paths, base {base or 'unknown'}", flush=True)
    with tempfile.TemporaryDirectory() as temp:
        profile = Path(temp, "coverage.out")
        for command in commands(ROOT, base, paths, tier, str(profile)):
            print(shlex.join(command), flush=True)
            if not args.explain:
                start = time.monotonic()
                status = subprocess.run(command, cwd=ROOT).returncode
                print(f"verify: {command[0]} exited {status} in {time.monotonic() - start:.1f}s", flush=True)
                if status:
                    return status if status > 0 else 128 - status
        if tier == "presentation" and not args.explain:
            check_presentation_floor(ROOT, profile)
    if args.shadow and tier == "presentation" and not args.explain:
        return subprocess.run(["make", "check"], cwd=ROOT).returncode
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
