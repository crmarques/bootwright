"""Run the collection's unit tests: every test_*.py under the collection's tests/unit, each in its own process.

The files keep their pytest form and run through tests/pytest_shim.py, which
stands in for pytest, so the host needs nothing beyond ansible-core.

    python3 -I -B tests/test_collection_units.py                 every file, in parallel
    python3 -I -B tests/test_collection_units.py FILE... [-k X]  the named files, with unittest's -k filter
    python3 -I -B tests/test_collection_units.py --changed BASE  the files that the change since BASE can break
"""

import concurrent.futures
import importlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
COLLECTION = ROOT / "ansible/collections/ansible_collections/bootwright/core"
UNIT = COLLECTION / "tests/unit"
sys.path.insert(0, str(Path(__file__).resolve().parent))
import pytest_shim  # noqa: E402


def test_files(root=UNIT):
    return sorted(root.rglob("test_*.py"))


def module_name(path):
    return ".".join(path.resolve().relative_to(ROOT / "ansible/collections").with_suffix("").parts)


def run_file(path, patterns, verbosity):
    """Run one file with a temporary directory that only this user can enter, as the modules' ownership checks require of a parent."""
    base = ROOT / ".cache/collection-unit"
    base.mkdir(parents=True, exist_ok=True)
    area = tempfile.mkdtemp(prefix="run-", dir=base)
    os.environ["TMPDIR"], os.environ["PYTHONDONTWRITEBYTECODE"], tempfile.tempdir = area, "1", area
    try:
        sys.modules["pytest"] = pytest_shim
        module = importlib.import_module(module_name(path))
        loader = unittest.TestLoader()
        loader.testNamePatterns = ["*" + pattern + "*" for pattern in patterns] or None
        result = unittest.TextTestRunner(verbosity=verbosity).run(pytest_shim.suite(module, loader))
        return 0 if result.wasSuccessful() else 1
    finally:
        shutil.rmtree(area, ignore_errors=True)


def child(path):
    environment = dict({key: value for key, value in os.environ.items() if key != "PYTHONPATH"}, PYTHONDONTWRITEBYTECODE="1")
    done = subprocess.run([sys.executable, "-I", "-B", str(Path(__file__).resolve()), str(path)], cwd=ROOT, env=environment,
                          capture_output=True, text=True, check=False)
    return path, done.returncode, done.stdout + done.stderr


def summary(output):
    """The failing test names of one file's run, or the end of its output when it did not get as far as running."""
    names = [line.split(" (", 1)[0] for line in output.splitlines() if line.startswith(("FAIL: ", "ERROR: "))]
    if not names:
        return output[-3000:]
    return "\n".join(names[:30] + (["... and %d more" % (len(names) - 30)] if len(names) > 30 else [])) + "\nrerun the file alone for the details"


def changed(base):
    tracked = subprocess.run(["git", "diff", "--name-only", "-z", "--no-renames", base], cwd=ROOT, capture_output=True, text=True, check=True)
    untracked = subprocess.run(["git", "ls-files", "-z", "--others", "--exclude-standard"], cwd=ROOT, capture_output=True, text=True, check=True)
    return sorted(set(name for name in (tracked.stdout + untracked.stdout).split("\0") if name))


def select(names):
    """The test files a change can break: those naming a changed plugin or helper, or all of them for a change nothing names."""
    prefix = str(COLLECTION.relative_to(ROOT)) + "/"
    files = test_files()
    texts = {path: path.read_text(encoding="utf-8", errors="replace") for path in files}
    picked = set()
    for name in names:
        if name == "tests/pytest_shim.py" or name == "tests/test_collection_units.py":
            return files
        if not name.startswith(prefix):
            continue
        relative = name[len(prefix):]
        stem = Path(relative).stem
        if relative.startswith("tests/unit/") and Path(relative).name.startswith("test_") and relative.endswith(".py"):
            picked.add(ROOT / name)
        elif relative.startswith(("plugins/", "tests/unit/")):
            picked.update(path for path, text in texts.items() if re.search(r"(?<![\w])" + re.escape(stem) + r"(?![\w])", text)
                          or re.search(re.escape(Path(relative).name), text))
        else:
            return files
    return sorted(path for path in picked if path.exists())


def main(argv):
    if argv[:1] == ["--changed"]:
        files = select(changed(argv[1]))
        if not files:
            print("collection unit tests: no file selected")
            return 0
    else:
        names = [item for item in argv if not item.startswith("-")]
        flags = [item for item in argv if item.startswith("-")]
        patterns = [argv[argv.index("-k") + 1]] if "-k" in argv else []
        names = [item for item in names if item not in patterns]
        if names:
            if len(names) == 1:
                return run_file(Path(names[0]).resolve(), patterns, 2 if "-v" in flags else 1)
            files = [Path(item).resolve() for item in names]
        else:
            files = test_files()
    failed = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=os.cpu_count() or 4) as pool:
        for path, code, output in pool.map(child, files):
            if code:
                failed += 1
                print("FAILED " + str(path.relative_to(ROOT)) + "\n" + summary(output))
    print(f"collection unit tests: {len(files) - failed} of {len(files)} files passed")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
