#!/usr/bin/env python3
"""Builds the whole example `cloud-platform` with the real program, against stand-ins of every product. See README.md."""

import argparse
import os
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import box  # noqa: E402

PROGRAM = "scripts/simulation/simulate.py"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("scenarios", nargs="?", default="build", help="what to play, one after the other, for example `build,change,site`")
    parser.add_argument("--only", default="", help="only these units, for example `StorageCluster/ceph-stretch`, and what they need")
    parser.add_argument("--keep", default="", metavar="FOLDER", help="a folder outside that gets the logs at the end")
    parser.add_argument("--inside", choices=["bare", "ready"], help=argparse.SUPPRESS)
    given = parser.parse_args()
    line = [given.scenarios, "--only", given.only, "--keep", given.keep]
    if not given.inside:
        if not (HERE.parent.parent / "bin/bootwright").exists():
            sys.exit("bin/bootwright is missing. Run `make build` first.")
        box.enter(__file__, line)
    if not box.around():
        sys.exit("`--inside` is only for this program itself, in the box that it makes.")
    if given.inside == "bare":
        box.furnish(given.keep)
        # This program itself lies in a folder that is covered now. The shell buries what nobody waits for.
        python = [sys.executable, "-I", "-B", str(box.REPOSITORY / PROGRAM), "--inside", "ready", *line]
        os.execv("/bin/sh", ["sh", "-c", '"$@"; exit $?', "sh", *python])
    import scenarios
    sys.exit(scenarios.play(given))


if __name__ == "__main__":
    main()
