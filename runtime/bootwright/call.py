"""What a module sees of its call: the request, its progress, and the ways to end."""

import copy
import datetime
import os
import re
import threading
import time

ANSWERS = ("absent", "present", "partial", "foreign", "unknown")
EVIDENCE = 1 << 18  # characters of a message or a detail


class Failure(Exception):
    """The operation did not do what it was asked. `message` is one sentence for the operator, `detail` is evidence.

    Give both as they are. Only the core shortens them, after it replaced the secret values: half of one would get out.
    The operator sees the message as one line of up to 1000 characters, and the last 20 lines of the detail. The log has
    all of it.
    """

    def __init__(self, code, message, detail=""):
        message, detail = str(message), str(detail)
        # The core takes no result without an end. What is dropped are whole lines, so no half of a secret value stays.
        if len(message) > EVIDENCE:
            message = "The reason is too long to be shown."
        if len(detail) > EVIDENCE:
            detail = detail[-EVIDENCE:].partition("\n")[2]
        super().__init__(message)
        self.code, self.message, self.detail = code, message, detail


class NoAnswer(Failure):
    """The other side gave no answer, or one that makes no sense."""

    def __init__(self, message, detail="", code="safety.unknown"):
        super().__init__(code, message, detail)


class Stopped(BaseException):
    """The core ends the call: its time is over, or the operator stopped it. Clean up quickly, then let it pass."""


# The launcher sets it on SIGTERM. The main thread gets `Stopped` at once, every other thread asks here.
stopping = []
_told = threading.local()


def check_stopped():
    """Raises `Stopped` only once in a thread. So its `finally` blocks can still run commands."""
    if stopping and not told():
        told(True)
        raise Stopped("the core ends the call")


def told(now=None):
    """Whether this thread cleans up already. A thread that it starts for that must know it too."""
    if now is not None:
        _told.value = now
    return getattr(_told, "value", False)


def stop(*_):
    """What SIGTERM does. A second one does nothing, so that it cannot disturb the cleaning up."""
    stopping.append(True)
    check_stopped()


def pause(seconds):
    """Sleeps, but not longer than the call may live."""
    end = time.monotonic() + seconds
    while True:
        check_stopped()
        left = end - time.monotonic()
        if left <= 0:
            return
        time.sleep(min(left, 0.5))


class Answer:
    """What `read` found. Make it with `call.answer`."""

    def __init__(self, name, outputs, reason):
        self.name, self.outputs, self.reason = name, outputs, reason


class Call:
    """One operation. The attributes are the fields of the request (`apis/core/interfaces/call.yaml`)."""

    FIELDS = ("operation", "unit", "context", "mark", "deadline", "object", "objects", "inputs", "secrets",
              "hosts", "tools", "record", "work")

    def __init__(self, request, private, emit):
        for name in self.FIELDS:
            setattr(self, name, request[name])
        # A folder in memory for files that hold secrets. Like `work`, it is gone when the call ends.
        self.private = private
        self.kept, self.findings = {}, []
        # The function of this operation in each extension that this one extends.
        self.functions = []
        self._emit, self._lock = emit, threading.Lock()
        # Python 3.9 reads no `Z` and only some lengths of a fraction.
        end = datetime.datetime.fromisoformat(re.sub(r"\.\d+", "", self.deadline).replace("Z", "+00:00"))
        self._end = time.monotonic() + end.timestamp() - time.time()

    @property
    def spec(self):
        return self.object["spec"]

    @property
    def real(self):
        """Only in `runbook`: this call with the values of the input instead of their variables, to compute a value."""
        other = copy.copy(self)
        vars(other).update(self.inputs["real"])
        return other

    def remaining(self):
        """Seconds until the deadline, never less than 0."""
        return max(0.0, self._end - time.monotonic())

    def step(self, text):
        """Says what it does now, in a few words. Never put a secret value into it. The operator sees one line of up to
        200 characters. The log has all of it, so do not cut a text yourself."""
        with self._lock:
            self._emit({"step": text})

    def note(self, message, code=""):
        """Says what the operator should know although nothing failed (CALLS-30). The command shows it again at its end.
        `code` is one that a rule names. Never put a secret value into it. A step says only what happens now. It is
        shown like the message of a `Failure`."""
        if self.operation == "runbook":
            raise TypeError("`runbook` gives no note")  # nobody would see it on a page
        with self._lock:
            self._emit({"note": dict({"message": message}, **({"code": code} if code else {}))})

    def keep(self, **outputs):
        """Gives outputs now. It returns when the core has saved them, so an effect after it cannot be forgotten."""
        with self._lock:
            self._emit({"output": outputs})
            self.kept.update(outputs)

    def output_secret(self, name, value):
        """Gives a secret output now: a text, or one text per part. Like `keep`, it returns when it is saved."""
        parts = value if isinstance(value, dict) else {"": value}
        files = {}
        for part, text in parts.items():
            files[part] = os.path.join(self.private, "output-" + name + ("-" + part if part else ""))
            write_private(files[part], text)
        self.keep(**{name: files if isinstance(value, dict) else files[""]})

    def secret_file(self, name, part=None):
        """The path of a private file with one part of a Secret. Without `part`: its only part."""
        if self.operation == "runbook":
            return self.secret(name, part).replace("}", "_FILE}")  # the variable with the path that the person has
        return self._secret_file(name, part)

    def _secret_file(self, name, part):
        parts = self.secrets.get(name)
        if parts is None:
            raise KeyError("the request holds no Secret `%s`" % name)
        if part is None:
            if len(parts) != 1:
                raise KeyError("the Secret `%s` has the parts %s: name one" % (name, ", ".join(sorted(parts))))
            part = next(iter(parts))
        if part not in parts:
            raise KeyError("the Secret `%s` has no part `%s`" % (name, part))
        return parts[part]

    def secret(self, name, part=None):
        """The text of one part of a Secret, exactly as it is stored."""
        with open(self._secret_file(name, part), encoding="utf-8", newline="") as stream:
            return stream.read()

    def tool(self, name):
        """The path of a program that `tools` of the implementation lists."""
        if name not in self.tools:
            raise KeyError("`tools` of the implementation does not list `%s`" % name)
        if not self.tools[name]:  # `plan` downloads none (CONTROLLER-84)
            raise NoAnswer("The program `%s` is not on the controller yet. `bootwright apply` downloads it." % name)
        return self.tools[name]

    def host(self, name):
        """The Machine `name`, to run commands and programs on it (`bootwright.ssh`)."""
        from bootwright import ssh
        return ssh.Host(self, name)

    def answer(self, name, reason="", **outputs):
        """The result of `read`: one of the five answers, with a reason when it is not `present` or `absent`."""
        if name not in ANSWERS:
            raise ValueError("`%s` is no answer of `read`" % name)
        return Answer(name, outputs, reason)

    def finding(self, path, message, code="", object=None):
        """Only in `validate`: says what is wrong with a field. All findings are shown together."""
        found = {"object": object or "%s/%s" % (self.object["kind"], self.object["metadata"]["name"]),
                 "path": path, "message": message}
        if code:
            found["code"] = code
        self.findings.append(found)

    def inherited(self):
        """Runs the same operation of the extension that this one `extends`, and gives what it returns."""
        if not self.functions:
            raise LookupError("no extension that this one extends has a function `%s`" % self.operation)
        return self.functions.pop(0)(self)


def is_given(spec, path):
    """Whether the input has the field with this path, such as `security.fips.enabled` (CALLS-4)."""
    for name in path.split("."):
        if name not in spec:
            return False
        spec = spec[name]
    return True


def write_private(path, content):
    """Writes a file that only its owner can read."""
    data = content.encode("utf-8") if isinstance(content, str) else content
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC | os.O_CLOEXEC, 0o600)
    with os.fdopen(descriptor, "wb") as stream:
        stream.write(data)
