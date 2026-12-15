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

    # Proves: CONTROLLER-35
    def test_export(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            engine = work / "test engine"
            engine.write_text("""#!/bin/sh
set -eu
test "$1" = build
for arg do
    case "$arg" in
        type=local,dest=*) stage=${arg#type=local,dest=} ;;
        id=build-env,src=*) secret=${arg#id=build-env,src=} ;;
        *synthetic-token*) exit 2 ;;
    esac
done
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
            out = work / "custom output"
            out.mkdir()
            binary = out / "bootwright"
            binary.write_text("old")
            for mode in ("fail", "partial", "success"):
                with self.subTest(mode=mode):
                    result = subprocess.run(
                        ["make", "container-build", f"CONTAINER_ENGINE={engine}", f"CONTAINER_OUT={out}"],
                        cwd=ROOT, capture_output=True, text=True,
                        env=dict(os.environ, TMPDIR=tmp, MODE=mode,
                                 HTTPS_PROXY="https://synthetic-token@example.test"))
                    self.assertNotIn("synthetic-token", result.stdout + result.stderr)
                    self.assertEqual(result.returncode == 0, mode == "success", result.stderr)
                    self.assertEqual(binary.read_text(), "new" if mode == "success" else "old")
                    self.assertEqual(set(work.iterdir()), {engine, out})
                    self.assertEqual(list(out.iterdir()), [binary])


if __name__ == "__main__":
    unittest.main()
