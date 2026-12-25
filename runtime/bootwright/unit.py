"""What `ssh` runs on a machine: files, private folders and `systemd` units. Each function runs there by `remote`."""

import contextlib
import json
import os
import shutil
import tempfile

from bootwright import guard, run
from bootwright.call import Failure, write_private


def base():
    """The place in memory for private files."""
    return guard.base()


@contextlib.contextmanager
def folder():
    """A private folder in memory for files that a tool needs: `with unit.folder() as folder:` in a function that runs on
    a machine. It is gone after the block. It lies in the folder of `guard`, like every temporary file there."""
    path = tempfile.mkdtemp()
    try:
        yield path
    finally:
        # What still writes there ends soon. Then `guard` takes the rest.
        shutil.rmtree(path, ignore_errors=True)


def write(path, text, mode, owner):
    """Writes a file as a whole or not at all. Nobody else can open the new one before it has its owner and rights."""
    descriptor, new = tempfile.mkstemp(dir=os.path.dirname(path))
    try:
        with open(descriptor, "wb") as stream:
            stream.write(text.encode("utf-8"))
            stream.flush()
            os.fsync(stream.fileno())
        if owner:
            shutil.chown(new, *owner.split(":"))
        os.chmod(new, mode)
        os.replace(new, path)
    except BaseException:
        os.unlink(new)
        raise


def systemctl(*arguments):
    return run.command(["systemctl", *_scope(), *arguments], check=False, quiet=True, env=_environment(), timeout=120)


def _scope():
    return [] if os.geteuid() == 0 else ["--user"]


def _environment():
    return {} if os.geteuid() == 0 else {"XDG_RUNTIME_DIR": "/run/user/%d" % os.geteuid()}


def start(name, request, limit, settings):
    if state(name, 0)["state"] == "running":
        raise Failure("build.failed", "The unit `%s` of an earlier call still works." % name)
    stop(name)
    folder = os.path.join(base(), name)
    os.makedirs(folder, mode=0o700)
    file, output = os.path.join(folder, "request.json"), "file:" + os.path.join(folder, "output")
    try:
        for module in "guard", "remote":
            write_private(os.path.join(folder, module + ".py"), request["sources"]["bootwright." + module])
        write_private(file, json.dumps(request))
        python = ["/usr/bin/python3", "-I", "-B", "-u"]
        # RemainAfterExit: a unit that ended well stays to be found, like one that failed. KillMode: `guard` ends the rest.
        run.command(["systemd-run", *_scope(), "--quiet", "--unit", name, "--property=Type=exec", "--property=RemainAfterExit=yes",
                     "--property=RuntimeMaxSec=%d" % limit, "--property=KillMode=mixed", "--property=TimeoutStopSec=60",
                     "--property=StandardOutput=" + output, "--property=StandardError=" + output,
                     *python, os.path.join(folder, "guard.py"), json.dumps(settings),
                     *python, os.path.join(folder, "remote.py"), folder], env=_environment(), timeout=120)
    except BaseException as error:
        # The arguments can hold secrets. A unit that did start has read them already.
        if os.path.exists(file):
            os.unlink(file)
        if isinstance(error, run.Failed):
            shutil.rmtree(folder)
        raise


def state(name, offset):
    """How far a unit is: its state, its result, and its output from `offset` on."""
    folder = os.path.join(base(), name)
    shown = systemctl("show", name + ".service", "--property=ActiveState,SubState,Result")
    if shown.code != 0:
        raise Failure("safety.unknown", "`systemctl` does not say how the unit `%s` is: %s" % (name, shown.err.strip()))
    values = dict(line.split("=", 1) for line in shown.out.splitlines() if "=" in line)
    active, result = values.get("ActiveState"), None
    if os.path.exists(os.path.join(folder, "result.json")):
        with open(os.path.join(folder, "result.json"), encoding="ascii") as stream:
            result, found = json.load(stream), "ended"
    elif active == "failed" or active == "active" and values.get("SubState") == "exited":
        found = "ended"
        late = values.get("Result") == "timeout"
        result = {"code": "calls.time-limit" if late else "build.failed", "detail": "", "message": "The unit `%s` %s." % (
            name, "passed its time limit" if late else "ended without a result (%s)" % values.get("Result"))}
    else:
        found = "absent" if active == "inactive" else "running"
    text = b""
    if os.path.exists(os.path.join(folder, "output")):
        with open(os.path.join(folder, "output"), "rb") as stream:
            stream.seek(offset)
            text = stream.read(1 << 20)
        if found == "running":
            text = text[:text.rfind(b"\n") + 1]
    return {"state": found, "result": result, "output": text.decode("utf-8", "replace"), "offset": offset + len(text)}


def stop(name):
    """Ends every process of the unit, and forgets it with its files."""
    systemctl("stop", name + ".service")
    left = state(name, 0)
    if left["state"] == "running":
        raise Failure("build.failed", "The unit `%s` cannot be stopped." % name)
    systemctl("reset-failed", name + ".service")
    if os.path.exists(os.path.join(base(), name)):
        shutil.rmtree(os.path.join(base(), name))
