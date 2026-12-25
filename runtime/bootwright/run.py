"""Runs commands of the controller. Their output goes to the log as it comes."""

import collections
import concurrent.futures
import io
import os
import selectors
import signal
import subprocess
import sys
import threading
import time

from bootwright.call import Failure, check_stopped, told

# Nothing else of the environment reaches a command.
ENVIRONMENT = ("PATH", "HOME", "XDG_CACHE_HOME", "TMPDIR", "LANG", "BOOTWRIGHT_CALL", "BOOTWRIGHT_GUARD",
               "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy")
GRACE = 5
MAX_OUTPUT = 64 << 20  # bytes that a command may print
_log_lock = threading.Lock()

Result = collections.namedtuple("Result", "code out err")


class Failed(Failure):
    """A command ended with another exit code than 0. `result` holds the code and what it printed. With `quiet`, nothing
    here holds what it printed."""

    def __init__(self, what, result, code="build.failed", quiet=False):
        self.result = result._replace(out="", err="") if quiet else result
        said = [line.strip() for text in (self.result.out, self.result.err) for line in text.splitlines() if line.strip()]
        last = "its output can hold a secret, so it is not shown" if quiet else said[-1] if said else "no message"
        super().__init__(code, "%s ended with exit code %s: %s" % (what, result.code, last), "\n".join(said))


def command(argv, input=None, timeout=None, check=True, code="build.failed", env=None, quiet=False):
    """Runs a command and gives `Result(code, out, err)`.

    `input` is its standard input: a text, bytes or an open file. Without it, the input is empty. An exit code other
    than 0 raises `Failed` with the given code, unless `check` is false. Without `timeout` only the end of the call
    limits it. `quiet` keeps its output out of the log and out of `Failed`: use it when the output holds a new secret.
    """
    argv = [str(argument) for argument in argv]
    name = os.path.basename(argv[0])
    log(name, "$ " + " ".join(argv))
    result = Process(argv, input, timeout, name, env, quiet).finish()
    if check and result.code != 0:
        raise Failed("`%s`" % name, result, code, quiet)
    return result


def each(function, items, limit=16):
    """Calls `function(item)` for all items at the same time and gives the results in their order.

    When some fail, the others still end. Then the first failure is raised, with the others in its detail.
    """
    items = list(items)
    with concurrent.futures.ThreadPoolExecutor(limit, initializer=told, initargs=(told(),)) as pool:
        futures = [pool.submit(function, item) for item in items]
        try:
            concurrent.futures.wait(futures)
        except BaseException:
            for future in futures:
                future.cancel()
            raise
    errors = [future.exception() for future in futures if future.exception()]
    # A defect counts more than a failure: it must not hide in the detail.
    errors.sort(key=lambda found: isinstance(found, Failure))
    if len(errors) > 1 and isinstance(errors[0], Failure):
        errors[0].detail = "\n".join([str(errors[0].detail)] + [str(other) for other in errors[1:]]).strip()
    if errors:
        raise errors[0]
    return [future.result() for future in futures]


def log(label, text):
    """Writes one whole line to the log, also when several threads write."""
    with _log_lock:
        try:
            sys.stderr.write("[%s] %s\n" % (label, text))
            sys.stderr.flush()
        except OSError:
            pass  # nobody listens any more, and that must not stop the cleaning up


class Process:
    """One running command. `ssh` changes what its lines mean, what its input is, and how it ends early."""

    def __init__(self, argv, input, timeout, label, env=None, quiet=False):
        self.argv, self.label, self.quiet = argv, label, quiet
        if isinstance(input, str):
            input = input.encode("utf-8")
        self.source = io.BytesIO(input) if isinstance(input, bytes) else input
        self.end = None if timeout is None else time.monotonic() + timeout
        self.timeout = timeout
        self.environment = {name: os.environ[name] for name in ENVIRONMENT if name in os.environ}
        self.environment.update(env or {})
        self.size, self.out, self.err = 0, [], []
        self._partial = {"out": [], "err": []}

    def more(self):
        """The next piece of the input. It is empty as long as there is none yet, and `None` at the end."""
        return self.source.read(65536) or None

    def line(self, stream, text):
        """Takes one line of output. `stream` is `out` or `err`."""
        if not self.quiet:
            log(self.label, text)

    def check(self):
        """Runs several times a second. It can raise to end the command."""
        check_stopped()
        if self.size > MAX_OUTPUT:
            raise Failure("build.failed", "`%s` printed more than %d MiB." % (self.label, MAX_OUTPUT >> 20))
        if self.end is not None and time.monotonic() > self.end:
            raise Failure("calls.time-limit", "`%s` did not end within %d seconds." % (self.label, self.timeout), self.tail())

    def tail(self):
        """The evidence for a `Failure`: all that it printed until now. The core shows the end of it."""
        return "" if self.quiet else (self.text(self.out) + "\n" + self.text(self.err)).strip()

    @staticmethod
    def text(chunks):
        return b"".join(chunks).decode("utf-8", "replace")

    def finish(self):
        try:
            process = subprocess.Popen(
                self.argv, stdin=subprocess.DEVNULL if self.source is None else subprocess.PIPE, stdout=subprocess.PIPE,
                stderr=subprocess.PIPE, env=self.environment, start_new_session=True)
        except (FileNotFoundError, PermissionError) as error:
            raise Failure("build.failed", "The program `%s` cannot be started: %s." % (self.argv[0], error.strerror)) from None
        try:
            self._pass_on(process)
        except BaseException:
            self.give_up(process)
            raise
        finally:
            for stream in (process.stdin, process.stdout, process.stderr):
                _close(stream)
        code = process.wait()
        for stream in ("out", "err"):
            self.take(stream, b"", last=True)
        return Result(code, self.text(self.out), self.text(self.err))

    def give_up(self, process):
        """Ends the command before its time."""
        _end(process)

    def _pass_on(self, process):
        with selectors.DefaultSelector() as selector:
            for name, stream in (("out", process.stdout), ("err", process.stderr)):
                os.set_blocking(stream.fileno(), False)
                selector.register(stream, selectors.EVENT_READ, name)
            sending, last = None if self.source is None else b"", None
            if process.stdin:
                os.set_blocking(process.stdin.fileno(), False)
            while True:
                self.check()
                if sending == b"":
                    sending = self.more()
                    if sending:
                        selector.register(process.stdin, selectors.EVENT_WRITE, "in")
                    elif sending is None:
                        _close(process.stdin)
                # First ask whether it ended, then read: so nothing that it printed is missed.
                ended = _ended(process)
                if ended and last is None:
                    last = time.monotonic() + GRACE
                ready = selector.select(0 if ended else 0.2 if selector.get_map() else 0.005)
                for key, _ in ready:
                    if key.data != "in":
                        data = os.read(key.fd, 65536)
                        if not data:
                            selector.unregister(key.fileobj)
                        self.take(key.data, data)
                        continue
                    try:
                        sending = sending[os.write(key.fd, sending):]
                    except BlockingIOError:
                        continue
                    except BrokenPipeError:
                        sending = None
                    if not sending:
                        selector.unregister(process.stdin)
                # A child that it left behind can hold the output open for ever. Do not wait for that.
                if ended and (time.monotonic() > last or not any(key.data != "in" for key, _ in ready)):
                    return

    def take(self, stream, data, last=False):
        """Keeps what came, and hands over each whole line. A carriage return ends one too, so that progress is seen."""
        rest = self._partial[stream]
        self.size += len(data)
        getattr(self, stream).append(data)
        rest.append(data)
        if not last and b"\n" not in data and b"\r" not in data:
            return  # a line can be very long, so it is put together only once
        text, hold = b"".join(rest), b""
        if text.endswith(b"\r") and not last:
            text, hold = text[:-1], b"\r"  # `\r\n` is one end, and can come in two pieces
        lines = text.replace(b"\r\n", b"\n").replace(b"\r", b"\n").split(b"\n")
        rest[:] = [] if last else [lines.pop() + hold]
        for line in lines:
            if line:
                self.line(stream, line.decode("utf-8", "replace"))


def _close(stream):
    try:
        if stream:
            stream.close()
    except BrokenPipeError:
        pass


def _ended(process):
    # It is not collected yet, so its process group cannot be another one meanwhile.
    return os.waitid(os.P_PID, process.pid, os.WEXITED | os.WNOWAIT | os.WNOHANG) is not None


def _end(process):
    """Ends the command with everything in its process group."""
    for number in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(process.pid, number)
        except (ProcessLookupError, PermissionError):
            pass
        limit = time.monotonic() + GRACE
        while not _ended(process) and time.monotonic() < limit:
            time.sleep(0.02)
    process.wait()
