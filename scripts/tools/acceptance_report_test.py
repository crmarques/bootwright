"""Tests of the acceptance report; run: python3 -I -B acceptance_report_test.py."""

from __future__ import annotations

from pathlib import Path
import importlib.util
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
        self.assertIn("Overdue (batch run is before phase 1): 0", out)

    def test_an_item_past_its_batch_run_is_overdue(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", line("any-lab", "P1", "backlog")),
            ("B2", "awaiting operator acceptance", line("any-lab", "WP3.4", "P2")),
            ("B3", "awaiting operator acceptance", line("any-lab", "P4", "P3")),
        ])}, ["| 1 | 1 | 1 | 1 |", "| 2 | 1 | 1 | not recorded |", "| 3 | 1 | 1 | not recorded |"])
        out = self.run_tool(root).stdout
        self.assertIn("Overdue (batch run is before phase 3): 1", out)
        self.assertIn("B1 (any-lab, batch P1, origin backlog)", out)
        self.assertNotIn("B2 (any-lab", out)
        later = self.run_tool(root, "--phase", "4").stdout
        self.assertIn("Overdue (batch run is before phase 4): 2", later)
        self.assertIn("B2 (any-lab, batch WP3.4, origin P2)", later)

    def test_an_untriaged_or_malformed_item_is_named_and_fails_the_report(self):
        root = self.tree({"m1.md": page([
            ("B1", "awaiting operator acceptance", None),
            ("B2", "awaiting operator acceptance", "**Live acceptance:** environment lab; batch soon; origin backlog."),
            ("B3", "awaiting operator acceptance", line("any-lab", "WP9.9", "backlog")),
            ("B4", "awaiting operator acceptance", line("any-lab", "P1", "backlog") + "\n" + line("any-lab", "P1", "backlog")),
            ("B5", "awaiting operator acceptance", line("any-lab", "P1", "backlog")),
        ])}, ["| 1 | 1 | 1 | not recorded |"])
        result = self.run_tool(root)
        self.assertEqual(result.returncode, 1)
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


if __name__ == "__main__":
    unittest.main()
