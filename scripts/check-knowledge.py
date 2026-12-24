#!/usr/bin/env python3
"""Check the knowledge base, and the links of the guides in `apis/`: the row `Knowledge` of HARNESS-5.

    python3 -I scripts/check-knowledge.py

A name that must never stand in this repository, such as that of a customer, is
itself private. So give it only to your clone, and this check looks for it in
`specs/`, `apis/` and `knowledge_base/`:

    git config --local --add bootwright.privateName <name>

Exit status 1 when a check fails.
"""
import pathlib
import re
import subprocess
import sys

HERE = pathlib.Path(__file__).resolve().parent.parent
NOTES = HERE / "knowledge_base"
NOTE, INDEX = 9 * 1024, 24 * 1024  # bytes; the index has one row for each note, with the words to search
# These hold one row for each decision, or a guide for people.
LONG = {"decisions", "operations"}
RULE = re.compile(r"^\s*- \*\*([A-Z][A-Z-]*-\d+)\*\*|^#{2,5} ([A-Z][A-Z-]*-S\d+)\b", re.M)
ID = re.compile(r"\b([A-Z][A-Z]+(?:-[A-Z]+)*-S?\d+)\b")
# Words that look like an ID.
NO_ID = re.compile(r"(SHA|RFC|UTF|ISO|AES|TLS|CVE|FIPS|HTTP|ED|RSA|MD|STS|OSD|VLAN|PCR|RHEL|IPV)-?\d")


def plain(text):
    """The text without code blocks."""
    return re.sub(r"^```.*?^```", "", text, flags=re.S | re.M)


def private():
    done = subprocess.run(["git", "-C", str(HERE), "config", "--get-all", "bootwright.privateName"], capture_output=True, text=True)
    return done.stdout.split()


def main():
    problems = []
    texts = {p: p.read_text() for folder in ("specs", "apis", "knowledge_base") for p in sorted((HERE / folder).rglob("*.md"))}
    notes = [p for p in texts if NOTES in p.parents]
    rules = {name for p, t in texts.items() if HERE / "specs" in p.parents for pair in RULE.findall(t) for name in pair if name}
    decided = {name for p in notes if p.parent.name == "decisions" for name in re.findall(r"^\| (DEC-\d+) \|", texts[p], re.M)}
    index = texts[NOTES / "README.md"]

    def bad(path, message):
        problems.append(f"{path.relative_to(HERE)}: {message}")

    for path, text in texts.items():
        body = plain(text)
        for link in re.findall(r"\]\(([^)\s]+)\)", body):
            if not re.match(r"[a-z]+:|#", link) and not (path.parent / link.partition("#")[0]).exists():
                bad(path, f"the link {link} leads nowhere")
        for name in re.findall(r"`(knowledge_base/[^`]+)`", body):
            if not (HERE / name).exists():
                bad(path, f"{name} does not exist")
    for path in notes:
        text, size = texts[path], len(texts[path].encode())
        if path.parent.name != "decisions":  # a decision names also what is gone
            for name in sorted(set(ID.findall(plain(text)))):
                if name.startswith("DEC-") and name not in decided:
                    bad(path, f"{name} is no decision")
                elif not name.startswith("DEC-") and name not in rules and not NO_ID.match(name):
                    bad(path, f"{name} is no rule")
        if path != NOTES / "README.md" and f"]({path.relative_to(NOTES)})" not in index:
            bad(path, "it is not in the index")
        limit = INDEX if path == NOTES / "README.md" else NOTE
        if size > limit and path.parent.name not in LONG:
            bad(path, f"{size} bytes, the budget is {limit}")
        if not re.match(r"# .+\n", text):
            bad(path, "it has no title")
        for word in re.findall(r"(?i)\b(?:claude|codex|chatgpt)\b", text):
            bad(path, f"a note names the tool that wrote it: {word}")
    names = private()
    if names:
        known = re.compile("|".join(map(re.escape, names)), re.I)
        for path in (p for folder in ("specs", "apis", "knowledge_base") for p in sorted((HERE / folder).rglob("*")) if p.is_file()):
            for number, line in enumerate(path.read_text(errors="replace").splitlines(), 1):
                if known.search(line):
                    bad(path, f"line {number} holds a private name")
    print("\n".join(problems))
    print(f"{len(notes)} notes, {len(decided)} decisions, {len(names)} private names, {len(problems)} problems")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
