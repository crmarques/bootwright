"""What the tests of `StorageObject` share: a fake cluster, and a core that reads, creates and removes one object."""

import contextlib
import io
import itertools
import json
import os
import pathlib
import socket
import subprocess
import tempfile
import types
import unittest
from unittest import mock

import objects_fake as fake
import objects_input as given

from StorageObject import main
from bootwright import run, ssh, unit
from bootwright.call import Failure, Stopped
from lib import member

# A unit of `systemd`: what starts it does not wait, and what stops it does. A file holds the number of its process.
SYSTEMD_RUN = r"""#!/bin/sh
while [ "$1" != /usr/bin/python3 ]; do [ "$1" = --unit ] && unit=$2; shift; done
for folder; do :; done
setsid "$@" > "$folder/output" 2>&1 < /dev/null &
echo $! > "$UNITS/unit-$unit"
"""
SYSTEMCTL = r"""#!/bin/sh
while [ "$1" != show ] && [ "$1" != stop ] && [ "$1" != reset-failed ]; do shift; done
file=$UNITS/unit-${2%.service}
works() { kill -0 "$(cat "$file")" 2> /dev/null; }
case $1 in
show) if [ ! -e "$file" ]; then printf 'ActiveState=inactive\nSubState=dead\n'
      elif works; then printf 'ActiveState=active\nSubState=running\nResult=success\n'
      else printf 'ActiveState=active\nSubState=exited\nResult=success\n'; fi ;;
stop) [ ! -e "$file" ] || ! works || kill "$(cat "$file")"
      while [ -e "$file" ] && works; do sleep 0.02; done
      rm -f "$file" ;;
esac
"""
USER_UNITS = subprocess.run(["systemctl", "--user", "show-environment"], capture_output=True).returncode == 0


class Case(unittest.TestCase):
    stretch = False

    def setUp(self):
        self.folder = self.temporary()
        self.ceph = fake.Ceph(self.folder, self.stretch)
        self.objects = given.platform(self.stretch)
        self.records, self.secrets, self.said, self.log = {}, dict(given.SECRETS), [], io.StringIO()
        fake.program(self.folder)
        for name, text in ("systemd-run", SYSTEMD_RUN), ("systemctl", SYSTEMCTL):
            path = pathlib.Path(self.folder, name)
            path.write_text(text.replace("$UNITS", self.folder))
            path.chmod(0o755)
        self.away = set()  # administration hosts that do not answer
        real, case = socket.getaddrinfo, self

        def on_host(host, argv, input=None, timeout=None, check=True, code="", quiet=False):
            """`ssh.Host.run`, up to the command line that reaches the host."""
            if host.name in case.away:
                raise ssh.NotConnected("%s does not answer over SSH: no route." % host.name)
            case.said.append(" ".join(argv))
            result = run.Result(*case.ceph.execute(argv, input or ""))
            case.said += [] if quiet else [result.out, result.err]
            return result

        def call(host, function, arguments=None, timeout=None, reads=False):
            """`ssh.Host._call`, in this process."""
            if host.name in case.away:
                raise ssh.NotConnected("%s does not answer over SSH: no route." % host.name)
            if function is member.login:
                return 2
            return json.loads(json.dumps(function(**json.loads(json.dumps(arguments or {})))))
        self.directly = [mock.patch.object(ssh.Host, "run", on_host), mock.patch.object(ssh.Host, "_call", call)]
        for patch in self.directly + [
                mock.patch.object(unit, "base", lambda: os.path.join(self.folder, "units")),
                mock.patch("bootwright.wait.pause", lambda seconds: None),
                mock.patch.dict(os.environ, PATH=self.folder + ":" + os.environ["PATH"]),
                mock.patch("socket.getaddrinfo", lambda name, *more, **kinds: real("127.0.0.1" if name == given.ENDPOINT else name, *more, **kinds)),
                mock.patch("sys.stderr", self.log)]:
            patch.start()
            self.addCleanup(patch.stop)

    def with_real_programs(self):
        """From here on, `ssh.Host` starts real processes on this machine, and `systemd` real units: `guard` would end those
        of the script above after 2 seconds. They keep their folder in the test, and have names of their own, because
        another run of this file can be at work."""
        for patch in self.directly:
            patch.stop()
        named, own = ssh.Host.unit, "-" + os.path.basename(self.folder)
        os.unlink(os.path.join(self.folder, "systemctl"))
        pathlib.Path(self.folder, "systemd-run").write_text('#!/bin/sh\nexec /usr/bin/systemd-run --setenv=PATH="$PATH" "$@"\n')
        self.addCleanup(subprocess.run, ["systemctl", "--user", "stop", "bootwright-*%s.service" % own], check=False)
        patch = mock.patch.object(ssh.Host, "unit", lambda host, name: named(host, name + own))
        patch.start()
        self.addCleanup(patch.stop)
        real, start = ssh.sources, "def base():\n"

        def sources(name):
            found = dict(real(name))
            self.assertIn(start, found["bootwright.unit"])
            found["bootwright.unit"] = found["bootwright.unit"].replace(
                start, start + "    return %r\n" % os.path.join(self.folder, "units"))
            return found
        patch = mock.patch.object(ssh, "sources", sources)
        patch.start()
        self.addCleanup(patch.stop)

    @contextlib.contextmanager
    def slow_deletion(self):
        """Every deletion of a bucket lasts until the end of this block."""
        file = pathlib.Path(self.folder, "slow")
        file.touch()
        try:
            yield file
        finally:
            file.unlink(missing_ok=True)

    def temporary(self):
        folder = tempfile.TemporaryDirectory(prefix="bootwright-test-")
        self.addCleanup(folder.cleanup)
        return folder.name

    def save(self):
        """Keeps what a test changed in `self.ceph.state`."""
        self.ceph.file.write_text(json.dumps(self.ceph.state))

    # The core.

    def do(self, name, operation, stop=None):
        """One call. `stop` ends it right before that change of the cluster, counted from 1, and nothing after it
        changes the cluster either. Gives what `read` answers."""
        changes = []

        def before(argv):
            changes.append(argv)
            if stop and len(changes) >= stop:
                raise Stopped("the core ends the call")
        self.ceph.before = before
        call = given.call_for(name, operation, self.objects, {one: {"local": True} for one in given.MEMBERS[:3]}, self.records.get(name), self.secrets)
        try:
            return getattr(main, operation)(call)
        except Failure as failure:
            self.said += [failure.message, self.cleaned(failure.detail)]
            raise
        finally:
            self.said += call.steps
            self.changes = changes
            for output, parts in call.kept.items():
                # The files of the call are gone with it. The core keeps what they held.
                saved = self.records.setdefault(name, {}).setdefault(output, {})
                for part, path in parts.items():
                    saved[part] = os.path.join(self.folder, "%s-%s" % (name.replace("/", "-"), part))
                    pathlib.Path(saved[part]).write_text(pathlib.Path(path).read_text())
            call._folder.cleanup()

    def cleaned(self, text):
        """What the core does with evidence: it replaces each line of a value that the call got (SECRETS-12)."""
        for line in (line for parts in self.secrets.values() for value in parts.values() for line in value.splitlines()):
            text = text.replace(line, "***")
        return text

    def answer(self, name):
        found = self.do(name, "read")
        self.assertEqual(self.changes, [], "`read` changed something")
        return found.name

    def build(self, *names):
        for name in names:
            self.do(name, "create")
            found = self.do(name, "read")
            self.assertEqual((found.name, found.reason, self.changed(name, found)), ("present", "", {}), name)

    def changed(self, name, found):
        """The real values that are not those of the input. The core compares them (CALLS-4)."""
        def given_as(path):
            value = self.objects[name]
            for part in path.split(".")[1:]:
                value = (value or {}).get(part)
            return value
        return {path: value for path, value in found.outputs.get("declared", {}).items()
                if given_as(path) not in (None, value)}

    def fails(self, code, name, operation, text=""):
        with self.assertRaises(Failure) as raised:
            self.do(name, operation)
        self.assertEqual(raised.exception.code, code, raised.exception.message)
        self.assertIn(text, raised.exception.message)
        return raised.exception.message

    def interrupted(self, name, operation, end):
        """Ends the call before each of its changes, and starts again each time from the same cluster."""
        start, records = json.dumps(self.ceph.load()), json.dumps(self.records)
        for number in range(1, 200):
            self.ceph.file.write_text(start)
            self.records = json.loads(records)
            with contextlib.suppress(Stopped):
                self.do(name, operation, stop=number)
                return number - 1
            with self.subTest(operation=operation, before=self.changes[-1]):
                between = self.answer(name)
                self.assertIn(between, ("absent", "partial", "present"))
                self.do(name, operation)
                found = self.do(name, "read")
                self.assertEqual((found.name, self.changed(name, found), self.ceph.load()["allowed"]), (end, {}, []))
                if end == "present" and not name.startswith("ObjectUser/"):
                    self.assertIn("id", json.loads(self.ceph.state["keys"]["owner/" + name]))

    def assertNoSecret(self, *more):
        """No key or password was in a command line, an output that is logged, a step or a message."""
        text = "\n".join(self.said) + self.log.getvalue()
        users = [key["secret_key"] for user in self.ceph.load()["users"].values() for key in user["keys"]]
        others = [given.STS_KEY, given.BIND_PASSWORD, given.PRIVATE_KEY.splitlines()[1], fake.SYSTEM_KEY]
        for secret in others + users + list(more):
            self.assertNotIn(secret, text)

    def ran(self, *start):
        return [argv for argv in self.ceph.commands if argv[:len(start)] == list(start)]


def short():
    """The end of the time of a wait, at once."""
    clock = types.SimpleNamespace(monotonic=itertools.count(step=100).__next__)
    return mock.patch("bootwright.wait.time", clock)
