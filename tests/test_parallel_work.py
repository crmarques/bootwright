"""Exercise the shared agent workflow with real linked worktrees and cheap gates."""

import os
import subprocess
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

WORK = Path(__file__).resolve().parents[1] / ".agents/skills/parallel-work/scripts/work"


class ParallelWork(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.main = self.root / "main checkout"
        self.main.mkdir()
        self.calls = self.root / "calls"
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", CALLS=str(self.calls))
        self.git(self.main, "init", "-q", "-b", "main")
        self.git(self.main, "config", "user.name", "Test")
        self.git(self.main, "config", "user.email", "test@example.invalid")
        (self.main / "Makefile").write_text(
            "focus verify:\n"
            "\t@echo $@ $$(git branch --show-current) $$(git rev-parse HEAD) >> \"$$CALLS\"\n"
            "\t@test ! -f \"$$CALLS.fail-$@\"\n"
        )
        self.commit(self.main, "base")

    def git(self, cwd, *args):
        return subprocess.check_output(["git", *args], cwd=cwd, env=self.env, text=True).strip()

    def commit(self, cwd, name):
        (cwd / name).touch()
        self.git(cwd, "add", ".")
        self.git(cwd, "commit", "-qm", name)
        return self.git(cwd, "rev-parse", "HEAD")

    def work(self, cwd, action, *, fails=False):
        result = subprocess.run([WORK, action], cwd=cwd, env=self.env, capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode != 0, fails, result.stdout + result.stderr)

    def start(self, name):
        path = self.root / name
        self.git(self.main, "worktree", "add", "-qb", name, str(path), "main")
        self.work(path, "start")
        return path

    def test_only_last_task_verifies_combined_main(self):
        a, b = self.start("first"), self.start("second")
        first = self.commit(a, "one")
        self.work(a, "land")
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), first)
        self.assertEqual(self.calls.read_text().splitlines(), [f"focus first {first}"])
        self.commit(b, "two")
        self.work(b, "land", fails=True)  # Needs the new main before testing and landing.
        self.git(b, "rebase", "-q", "main")
        second = self.git(b, "rev-parse", "HEAD")
        self.work(b, "land")
        self.assertEqual(self.calls.read_text().splitlines(), [
            f"focus first {first}", f"focus second {second}", f"verify main {second}",
        ])

    def test_focus_failure_and_dirty_main_preserve_work(self):
        task = self.start("task")
        base = self.git(self.main, "rev-parse", "HEAD")
        self.commit(task, "one")
        failure = self.root / "calls.fail-focus"
        failure.touch()
        self.work(task, "land", fails=True)
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), base)
        failure.unlink()
        (self.main / "local").write_text("keep")
        self.work(task, "land", fails=True)
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), base)
        self.assertEqual((self.main / "local").read_text(), "keep")

    def test_registration_cannot_land_a_different_branch(self):
        task = self.start("task")
        base = self.git(self.main, "rev-parse", "HEAD")
        self.git(task, "switch", "-qc", "unrelated")
        self.commit(task, "other")
        self.work(task, "land", fails=True)
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), base)

    def test_simultaneous_landings_retry_the_stale_task(self):
        tasks = [self.start("first"), self.start("second")]
        for path in tasks:
            self.commit(path, path.name)
        with ThreadPoolExecutor(2) as pool:
            results = list(pool.map(lambda path: subprocess.run(
                [WORK, "land"], cwd=path, env=self.env, capture_output=True, timeout=15,
            ).returncode, tasks))
        self.assertEqual(sorted(results), [0, 1])
        self.assertNotIn("verify", self.calls.read_text())
        stale = tasks[results.index(1)]
        self.git(stale, "rebase", "-q", "main")
        self.work(stale, "land")
        self.assertTrue(all((self.main / path.name).exists() for path in tasks))
        self.assertEqual(self.calls.read_text().count("verify main"), 1)

    def test_failed_verification_can_be_repaired_on_same_branch(self):
        task = self.start("task")
        first = self.commit(task, "one")
        failure = self.root / "calls.fail-verify"
        failure.touch()
        self.work(task, "land", fails=True)
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), first)
        failure.unlink()
        fix = self.commit(task, "repair")
        self.work(task, "land")
        self.assertEqual(self.calls.read_text().splitlines(), [
            f"focus task {first}", f"verify main {first}", f"focus task {fix}", f"verify main {fix}",
        ])

    def test_concurrent_departures_cannot_skip_or_duplicate_pending_verification(self):
        a, b, c = self.start("first"), self.start("second"), self.start("third")
        tip = self.commit(a, "one")
        self.work(a, "land")
        with ThreadPoolExecutor(2) as pool:
            list(pool.map(lambda path: self.work(path, "leave"), (b, c)))
        self.assertEqual(self.calls.read_text().splitlines(), [f"focus first {tip}", f"verify main {tip}"])

    def test_withdrawn_changes_stay_out_of_a_repair(self):
        a, b = self.start("first"), self.start("second")
        tip = self.commit(a, "one")
        self.commit(b, "withdrawn")
        self.work(a, "land")
        failure = self.root / "calls.fail-verify"
        failure.touch()
        self.work(b, "leave", fails=True)
        self.assertEqual(self.git(self.main, "rev-parse", "HEAD"), tip)
        repair = self.start("repair")
        self.work(b, "leave")
        failure.unlink()
        self.commit(repair, "fix")
        self.work(repair, "land")
        self.assertTrue((self.main / "fix").exists())
        self.assertFalse((self.main / "withdrawn").exists())
        self.assertTrue((b / "withdrawn").exists())


if __name__ == "__main__":
    unittest.main()
