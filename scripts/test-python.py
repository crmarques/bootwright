#!/usr/bin/env python3
"""Run every Python test file in its own process, several at a time. Name what was skipped, because it proves nothing.
Before that, compile each Python file: a warning there would come with every call on a newer Python.

    python3 -I -B scripts/test-python.py [part of a path]...
"""
import collections
import concurrent.futures
import os
import pathlib
import re
import subprocess
import sys
import warnings

HERE = pathlib.Path(__file__).resolve().parent.parent


def run(path):
    done = subprocess.run([sys.executable, "-I", "-B", str(path), "-v"], capture_output=True, text=True, timeout=1800, cwd="/")
    return path, done.returncode, done.stdout + done.stderr


def warned():
    """How many files the compiler refuses or warns about."""
    warnings.simplefilter("error")
    failed = 0
    for path in sorted(p for folder in ("runtime", "extensions", "addons", "scripts") for p in (HERE / folder).rglob("*.py")):
        try:
            compile(path.read_text(), str(path), "exec")
        except (SyntaxError, Warning) as e:
            failed += 1
            print(f"--- {path.relative_to(HERE)}: {e}")
    return failed


def main():
    wanted = sys.argv[1:]
    files = [p for folder in ("runtime", "extensions", "addons") for p in sorted((HERE / folder).rglob("test_*.py"))]
    files = [p for p in files if not wanted or any(w in str(p) for w in wanted)]
    count, failed = 0, warned()
    skipped = collections.Counter()
    with concurrent.futures.ThreadPoolExecutor(os.cpu_count()) as pool:
        for path, status, output in pool.map(run, files):
            ran = re.search(r"^Ran (\d+) tests?", output, re.M)
            count += int(ran[1]) if ran else 0
            skipped.update((path.relative_to(HERE), reason[1:-1]) for reason in re.findall(r"\.\.\. skipped (.+)$", output, re.M))
            if status or not ran or ran[1] == "0":
                failed += 1
                shown = re.sub(r"^.*\.\.\. ok\n", "", output, flags=re.M)
                print(f"--- {path.relative_to(HERE)} (exit {status})\n{shown}")
    for (path, reason), number in skipped.items():
        print(f"skipped: {number} in {path}: {reason}")
    print(f"{len(files)} files, {count} tests, {sum(skipped.values())} skipped, {failed} files failed")
    return 1 if failed or not files else 0


if __name__ == "__main__":
    sys.exit(main())
