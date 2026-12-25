"""The first thing that runs on a machine: it starts one command, and nothing of that command outlives it (CALLS-21).

`ssh` sends this file itself, over the standard input of a loader. After `ready`, the input brings the length of a JSON
object, the object, the input of the command, and then a byte every few seconds. When nothing comes for `silence` seconds,
or when the input ends, the connection is lost. Then the command ends with all that it started. In a `systemd` unit there
is no connection: the command follows as further arguments, and SIGTERM ends it (CALLS-22).

A process that a container engine starts for a container is no child of the engine, and `systemd` does not count it to the
unit. But whoever loses its parent gets this process as the new one, so none can hide while this process lives. After its
own SIGKILL only the random word below names them. So no command may clear its environment.

Each of these processes has a folder in memory, which is also the place for the temporary files of its command. Its name
says who works there and for whom, and nobody else can read it. So the next one of the same context waits for those of an
earlier command, and ends and removes what a killed one left (CALLS-18). It knows that by a random word in the environment.
"""

import ctypes
import json
import os
import resource
import select
import shutil
import signal
import subprocess
import sys
import time

PR_SET_CHILD_SUBREAPER = 36
MARK = "BOOTWRIGHT_GUARD"  # holds the random word


class Ended(Exception):
    """The connection is lost, or somebody stops the unit."""


class Stuck(Exception):
    """Something works here and does not end. Only a person can help."""


def base():
    """The place in memory for private files. Without root, that of the account."""
    return "/run/bootwright-work" if os.geteuid() == 0 else "/run/user/%d/bootwright-work" % os.geteuid()


def about(pid):
    """What `/proc` says about a process from its state on, or nothing when it has ended."""
    try:
        with open("/proc/%d/stat" % pid, "rb") as stream:
            said = stream.read().rpartition(b")")[2].split()
            return said if said[0] not in (b"Z", b"X") else []
    except OSError:
        return []


def began(pid):
    """When a process began, or 0 without one. Its number alone can belong to another one later."""
    said = about(pid)
    return int(said[19]) if said else 0


def below(roots):
    """Every process below these, with its parent."""
    parents = {int(pid): int(said[1]) for pid in os.listdir("/proc") if pid.isdigit() for said in [about(int(pid))] if said}
    found, new = {}, roots
    while new:
        new = {pid for pid, parent in parents.items() if parent in new and pid not in found}
        found.update((pid, parents[pid]) for pid in new)
    return found


def marked(word):
    """Every process with this word in its environment, and all below them, with their parents."""
    roots, mark = {}, ("%s=%s" % (MARK, word)).encode("ascii")
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            with open("/proc/%s/environ" % pid, "rb") as stream:
                if mark in stream.read().split(b"\0") and about(int(pid)):
                    roots[int(pid)] = 0
        except OSError:
            pass  # it has ended, or belongs to somebody else
    return {**roots, **below(set(roots))} if roots else {}


def names(processes):
    found = []
    for pid in sorted(processes):
        try:
            with open("/proc/%d/comm" % pid, encoding="utf-8", errors="replace") as stream:
                found.append("%s (%d)" % (" ".join(stream.read().split()), pid))
        except OSError:
            pass
    return ", ".join(found)


def reap():
    """The exit codes of the children that ended, and whether there are others."""
    codes = {}
    while True:
        try:
            pid, status = os.waitpid(-1, os.WNOHANG)
        except ChildProcessError:
            return codes, False
        if not pid:
            return codes, True
        codes[pid] = os.waitstatus_to_exitcode(status)


def tell(processes, number):
    for pid in processes:
        try:
            os.kill(pid, number)
        except (ProcessLookupError, PermissionError):
            pass


def end(look, grace, alone=0, sleep=time.sleep):
    """Returns when `look` finds nothing any more. After `alone` seconds each gets a SIGTERM. `grace` seconds later those
    without children get a SIGKILL: who waits for one can then still clean up, as a container engine does. It has `grace`
    seconds for that, and then all get one."""
    start, step, quiet = time.monotonic() + alone, 0, 0
    # One can start another one while they are looked for. So only the second look that finds none counts.
    while quiet < 2:
        found, late = look(), time.monotonic() - start
        quiet = 0 if found else quiet + 1
        if found and late > 3 * grace:
            raise Stuck("These processes cannot be ended: %s. Restart the machine, and then run the command again." % names(found))
        if late > 2 * grace:
            tell(found, signal.SIGKILL)
        elif late > grace and step == 1:
            tell(set(found) - set(found.values()), signal.SIGKILL)
            step = 2
        elif late >= 0 and step == 0:
            tell(found, signal.SIGTERM)
            step = 1
        if found:
            sleep(0.02)


class Guard:
    def __init__(self, silence, grace, alone, limit, mark, place, context, command):
        self.silence, self.grace, self.alone, self.limit, self.mark = silence, grace, alone, limit, mark
        self.place, self.context, self.command = place or base(), context, command
        self.word, self.folder, self.heard = os.urandom(16).hex(), "", time.monotonic()
        # Signals come as bytes of a pipe, so that they interrupt nothing.
        self.signals, alarm = os.pipe()
        os.set_blocking(alarm, False)
        signal.set_wakeup_fd(alarm, warn_on_full_buffer=False)
        for number in signal.SIGTERM, signal.SIGCHLD:
            signal.signal(number, lambda *_: None)
        self.inputs = [self.signals]

    def say(self, text):
        """A word for `ssh`, which is no output of the command."""
        try:
            os.write(2, ("\n%s %s\n" % (self.mark, text)).encode("utf-8"))
        except OSError:
            pass

    def turn(self, limit=None, output=()):
        """Waits until something happens or `limit` seconds are over. Gives what of `output` takes more."""
        if self.silence:
            left = max(0, self.heard + self.silence - time.monotonic())
            limit = left if limit is None else min(limit, left)
        ready, free, _ = select.select(self.inputs, output, [], limit)
        if self.signals in ready and signal.SIGTERM in os.read(self.signals, 4096):
            raise Ended
        if 0 in ready:
            if not os.read(0, 4096):
                raise Ended
            self.heard = time.monotonic()
        if self.silence and time.monotonic() >= self.heard + self.silence:
            raise Ended
        return free

    def take(self, size):
        data = b""
        while len(data) < size:
            ready = select.select([0, self.signals], [], [], self.silence or None)[0]
            piece = os.read(0, min(size - len(data), 1 << 20)) if ready == [0] else b""
            if not piece:
                raise Ended
            data += piece
        self.heard = time.monotonic()
        return data

    def others(self):
        """The folders of this context here, but not the own one: `(path, word, command, when it began, process)`."""
        found = []
        # A unit has its folder in the usual place, also on the controller.
        for place in {self.place, base()}:
            for name in os.listdir(place) if os.path.isdir(place) else []:
                parts = name.split("-")
                if parts[:2] == ["private", self.context] and len(parts) == 6 and parts[-1] != self.word:
                    found.append((os.path.join(place, name), parts[-1], parts[2], int(parts[3]), int(parts[4])))
        return found

    def wait(self):
        """Returns when nothing of an earlier command works here any more."""
        waits, start, me = False, time.monotonic(), (began(os.getpid()), os.getpid())
        while True:
            busy = []
            for path, word, command, start_of, pid in self.others():
                if began(pid) == start_of:
                    # Calls of one command may work side by side. A unit, and a look that changes nothing, have no command.
                    busy += [pid] if command and self.command not in ("", command) and (start_of, pid) < me else []
                    continue
                if not waits and marked(word):
                    waits = True
                    self.say("waits")
                end(lambda: marked(word), self.grace, sleep=self.turn)
                shutil.rmtree(path, ignore_errors=True)
            if not busy:
                return
            if not waits:
                waits = True
                self.say("waits")
            if time.monotonic() > start + self.limit:
                raise Stuck("An earlier command still works here after %d seconds: %s. Wait until it has ended, or end it." % (
                    self.limit, names({*busy, *below(set(busy))})))
            self.turn(0.2)

    def work(self, argv):
        """Runs the command, and gives its exit code."""
        rest = b""
        self.folder = os.path.join(self.place, "private-%s-%s-%d-%d-%s" % (
            self.context, self.command, began(os.getpid()), os.getpid(), self.word))
        os.makedirs(self.place, mode=0o700, exist_ok=True)
        os.mkdir(self.folder, mode=0o700)
        if not argv:
            # A request can still arrive long after the other side gave up. So this has a limit too, and only a whole one counts.
            self.say("ready")
            size = b""
            while not size.strip() or not size.endswith(b"\n"):  # signs of life can come first
                size += self.take(1)
            request = json.loads(self.take(int(size)))
            argv, rest = request["argv"], self.take(request["input"])
            self.inputs.append(0)
            self.wait()
        environment = dict(os.environ, LC_ALL="C.UTF-8", TMPDIR=self.folder, **{MARK: self.word})
        # With it, a container engine puts the parent of a container into the cgroup of the unit. When this process is
        # killed, `systemd` then kills that one too, and nothing with the mark is left above the container.
        environment.pop("INVOCATION_ID", None)
        try:
            child = subprocess.Popen(argv, stdin=subprocess.PIPE, env=environment)
        except OSError as error:
            print("%s: %s" % (argv[0], error.strerror), file=sys.stderr)
            return 127
        os.set_blocking(child.stdin.fileno(), False)
        while True:
            if not rest:
                child.stdin.close()
            free = self.turn(output=[child.stdin] if rest else [])
            code = reap()[0].get(child.pid)
            if code is not None:
                return code if code >= 0 else 128 - code
            if free:
                try:
                    rest = rest[os.write(child.stdin.fileno(), rest):]
                except BrokenPipeError:
                    rest = b""

    def run(self, argv):
        code = None
        try:
            try:
                code = self.work(argv)
            except Ended:
                pass
            end(lambda: below({os.getpid()}) if reap()[1] else {}, self.grace, 0 if code is None else self.alone)
        except (Stuck, OSError) as error:
            # The folder stays, so that the next one looks for these processes again.
            self.say(str(error))
            return 1
        shutil.rmtree(self.folder, ignore_errors=True)
        if code is None:
            # The connection can still be there, for example after the controller slept. This is no result of the command.
            self.say("lost")
        return 1 if code is None else code


if __name__ == "__main__":
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))  # what works here can hold a secret
    ctypes.CDLL(None).prctl(PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
    sys.exit(Guard(**json.loads(sys.argv[1])).run(sys.argv[2:]))
