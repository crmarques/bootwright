#!/usr/bin/env python3
"""Check the specs, the notes and the guides: links, IDs, sizes, product words, private names.

    python3 -I scripts/check-specs.py [--coverage]

--coverage lists the rules that no test names (`Proves: BUILD-6`). It never fails.

A name that must never stand in this repository, such as that of a customer, is itself
private. Give it only to your clone:

    git config --local --add bootwright.privateName <name>
"""
import collections
import pathlib
import re
import subprocess
import sys

import yaml

HERE = pathlib.Path(__file__).resolve().parent.parent
BUDGET = {"specs/README.md": 9, "specs/index.md": 6, "knowledge_base/README.md": 24, "AGENTS.md": 4}  # KB
GUIDES = ("specs", "knowledge_base", "apis", "extensions", "addons", "examples", "runtime", ".agents")
RULE = re.compile(r"^- \*\*([A-Z][A-Z-]*-\d+)\*\*", re.M)
CODE = re.compile(r"^\| `([a-z][a-z-]*\.(?!sh`|py`|md`|yaml`)[a-z0-9-]+)` \|(.*)$", re.M)
ID = re.compile(r"(?<![\w-])([A-Z][A-Z]+(?:-[A-Z]+)*-\d+)\b")
NO_ID = re.compile(r"(SHA|RFC|UTF|ISO|AES|TLS|CVE|FIPS|HTTP|ED|RSA|MD|DS|STS|OSD|VLAN|PCR|RHEL|IPV|RHSA|RHBA|RHSB|BMC|IP)-")


def plain(text):
    """The text without code blocks."""
    return re.sub(r"^```.*?^```", "", text, flags=re.S | re.M)


def anchor(heading):
    heading = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading.strip().lower())
    return re.sub(r"[^\w\- ]", "", heading).replace(" ", "-")


def main():
    problems = []
    files = [HERE / "AGENTS.md", HERE / "PLAN.md", *(p for folder in GUIDES for p in sorted((HERE / folder).rglob("*.md")))]
    texts = {str(p.relative_to(HERE)): p.read_text() for p in files}
    specs = {name: text for name, text in texts.items() if name.startswith("specs/")}
    notes = {name: text for name, text in texts.items() if name.startswith("knowledge_base/")}
    anchors = {name: {anchor(h) for h in re.findall(r"^#+ (.+)$", plain(text), re.M)} for name, text in texts.items()}

    rules, codes = collections.defaultdict(list), collections.defaultdict(list)
    for name, text in specs.items():
        for rule in RULE.findall(text):
            rules[rule].append(name)
        for code, rest in CODE.findall(text):
            codes[code].append(name)
            if len(re.split(r"(?<!\\)\|", rest)) != 3:
                problems.append(f"{name}: the row of {code} needs three columns: code, when, what the operator does")
        head = text.partition("\n## ")[0]
        if not name.endswith(("README.md", "index.md")) and not re.search(r"^- \*\*(?:Area|Extension):\*\* .*?^- \*\*Owns:\*\* ", head, re.M | re.S):
            problems.append(f"{name}: the header does not say the area and what the file owns")
        if name.count("/") > 1 and f"]({name[len('specs/'):]})" not in specs["specs/index.md"] and not name.startswith(("specs/extensions/", "specs/addons/")):
            problems.append(f"specs/index.md: no link to {name}")
        for part in ("extensions", "addons"):
            if name.startswith(f"specs/{part}/") and not name.endswith(f"{part}/README.md") and f"]({name[len(f'specs/{part}/'):]})" not in specs[f"specs/{part}/README.md"]:
                problems.append(f"specs/{part}/README.md: no link to {name}")
    decided = collections.defaultdict(list)
    for name, text in notes.items():
        if "/decisions/" in name:
            for item in re.findall(r"^\| (DEC-\d+) \|", text, re.M):
                decided[item].append(name)
    for item, names in {**rules, **codes, **decided}.items():
        if len(names) > 1:
            problems.append(f"{item} is defined twice: {', '.join(names)}")

    for name, text in texts.items():
        body, path = plain(text), HERE / name
        limit = 1024 * BUDGET.get(name, 16 if name in specs else 9 if name in notes and not re.search("/(decisions|operations)/", name) else 40)
        if len(text.encode()) > limit:
            problems.append(f"{name}: {len(text.encode())} bytes, the budget is {limit}")
        for link in re.findall(r"\]\(([^)\s]+)\)", body):
            if re.match(r"[a-z]+:", link):
                continue
            target, _, part = link.partition("#")
            found = (path.parent / target).resolve() if target else path
            if not found.exists():
                problems.append(f"{name}: the link {link} leads nowhere")
            elif part and found.suffix == ".md" and part not in anchors.get(str(found.relative_to(HERE)), {part}):
                problems.append(f"{name}: the link {link} names no heading")
        if "/decisions/" in name:  # they also name what is gone
            continue
        for item in sorted(set(ID.findall(body))):
            if item not in rules and item not in decided and not NO_ID.match(item):
                problems.append(f"{name}: {item} is not defined")
        areas = {code.split(".")[0] for code in codes}
        for area, code in sorted({(a or c, b or d) for a, b, c, d in re.findall(r"`([a-z][a-z-]*)\.([a-z0-9]+(?:-[a-z0-9]+)+)`|\(`([a-z][a-z-]*)\.([a-z0-9]+)`\)", body)}):
            if name in specs and area in areas and f"{area}.{code}" not in codes:
                problems.append(f"{name}: the code {area}.{code} is not defined")
        if name in notes and name != "knowledge_base/README.md" and f"]({name[len('knowledge_base/'):]})" not in notes["knowledge_base/README.md"]:
            problems.append(f"knowledge_base/README.md: no link to {name}")

    # Definitions and descriptors cite rules too.
    for path in sorted(p for folder in ("apis", "extensions", "addons") for p in (HERE / folder).rglob("*.yaml") if "/k8s/" not in str(p)):
        for item in sorted(set(ID.findall(path.read_text()))):
            if item not in rules and not NO_ID.match(item):
                problems.append(f"{path.relative_to(HERE)}: {item} is not defined")

    # ARCHITECTURE-22: no product word in the core.
    words = {word.lower(): path.parent.name for path in sorted((HERE / "extensions").glob("*/extension.yaml")) for word in yaml.safe_load(path.read_text())["spec"].get("words", [])}
    known = re.compile(r"(?<![a-z0-9])(" + "|".join(map(re.escape, sorted(words, key=len, reverse=True))) + r")(?![a-z0-9])") if words else re.compile(r"(?!)")
    core = [p for p in files if re.match(r"specs/(?!extensions/|addons/)", str(p.relative_to(HERE)))]
    core += sorted((HERE / "apis").rglob("*.yaml")) + sorted(p for folder in ("internal", "cmd", "runtime") for p in (HERE / folder).rglob("*") if p.suffix in {".go", ".py"})
    for path in core:
        for number, line in enumerate(path.read_text().lower().splitlines(), 1):
            for word in known.findall(line):
                problems.append(f"{path.relative_to(HERE)}:{number}: `{word}` belongs to the extension {words[word]}")

    done = subprocess.run(["git", "-C", str(HERE), "config", "--get-all", "bootwright.privateName"], capture_output=True, text=True)
    names = done.stdout.split()
    if names:
        private = re.compile("|".join(map(re.escape, names)), re.I)
        listed = subprocess.run(["git", "-C", str(HERE), "ls-files", "-z", "--cached", "--others", "--exclude-standard"], capture_output=True, text=True, check=True).stdout
        for name in filter(None, listed.split("\0")):
            path = HERE / name
            if path.is_file() and (private.search(name) or private.search(path.read_text(errors="replace"))):
                problems.append(f"{name}: it holds a private name")

    if "--coverage" in sys.argv[1:]:
        tests = [p for folder in ("internal", "cmd", "runtime", "extensions", "addons") for p in (HERE / folder).rglob("*") if re.search(r"_test\.go$|^test_.*\.py$", p.name)]
        proved = {item for p in tests for line in re.findall(r"Proves: ((?:.*,\n)*.*)", p.read_text()) for item in ID.findall(line)}
        for name, text in specs.items():
            missing = [r for r in RULE.findall(text) if r not in proved]
            if missing:
                print(f"{name}: no test names {', '.join(missing)}")
        print(f"{len(proved & set(rules))} of {len(rules)} rules have a test")
        return 0
    print("\n".join(problems))
    print(f"{len(specs)} spec files, {len(rules)} rules, {len(codes)} codes, {len(notes)} notes, {len(problems)} problems")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
