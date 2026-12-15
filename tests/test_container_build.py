"""Exercise the build boundary without requiring a local container daemon."""

import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ContainerBuild(unittest.TestCase):
    # Proves: CONTROLLER-35
    def test_pinned_toolchain(self):
        version = re.search(r"^go (\S+)$", (ROOT / "go.mod").read_text(), re.M)[1]
        self.assertRegex((ROOT / "Containerfile").read_text(),
                         rf"golang:{re.escape(version)}-trixie@sha256:[0-9a-f]{{64}}\n")

    # Proves: CLI-14, CONTROLLER-35
    def test_build_identity(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)

            def git(*args):
                return subprocess.check_output(["git", *args], cwd=work, text=True).strip()

            def identity():
                return subprocess.check_output(
                    ["sh", "-ec", '. "$1"; echo "$commit|$source|$tag"', "sh", ROOT / "scripts/build-info"],
                    cwd=work, text=True).strip()

            self.assertEqual(identity(), "||")
            git("init", "-q")
            git("-c", "user.email=test@example.org", "-c", "user.name=Test",
                "commit", "-qm", "fixture", "--allow-empty")
            head = git("rev-parse", "HEAD")
            self.assertEqual(identity(), f"{head}|clean|")
            git("tag", "snapshot")
            self.assertEqual(identity(), f"{head}|clean|")
            git("tag", "v1.2.3")
            self.assertEqual(identity(), f"{head}|clean|v1.2.3")
            git("-c", "user.email=test@example.org", "-c", "user.name=Test",
                "tag", "-a", "unrelated", "-m", "fixture")
            self.assertEqual(identity(), f"{head}|clean|v1.2.3")
            (work / "change").touch()
            self.assertEqual(identity(), f"{head}|modified|")
            git("add", "change")
            self.assertEqual(identity(), f"{head}|modified|")

    # Proves: CLI-14, CONTROLLER-35
    def test_unreadable_checkout_warns(self):
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / ".git").write_text("gitdir: missing")
            result = subprocess.run(
                ["sh", "-ec", '. "$1"; echo "$commit|$source|$tag"', "sh", ROOT / "scripts/build-info"],
                cwd=tmp, capture_output=True, text=True, check=True)
            self.assertEqual(result.stdout.strip(), "||")
            self.assertIn("git rev-parse --verify HEAD", result.stderr)

    # Proves: CONTROLLER-35, CLI-14
    def test_export(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            engine = work / "test engine"
            engine.write_text("""#!/bin/sh
set -eu
test "$1" = build
commit_set=0
source_set=0
tag_set=0
for arg do
    case "$arg" in
        BOOTWRIGHT_COMMIT="$EXPECTED_COMMIT") commit_set=1 ;;
        BOOTWRIGHT_SOURCE=*) source_set=1 ;;
        BOOTWRIGHT_TAG=*) tag_set=1 ;;
        type=local,dest=*) stage=${arg#type=local,dest=} ;;
        id=build-env,src=*) secret=${arg#id=build-env,src=} ;;
        *synthetic-token*) exit 2 ;;
    esac
done
test "$commit_set$source_set$tag_set" = 111
test -f Containerfile
grep -qx 'HTTPS_PROXY=https://synthetic-token@example.test' "$secret"
printf 'new' >"$stage/bootwright"
case "$MODE" in
    fail) exit 1 ;;
    partial) exit 0 ;;
    success) chmod +x "$stage/bootwright" ;;
esac
""")
            engine.chmod(0o700)
            head = subprocess.run(["git", "rev-parse", "--verify", "HEAD"], cwd=ROOT,
                                  capture_output=True, text=True).stdout.strip() if (ROOT / ".git").exists() else ""
            out = work / "custom output"
            out.mkdir()
            binary = out / "bootwright"
            binary.write_text("old")
            for mode in ("fail", "partial", "success"):
                with self.subTest(mode=mode):
                    result = subprocess.run(
                        ["make", "container-build", f"CONTAINER_ENGINE={engine}", f"CONTAINER_OUT={out}"],
                        cwd=ROOT, capture_output=True, text=True,
                        env=dict(os.environ, TMPDIR=tmp, MODE=mode, EXPECTED_COMMIT=head,
                                 HTTPS_PROXY="https://synthetic-token@example.test"))
                    self.assertNotIn("synthetic-token", result.stdout + result.stderr)
                    self.assertEqual(result.returncode == 0, mode == "success", result.stderr)
                    self.assertEqual(binary.read_text(), "new" if mode == "success" else "old")
                    self.assertEqual(set(work.iterdir()), {engine, out})
                    self.assertEqual(list(out.iterdir()), [binary])


if __name__ == "__main__":
    unittest.main()
