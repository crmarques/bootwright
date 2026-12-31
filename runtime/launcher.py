"""Runs one operation of an extension or one program of an add-on: `python3 -I -B -u launcher.py <folder>`.

The folder holds `request.json` (apis/core/interfaces/call.yaml) and `launch.json`: the files that may have the
function, best first, and the folders to import from. At the end it holds `result.json`.
"""

import contextlib
import importlib.util
import json
import os
import resource
import select
import signal
import sys
import traceback

RUNTIME = os.path.dirname(os.path.abspath(__file__))
# Only the standard library, the helpers and the own folders can be imported (CALLS-11).
sys.path = [RUNTIME] + [p for p in sys.path if p != RUNTIME and os.path.basename(p) not in ("site-packages", "dist-packages")]

from bootwright.call import Answer, Call, Failure, Stopped, stop, stopping  # noqa: E402

# The code that goes with the reason of an answer.
CODES = {"foreign": "safety.foreign", "unknown": "safety.unknown"}


@contextlib.contextmanager
def together():
    """The signal that ends the call comes before or after this block, but not within it."""
    signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGTERM})
    try:
        yield
    finally:
        signal.pthread_sigmask(signal.SIG_UNBLOCK, {signal.SIGTERM})


class Channel:
    """The events for the core. What a module or its programs print goes to the log instead."""

    def __init__(self):
        self.events = os.fdopen(os.dup(1), "wb", buffering=0)
        self.saved = os.fdopen(os.dup(0), "rb", buffering=0)
        self.waiting = 0  # for how many answers
        # A signal that comes right before `select` does not end it. So each one also writes into this pipe.
        self.woken, wakes = os.pipe()
        os.set_blocking(self.woken, False)
        os.set_blocking(wakes, False)
        signal.set_wakeup_fd(wakes, warn_on_full_buffer=False)
        os.dup2(2, 1)
        empty = os.open(os.devnull, os.O_RDONLY)
        os.dup2(empty, 0)
        os.close(empty)

    def emit(self, event):
        try:
            with together():
                self.events.write(json.dumps(event).encode("ascii") + b"\n")
                self.waiting += "output" in event
            # The end of the call can come while it waits. The answer to that output then still comes before the next one.
            while "output" in event and self.waiting:
                ready = select.select([self.saved, self.woken], [], [])[0]
                if self.woken in ready:
                    os.read(self.woken, 100)
                if self.saved not in ready:
                    continue
                with together():
                    if self.saved.readline() != b"saved\n":
                        raise Stopped("the core did not save an output")
                    self.waiting -= 1
        except BrokenPipeError:
            raise Stopped("the core is gone") from None


def load(files):
    """The modules of `files` that exist, in the same order."""
    modules = []
    for number, file in enumerate(files):
        if not os.path.exists(file):
            continue
        name = "main" if number == 0 else "main_%d" % number
        spec = importlib.util.spec_from_file_location(name, file)
        module = sys.modules[name] = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        modules.append(module)
    return modules


def start(call, files):
    """Runs the function of the operation: that of the first module that has it."""
    functions = [f for f in (getattr(m, call.operation, None) for m in load(files)) if callable(f)]
    if not functions:
        if call.operation == "runbook":
            raise Failure("runbook.unsupported", "It has no instructions for a person who builds this by hand.")
        raise LookupError("no module has a function `%s`" % call.operation)
    call.functions = functions
    return call.inherited()


def outcome(call, value):
    """The result for what the function returned."""
    if call.operation == "validate":
        if not isinstance(value, (list, type(None))):
            raise TypeError("`validate` must return nothing or a list of findings")
        return {"ok": True, "findings": call.findings + (value or [])}
    if isinstance(value, Answer) != (call.operation == "read"):
        raise TypeError("`read`, and nothing else, must return `call.answer(...)`")
    if call.operation != "read":
        return {"ok": True, "outputs": dict(value or {})}
    result = {"ok": True, "answer": value.name, "outputs": value.outputs}
    if value.reason:
        result.update(ok=False, error=error(CODES.get(value.name, "build.failed"), value.reason))
    return result


def error(code, message, detail=""):
    found = {"code": code, "message": str(message)}
    if detail:
        found["detail"] = str(detail)
    return found


def run(call, files):
    """The result of one operation, whatever happens in it."""
    try:
        result = outcome(call, start(call, files))
        json.dumps(result)
        return result
    except Failure as failure:
        traceback.print_exc()
        result = {"ok": False, "error": error(failure.code, failure.message, failure.detail)}
    except (Exception, SystemExit) as defect:
        traceback.print_exc()
        where = traceback.extract_tb(defect.__traceback__)[-1]
        result = {"ok": False, "error": error("build.failed", "A defect in `%s`, line %d: %s: %s" % (
            os.path.basename(where.filename), where.lineno, type(defect).__name__, defect))}
    # A `read` that failed says nothing about the thing, and never that it is absent (SAFETY-3).
    return dict(result, answer="unknown") if call.operation == "read" else result


def main(folder):
    os.umask(0o077)
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))  # what works here can hold a secret
    channel = Channel()
    signal.signal(signal.SIGTERM, stop)
    status = 1
    try:
        with open(os.path.join(folder, "request.json"), encoding="utf-8") as stream:
            request = json.load(stream)
        with open(os.path.join(folder, "launch.json"), encoding="utf-8") as stream:
            launch = json.load(stream)
        sys.path[1:1] = launch["folders"]
        call = Call(request, os.path.join(folder, "private"), channel.emit)
        result = run(call, launch["files"])
        if stopping:
            raise Stopped  # the module went on after the core had ended the call
        new = os.path.join(folder, "result.json.new")
        with open(new, "w", encoding="ascii") as stream:
            json.dump(result, stream)
        os.rename(new, os.path.join(folder, "result.json"))
        status = 0
    except Stopped as reason:
        if not stopping:  # else the core knows why, and shows the last lines to the operator
            print("stopped:", reason, file=sys.stderr)
    except BaseException:
        traceback.print_exc()
    sys.stderr.flush()
    # A thread that a module left must not keep the call alive.
    os._exit(status)


if __name__ == "__main__":
    main(sys.argv[1])
