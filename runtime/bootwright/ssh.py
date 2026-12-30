"""Work on a machine: over SSH, or directly when the machine is the controller. Get a host with `call.host(name)`."""

import base64
import contextlib
import hashlib
import io
import itertools
import json
import os
import re
import secrets
import shlex
import sys
import time

from bootwright import guard, remote, run, unit, wait
from bootwright.call import Failure, NoAnswer, pause, told, write_private

SSH = "/usr/bin/ssh"
KEYSCAN = "/usr/bin/ssh-keyscan"
CONNECT = 60  # seconds until a command must have started; `ConnectTimeout` does not cover a server that says nothing
PAUSES = (2, 4)  # seconds between the tries to connect
# And then these when the server itself ends each connection. After a login that broke, for example with the power of the
# controller, `sshd` does that to its address. OpenSSH 9.9 did it for 90 seconds, and more such logins add up.
CLOSED = (15, 30, 30, 30)
EVERY = 5  # seconds between two looks at something that is waited for
BEAT = 10  # seconds between two signs of life that a command there gets
SILENCE = 45  # seconds without one after which it ends (CALLS-21)
GRACE = 10  # seconds that it then has to clean up, before it is killed
ALONE = 2  # seconds that the rest has to end by itself after a command that ended well
# So long after a lost connection, nothing of the command can still work there. GRACE counts twice, because who waits for a
# killed child has the same time again to clean up.
LOST = SILENCE + 2 * GRACE + 5
COMMAND = "%d.%d" % (os.getppid(), guard.began(os.getppid()))  # the core. So calls of one command know each other
# `-F` with an own file skips the settings of the system and of the account, and with them the crypto policy of the
# controller. So the file includes the policy again. It selects no algorithm itself: `ssh` then asks for the type of
# the key in `known_hosts` first, and only for types that the policy allows. Only for an RSA key it does, because a
# policy can still allow SHA-1 (TRUST-60).
# Below the level INFO, `ssh` does not say why it could not agree on a key or why the server hung up.
CONFIG = """Host *
  HostName {address}
  Port {port}
  User {user}
  IdentityFile {key}
  IdentitiesOnly yes
  IdentityAgent none
  PreferredAuthentications publickey
  BatchMode yes
  HostKeyAlias {name}
  UserKnownHostsFile {known}
  GlobalKnownHostsFile none
  StrictHostKeyChecking yes
  UpdateHostKeys no
  CheckHostIP no
  ClearAllForwardings yes
  ForwardAgent no
  ForwardX11 no
  RequestTTY no
  ControlMaster no
  ControlPath none
  ConnectTimeout 15
  ServerAliveInterval 15
  ServerAliveCountMax 3
  LogLevel INFO
{more}Include {policy}
"""
POLICY = "/etc/crypto-policies/back-ends/openssh.config"
# The first mark comes before the input is sent, and without its input no command starts. So without that mark nothing
# ran. The last ones are the end of both streams: with them, nothing of the output is lost.
SCRIPT = ("mark=$1; shift; printf '%s\\n' \"$mark\" >&2; \"$@\"; code=$?; "
          "printf '\\n%s %d\\n' \"$mark\" $code; printf '\\n%s\\n' \"$mark\" >&2; exit $code")
# `sudo` writes each command line to the log of the machine. So only this stands there, and it takes the program of `guard`
# from the standard input. When that does not come, it ends like `guard`.
LOADER = """import os, select, signal
def lost(*_):
    os.write(2, b"\\n%(mark)s lost\\n")
    os._exit(1)
signal.signal(signal.SIGTERM, lost)
text = b""
while len(text) < %(size)d:
    ready = select.select([0], [], [], %(silence)r or None)[0]
    text += ready and os.read(0, %(size)d - len(text)) or lost()
exec(compile(text, "guard.py", "exec"))"""
HOST_KEY = ("Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED", "no matching host key type found")
REFUSED = ("Permission denied", "Too many authentication failures")


class NotConnected(NoAnswer):
    """No connection was made, so nothing ran."""


class Refused(NotConnected):
    """The machine refused the login."""


class Closed(NotConnected):
    """The server ended the connection before the command could start."""


class Lost(NoAnswer):
    """The connection broke while a command ran. It has ended there with all that it started, but nobody knows how far it
    came. So with a silent network this comes only after about two minutes."""


class Host:
    """One Machine of `call.hosts`. Making it connects to nothing."""

    def __init__(self, call, name):
        if name not in call.hosts:
            raise KeyError("the request does not say how to reach the Machine `%s`" % name)
        self.call, self.name, self.login = call, name, call.hosts[name]
        self.local = bool(self.login.get("local"))
        # Not so in a test on the own host.
        self.root = os.geteuid() == 0 if self.local else bool(self.login.get("sudo")) or self.login.get("user") == "root"
        self.python = sys.executable if self.local else "/usr/bin/python3"
        self.context = hashlib.sha256(call.mark.split("/")[0].encode()).hexdigest()[:8]
        self._config = None

    # What a module uses.

    def run(self, argv, input=None, timeout=None, check=True, code="build.failed", quiet=False, reads=False):
        """Like `run.command`, on this machine and as root. `input` is a text or bytes. With `reads`, a second one at the
        same time does no harm. So it waits for no earlier command, and nobody waits when its connection breaks.

        `NotConnected`: it never ran. `Lost`: the connection broke, and it has ended. Use it for short commands, and
        `unit` for work that takes longer or that can cut the connection.
        """
        argv = [str(argument) for argument in argv]
        name = os.path.basename(argv[0])
        run.log(self.name, "$ " + " ".join(argv))
        result = self._execute(argv, input.encode("utf-8") if isinstance(input, str) else input or b"", timeout, name, quiet, reads=reads)
        if check and result.code != 0:
            raise run.Failed("`%s` on %s" % (name, self.name), result, code, quiet)
        return result

    def program(self, function, arguments=None, timeout=None, reads=False):
        """Calls a function of a module of the extension on this machine, as root, and gives what it returns.

        Its source goes over the connection with every module of the extension that is loaded here. Arguments and
        result are JSON. The arguments may hold secrets. A `Failure` in the function is raised here. When the
        connection breaks, the function ends too, with all that it started. `reads` is as in `run`.
        """
        return self._call(function, arguments, timeout, reads)

    def write(self, path, text, mode=0o600, owner="root:root"):
        """Writes a text file as a whole or not at all."""
        self.program(unit.write, {"path": path, "text": text, "mode": mode, "owner": owner if self.root else ""})

    def unit(self, name):
        """Work that can outlive its connection (CALLS-22): a `systemd` unit whose name follows from the object."""
        slug = re.sub(r"[^a-z0-9]+", "-", self.call.unit.lower()).strip("-")[:60]
        return Unit(self, "bootwright-%s-%s-%s" % (slug, hashlib.sha256(self.call.mark.encode()).hexdigest()[:8], name))

    def wait(self, limit=600):
        """Waits until this machine answers, takes the login, and gives root rights."""
        wait.until(self.call, "%s answers" % self.name, self._answers, limit=limit, every=EVERY, passes=(NotConnected, Lost))

    # How it works.

    def _answers(self):
        found = self._execute(["/usr/bin/id", "-u"], b"", 60, "id", True, reads=True, pauses=())
        if found.code != 0 or self.root and found.out.strip() != "0":
            raise NotConnected("%s gives no root rights: %s" % (self.name, (found.err or found.out).strip()))
        return True

    @staticmethod
    def _request(function, arguments):
        """What `remote` needs."""
        name = function.__module__
        return {"module": name, "function": function.__name__, "arguments": arguments or {}, "sources": sources(name)}

    def _settings(self, silence=0, mark="", place="", command=""):
        """What `guard` needs. Without a `command`, it waits for no earlier one, and no later one waits for it."""
        return {"silence": silence, "grace": GRACE, "alone": ALONE, "limit": LOST, "mark": mark, "place": place, "context": self.context,
                "command": command}

    def _call(self, function, arguments=None, timeout=None, reads=False):
        label = function.__name__
        run.log(self.name, "$ " + label + " (" + function.__module__ + ")")
        request = json.dumps(self._request(function, arguments)).encode("ascii")
        result = self._execute([self.python, "-I", "-B", "-u", "-c", _source(remote)], request, timeout, label, False, silent=True, reads=reads)
        try:
            found = json.loads(result.out)
        except ValueError:
            # A part of the answer can be there already, and it can hold a secret.
            raise run.Failed("`%s` on %s" % (label, self.name), result._replace(out="")) from None
        if "code" in found:
            raise Failure(found["code"], found["message"], found["detail"])
        return found["value"]

    def _execute(self, argv, input, timeout, label, quiet, silent=False, reads=False, pauses=None):
        """Runs a command below `guard`. With `silent`, its standard output is not in the log. With `reads`, a second one
        at the same time does no harm."""
        for number in itertools.count():
            process = _Process(self, argv, input, timeout, label, quiet, silent, reads)
            result = process.finish()
            if process.stuck:
                raise Failure("build.failed", "%s: %s" % (self.name, process.stuck))
            if self.local:
                return result
            found = process.answer(result)
            if found:
                return found
            if process.marks:
                process.wait_out()
                raise Lost("The connection to %s broke while `%s` ran. It works there no longer, but nobody knows how far it came."
                           % (self.name, label), result.err.partition(process.mark + "\n")[2])
            error = self._not_connected(result.err)
            allowed = PAUSES + (CLOSED if isinstance(error, Closed) else ()) if pauses is None else pauses
            if isinstance(error, Refused) or number >= len(allowed):
                raise error
            if number == len(PAUSES):
                self.call.step("%s closes each connection. Trying again for %d seconds" % (self.name, sum(CLOSED)))
            run.log(self.name, "%s Trying again in %d seconds." % (error, allowed[number]))
            pause(allowed[number])

    def _not_connected(self, text):
        # Only the last two lines are certainly from `ssh`. Before them can be a banner, with any text.
        lines = [line.strip() for line in reversed(text.splitlines()) if line.strip()][:2]
        said = lines[0] if lines else "`ssh` gave no reason"
        reason = next((line for line in lines if any(part in line for part in HOST_KEY + REFUSED)), "")
        if any(part in reason for part in HOST_KEY):
            raise Failure("calls.host-key", "%s shows another SSH host key than the declared or recorded one%s." % (self.name, self._shown()), text)
        if reason:
            return Refused("%s refuses the login of `%s`." % (self.name, self.login["user"]), text)
        message = "%s does not answer over SSH: %s." % (self.name, said.rstrip("."))
        if re.match("Connection (closed|reset) by ", said):
            return Closed(message + " A server can refuse a controller for some minutes after a login that broke.", text)
        return NotConnected(message, text)

    def _shown(self):
        """The key that the machine shows, in the form of the input and with its fingerprint (TRUST-37)."""
        scan = [KEYSCAN, "-T", "10", "-p", str(self.login.get("port") or 22), "-t", "ed25519,ecdsa,rsa", self.login["address"]]
        try:
            lines = [line.split() for line in run.command(scan, timeout=30, check=False, quiet=True).out.splitlines()]
        except Failure:
            return ""  # what cannot be shown must not hide the reason
        keys = [line[1:3] for line in lines if len(line) == 3 and line[0] != "#"]
        # The one of the same type is what the operator has to compare.
        keys = [key for key in keys if key[0] == self.login["hostKey"].split()[0]] or keys
        return "".join("%s `%s %s` with the fingerprint SHA256:%s" % (
            " and" if number else ":", key[0], key[1], base64.b64encode(hashlib.sha256(base64.b64decode(key[1])).digest()).decode().rstrip("="))
            for number, key in enumerate(keys))

    def _configuration(self):
        """The files of `ssh` for this machine, in memory. No other machine and no other call shares them."""
        if self._config is None:
            key = (self.login.get("hostKey") or "").split()
            if len(key) < 2:
                raise NotConnected("Bootwright knows no SSH host key of %s, so nothing would prove who answers there." % self.name)
            folder = os.path.join(self.call.private, "ssh-" + self.name)
            os.makedirs(folder, mode=0o700, exist_ok=True)
            known, config = os.path.join(folder, "known_hosts"), os.path.join(folder, "config")
            write_private(known, "%s %s %s\n" % (self.name, key[0], key[1]))
            write_private(config, CONFIG.format(
                name=self.name, address=self.login["address"], port=self.login.get("port") or 22, user=self.login["user"],
                key=self.login["keyFile"], known=known, policy=POLICY,
                more="  HostKeyAlgorithms rsa-sha2-512,rsa-sha2-256\n" if key[0] == "ssh-rsa" else ""))
            self._config = config
        return self._config


class Unit:
    """Work in a transient `systemd` unit of one machine. A later call with the same name finds it."""

    def __init__(self, host, name):
        self.host, self.name = host, name

    def start(self, function, arguments=None, limit=3600):
        """Starts a function there like `Host.program`, and returns at once. It fails when the unit still works."""
        self.host.program(unit.start, {
            "name": self.name, "request": self.host._request(function, arguments), "limit": limit, "settings": self.host._settings()})

    def state(self):
        """`absent`, `running` or `ended`."""
        return self._state(0)["state"]

    def _state(self, offset):
        return self.host._call(unit.state, {"name": self.name, "offset": offset}, reads=True)

    def wait(self, what, limit=None):
        """Waits for the end and gives what the function returned. Then nothing of the unit is left. Its output goes to
        the log. A connection that breaks meanwhile does not matter."""
        offset = 0

        def look():
            nonlocal offset
            found = self._state(offset)
            offset = found["offset"]
            for line in found["output"].splitlines():
                run.log(self.host.name + " " + self.name, line)
            return found if found["state"] != "running" else None

        found = wait.until(self.host.call, what, look, every=EVERY, limit=limit, passes=(NotConnected, Lost))
        if found["state"] == "absent":
            raise Failure("build.failed", "The unit `%s` on %s is gone. The machine has probably started again." % (self.name, self.host.name))
        self.stop()
        if "code" in found["result"]:
            raise Failure(found["result"]["code"], found["result"]["message"], found["result"]["detail"])
        return found["result"]["value"]

    def stop(self):
        """Ends the unit with every process of it and removes what it left. It is fine when there is none."""
        self.host.program(unit.stop, {"name": self.name})


class _Process(run.Process):
    """`guard` with one command, on the machine or on the controller itself.

    After the input it gets a byte again and again. So the other end knows that the connection works. `marks` are the
    lines on the standard error output that say how far it is: two of SCRIPT, or `lost` of `guard`. Only after `ready` of
    `guard` it gets its request. So a later command sees everything that can still start.
    """

    def __init__(self, host, argv, input, timeout, label, quiet, silent, reads):
        # An operation `read` changes nothing, and `plan` does it also while another command works.
        self.reads = reads or host.call.operation == "read"
        self.host, self.silent, self.marks, self.stuck = host, silent, [], ""
        self.mark = "bootwright-" + secrets.token_hex(8)
        about = json.dumps({"argv": argv, "input": len(input)}).encode("ascii")
        # On the controller, the core ends what works, whatever happens to a call, and removes its private files. There,
        # only the end of the input counts.
        program, silence = _source(guard).encode("utf-8"), 0 if host.local else SILENCE
        self.request = io.BytesIO(b"%d\n%s%s" % (len(about), about, input))
        settings = host._settings(silence, self.mark, host.call.private if host.local else "", "" if self.reads else COMMAND)
        command = [host.python, "-I", "-B", "-u", "-c", LOADER % {
            "mark": self.mark, "size": len(program), "silence": silence}, json.dumps(settings)]
        if not host.local:
            command = ["/bin/sh", "-c", SCRIPT, "sh", self.mark] + (["sudo", "-n", "--"] if host.login.get("sudo") else []) + command
            command = [SSH, "-F", host._configuration(), host.name, shlex.join(command)]
        super().__init__(command, program, timeout, host.name + " " + label, quiet=quiet)
        self.connect, self.beat = time.monotonic() + CONNECT, 0

    def more(self):
        if not self.host.local and not self.marks:
            return b""
        data = super().more()
        if data is None and time.monotonic() < self.beat + BEAT:
            return b""
        self.beat = time.monotonic()
        return data or b"\n"

    def check(self):
        super().check()
        if not self.host.local and not self.marks and time.monotonic() > self.connect:
            raise NotConnected("%s does not answer over SSH: it said nothing for %d seconds." % (self.host.name, CONNECT))

    def line(self, stream, text):
        if text.startswith(self.mark):
            word = text[len(self.mark) + 1:]
            if stream == "out":
                pass
            elif word in ("", "lost"):
                self.marks.append(text)
            elif word == "ready":
                self.source = self.request
            elif word == "waits":
                self.host.call.step("Waiting until nothing of an earlier try works on %s any more" % self.host.name)
                self.end = self.end and self.end + LOST
            else:
                self.stuck = word
        elif stream == "err" or not self.silent:
            super().line(stream, text)

    def finish(self):
        result = super().finish()
        return result._replace(err=re.sub("\n%s (ready|waits)\n" % self.mark, "", result.err))

    def answer(self, result):
        """The result of the command itself, or nothing when a part of it is lost."""
        out, whole, code = result.out.rpartition("\n%s " % self.mark)
        if not whole or self.marks != [self.mark, self.mark]:
            return None
        # Before the first mark comes the banner of the server.
        return run.Result(int(code.split()[0]), out, result.err.split(self.mark + "\n")[1][:-1])

    def give_up(self, process):
        """The end of the input ends the command there. Its end is news worth waiting for: the next try can start then."""
        far = not self.host.local
        began = not far or bool(self.marks)
        run._close(process.stdin)
        # A call that is stopped has no time for more. When the machine is silent, the next command waits there.
        limit, ended = time.monotonic() + (1 if told() else 2) * GRACE + 5, not began
        while not ended and time.monotonic() < limit:
            time.sleep(0.02)
            ended = run._ended(process)  # first, so that nothing of its last words is missed
            for name, stream in (("out", process.stdout), ("err", process.stderr)) * 2:  # a pipe holds 64 KiB
                with contextlib.suppress(BlockingIOError):
                    self.take(name, os.read(stream.fileno(), 65536))
        super().give_up(process)
        if began and far and not told():
            self.wait_out()

    def wait_out(self):
        """Waits until nothing of the command can work there any more, unless the machine said so already."""
        if len(self.marks) < 2 and not self.reads:
            self.host.call.step("No answer from %s. Waiting until nothing works there any more" % self.host.name)
            pause(LOST)


def _source(module):
    with open(module.__file__, encoding="utf-8") as stream:
        return stream.read()


def sources(name):
    """The sources of a module and of every other one of the extension or the helpers that is loaded here."""
    found = {}
    for other, module in list(sys.modules.items()):
        top = other.split(".")[0]
        if top in ("bootwright", "lib", "programs") or top == "main" or top.startswith("main_") or other == name:
            file = getattr(module, "__file__", None)
            # A folder without `__init__.py` is a package too, but it has no file.
            found[other] = _source(module) if file else ""
    return found
