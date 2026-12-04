"""Tests of the acceptance report; run: python3 -I -B acceptance_report_test.py."""

from __future__ import annotations

from pathlib import Path
import importlib.util
import re
import subprocess
import sys
import tempfile
import unittest

TOOL = Path(__file__).with_name("acceptance_report.py")
SPECIFICATION = importlib.util.spec_from_file_location("acceptance_report", TOOL)
report = importlib.util.module_from_spec(SPECIFICATION)
SPECIFICATION.loader.exec_module(report)


def row(item: str, delivery: str) -> str:
    return f"| [{item}](#{item.lower()}) | new | defect | CLI | Outcome | none | Specified | {delivery} |"


def line(environment: str, batch: str, origin: str) -> str:
    return f"**Live acceptance:** environment {environment}; batch {batch}; origin {origin}."


def page(items: list[tuple[str, str, str | None]]) -> str:
    rows = "\n".join(row(item, delivery) for item, delivery, _ in items)
    sections = "".join(f"\n### {item}\n\nDetail.\n" + (f"\n{text}\n" if text else "") for item, _, text in items)
    return f"# M1\n\n## Items\n\n| ID |\n| --- |\n{rows}\n\n## Item detail\n{sections}"


def ledger(rows: list[str]) -> str:
    return "# Ledger\n\n## Acceptance track\n\n" + report.TRACK_HEADER + "\n| --- | --- | --- | --- |\n" + "\n".join(rows) + "\n\n## Next\n"


class ReportTest(unittest.TestCase):
    def tree(self, pages: dict[str, str], rows: list[str]) -> Path:
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name)
        (root / "specs/milestones").mkdir(parents=True)
        (root / "docs").mkdir()
        for name, text in pages.items():
            (root / "specs/milestones" / name).write_text(text, encoding="utf-8")
        (root / "docs/acceptance.md").write_text(ledger(rows), encoding="utf-8")
        return root

    def run_tool(self, root: Path, *arguments: str) -> subprocess.CompletedProcess:
        return subprocess.run([sys.executable, "-I", "-B", str(TOOL), "--root", str(root), *arguments],
                              capture_output=True, text=True, check=False)

    def test_counts_split_the_backlog_from_the_new_items_by_phase_and_environment(self):
        root = self.tree({
            "m1.md": page([
                ("B1", "awaiting operator acceptance, X1", line("libvirt-lab", "P1", "backlog")),
                ("B2", "awaiting operator acceptance", line("libvirt-lab", "P4", "backlog")),
                ("B3", "awaiting operator acceptance, X2", line("real-bare-metal", "P4", "backlog")),
                ("B4", "awaiting operator acceptance, X3", line("real-bare-metal", "WP3.4", "P1")),
                ("B5", "in progress", None),
            ]),
            "m2.md": page([("B6", "awaiting operator acceptance", line("libvirt-lab", "P1", "P1"))]),
        }, ["| 1 | 3 | 1 | not recorded |"])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        out = result.stdout
        self.assertIn("Backlog (owed at the start of phase 1), by phase batch: 3", out)
        self.assertIn("New (owed by the packages of a phase), by origin phase: 2", out)
        backlog, new = out.split("New (")
        self.assertRegex(backlog, r"libvirt-lab\s+1\s+1\s+2\n")
        self.assertRegex(backlog, r"real-bare-metal\s+0\s+1\s+1\n")
        self.assertRegex(new, r"libvirt-lab\s+1\s+1\n")
        self.assertRegex(new, r"real-bare-metal\s+1\s+1\n")
        self.assertIn("Backlog overdue (batch run is before phase 1): 0", out)
        self.assertIn("New overdue (batch run is before phase 1): 0", out)

    def test_an_item_past_its_batch_run_is_overdue_and_the_two_counts_list_apart(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", line("any-lab", "P1", "backlog")),
            ("B2", "awaiting operator acceptance", line("any-lab", "WP3.4", "P2")),
            ("B3", "awaiting operator acceptance", line("any-lab", "P4", "P3")),
            ("B4", "awaiting operator acceptance", line("any-lab", "P2", "P2")),
        ])}, ["| 1 | 1 | 1 | 1 |", "| 2 | 1 | 1 | not recorded |", "| 3 | 1 | 1 | not recorded |"])
        out = self.run_tool(root).stdout
        backlog, new = out.split("New overdue")
        self.assertIn("Backlog overdue (batch run is before phase 3): 1", backlog)
        self.assertIn("B1 (any-lab, batch P1, origin backlog)", backlog)
        self.assertIn("New overdue (batch run is before phase 3)", out)
        self.assertIn("B4 (any-lab, batch P2, origin P2)", new)
        self.assertNotIn("B2 (any-lab", new.split("Backlog target")[0])
        later = self.run_tool(root, "--phase", "4").stdout
        self.assertIn("B2 (any-lab, batch WP3.4, origin P2)", later.split("New overdue")[1])

    def test_an_exit_is_blocked_by_a_new_item_batched_in_the_exiting_phase_or_earlier(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", line("any-lab", "P1", "backlog")),
            ("B2", "awaiting operator acceptance", line("libvirt-lab", "P1", "P1")),
            ("B3", "awaiting operator acceptance", line("libvirt-lab", "WP3.4", "P1")),
        ])}, ["| 1 | 1 | 1 | not recorded |"])
        blocked = self.run_tool(root, "--exit", "1")
        self.assertEqual(blocked.returncode, 1, blocked.stdout)
        self.assertIn("Blocking the exit of phase 1 (new items batched in phase 1 or earlier): 1", blocked.stdout)
        self.assertIn("B2 (libvirt-lab, batch P1, origin P1)", blocked.stdout.split("Blocking")[1])
        self.assertNotIn("B1 (any-lab", blocked.stdout.split("Blocking")[1])
        self.assertNotIn("B3 (libvirt-lab", blocked.stdout.split("Blocking")[1])
        clear = self.run_tool(root, "--exit", "0")
        self.assertEqual(clear.returncode, 0, clear.stdout)
        later = self.run_tool(root, "--exit", "3")
        self.assertEqual(later.returncode, 1)
        self.assertIn("B3 (libvirt-lab, batch WP3.4, origin P1)", later.stdout.split("Blocking")[1])

    def test_an_untriaged_or_malformed_item_is_named_and_fails_the_report(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", None),
            ("B2", "awaiting operator acceptance", "**Live acceptance:** environment lab; batch soon; origin backlog."),
            ("B3", "awaiting operator acceptance", line("any-lab", "WP9.9", "backlog")),
            ("B4", "awaiting operator acceptance", line("any-lab", "P1", "backlog") + "\n" + line("any-lab", "P1", "backlog")),
            ("B5", "awaiting operator acceptance", line("any-lab", "P1", "backlog")),
            ("B6", "awaiting operator acceptance", line("the-lab", "P1", "backlog")),
        ])}, ["| 1 | 1 | 1 | not recorded |"])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 1)
        self.assertIn("m1.md B6 names environment the-lab, which docs/acceptance.md does not list", result.stdout)
        self.assertIn("m1.md B1 has 0 Live acceptance lines, want 1", result.stdout)
        self.assertIn("m1.md B2 has a malformed Live acceptance line", result.stdout)
        self.assertIn("m1.md B3 names batch WP9.9, which no phase runs", result.stdout)
        self.assertIn("m1.md B4 has 2 Live acceptance lines, want 1", result.stdout)
        self.assertNotIn("B5 ", result.stdout.split("Untriaged or malformed:")[1])
        self.assertIn("Backlog (owed at the start of phase 1), by phase batch: 1", result.stdout)

    def test_targets_read_against_the_count_now_and_two_misses_ask_for_a_replan(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", line("any-lab", "P9", "backlog")),
            ("B2", "awaiting operator acceptance", line("any-lab", "P9", "backlog")),
        ])}, ["| 1 | 10 | 3 | 8 |", "| 2 | 8 | 3 | 7 |", "| 3 | 7 | 2 | 3 |", "| 4 | 2 | 1 | not recorded |"])
        out = self.run_tool(root).stdout
        self.assertIn("phase 1: entry 10, target 3, exit 8, reduced 2: missed", out)
        self.assertIn("phase 2: entry 8, target 3, exit 7, reduced 1: missed", out)
        self.assertIn("phase 3: entry 7, target 2, exit 3, reduced 4: met", out)
        self.assertIn("phase 4: entry 2, target 1, now 2, reduced 0: short so far", out)
        self.assertNotIn("re-plan", out)
        missed = self.tree({"m1.md": page([])}, ["| 1 | 10 | 3 | 8 |", "| 2 | 8 | 3 | 7 |", "| 3 | 7 | not set | not recorded |"])
        self.assertIn("2 missed targets in a row: re-plan the live acceptance track", self.run_tool(missed, "--phase", "3").stdout)

    def test_an_unset_target_says_the_owner_sets_it(self):
        root = self.tree({"m1.md": page([])}, ["| 1 | 5 | not set | not recorded |"])
        self.assertIn("phase 1: entry 5, target not set; the owner sets it at the phase entry", self.run_tool(root).stdout)

    def test_a_track_cell_that_is_not_a_number_or_its_literal_is_a_problem(self):
        root = self.tree({"m1.md": page([])}, ["| 1 | 5 | soon | not recorded |", "| 2 | many | 1 | n/a |", "| 3 | 4 | not set | not recorded |"])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 1)
        self.assertIn("phase 1 has target 'soon', want a number or 'not set'", result.stdout)
        self.assertIn("phase 2 has entry 'many', want a number", result.stdout)
        self.assertIn("phase 2 has exit 'n/a', want a number or 'not recorded'", result.stdout)
        self.assertNotIn("phase 3 has", result.stdout)

    def test_a_finished_phase_without_a_target_is_a_problem(self):
        root = self.tree({"m1.md": page([])}, ["| 1 | 5 | not set | 4 |"])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 1)
        self.assertIn("phase 1 has an exit count and no target", result.stdout)

    def test_the_tool_and_the_ledger_list_the_same_environments_and_batches(self):
        text = (Path(__file__).resolve().parents[2] / "docs/acceptance.md").read_text(encoding="utf-8")
        rows = {cells[0]: cells[1] for cells in (
            [cell.strip() for cell in line.strip("|\n ").split("|", 1)] for line in text.splitlines() if line.startswith("| ") and "|" in line[2:]
        )}
        listed = lambda field: set(re.findall(r"`([^`]+)`", rows[field].split(". ")[0]))
        self.assertEqual(listed("Environment"), set(report.ENVIRONMENTS))
        self.assertEqual(listed("Batch"), {f"P{n}" for n in range(1, 10)} | set(report.RUNS))

    def test_a_ledger_without_the_track_table_fails(self):
        root = self.tree({"m1.md": page([])}, [])
        (root / "docs/acceptance.md").write_text("# Ledger\n", encoding="utf-8")
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 1)
        self.assertIn("has no '## Acceptance track' section", result.stdout)

    def test_the_repository_ledger_holds_a_readable_track_table(self):
        rows, problems = report.read_track(Path(__file__).resolve().parents[2])
        self.assertEqual(problems, [])
        self.assertEqual(rows[0]["phase"], 1)


class HistoryTest(unittest.TestCase):
    ZERO = "0" * 39 + "1"

    def repository(self) -> Path:
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name)
        (root / "specs/milestones").mkdir(parents=True)
        (root / "docs").mkdir()
        (root / "internal").mkdir()
        self.git(root, "init", "-q", "-b", "main")
        return root

    def git(self, root: Path, *arguments: str) -> str:
        done = subprocess.run(["git", "-C", str(root), "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", *arguments],
                              capture_output=True, text=True, check=True)
        return done.stdout.strip()

    def commit(self, root: Path, name: str, text: str) -> str:
        (root / name).write_text(text, encoding="utf-8")
        self.git(root, "add", name)
        self.git(root, "commit", "-q", "-m", f"change {name}")
        return self.git(root, "rev-parse", "HEAD")

    def journey(self, build: str, subject: str, case: str = "lab-sno", accepted: str = "Owner: B4, accepted on 2026-12-03") -> str:
        return f"| 2026-12-03 | Commit {build}; Source clean | {case} | none | {subject} | drills | none | none | Retained locally | {accepted} |"

    def write(self, root: Path, journeys: list[str], gate: str = "", ledger_row: str = "") -> None:
        pages = page([("B4", "awaiting operator acceptance", line("any-lab", "P1", "backlog") + ("\n\n" + gate if gate else ""))])
        (root / "specs/milestones/m1.md").write_text(pages, encoding="utf-8")
        text = ledger(["| 1 | 1 | 1 | not recorded |"]).replace("## Next\n", "")
        text += "\n## Journey row\n\n" + report.JOURNEY_HEADER + "\n| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n" + "\n".join(journeys)
        text += "\n\n## Ledger\n\n| Date | Build | Host OS | Example | Commands | Outcome | Log digest | Accepted by |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n" + ledger_row + "\n"
        (root / "docs/acceptance.md").write_text(text, encoding="utf-8")

    def run_tool(self, root: Path) -> subprocess.CompletedProcess:
        return subprocess.run([sys.executable, "-I", "-B", str(TOOL), "--root", str(root)], capture_output=True, text=True, check=False)

    def test_a_commit_that_does_not_resolve_is_listed_and_the_report_still_exits_zero(self):
        root = self.repository()
        gate = f"**Gate:** case lab-sno; baseline {self.ZERO}; subject internal/x.go."
        ledger_row = f"| 2026-10-05 | Commit {self.ZERO[:-1]}2; Source clean | Retained locally | x | x | x | x | observation, not acceptance |"
        self.commit(root, "internal/x.go", "a\n")
        self.write(root, [], gate, ledger_row)
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        listed = result.stdout.split("Commits that do not resolve")[1].split("Stale accepted")[0]
        self.assertIn(f"m1.md B4 Gate line: {self.ZERO}", listed)
        self.assertIn(f"ledger row of 2026-10-05: {self.ZERO[:-1]}2", listed)

    def test_a_row_whose_subject_changed_since_its_build_is_stale_and_the_report_exits_zero(self):
        root = self.repository()
        build = self.commit(root, "internal/x.go", "a\n")
        built_y = self.commit(root, "internal/y.go", "a\n")
        later = self.commit(root, "internal/x.go", "b\n")
        self.write(root, [self.journey(build, "internal/x.go"), self.journey(built_y, "internal/y.go", "other"),
                          self.journey(build, "internal/x.go", "observed", "observation, not acceptance")])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        stale = result.stdout.split("Stale accepted Journey rows")[1].split("Backlog target")[0]
        self.assertIn("(the item stays closed): 1", stale)
        self.assertIn(f"2026-12-03 lab-sno: 1 commits changed its subject since {build[:9]}, the first {later[:7]}", stale)
        self.assertNotIn("other", stale)
        self.assertNotIn("observed", stale)
        self.assertIn("Commits that do not resolve (a rewritten history makes these normal; the report never fails on them): 0", result.stdout)

    def test_a_build_off_the_history_of_head_is_listed_and_its_staleness_is_unknown(self):
        root = self.repository()
        base = self.commit(root, "internal/x.go", "a\n")
        self.git(root, "checkout", "-q", "-b", "other")
        off = self.commit(root, "internal/x.go", "b\n")
        self.git(root, "checkout", "-q", "main")
        self.commit(root, "internal/x.go", "c\n")
        self.write(root, [self.journey(off, "internal/x.go"), self.journey(base, "internal/x.go", "kept")])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        off_listing = result.stdout.split("Commits not on HEAD's history")[1].split("Subject paths absent")[0]
        self.assertIn(f"Journey row of 2026-12-03: {off}", off_listing)
        self.assertNotIn(base, off_listing)
        stale = result.stdout.split("Stale accepted Journey rows")[1].split("Accepted Journey rows whose staleness is unknown")[0]
        self.assertIn("(the item stays closed): 1", stale)
        self.assertNotIn(off[:9], stale)
        unknown = result.stdout.split("whose staleness is unknown")[1].split("Backlog target")[0]
        self.assertIn(f"2026-12-03 lab-sno: unknown, build {off[:9]} is not on HEAD", unknown)
        self.assertIn(": 1", unknown.split("\n")[0])

    def test_a_subject_path_absent_at_its_commit_is_listed(self):
        root = self.repository()
        build = self.commit(root, "internal/x.go", "a\n")
        self.commit(root, "internal/later.go", "a\n")
        gate = f"**Gate:** case lab-sno; baseline {build}; subject internal/x.go, internal/gate_later.go."
        self.write(root, [self.journey(build, "internal/x.go, internal/later.go")], gate)
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        listing = result.stdout.split("Subject paths absent at their commit")[1].split("Stale accepted")[0]
        self.assertIn("(created later or renamed since; never a failure): 2", listing)
        self.assertIn(f"Journey row of 2026-12-03: internal/later.go at {build[:9]}", listing)
        self.assertIn(f"m1.md B4 Gate line: internal/gate_later.go at {build[:9]}", listing)
        self.assertNotIn("internal/x.go at", listing)

    def test_a_root_outside_a_git_work_tree_is_not_checked(self):
        root = self.repository()
        self.write(root, [])
        self.git(root, "init", "-q", "-b", "main")
        result = subprocess.run([sys.executable, "-I", "-B", str(TOOL), "--root", str(root)], capture_output=True, text=True, check=False, env={"GIT_DIR": "/nonexistent"})
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("not checked", result.stdout)

    def test_the_repository_ledger_holds_the_journey_row_header(self):
        text = (Path(__file__).resolve().parents[2] / "docs/acceptance.md").read_text(encoding="utf-8")
        self.assertIn("\n" + report.JOURNEY_HEADER + "\n", text)


if __name__ == "__main__":
    unittest.main()
