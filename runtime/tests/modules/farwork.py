"""Functions that the tests of `ssh` run on a machine."""

import contextlib
import os
import pathlib
import resource
import subprocess
import sys
import tempfile
import time

from bootwright import run, unit
from bootwright.call import Failure, write_private
from lib import shared


def facts(word, secret):
    print("a line for the log")
    return {"word": shared.shout(word), "length": len(secret), "root": os.geteuid() == 0, "arguments": sys.argv,
            "echo": run.command(["cat"], input=secret, quiet=True).out == secret}


def fails():
    raise Failure("demo.far", "It is broken there.", "evidence")


def defect():
    return {}["missing"]


def much(path, seconds):
    """Works in each way that can leave something: in the background, with what hears no SIGTERM, and in threads."""
    try:
        subprocess.Popen(["sleep", seconds])
        subprocess.Popen(["sh", "-c", "trap '' TERM; setsid sleep %s & sleep %s" % (seconds, seconds)])
        run.each(lambda _: run.command(["sleep", seconds]), range(3))
    finally:
        pathlib.Path(path).write_text("yes")


def makes(path):
    """Writes a new secret of this machine to a private folder, and works on with it."""
    with unit.folder() as folder:
        write_private(os.path.join(folder, "key"), "left")
        pathlib.Path(path).write_text(folder)
        time.sleep(600)


def limits():
    return resource.getrlimit(resource.RLIMIT_CORE)


def lingers(path, seconds):
    """Works with a child, and notes when it was told to stop."""
    try:
        subprocess.Popen(["sleep", seconds])
        time.sleep(600)
    finally:
        pathlib.Path(path + ".stopped").write_text("yes")


def escapes(argv, seconds=600):
    """Starts something that is soon no child of this function and in no cgroup of the unit, like a container."""
    subprocess.Popen(["systemd-run", "--user", "--scope", "--quiet", "setsid", "--fork"] + argv,
                     env=dict(os.environ, XDG_RUNTIME_DIR="/run/user/%d" % os.getuid()), start_new_session=True)
    time.sleep(seconds)
    return tempfile.gettempdir()


def contains(argv, clean):
    """Runs an engine with a container, in a clean environment or in that of the unit."""
    if clean:
        run.command(argv, env={"XDG_RUNTIME_DIR": "/run/user/%d" % os.getuid()})
    else:
        subprocess.run(argv, check=True)


def orphans(count):
    """How many of the processes that ended without their parent nobody has taken note of."""
    for _ in range(count):
        subprocess.run(["sh", "-c", "setsid true &"], check=True)
    time.sleep(0.5)
    found = []
    for pid in filter(str.isdigit, os.listdir("/proc")):
        with contextlib.suppress(OSError):
            found.append(pathlib.Path("/proc", pid, "stat").read_text().rpartition(")")[2].split()[:2])
    return found.count(["Z", str(os.getppid())])


def slow(value, until=""):
    """Works until there is a file."""
    print("begins", flush=True)
    while not os.path.exists(until):
        time.sleep(0.05)
    print("ends", flush=True)
    return {"value": value}


def dies():
    os._exit(7)
