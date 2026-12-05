"""Run the release candidate's host-independent gates and pinned continuation test."""

import json
import os
from pathlib import Path
import platform
import re
import subprocess
import sys


def checkout(root: Path, path: Path, revision: str) -> None:
    subprocess.run(["git", "init", "--quiet", str(path)], check=True)
    subprocess.run(["git", "fetch", "--quiet", "--no-tags", str(root), revision],
                   cwd=path, check=True)
    subprocess.run(["git", "checkout", "--quiet", "--detach", revision], cwd=path, check=True)


def qualify(root: Path, work: Path, candidate: str) -> None:
    if (platform.system(), platform.machine()) != ("Linux", "x86_64"):
        raise SystemExit("release qualification requires Linux amd64 for removal and continuation")
    isolated, baseline = work / "candidate", work / "baseline"
    checkout(root, isolated, candidate)
    revision = json.loads((isolated / "scripts/tools/fix-pack-baseline.json").read_text())["revision"]
    if not re.fullmatch("[0-9a-f]{40}", revision):
        raise SystemExit("release qualification requires a pinned fix-pack baseline commit")
    subprocess.run(["git", "cat-file", "-e", revision + "^{commit}"], cwd=root, check=True)
    cache = subprocess.check_output(["./scripts/cache-dir"], cwd=root, text=True).strip()
    env = dict(os.environ, BOOTWRIGHT_ANSIBLE_CHECK_FULL="1", BOOTWRIGHT_TEST_ALL_SHELLS="1",
               BOOTWRIGHT_CACHE_DIR=str((root / cache).resolve()))
    checkout(root, baseline, revision)
    for target in (["check"], ["race"], ["cover"], ["walk"], ["fix-pack", "FIX_PACK_BASE=" + str(baseline)]):
        print("release qualification: " + target[0], flush=True)
        subprocess.run(["make", *target], cwd=isolated, env=env, check=True)


if __name__ == "__main__":
    try:
        qualify(Path(__file__).resolve().parents[2], Path(sys.argv[1]), sys.argv[2])
    except subprocess.CalledProcessError as failure:
        sys.exit(str(failure))
