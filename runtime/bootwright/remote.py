"""Calls a function of a module on a machine. The function comes with the sources of its modules, as one JSON object.

`guard` starts this file with the object on standard input, and the result goes to standard output. In a `systemd` unit
both are files of a folder. The helpers are imported only after they arrived.
"""

import importlib.abc
import importlib.util
import json
import os
import signal
import sys
import traceback


class Sources(importlib.abc.MetaPathFinder, importlib.abc.Loader):
    """Imports modules from the sources that were sent. Nothing is written to a disk."""

    def __init__(self, sources):
        self.sources = sources

    def find_spec(self, name, path=None, target=None):
        if name not in self.sources:
            return None
        package = any(other.startswith(name + ".") for other in self.sources)
        return importlib.util.spec_from_loader(name, self, origin=name + ".py", is_package=package)

    def exec_module(self, module):
        exec(compile(self.sources[module.__name__], module.__name__ + ".py", "exec"), module.__dict__)


def answer(request):
    """What the function returned, or how it failed."""
    sys.meta_path.insert(0, Sources(request["sources"]))
    from bootwright import call
    signal.signal(signal.SIGTERM, call.stop)
    try:
        return {"value": getattr(importlib.import_module(request["module"]), request["function"])(**request["arguments"])}
    except call.Failure as failure:
        traceback.print_exc()
        return {"code": failure.code, "message": failure.message, "detail": failure.detail}
    except Exception as defect:
        traceback.print_exc()
        return {"code": "build.failed", "message": "A defect in `%s`: %s: %s" % (request["function"], type(defect).__name__, defect),
                "detail": ""}


def from_folder(folder):
    with open(os.path.join(folder, "request.json"), encoding="ascii") as stream:
        request = json.load(stream)
    # The arguments can hold secrets.
    os.unlink(stream.name)
    text, result = json.dumps(answer(request)), os.path.join(folder, "result.json")
    with open(result + ".new", "w", encoding="ascii") as stream:
        stream.write(text)
    os.rename(result + ".new", result)


def from_input():
    request = json.load(sys.stdin)
    result = os.fdopen(os.dup(1), "w", encoding="ascii")
    os.dup2(2, 1)  # what the function prints is no result
    with result:
        result.write(json.dumps(answer(request)))


if __name__ == "__main__":
    status = 1
    try:
        from_folder(sys.argv[1]) if len(sys.argv) > 1 else from_input()
        status = 0
    except BaseException:
        traceback.print_exc()
    sys.stderr.flush()
    # A thread that the function left must not keep the program alive.
    os._exit(status)
