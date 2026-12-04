"""Count the live acceptance Bootwright owes, by phase and environment.

`make acceptance-report` reads every item an `## Items` table of
specs/milestones/m*.md marks `awaiting operator acceptance` and the one
`**Live acceptance:**` line of its `### B<n>` section, and prints two counts:
the backlog, the items owed when the audit 010 plan began, and the new items,
which the packages of a phase owe. docs/acceptance.md owns the line's form,
the environments and batches, and the phase targets this tool reads. It also
lists the commits of Gate lines, ledger rows and Journey rows that do not
resolve or are not on HEAD's history, the subject paths absent at their commit
and the Journey rows stale since their build; these listings are information
and never change the exit status.

Usage: acceptance_report.py [--root ROOT] [--phase N] [--exit N]
Exit status: 0 when every awaiting item is triaged, 1 when one is not or, with
--exit N, when a new item whose batch run is phase N or earlier still awaits,
so the report is complete or it says what it lacks.
"""

from __future__ import annotations

import argparse
from collections import Counter
from pathlib import Path
import re
import subprocess
import sys

PAGES = "specs/milestones"
LEDGER = "docs/acceptance.md"
AWAITING = "awaiting operator acceptance"
LINE = re.compile(
    r"^\*\*Live acceptance:\*\* environment (?P<environment>[a-z]+(?:-[a-z]+)*); "
    r"batch (?P<batch>P[1-9]|WP\d+\.\d+); origin (?P<origin>backlog|P[1-9])\.$"
)
PREFIX = "**Live acceptance:**"

# The phase of each landing run a batch may name instead of a phase, and the
# environments an item may name; docs/acceptance.md lists the same values.
RUNS = {"WP3.4": 3, "WP6.11": 6, "WP8.68": 8}
ENVIRONMENTS = (
    "libvirt-lab", "kubevirt-lab", "vsphere-lab", "provided-host", "real-bare-metal",
    "real-ceph-hardware", "any-lab", "controller-host", "no-live-run",
)

ITEM_ROW = re.compile(r"^\| \[(B\d+)\]\(#b\d+\) \|")
SECTION = re.compile(r"^### (B\d+)\s*$")
HEADING = re.compile(r"^#{1,6} ")
GATE = re.compile(r"^\*\*Gate:\*\* case [A-Za-z0-9][A-Za-z0-9-]*; baseline (?P<commit>[0-9a-f]{40}); subject (?P<subject>.+)\.$")
GATE_PREFIX = "**Gate:**"
COMMIT = re.compile(r"\b[0-9a-f]{40}\b")
LEDGER_HEADING = "## Ledger"
JOURNEY_HEADER = "| Date | Build | Case | Profile | Subject | Drills | Facts | Deviations | Log digest | Accepted by |"
TRACK_HEADING = "## Acceptance track"
TRACK_HEADER = "| Phase | Entry backlog | Target | Exit backlog |"
UNSET = {"target": "not set", "exit": "not recorded"}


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
            if match.group("environment") not in ENVIRONMENTS:
                problems.append(f"{where} names environment {match.group('environment')}, which docs/acceptance.md does not list")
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
        row = {"phase": int(cells[0])}
        valid = True
        for name, cell, unset in (("entry", cells[1], None), ("target", cells[2], UNSET["target"]), ("exit", cells[3], UNSET["exit"])):
            if cell.isdigit():
                row[name] = int(cell)
            elif cell == unset:
                row[name] = None
            else:
                problems.append(f"{LEDGER} track row of phase {cells[0]} has {name} {cell!r}, want a number" + (f" or {unset!r}" if unset else ""))
                valid = False
        if valid:
            rows.append(row)
    if not seen_header:
        problems.append(f"{LEDGER} track table lacks the header {TRACK_HEADER!r}")
    return rows, problems


def cells(line: str) -> list[str]:
    """Return the trimmed cells of a table row."""
    return [cell.strip() for cell in line.strip().strip("|").split("|")]


def git(root: Path, *arguments: str) -> subprocess.CompletedProcess | None:
    """Run git over root, or return None when git cannot run there."""
    try:
        return subprocess.run(["git", "-C", str(root), *arguments], capture_output=True, text=True, check=False)
    except OSError:
        return None


def read_gates(root: Path) -> list[dict]:
    """Return each Gate line of an item section: the item, its baseline and its subject paths."""
    gates: list[dict] = []
    for page in sorted((root / PAGES).glob("m*.md")):
        current = None
        for line in page.read_text(encoding="utf-8").splitlines():
            heading = SECTION.match(line)
            if heading:
                current = heading.group(1)
            elif HEADING.match(line):
                current = None
            elif current is not None and line.startswith(GATE_PREFIX):
                match = GATE.match(line)
                if match:
                    gates.append({"where": f"{page.name} {current} Gate line", "commit": match.group("commit"), "subject": match.group("subject").split(", ")})
    return gates


def read_ledger(root: Path) -> tuple[list[dict], list[dict]]:
    """Return the commits the Ledger rows name and the rows of the Journey row table."""
    text = (root / LEDGER).read_text(encoding="utf-8").splitlines()
    commits: list[dict] = []
    journeys: list[dict] = []
    inside = None
    for line in text:
        if line.startswith("## "):
            inside = "ledger" if line == LEDGER_HEADING else None
        if line == JOURNEY_HEADER:
            inside = "journey"
            continue
        if not line.startswith("|") or line.startswith("| ---"):
            continue
        row = cells(line)
        if inside == "ledger" and len(row) == 8 and row[0] != "Date":
            commits += [{"where": f"ledger row of {row[0]}", "commit": commit} for commit in COMMIT.findall(row[1])]
        elif inside == "journey" and len(row) == 10:
            found = COMMIT.search(row[1])
            if found:
                journeys.append({"date": row[0], "case": row[2], "commit": found.group(0), "subject": row[4].split(", "), "accepted": row[9].startswith("Owner")})
    return commits, journeys


def history(root: Path) -> list[str]:
    """Return the listings of commits that do not resolve or are off HEAD, of absent subject paths and of stale Journey rows.

    All are information: a rewritten history and a deleted fix branch make an
    unresolvable or off-history commit normal, and a stale row leaves its item
    closed.
    """
    inside = git(root, "rev-parse", "--is-inside-work-tree")
    if inside is None or inside.returncode != 0 or inside.stdout.strip() != "true":
        return ["Commit resolution and staleness: not checked, the root is no git work tree"]
    commits, journeys = read_ledger(root)
    gates = read_gates(root)
    named = gates + commits + [{"where": f"Journey row of {row['date']}", "commit": row["commit"]} for row in journeys]
    resolved: dict[str, bool] = {}
    on_head: dict[str, bool] = {}
    for entry in named:
        commit = entry["commit"]
        if commit in resolved:
            continue
        result = git(root, "cat-file", "-e", commit + "^{commit}")
        resolved[commit] = result is not None and result.returncode == 0
        ancestor = git(root, "merge-base", "--is-ancestor", commit, "HEAD") if resolved[commit] else None
        on_head[commit] = ancestor is not None and ancestor.returncode == 0
    missing = [entry for entry in named if not resolved[entry["commit"]]]
    off = [entry for entry in named if resolved[entry["commit"]] and not on_head[entry["commit"]]]
    out = [f"Commits that do not resolve (a rewritten history makes these normal; the report never fails on them): {len(missing)}"]
    out += [f"  {entry['where']}: {entry['commit']}" for entry in missing]
    out += ["", f"Commits not on HEAD's history (a build of another branch or a replaced history; never a failure): {len(off)}"]
    out += [f"  {entry['where']}: {entry['commit']}" for entry in off]
    absent = []
    subjects = [{"where": f"{gate['where']}", "commit": gate["commit"], "subject": gate["subject"]} for gate in gates]
    subjects += [{"where": f"Journey row of {row['date']}", "commit": row["commit"], "subject": row["subject"]} for row in journeys]
    for entry in subjects:
        if not resolved[entry["commit"]]:
            continue
        for path in entry["subject"]:
            result = git(root, "cat-file", "-e", f"{entry['commit']}:{path}")
            if result is None or result.returncode != 0:
                absent.append(f"  {entry['where']}: {path} at {entry['commit'][:9]}")
    out += ["", f"Subject paths absent at their commit (created later or renamed since; never a failure): {len(absent)}"] + absent
    stale = []
    unknown = []
    for row in journeys:
        if not row["accepted"] or not resolved[row["commit"]] or not row["subject"]:
            continue
        if not on_head[row["commit"]]:
            unknown.append(f"  {row['date']} {row['case']}: unknown, build {row['commit'][:9]} is not on HEAD")
            continue
        result = git(root, "log", "--reverse", "--format=%h", f"{row['commit']}..HEAD", "--", *row["subject"])
        changes = result.stdout.split() if result is not None and result.returncode == 0 else []
        if changes:
            stale.append(f"  {row['date']} {row['case']}: {len(changes)} commits changed its subject since {row['commit'][:9]}, the first {changes[0]}")
    out += ["", f"Stale accepted Journey rows (the item stays closed): {len(stale)}"] + stale
    out += ["", f"Accepted Journey rows whose staleness is unknown: {len(unknown)}"] + unknown
    return out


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


def verdicts(track: list[dict], backlog: int, current: int) -> tuple[list[str], int, list[str]]:
    """Return one line per phase row on target, the missed targets in a row now, and problems.

    A finished phase row holds its exit count; the current phase is read
    against the backlog still owed. Two missed targets in a row call for a
    re-plan of the live track. A finished phase with no target is a problem:
    the owner sets the target at the phase entry.
    """
    lines = []
    problems = []
    streak = 0
    for row in sorted(track, key=lambda row: row["phase"]):
        exit_count = row["exit"]
        if exit_count is None and row["phase"] == current:
            exit_count = backlog
        done = row["exit"] is not None
        where = f"phase {row['phase']}: entry {row['entry']}"
        if row["target"] is None:
            lines.append(f"{where}, target not set; the owner sets it at the phase entry")
            if done:
                problems.append(f"{LEDGER} phase {row['phase']} has an exit count and no target")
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
    return lines, streak, problems


def listing(title: str, items: list[dict]) -> list[str]:
    """Return a titled list of items, one line each."""
    lines = [f"{title}: {len(items)}"]
    lines += [f"  {item['id']} ({item['environment']}, batch {item['batch']}, origin {item['origin']})" for item in items]
    return lines


def report(root: Path, phase: int | None, exiting: int | None = None) -> tuple[str, int]:
    """Return the report text and its exit status."""
    items, problems = read_pages(root)
    track, track_problems = read_track(root)
    problems += track_problems
    current = phase if phase is not None else exiting if exiting is not None else max([row["phase"] for row in track], default=1)
    backlog = [item for item in items if item["origin"] == "backlog"]
    new = [item for item in items if item["origin"] != "backlog"]
    out = [f"Live acceptance owed, current phase {current}", ""]
    out += table("Backlog (owed at the start of phase 1), by phase batch", backlog, "phase") + [""]
    out += table("New (owed by the packages of a phase), by origin phase", new, "origin") + [""]
    order = lambda item: (item["phase"], item["id"])
    out += listing(f"Backlog overdue (batch run is before phase {current})", sorted((item for item in backlog if item["phase"] < current), key=order)) + [""]
    out += listing(f"New overdue (batch run is before phase {current})", sorted((item for item in new if item["phase"] < current), key=order)) + [""]
    status = 0
    if exiting is not None:
        blocking = sorted((item for item in new if item["phase"] <= exiting), key=order)
        out += listing(f"Blocking the exit of phase {exiting} (new items batched in phase {exiting} or earlier)", blocking) + [""]
        status = 1 if blocking else 0
    out += history(root) + [""]
    lines, streak, track_verdict_problems = verdicts(track, len(backlog), current)
    problems += track_verdict_problems
    out.append("Backlog target by phase")
    out += ["  " + line for line in lines] or ["  none recorded"]
    if streak >= 2:
        out.append(f"  {streak} missed targets in a row: re-plan the live acceptance track")
    if problems:
        out += ["", "Untriaged or malformed:"] + ["  " + problem for problem in problems]
    return "\n".join(out) + "\n", 1 if problems else status


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[2])
    parser.add_argument("--phase", type=int, help="the current phase; the last row of the track table by default")
    parser.add_argument("--exit", type=int, dest="exiting", help="a phase being exited: new items batched in it or earlier block the exit")
    arguments = parser.parse_args()
    text, status = report(arguments.root, arguments.phase, arguments.exiting)
    sys.stdout.write(text)
    return status


if __name__ == "__main__":
    sys.exit(main())
