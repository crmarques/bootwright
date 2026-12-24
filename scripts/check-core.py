#!/usr/bin/env python3
"""Find product words in the code of the core: the row `Product words` of HARNESS-5.

    python3 -I scripts/check-core.py [--repo DIR]

Core code is every Go file outside `extensions/` and the core Ansible
collection (ARCHITECTURE-22). `check-specs.py` does the same for the specs and
the definitions of the core. Exit status 1 when a file holds a product word.
"""
import argparse
import pathlib
import re
import subprocess
import sys

import yaml

HERE = pathlib.Path(__file__).resolve().parent.parent
CORE = re.compile(r"(?!extensions/)(.*\.go$|ansible/collections/ansible_collections/bootwright/core/)")


def pattern(words):
    """A product word in an identifier too: `newCephClient` and `RHEL9` hold one, `worker` and `ACME` hold none."""
    any_word = "|".join(map(re.escape, sorted(words, key=len, reverse=True)))
    return re.compile(rf"(?:(?<![A-Za-z0-9])|(?<=[a-z0-9])(?=[A-Z]))(?i:{any_word})s?(?![a-z])(?!(?<=[A-Z])[A-Z](?![a-z]))")


def main():
    args = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    args.add_argument("--repo", type=pathlib.Path, default=HERE)
    repo = args.parse_args().repo
    owners = {}
    for path in [*sorted(repo.glob("apis/extensions/*/extension.yaml")), *sorted(repo.glob("apis/addons/*/addon.yaml"))]:
        owners |= {word.lower(): path.parent.name for word in yaml.safe_load(path.read_text())["spec"].get("words", [])}
    known, files, found = pattern(owners), 0, 0
    listed = subprocess.run(["git", "-C", str(repo), "ls-files", "-z", "--cached", "--others", "--exclude-standard"], capture_output=True, text=True, check=True).stdout
    for name in sorted(set(listed.split("\0"))):
        path = repo / name
        if not CORE.match(name) or not path.is_file():
            continue
        files += 1
        for number, line in enumerate([name, *path.read_text(errors="replace").splitlines()]):
            for word in map(str.lower, known.findall(line)):
                found += 1
                print(f"{name}{f':{number}' if number else ''}: `{word}` belongs to {owners.get(word) or owners[word[:-1]]} (ARCHITECTURE-22)")
    print(f"{files} core files, {found} product words")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
