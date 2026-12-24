#!/usr/bin/env python3
"""Check the spec tree: the rows `Product words` and `Specs` of HARNESS-5.

    python3 -I scripts/check-specs.py [--specs DIR] [--apis DIR] [--extension DIR]...

--extension is the folder of an extension that is not in this tree. Its specs
are checked like the others. Exit status 1 when a check fails.
"""
import argparse
import collections
import pathlib
import re
import sys

import yaml

HERE = pathlib.Path(__file__).resolve().parent.parent
LOADER = getattr(yaml, "CSafeLoader", yaml.SafeLoader)
SMALL, BUDGET = {"README.md": 9 * 1024, "index.md": 6 * 1024}, 24 * 1024
# What a person must find in the entry file (HARNESS-14).
ENTRY = ("## What it is for", "## How it works", "## Parts", "### Extension or add-on?", "## Rules")
CLASSES = "refused|blocked|failed|note|waiting|usage|defect"
RULE = re.compile(r"^\s*- \*\*([A-Z][A-Z-]*-\d+)\*\*", re.M)
SCENARIO = re.compile(r"^#{2,5} ([A-Z][A-Z-]*-S\d+)\b", re.M)
ID = re.compile(r"\b([A-Z][A-Z]+(?:-[A-Z]+)*-S?\d+)\b")
CODE = re.compile(rf"^\| `([a-z][a-z-]*\.[a-z0-9-]+)` \| (?:{CLASSES}) \|(.*)$", re.M)
# A code that a sentence raises, also in an area that has no table yet.
RAISED = re.compile(r"\b(?:refuse[sd]?|refusal|block(?:s|ed)?|fail(?:s|ed)?|ends?|reports?|gives?)\b[^.;`]{0,120}?(?:\(|\bwith\s+|\bnote\s+)`([a-z][a-z-]*\.[a-z0-9-]+)`")
# Words that look like an ID.
NO_ID = re.compile(r"^(SHA|RFC|UTF|ISO|AES|TLS|HTTP|ED|RSA|CVE|FIPS|DS|MD|RIPEMD)-")
# The folders of the products. Each has a list of its own in `README.md`.
PRODUCTS = {"extensions", "addons"}


def plain(text):
    """The text without code blocks."""
    return re.sub(r"^```.*?^```", "", text, flags=re.S | re.M)


def anchor(heading):
    heading = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading.strip().lower())
    return re.sub(r"[^\w\- ]", "", heading).replace(" ", "-")


def product_words(descriptors, addons):
    """Each product word with its owner."""
    return {word.lower(): f"the {what} {name}" for what, specs in (("add-on", addons), ("extension", descriptors)) for name, spec in specs.items() for word in spec.get("words", [])}


def main():
    args = argparse.ArgumentParser()
    args.add_argument("--specs", type=pathlib.Path, default=HERE / "specs")
    args.add_argument("--apis", type=pathlib.Path, default=HERE / "apis")
    args.add_argument("--extension", type=pathlib.Path, action="append", default=[])
    args = args.parse_args()
    root, outside = args.specs.resolve(), [d.resolve() for d in args.extension]
    # Each file with its name in the tree. The specs of an extension from another folder stand where they would be here.
    names = {p: p.relative_to(root) for p in sorted(root.rglob("*.md"))}
    names |= {p: pathlib.Path("extensions", d.name, p.relative_to(d / "specs")) for d in outside for p in sorted((d / "specs").rglob("*.md"))}
    texts = {p: p.read_text() for p in names}
    descriptors = {p.parent.name: yaml.load(p.read_text(), LOADER)["spec"]
                   for p in [*sorted(args.apis.glob("extensions/*/extension.yaml")), *(d / "extension.yaml" for d in outside)]}
    addons = {p.parent.name: yaml.load(p.read_text(), LOADER)["spec"] for p in sorted(args.apis.glob("addons/*/addon.yaml"))}
    anchors = {p: {anchor(h) for h in re.findall(r"^#+ (.+)$", plain(t), re.M)} for p, t in texts.items()}
    problems = []

    def bad(path, message):
        problems.append(f"{names[path]}: {message}")

    owners, codes = collections.defaultdict(list), collections.defaultdict(list)
    for path, text in texts.items():
        limit = SMALL.get(str(names[path]), BUDGET)
        if len(text.encode()) > limit:
            bad(path, f"{len(text.encode())} bytes, the budget is {limit}")
        for name in RULE.findall(text) + SCENARIO.findall(text):
            owners[name].append(path)
        titles = collections.Counter(re.findall(r"^#+ (.+)$", plain(text), re.M))
        for title in [t for t, count in titles.items() if count > 1]:
            bad(path, f"the heading `{title}` stands twice")
        head = text.partition("\n## ")[0]
        if path.name.endswith(".scenarios.md"):
            if not re.search(r"^Rules: \[", head, re.M):
                bad(path, "the header does not name the rules (`Rules:`)")
        elif path.name != "README.md" and not re.search(r"^- \*\*(Area|Extension):\*\* .*?^- \*\*Owns:\*\* ", head, re.M | re.S):
            bad(path, "the header does not say the area and what the file owns")
        for name, rest in CODE.findall(text):
            codes[name].append(path)
            if len(re.split(r"(?<!\\)\|", rest)) != 3:
                bad(path, f"the row of {name} has not four columns")
    for name, paths in {**owners, **codes}.items():
        for path in paths[1:]:
            bad(path, f"{name} is already defined in {names[paths[0]]}")

    for path, text in texts.items():
        head = " ".join(text.partition("\n## ")[0].split())
        here = {name.split(".")[0] for name, paths in codes.items() if any(p.parent == path.parent for p in paths)}
        for area in re.findall(r"(?<!core )codes `([a-z-]+)\.\*`", head) if "**Extension:**" in head else []:
            if area not in here:
                bad(path, f"announces the codes {area}.* and defines none")

    entry = texts[root / "README.md"]
    if any(not name.startswith("CORE-") for name in RULE.findall(entry)):
        bad(root / "README.md", "the entry file holds a rule of another area (HARNESS-14)")
    for part in ENTRY:
        if part not in entry.splitlines():
            bad(root / "README.md", f"the entry file has no part `{part}` (HARNESS-14)")
    for path, name in names.items():
        if root in path.parents and len(name.parts) > 1 and not name.name.endswith(".scenarios.md"):
            index = root / (f"{name.parts[0]}/README.md" if name.parts[0] in PRODUCTS and name.name != "README.md" else "index.md")
            if f"]({path.relative_to(index.parent)})" not in texts[index]:
                bad(index, f"no link to {name}")

    decisions = "\n".join(p.read_text() for p in sorted((root.parent / "knowledge_base/decisions").glob("*.md")))
    decided = set(re.findall(r"^\| (DEC-\d+) \|", decisions, re.M)) | set(re.findall(r"(?:[Rr]eplaces|and) (DEC-\d+)", decisions))
    areas = {name.split(".")[0] for name in codes}
    needs = {name: {need["extension"] for need in spec.get("requires", [])} for name, spec in descriptors.items()}

    def extension(path):
        parts = names[path].parts
        return parts[1] if parts[0] == "extensions" and len(parts) > 2 else None

    def folder(path):
        """The spec folder of the extension that a file belongs to."""
        return next((d / "specs" for d in outside if d in path.parents), root / "extensions" / str(extension(path)))

    # EXTENSIONS-24: each effect with the vendor's tool and document.
    tables, holds = {}, set()
    for name in sorted(set(descriptors) - {names[p].parts[1] for p in texts if names[p].parts[0] == "extensions" and len(names[p].parts) > 2}):
        problems.append(f"the extension {name} has no specs (EXTENSIONS-24)")
    for path in texts:
        if extension(path) or any(d in path.parents for d in outside):
            tables.setdefault(folder(path), []).append(path)
    for home, paths in sorted(tables.items()):
        for path in paths:
            for rows in re.findall(r"^\| Effect \| Vendor tool or resource \| Vendor document \|\n\| --- \| --- \| --- \|\n((?:\|.*\n)*)", texts[path] + "\n", re.M):
                holds.add(home)
                for row in rows.splitlines():
                    cells = [cell.strip() for cell in re.split(r"(?<!\\)\|", row)[1:-1]]
                    if len(cells) != 3 or not all(cells) or "](https://" not in cells[2]:
                        bad(path, f"an effect without the vendor's tool and document: {row[:80]} (EXTENSIONS-24)")
                    elif cells[1].startswith("Own:") and not ID.search(cells[1]) and not ID.search(cells[0]):
                        bad(path, f"an effect of its own without the rule that allows it: {row[:80]} (EXTENSIONS-24)")
        if home not in holds:
            bad(min(paths), "the extension has no table of effects with the vendor's tools (EXTENSIONS-24)")
        # EXTENSIONS-25: what stays, and how it lives without Bootwright.
        parts = [p for path in paths for p in re.findall(r"^## Without Bootwright\n(.*?)(?=^## |\Z)", texts[path] + "\n", re.M | re.S)]
        rows = [r for p in parts for block in re.findall(r"^\| Stays running \| Start and stop \| Renew \| Upgrade \| Restore \|\n\|(?: --- \|){5}\n((?:\|.*\n)*)", p, re.M) for r in block.splitlines()]
        if len(parts) != 1 or not (rows or "Nothing stays running." in parts[0]):
            bad(min(paths), "the extension does not say in one `## Without Bootwright` how what stays lives on (EXTENSIONS-25)")
        for row in rows:
            cells = [c.strip() for c in re.split(r"(?<!\\)\|", row)[1:-1]]
            if len(cells) != 5 or not all(cells) or any("Only with Bootwright" in c for c in cells):
                bad(min(paths), f"a thing that stays has no way without Bootwright: {row[:80]} (EXTENSIONS-25)")

    for path, text in texts.items():
        # A rule starts its own line: one that follows other text is no rule for `lookup.py`.
        for name in re.findall(r"^.*\S.*- \*\*([A-Z][A-Z-]*-\d+)\*\*", text, re.M):
            bad(path, f"{name} does not start its own line")
        # A link whose text is a rule leads to the file that holds the rule.
        for name, target in re.findall(r"\[([A-Z][A-Z-]*-\d+)\]\(([^)#]+\.md)", text):
            if name in owners and (path.parent / target).resolve() != owners[name][0].resolve():
                bad(path, f"the link of {name} leads to {target}, which does not hold it")
        body, own = plain(text), extension(path)
        for name in sorted(set(ID.findall(body))):
            if name.startswith("DEC-"):
                if name not in decided:
                    bad(path, f"{name} is no decision")
            elif name not in owners and not NO_ID.match(name):
                bad(path, f"{name} is cited and not defined")
            elif own and name in owners and extension(owners[name][0]) not in {None, own, *needs.get(own, ())}:
                bad(path, f"{name} belongs to the extension {extension(owners[name][0])}, which {own} does not require (EXTENSIONS-14)")
        named = {f"{area}.{name}" for area, name in re.findall(r"`([a-z][a-z-]*)\.([a-z0-9]+(?:-[a-z0-9]+)+)`", body) if area in areas}
        # The fake products of the scenarios raise codes that no table has.
        named |= {name for name in RAISED.findall(body) if not name.startswith("demo.")}
        for name in sorted(named - set(codes)):
            bad(path, f"the code {name} is cited and not defined")
        links = re.findall(r"\[[^\]]+\]\(([^)\s]+)\)", body) + re.findall(r"^\[[^\]]+\]: (\S+)", body, re.M)
        for link in links:
            if re.match(r"[a-z]+:", link):
                continue
            target, _, part = link.partition("#")
            found = (path.parent / target).resolve() if target else path
            if own and folder(path) not in found.parents:
                bad(path, f"the link {link} leaves the folder of the extension (EXTENSIONS-14)")
            if not found.exists():
                bad(path, f"the link {link} leads nowhere")
            elif part and found in anchors and part not in anchors[found]:
                bad(path, f"the link {link} names no heading")

    for path in sorted(p for p in args.apis.rglob("*.yaml") if args.apis / "examples" not in p.parents):
        for name in sorted(set(ID.findall(path.read_text()))):
            if name not in owners and name not in decided and not NO_ID.match(name):
                problems.append(f"{path.relative_to(args.apis)}: {name} is cited and not defined")

    for path, text in texts.items():
        if not path.name.endswith(".scenarios.md"):
            continue
        for block in re.split(r"^(?=#{2,5} [A-Z][A-Z-]*-S\d+)", text, flags=re.M)[1:]:
            name, proves = SCENARIO.match(block)[1], re.search(r"^Proves: (.*?)\.\s*$", block, re.M | re.S)
            if not proves:
                bad(path, f"{name} proves no rule")
            elif not re.fullmatch(r"[A-Z][A-Z-]*-\d+(,\s+[A-Z][A-Z-]*-\d+)*", proves[1]):
                bad(path, f"{name} proves something that is no rule: {' '.join(proves[1].split())[:80]}")

    words = product_words(descriptors, addons)
    known = re.compile(r"(?<![a-z0-9])(" + "|".join(map(re.escape, sorted(words, key=len, reverse=True))) + r")(?![a-z0-9])")
    core = [(p, t) for p, t in texts.items() if names[p].parts[0] not in PRODUCTS]
    core += [(p, p.read_text()) for p in sorted(args.apis.glob("core/**/*.yaml"))]
    for path, text in core:
        for number, line in enumerate(text.lower().splitlines(), 1):
            for word in known.findall(line):
                problems.append(f"{path.name}:{number}: `{word}` belongs to {words[word]}")

    print("\n".join(problems))
    rules = sum(1 for n in owners if not re.search(r"-S\d+$", n))
    print(f"{len(texts)} files, {rules} rules, {len(owners) - rules} scenarios, {len(codes)} codes, {len(problems)} problems")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
