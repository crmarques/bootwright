"""Tests of `work` in throwaway repositories: python3 -I test_work.py"""

import subprocess
import tempfile
import unittest
from pathlib import Path

WORK = Path(__file__).with_name("work")


def run(cwd, *args):
    done = subprocess.run(args, cwd=cwd, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    return done.returncode, done.stdout


class Work(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.home, self.task = Path(folder.name, "home"), Path(folder.name, "task")
        self.git(Path(folder.name), "init", "-q", "-b", "refactoring", str(self.home))
        self.commit(self.home, "Makefile", "focus:\n\techo $(BASE) >> $(LOG)\nverify:\n\techo full >> $(LOG)\n".replace("$(LOG)", str(Path(folder.name, "log"))))
        self.log = Path(folder.name, "log")
        self.git(self.home, "worktree", "add", "-q", "-b", "work/a", str(self.task))

    def git(self, cwd, *args):
        code, out = run(cwd, "git", "-c", "user.name=t", "-c", "user.email=t@example.com", *args)
        self.assertEqual(code, 0, out)
        return out.strip()

    def commit(self, cwd, name, text):
        Path(cwd, name).write_text(text)
        self.git(cwd, "add", name)
        self.git(cwd, "commit", "-q", "-m", name)

    def tip(self):
        return self.git(self.home, "rev-parse", "refactoring")

    def refused(self, action, words):
        before = self.tip()
        code, out = run(self.task, str(WORK), action)
        self.assertNotEqual(code, 0, out)
        self.assertIn(words, out)
        self.assertEqual(self.tip(), before)

    def test_land_checks_the_change_and_moves_both_branch_and_checkout(self):
        base = self.tip()
        self.commit(self.task, "a", "a")
        code, out = run(self.task, str(WORK), "land")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.tip(), self.git(self.task, "rev-parse", "HEAD"))
        self.assertTrue(Path(self.home, "a").exists())
        self.assertEqual(self.log.read_text().split(), [base])

    def test_land_without_a_checkout_of_the_branch(self):
        self.git(self.home, "switch", "-q", "--detach")
        self.commit(self.task, "a", "a")
        code, out = run(self.task, str(WORK), "land")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.tip(), self.git(self.task, "rev-parse", "HEAD"))

    def test_land_refuses_work_of_others_and_its_own_open_changes(self):
        self.commit(self.task, "a", "a")
        Path(self.home, "theirs").write_text("open")
        self.refused("land", "uncommitted")
        self.assertEqual(Path(self.home, "theirs").read_text(), "open")
        Path(self.home, "theirs").unlink()
        Path(self.task, "mine").write_text("open")
        self.refused("land", "uncommitted")

    def test_land_refuses_an_old_base_and_a_branch_that_moves_during_the_check(self):
        self.commit(self.task, "a", "a")
        self.commit(self.home, "b", "b")
        self.refused("land", "Rebase")
        self.git(self.task, "rebase", "-q", "refactoring")
        move = f"focus:\n\tcd {self.home} && echo c > c && git add c && git -c user.name=t -c user.email=t@example.com commit -qm c\n"
        self.commit(self.task, "Makefile", move)
        code, out = run(self.task, str(WORK), "land")
        self.assertNotEqual(code, 0, out)
        self.assertIn("moved meanwhile", out)
        self.assertEqual(self.git(self.home, "log", "-1", "--format=%s"), "c")

    def test_a_failed_check_lands_nothing(self):
        self.commit(self.task, "Makefile", "focus:\n\tfalse\n")
        self.refused("land", "focus")

    def test_a_call_from_a_subfolder_still_runs_the_check(self):
        Path(self.task, "sub").mkdir()
        self.commit(self.task, "Makefile", "focus:\n\tfalse\n")
        code, out = run(Path(self.task, "sub"), str(WORK), "land")
        self.assertNotEqual(code, 0, out)
        self.assertNotIn("no gate ran", out)

    def test_land_keeps_an_ignored_file_of_the_other_checkout(self):
        self.commit(self.home, ".gitignore", "local\n")
        self.git(self.task, "rebase", "-q", "refactoring")
        Path(self.home, "local").write_text("theirs")
        Path(self.task, "local").write_text("mine")
        self.git(self.task, "add", "-f", "local")
        self.git(self.task, "commit", "-q", "-m", "local")
        before = self.tip()
        code, out = run(self.task, str(WORK), "land")
        self.assertNotEqual(code, 0, out)
        self.assertEqual((Path(self.home, "local").read_text(), self.tip()), ("theirs", before))

    def test_land_refuses_while_another_worktree_rebases_the_branch(self):
        self.commit(self.home, "x", "one")
        self.git(self.task, "rebase", "-q", "refactoring")
        self.git(self.home, "branch", "other")
        self.commit(self.home, "x", "two")
        self.git(self.task, "reset", "-q", "--hard", "refactoring")
        self.commit(self.task, "a", "a")
        other = self.home.with_name("other")
        self.git(self.home, "worktree", "add", "-q", str(other), "other")
        self.commit(other, "x", "three")
        code, out = run(self.home, "git", "-c", "user.name=t", "-c", "user.email=t@example.com", "rebase", "other")
        self.assertNotEqual(code, 0, "the rebase has to stop at a conflict")
        before = self.tip()
        code, out = run(self.task, str(WORK), "land")
        self.assertNotEqual(code, 0, out)
        self.assertEqual(self.tip(), before)

    def test_verify_runs_once_per_commit_and_only_at_the_tip(self):
        self.commit(self.task, "a", "a")
        self.refused("verify", "not at the tip")
        run(self.task, str(WORK), "land")
        for words in ("Verified", "passed already"):
            code, out = run(self.task, str(WORK), "verify")
            self.assertEqual(code, 0, out)
            self.assertIn(words, out)
        self.assertEqual(self.log.read_text().split().count("full"), 1)

    def test_without_a_makefile_land_says_so_and_verify_fails(self):
        self.git(self.task, "rm", "-q", "Makefile")
        self.git(self.task, "commit", "-q", "-m", "no gate")
        code, out = run(self.task, str(WORK), "land")
        self.assertEqual(code, 0, out)
        self.assertIn("no gate ran", out)
        self.refused("verify", "nothing was verified")


if __name__ == "__main__":
    unittest.main()
