"""Count the live acceptance Bootwright owes, by phase and environment.

`make acceptance-report` reads every item an `## Items` table of
specs/milestones/m*.md marks `awaiting operator acceptance` and the one
`**Live acceptance:**` line of its `### B<n>` section, and prints two counts:
the backlog, the items owed when the audit 010 plan began, and the new items,
which the packages of a phase owe. docs/acceptance.md owns the line's form,
the environments and batches, and the phase targets this tool reads.

Usage: acceptance_report.py [--root ROOT] [--phase N]
Exit status: 0 when every awaiting item is triaged, 1 when one is not, so the
report is complete or it says what it lacks.
"""

from __future__ import annotations

import argparse
from collections import Counter
from pathlib import Path
import re
import sys

PAGES = "specs/milestones"
LEDGER = "docs/acceptance.md"
AWAITING = "awaiting operator acceptance"
LINE = re.compile(
    r"^\*\*Live acceptance:\*\* environment (?P<environment>[a-z]+(?:-[a-z]+)*); "
    r"batch (?P<batch>P[1-9]|WP\d+\.\d+); origin (?P<origin>backlog|P[1-9])\.$"
)
PREFIX = "**Live acceptance:**"

# The phase of each landing run a batch may name instead of a phase.
RUNS = {"WP3.4": 3, "WP6.11": 6, "WP8.68": 8}

ITEM_ROW = re.compile(r"^\| \[(B\d+)\]\(#b\d+\) \|")
SECTION = re.compile(r"^### (B\d+)\s*$")
HEADING = re.compile(r"^#{1,6} ")
TRACK_HEADING = "## Acceptance track"
TRACK_HEADER = "| Phase | Entry backlog | Target | Exit backlog |"


def batch_phase(batch: str) -> int | None:
    """Return the phase a batch runs in, or None for a run the plan does not name."""
    if batch.startswith("P") and batch[1:].isdigit():
        return int(batch[1:])
    return RUNS.get(batch)


def read_pages(root: Path) -> tuple[list[dict], list[str]]:
    """Return each awaiting item with its triage, and the problems found.

    An item the problems name has no triage record; the others hold its
    environment, batch and origin.
    """
    items: list[dict] = []
    problems: list[str] = []
    for page in sorted((root / PAGES).glob("m*.md")):
        lines = page.read_text(encoding="utf-8").splitlines()
        awaiting = []
        for number, line in enumerate(lines, 1):
            match = ITEM_ROW.match(line)
            if match and line.rstrip().endswith("|"):
                delivery = line.rstrip()[:-1].rsplit("|", 1)[1].strip()
                if delivery.startswith(AWAITING):
                    awaiting.append(match.group(1))
        sections: dict[str, list[str]] = {}
        current = None
        for line in lines:
            heading = SECTION.match(line)
            if heading:
                current = heading.group(1)
                sections.setdefault(current, [])
            elif HEADING.match(line):
                current = None
            elif current is not None:
                sections[current].append(line)
        for item in awaiting:
            where = f"{page.name} {item}"
            marked = [line for line in sections.get(item, []) if line.startswith(PREFIX)]
            if len(marked) != 1:
                problems.append(f"{where} has {len(marked)} Live acceptance lines, want 1")
                continue
            match = LINE.match(marked[0])
            if match is None:
                problems.append(f"{where} has a malformed Live acceptance line: {marked[0]}")
                continue
            phase = batch_phase(match.group("batch"))
            if phase is None:
                problems.append(f"{where} names batch {match.group('batch')}, which no phase runs")
                continue
            items.append({"id": item, "page": page.name, "phase": phase, **match.groupdict()})
    return items, problems


def read_track(root: Path) -> tuple[list[dict], list[str]]:
    """Return the owner's phase rows of docs/acceptance.md, and the problems found.

    A target or an exit count the owner has not set reads as None.
    """
    text = (root / LEDGER).read_text(encoding="utf-8").splitlines()
    rows: list[dict] = []
    problems: list[str] = []
    if TRACK_HEADING not in text:
        return rows, [f"{LEDGER} has no {TRACK_HEADING!r} section"]
    inside = False
    seen_header = False
    for line in text[text.index(TRACK_HEADING) + 1:]:
        if line.startswith("## "):
            break
        if line == TRACK_HEADER:
            seen_header = inside = True
            continue
        if not inside or not line.startswith("|") or line.startswith("| ---"):
            continue
        cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
        if len(cells) != 4 or not cells[0].isdigit():
            problems.append(f"{LEDGER} track row is malformed: {line}")
            continue
        rows.append({"phase": int(cells[0]), **{
            name: int(cell) if cell.isdigit() else None
            for name, cell in zip(("entry", "target", "exit"), cells[1:])
        }})
    if not seen_header:
        problems.append(f"{LEDGER} track table lacks the header {TRACK_HEADER!r}")
    return rows, problems


def table(title: str, items: list[dict], key: str) -> list[str]:
    """Return a table of item counts, one row per environment and one column per phase."""
    lines = [f"{title}: {len(items)}"]
    if not items:
        return lines
    environments = sorted({item["environment"] for item in items})
    keys = sorted({item[key] for item in items})
    counts = Counter((item["environment"], item[key]) for item in items)
    width = max(len(name) for name in environments + ["environment"])
    lines.append("  " + "environment".ljust(width) + "".join(label(value, key).rjust(7) for value in keys) + "total".rjust(7))
    for name in environments:
        row = [counts[(name, value)] for value in keys]
        lines.append("  " + name.ljust(width) + "".join(str(n).rjust(7) for n in row) + str(sum(row)).rjust(7))
    totals = [sum(counts[(name, value)] for name in environments) for value in keys]
    lines.append("  " + "total".ljust(width) + "".join(str(n).rjust(7) for n in totals) + str(len(items)).rjust(7))
    return lines


def label(value, key: str) -> str:
    """Name a column: a batch phase reads P<n>, an origin reads as written."""
    return f"P{value}" if key == "phase" else str(value)


def verdicts(track: list[dict], backlog: int, current: int) -> tuple[list[str], int]:
    """Return one line per phase row on target, and the missed targets in a row now.

    A finished phase row holds its exit count; the current phase is read
    against the backlog still owed. Two missed targets in a row call for a
    re-plan of the live track.
    """
    lines = []
    streak = 0
    for row in sorted(track, key=lambda row: row["phase"]):
        exit_count = row["exit"]
        if exit_count is None and row["phase"] == current:
            exit_count = backlog
        done = row["exit"] is not None
        where = f"phase {row['phase']}: entry {row['entry']}"
        if row["target"] is None:
            lines.append(f"{where}, target not set; the owner sets it at the phase entry")
            continue
        if exit_count is None or row["entry"] is None:
            lines.append(f"{where}, target {row['target']}, exit not recorded")
            continue
        reduction = row["entry"] - exit_count
        met = reduction >= row["target"]
        state = ("met" if met else "missed") if done else ("on target" if met else "short so far")
        lines.append(f"{where}, target {row['target']}, {'exit' if done else 'now'} {exit_count}, reduced {reduction}: {state}")
        if done:
            streak = 0 if met else streak + 1
    return lines, streak


def report(root: Path, phase: int | None) -> tuple[str, int]:
    """Return the report text and its exit status."""
    items, problems = read_pages(root)
    track, track_problems = read_track(root)
    problems += track_problems
    current = phase if phase is not None else max([row["phase"] for row in track], default=1)
    backlog = [item for item in items if item["origin"] == "backlog"]
    new = [item for item in items if item["origin"] != "backlog"]
    out = [f"Live acceptance owed, current phase {current}", ""]
    out += table("Backlog (owed at the start of phase 1), by phase batch", backlog, "phase") + [""]
    out += table("New (owed by the packages of a phase), by origin phase", new, "origin") + [""]
    overdue = sorted((item for item in items if item["phase"] < current), key=lambda item: (item["phase"], item["id"]))
    out.append(f"Overdue (batch run is before phase {current}): {len(overdue)}")
    out += [f"  {item['id']} ({item['environment']}, batch {item['batch']}, origin {item['origin']})" for item in overdue]
    out.append("")
    lines, streak = verdicts(track, len(backlog), current)
    out.append("Backlog target by phase")
    out += ["  " + line for line in lines] or ["  none recorded"]
    if streak >= 2:
        out.append(f"  {streak} missed targets in a row: re-plan the live acceptance track")
    if problems:
        out += ["", "Untriaged or malformed:"] + ["  " + problem for problem in problems]
    return "\n".join(out) + "\n", 1 if problems else 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[2])
    parser.add_argument("--phase", type=int, help="the current phase; the last row of the track table by default")
    arguments = parser.parse_args()
    text, status = report(arguments.root, arguments.phase)
    sys.stdout.write(text)
    return status


if __name__ == "__main__":
    sys.exit(main())
