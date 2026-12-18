"""The installer evidence endpoint of OS-75 to OS-77, read from the publication host.

prepare generates the attempt's collection key pair in the install's work area
and returns its public half for the Kickstart, or nothing when the placement
host's SSH policy refuses the key type, so no endpoint starts. probe reads the
endpoint's report once, with the inventory session's SSH options, and trusts
the host key the endpoint presents at its first answer for this attempt only.
report parses what a stopped installer printed and redacts it. The private
key never leaves the work area, which a failed install removes and every new
attempt rebuilds. start fixes the wait's monotonic deadline, which no probe
outlives.
"""

from __future__ import annotations

import ipaddress
import os
from pathlib import Path
import re
import shutil
import time

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils import managedos_guest_ssh as guest
from ansible_collections.bootwright.core.plugins.module_utils import private_records as records
from ansible_collections.bootwright.core.plugins.module_utils import ssh_key_policy

DIRECTORY = "collect"
ALGORITHM = "ecdsa-sha2-nistp256"
PUBLIC = re.compile(r"ecdsa-sha2-nistp256 [A-Za-z0-9+/]+=*")
READY = "bootwright-installer-report 1 running"
STOPPED = "bootwright-installer-report 1 stopped"
SECTION = re.compile(r"=== (refusal|traceback anaconda-tb-[A-Za-z0-9_.-]{1,64}|log (?:anaconda|storage|program|packaging)\.log"
                     r"|log ks-script-[A-Za-z0-9_]{1,64}\.log)")
MAX_REPORT = 1 << 20
MAX_LINE = 4096
MAX_CAUSE = 900
TIMEOUT = 40
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
# accept-new keeps the first key the endpoint presents in this attempt's own
# file and refuses any other after it (DEC-152); every other option is the
# pinned guest session's.
PINNED = "StrictHostKeyChecking=yes"
ACCEPT_NEW = "StrictHostKeyChecking=accept-new"
TOKEN = re.compile(r"[0-9A-Fa-f]{64}")
# A key, certificate or token run: long base64 or base64url with both cases
# and a digit, which a log path or a word list does not have.
BLOB = re.compile(r"[A-Za-z0-9+/_-]{48,}={0,2}")
PEM_BEGIN = re.compile(r"-----BEGIN [A-Z0-9 ]{1,64}-----")
PEM_END = re.compile(r"-----END [A-Z0-9 ]{1,64}-----")
# A probe needs at least this many seconds of the wait to start.
LEAST = 1
NAMED = re.compile(r"(?i)(passphrase|password|passwd|rootpw|activation[-_ ]?key|activationkey|organi[sz]ation|--org\b|token|secret|private key)")
REDACTED = "[redacted]"
TRACEBACK = "Traceback (most recent call last):"


class Unavailable(ValueError):
    """The endpoint cannot be read in this attempt; the wait goes on as before."""


def custody(work):
    return os.path.join(work, DIRECTORY)


def source(value):
    """The publication host's IPv4 address the endpoint admits, or ''."""
    try:
        address = ipaddress.IPv4Address(value)
    except ValueError:
        return ""
    return str(address) if str(address) == value else ""


def start(seconds, clock=time.monotonic):
    """The wait's monotonic deadline: the placement host is the one that probes."""
    if isinstance(seconds, bool) or not isinstance(seconds, int) or seconds < 1:
        raise ValueError("the installer wait has no budget")
    return {"deadline": clock() + seconds, "remaining": seconds}


def withdraw(work):
    """Remove the attempt's collection key and endpoint trust, and keep the rest of the work area."""
    directory = custody(work)
    if os.path.islink(directory):
        os.unlink(directory)
    elif os.path.isdir(directory):
        shutil.rmtree(directory)
    return not os.path.lexists(directory)


def policy(machine):
    selected = ssh_key_policy.effective_policy(ssh_key_policy.read_policy())
    ssh_key_policy.check_keys(selected, [
        {"ref": ssh_key_policy.key_reference(machine, "collection-host-key"), "type": ALGORITHM, "usage": "host"},
        {"ref": ssh_key_policy.key_reference(machine, "collection-client-key"), "type": ALGORITHM, "usage": "fleet"},
    ])
    return selected


def native(argv):
    result = bounded_process.run(argv, timeout=30, limit=65536, environment=dict(ENVIRONMENT), cwd="/", umask=0o077)
    if result.code != 0:
        raise Unavailable("the collection key could not be generated")
    return result.stdout


def public_key(directory):
    fd = os.open(os.path.join(directory, "client-key.pub"), os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        data = os.read(fd, 4097)
    finally:
        os.close(fd)
    value = " ".join(data.decode("ascii").split()[:2])
    if len(data) > 4096 or not PUBLIC.fullmatch(value):
        raise Unavailable("the collection key is not one ECDSA public key")
    return value


def prepare(work, machine, run=native, select=policy):
    """The public half of this attempt's collection key and '', or '' and why no endpoint starts.

    The key is generated once in the work area, which each new attempt
    rebuilds; a continuation finds it there. A key the placement host's policy
    refuses, or one that cannot be made, only leaves the install unread."""
    try:
        selected = select(machine)
    except ssh_key_policy.PolicyError:
        return "", "policy"
    directory = Path(custody(work))
    try:
        records.directory(directory, True)
        if not (directory / "client-key").exists():
            run(["/usr/bin/ssh-keygen", "-q", "-t", "ecdsa", "-b", "256", "-N", "", "-C", "", "-f", str(directory / "client-key")])
            for name in ("client-key", "client-key.pub"):
                os.chmod(directory / name, 0o600)
        if not (directory / "known_hosts").exists():
            guest.write_private(str(directory / "known_hosts"), "")
        return public_key(str(directory)), ""
    except (OSError, ValueError, UnicodeError, bounded_process.Failure):
        return "", "custody"


def argv(work, address, selected, bind=""):
    """The one session that runs the endpoint's report: the pinned guest session's argv but its host-key
    check, sent from the one address the endpoint admits."""
    directory = custody(work)
    guest.write_private(os.path.join(directory, "ssh_config"), selected["configuration"])
    command = guest.guest_argv(
        ssh_config=os.path.join(directory, "ssh_config"), known_hosts=os.path.join(directory, "known_hosts"),
        host_key_algorithms=ALGORITHM, policy_host_key_algorithms=selected["hostKeyAlgorithms"],
        identity=os.path.join(directory, "client-key"), user="root", address=address, remote_argv=["report"])
    command = [ACCEPT_NEW if word == PINNED else word for word in command]
    if bind:
        command[1:1] = ["-o", "BindAddress=" + bind]
    return command


def probe(work, address, machine, deadline, bind="", pause=0, run=bounded_process.run, select=policy, clock=time.monotonic,
          sleep=time.sleep):
    """What the endpoint answers once within the wait's deadline: running, stopped with its report,
    or unanswered with a closed cause; each with the whole seconds of the wait still left. A probe
    that found no stopped installer takes at least pause seconds, the delay of the controller read
    it stands between, and never past the deadline."""
    begun = clock()
    if deadline - begun < LEAST:
        return {"state": "unanswered", "cause": "deadline", "remaining": 0}
    answer = answered(work, address, machine, bind, min(TIMEOUT, deadline - begun), run, select)
    if answer["state"] != "stopped" and pause > 0:
        rest = min(pause - (clock() - begun), deadline - clock())
        if rest > 0:
            sleep(rest)
    answer["remaining"] = max(0, int(deadline - clock()))
    return answer


def answered(work, address, machine, bind, timeout, run, select):
    bind = source(bind)
    if not bind:
        return {"state": "unanswered", "cause": "unavailable"}
    try:
        command = argv(work, address, select(machine), bind)
    except (OSError, ValueError):
        return {"state": "unanswered", "cause": "unavailable"}
    try:
        result = run(command, timeout=timeout, limit=MAX_REPORT + 65536, environment=dict(ENVIRONMENT), cwd="/")
    except bounded_process.Failure as failure:
        return {"state": "unanswered", "cause": "timeout" if failure.kind == "timeout" else "session"}
    if result.code != 0:
        stderr = result.stderr or b""
        return {"state": "unanswered", "cause": "host-key" if any(marker in stderr for marker in guest.HOST_KEY_MARKERS) else "session"}
    return read(result.stdout)


def read(stdout):
    if len(stdout) > MAX_REPORT:
        return {"state": "unanswered", "cause": "answer"}
    text = stdout.decode("utf-8", "replace")
    first, _newline, rest = text.partition("\n")
    if first == READY:
        return {"state": "running"}
    if first != STOPPED:
        return {"state": "unanswered", "cause": "answer"}
    return dict(report(rest), state="stopped")


def printable(line):
    return "".join(character if character == "\t" or character.isprintable() else "?" for character in line)


def keyed(match):
    run = match.group(0)
    if any(c.isdigit() for c in run) and any(c.isupper() for c in run) and any(c.islower() for c in run):
        return REDACTED
    return run


def redact(line):
    """A whole line with every token, key-shaped run and named secret value replaced (OS-77), then cut."""
    line = BLOB.sub(keyed, TOKEN.sub(REDACTED, printable(line)))
    named = NAMED.search(line)
    if named:
        line = line[:named.end()] + " " + REDACTED
    return line[:MAX_LINE]


def redacted(lines):
    """Every line redacted, and every line of a PEM block replaced whole."""
    inside = False
    for line in lines:
        if PEM_BEGIN.search(line):
            inside = not PEM_END.search(line)
            yield REDACTED
        elif inside:
            inside = not PEM_END.search(line)
            yield REDACTED
        else:
            yield redact(line)


def sections(text):
    found, current = [], None
    for line in text.split("\n"):
        if SECTION.fullmatch(line):
            current = (line[4:], [])
            found.append(current)
        elif current is not None:
            current[1].append(line)
    return found


def exception_line(lines):
    started = False
    for line in lines:
        if line.startswith(TRACEBACK):
            started = True
        elif started and line.strip() and not line[:1].isspace():
            return line.strip()
    return ""


def report(text):
    """The redacted report lines, its kind and its cause."""
    parts = sections(text)
    refusal = next((lines for name, lines in parts if name == "refusal"), None)
    traceback = next((lines for name, lines in parts if name.startswith("traceback ")), None)
    if refusal is not None and refusal and refusal[0].strip():
        kind, cause = "refused", refusal[0].strip()
    else:
        kind, cause = "traceback", "Anaconda stopped with a traceback: " + (exception_line(traceback or []) or "the exception line was not read")
    lines = []
    for name, body in parts:
        lines.append("=== " + name)
        lines.extend(redacted([line for line in body if line]))
    return {"kind": kind, "cause": redact(cause)[:MAX_CAUSE], "report": lines}
