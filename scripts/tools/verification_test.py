"""Regression tests for changed-path and release qualification decisions."""

from pathlib import Path
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import focus
import qualify_release
import verification


class SelectionTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def paths(self, *names):
        for name in names:
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.touch()
        return list(names)

    def test_safe_routes_and_fail_closed_fallback(self):
        docs = self.paths("docs/development.md")
        cli = self.paths("internal/cli/unified.go")
        for paths, base, safety, want in (
            (docs, "base", False, "docs"),
            (["docs/removed.md", *docs], "base", False, "docs"),
            (docs + cli, "base", False, "presentation"),
            (cli, "base", True, "full"),
            (docs, "", False, "full"),
            (["internal/cli/unified_test.go"], "base", False, "full"),
        ):
            with self.subTest(paths=paths, want=want):
                self.assertEqual(verification.scope(self.root, base, paths, safety), want)
        for path in self.paths("scripts/tools/go.mod", "internal/controller/stagelocal/assets.json",
                               ".github/workflows/check.yml", "ansible/README.md", "unknown.md"):
            self.assertEqual(verification.scope(self.root, "base", docs + [path], False), "full")

    def test_guide_uses_its_own_parity_and_spec_keeps_all_contract_checks(self):
        guide = str(focus.documentation_checks(["docs/development.md"]))
        self.assertIn("TestTheDevelopmentGuideStatesTheLockedMinorAndABIs", guide)
        self.assertNotIn("./cmd/bootwright", guide)
        self.assertEqual(focus.documentation_checks(["specs/ceph.md"]), [["make", "docs-check"]])

    def test_nested_module_and_tagged_completion_are_selected(self):
        paths = self.paths("scripts/tools/release/release.go", "test/completion/completion_test.go")
        commands = [step[2] for step in focus.plan(self.root, "base", paths)]
        self.assertIn(["./scripts/go", "-C", "scripts/tools", "test", "./release"], commands)
        self.assertIn(["make", "completion-test"], commands)

    def test_explicit_base_resolves_renames_and_unknown_history(self):
        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.test",
                 "-c", "commit.gpgsign=false", *args], cwd=self.root, text=True).strip()

        git("init", "-q")
        self.paths("docs/old.md")
        (self.root / "scripts").mkdir()
        shutil.copy(Path(focus.__file__).parents[1] / "quick-test", self.root / "scripts")
        git("add", ".")
        git("commit", "-qm", "base")
        base = git("rev-parse", "HEAD")
        git("mv", "docs/old.md", "docs/new.md")
        with mock.patch.dict(os.environ, BOOTWRIGHT_VERIFY_BASE=base):
            self.assertEqual(focus.changed_files(self.root), (base, ["docs/new.md", "docs/old.md"]))
        with mock.patch.dict(os.environ, BOOTWRIGHT_VERIFY_BASE="0" * 40):
            self.assertEqual(focus.changed_files(self.root), ("", []))

    def test_a_document_symlink_needs_the_full_gate(self):
        path = self.root / "README.md"
        path.symlink_to("elsewhere")
        self.assertEqual(verification.scope(self.root, "base", ["README.md"], False), "full")


class QualificationTest(unittest.TestCase):
    def test_runs_all_checks_on_the_candidate_and_stops_on_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            repo, bin_dir = root / "repo", root / "bin"
            for path in (repo / "scripts/tools", bin_dir):
                path.mkdir(parents=True)

            def git(*args):
                return subprocess.check_output(
                    ["git", "-c", "user.name=Test", "-c", "user.email=test@example.test", "-c",
                     "commit.gpgsign=false", *args], cwd=repo, text=True).strip()

            git("init", "-q")
            git("commit", "--allow-empty", "-qm", "baseline")
            baseline = git("rev-parse", "HEAD")
            (repo / "scripts/tools/fix-pack-baseline.json").write_text('{"revision":"' + baseline + '"}')
            cache = repo / "scripts/cache-dir"
            cache.write_text('#!/bin/sh\nprintf "%s\\n" ".cache"\n')
            cache.chmod(0o755)
            git("add", ".")
            git("commit", "-qm", "candidate")
            candidate = git("rev-parse", "HEAD")
            (repo / "scripts/tools/fix-pack-baseline.json").write_text('{"revision":"' + candidate + '"}')
            make = bin_dir / "make"
            make.write_text(
                '#!/bin/sh\nset -eu\n'
                'test "$BOOTWRIGHT_TEST_ALL_SHELLS/$BOOTWRIGHT_ANSIBLE_CHECK_FULL" = 1/1\n'
                'test "$(git rev-parse HEAD)" = "$CANDIDATE"\n'
                'printf "%s\\n" "$1" >>"$RESULTS"\n'
                'if [ "$1" = fix-pack ]; then\n'
                '    test "$(git -C "${2#FIX_PACK_BASE=}" rev-parse HEAD)" = "$BASELINE"\n'
                'fi\n'
                'test "$1" != "${FAIL:-}"\n'
            )
            make.chmod(0o755)
            for failure, expected in (("", "check race cover walk fix-pack"), ("cover", "check race cover")):
                work = Path(tempfile.mkdtemp(dir=root))
                results = work / "results"
                with (mock.patch.object(qualify_release.platform, "system", return_value="Linux"),
                      mock.patch.object(qualify_release.platform, "machine", return_value="x86_64"),
                      mock.patch.dict(os.environ, PATH=str(bin_dir) + os.pathsep + os.environ["PATH"],
                                      CANDIDATE=candidate, BASELINE=baseline, RESULTS=str(results), FAIL=failure)):
                    if failure:
                        with self.assertRaises(subprocess.CalledProcessError):
                            qualify_release.qualify(repo, work, candidate)
                    else:
                        qualify_release.qualify(repo, work, candidate)
                self.assertEqual(results.read_text().split(), expected.split())
                self.assertEqual(git("status", "--porcelain"), "M scripts/tools/fix-pack-baseline.json")


if __name__ == "__main__":
    unittest.main()
