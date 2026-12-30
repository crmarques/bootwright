"""Proves: CALLS-18, CALLS-20, CALLS-21, CALLS-22, TRUST-36, TRUST-37, TRUST-60 (the part of the helpers).

With a fake `ssh` that can fail in every way, with the real `ssh` and `sshd` of OpenSSH as this account, and with units
of this account.
"""

import base64
import contextlib
import getpass
import io
import json
import os
import pathlib
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
from support import gone, long, running

import farwork
from bootwright import run, ssh, unit
from bootwright.call import Failure
from bootwright.testing import FakeCall

KEY = "ecdsa-sha2-nistp256 " + base64.b64encode(b"\0\0\0\x13ecdsa-sha2-nistp256 example").decode()
STORE = os.path.expanduser("~/.local/share/containers/storage")
IMAGE = "registry.access.redhat.com/ubi9/ubi:latest"
if not shutil.which("podman") or subprocess.run(["podman", "image", "exists", IMAGE]).returncode:
    IMAGE = ""
OWN_MOUNTS = ["unshare", "--user", "--map-root-user", "--mount"]
USER_UNITS = subprocess.run(["systemctl", "--user", "show-environment"], capture_output=True).returncode == 0


class Case(unittest.TestCase):
    local = False

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        for name in ("SSH", "KEYSCAN", "PAUSES", "CLOSED", "EVERY", "BEAT", "SILENCE", "GRACE", "ALONE", "LOST", "COMMAND"):
            self.addCleanup(setattr, ssh, name, getattr(ssh, name))
        ssh.SSH, ssh.KEYSCAN, ssh.PAUSES, ssh.EVERY = str(HERE / "fake_ssh.py"), "/usr/bin/false", (0.01, 0.01), 0.2
        self.times(silence=30, grace=2)
        self.addCleanup(os.environ.__setitem__, "HOME", os.environ["HOME"])
        os.environ["HOME"] = str(self.folder)
        self.addCleanup(setattr, sys, "stderr", sys.stderr)
        sys.stderr = self.log = io.StringIO()
        entry = {"local": True} if self.local else {
            "address": "192.0.2.10", "port": 2222, "user": "ops", "keyFile": "/private/key", "hostKey": KEY + " comment", "sudo": False}
        # An own mark, because the units are real: two runs of this file at the same time must not share them.
        self.call = FakeCall(hosts={"store-01": entry}, unit="StorageCluster/Main_1", mark=secrets.token_hex(8) + "/StorageCluster/Main_1")
        self.host = self.call.host("store-01")

    @staticmethod
    def times(silence, grace):
        """The real times are too long for a test. A computer with much work still has to keep these."""
        ssh.BEAT, ssh.SILENCE, ssh.GRACE, ssh.LOST = 0.5, silence, grace, silence + 2 * grace + 5

    def appears(self, seconds):
        """Waits until only `sleep` itself has this argument, and gives its processes."""
        while True:
            with contextlib.suppress(OSError):
                found = running(seconds)
                if found and all(pathlib.Path("/proc/%d/comm" % pid).read_text() == "sleep\n" for pid in found):
                    return found
            time.sleep(0.05)

    def plan(self, *words):
        (self.folder / "plan").write_text(" ".join(words))

    def connections(self):
        file = self.folder / "connections"
        return [json.loads(line) for line in file.read_text().splitlines()] if file.exists() else []


class Remote(Case):
    def test_result_and_marks(self):
        found = self.host.run(["sh", "-c", "cat; printf 'no newline' >&2; exit 255"], input="in\n", check=False)
        self.assertEqual((255, "in\n"), (found.code, found.out))
        self.assertEqual("no newline", found.err.strip())
        self.assertNotIn("bootwright-", self.log.getvalue())
        self.assertIn("[store-01 sh] in\n", self.log.getvalue())

    def test_arguments_are_not_interpreted(self):
        odd = ["$HOME", "a b", "'", '"; exit 9', "*", "", "é"]
        self.assertEqual("|".join(odd) + "|", self.host.run(["printf", "%s|"] + odd).out)

    def test_failed_command(self):
        with self.assertRaises(run.Failed) as raised:
            self.host.run(["sh", "-c", "echo cause >&2; exit 5"], code="demo.bad")
        self.assertEqual(("demo.bad", "`sh` on store-01 ended with exit code 5: cause"),
                         (raised.exception.code, raised.exception.message))

    def test_configuration(self):
        self.host.run(["true"])
        config = self.connections()[0]["config"]
        for line in ("StrictHostKeyChecking yes", "BatchMode yes", "Port 2222", "HostName 192.0.2.10", "IdentityFile /private/key",
                     "ServerAliveInterval 15", "Include /etc/crypto-policies/back-ends/openssh.config"):
            self.assertIn(line, config)
        known = next(line.split()[1] for line in config.splitlines() if "UserKnownHostsFile" in line)
        self.assertEqual("store-01 " + KEY + "\n", pathlib.Path(known).read_text())
        self.assertEqual(0o600, os.stat(known).st_mode & 0o777)

    @unittest.skipUnless(os.path.exists("/usr/bin/ssh"), "OpenSSH is not installed")
    def test_the_real_ssh_takes_the_configuration(self):
        policy = self.folder / "policy"
        policy.write_text("Ciphers aes256-gcm@openssh.com\nPubkeyAcceptedAlgorithms ecdsa-sha2-nistp256\n")
        self.addCleanup(setattr, ssh, "POLICY", ssh.POLICY)
        ssh.POLICY = str(policy)
        shown = subprocess.run(["/usr/bin/ssh", "-G", "-F", self.host._configuration(), "store-01"], capture_output=True, text=True)
        self.assertEqual(0, shown.returncode, shown.stderr)
        for line in ("hostname 192.0.2.10", "port 2222", "user ops", "batchmode yes", "stricthostkeychecking true", "ciphers aes256-gcm@openssh.com",
                     "pubkeyacceptedalgorithms ecdsa-sha2-nistp256", "controlmaster false", "identitiesonly yes", "hostkeyalias store-01",
                     "serveraliveinterval 15", "forwardagent no"):
            self.assertIn(line, shown.stdout.lower().splitlines())

    def test_not_connected_is_tried_again(self):
        self.plan("refused", "refused", "works")
        self.assertEqual("once\n", self.host.run(["echo", "once"]).out)
        self.assertEqual(3, len(self.connections()))

    def test_not_connected(self):
        self.plan("refused", "refused", "refused")
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("store-01 does not answer over SSH", raised.exception.message)
        self.assertIn("Connection refused", raised.exception.message)
        self.assertEqual(3, len(self.connections()))

    def test_a_server_that_ends_each_connection(self):
        """Its penalty of 90 seconds was measured. A machine that is off gets no more tries than before."""
        self.assertGreater(sum(ssh.CLOSED), 90)
        ssh.CLOSED = (0.01, 0.01)
        self.plan("closed", "closed", "closed", "closed", "works")
        self.assertEqual("once\n", self.host.run(["echo", "once"]).out)
        self.assertEqual((5, 1), (len(self.connections()), len(self.call.steps)))
        self.plan(*["closed"] * 9)
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("after a login that broke", raised.exception.message)
        self.assertEqual(5 + 5, len(self.connections()))
        # A machine that goes down closes connections first, and is looked for more often then.
        self.plan(*["closed"] * 3, *["refused"] * 9)
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("Connection refused", raised.exception.message)
        self.assertEqual(5 + 5 + 4, len(self.connections()))

    def test_a_refused_login_is_not_repeated(self):
        self.plan("denied")
        with self.assertRaises(ssh.Refused):
            self.host.run(["true"])
        self.assertEqual(1, len(self.connections()))

    def test_another_host_key_ends_it(self):
        self.plan("changed")
        with self.assertRaises(Failure) as raised:
            self.host.wait(limit=5)
        self.assertEqual("calls.host-key", raised.exception.code)
        self.assertEqual(1, len(self.connections()))

    def test_no_host_key(self):
        self.host.login["hostKey"] = None
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("knows no SSH host key of %s" % self.host.name, raised.exception.message)
        self.assertEqual([], self.connections())

    def test_a_silent_server(self):
        self.addCleanup(setattr, ssh, "CONNECT", ssh.CONNECT)
        ssh.CONNECT = 0.5
        self.plan("silent", "silent", "silent")
        start = time.monotonic()
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("said nothing", raised.exception.message)
        self.assertLess(time.monotonic() - start, 5)

    def lost(self, function, *arguments, **more):
        """How many seconds passed until the connection counted as lost."""
        start = time.monotonic()
        with self.assertRaises(ssh.Lost) as raised:
            function(*arguments, **more)
        self.assertIn("nobody knows how far it came", raised.exception.message)
        return time.monotonic() - start

    def test_lost_is_neither_failed_nor_repeated(self):
        seconds = long()
        self.times(silence=5, grace=1)
        self.plan("breaks=" + seconds)
        self.lost(self.host.run, ["sh", "-c", "echo x >> %s/count; sleep %s" % (self.folder, seconds)])
        self.assertEqual("x\n", (self.folder / "count").read_text())
        self.assertEqual(1, len(self.connections()))

    def test_what_works_there_ends_with_its_connection(self):
        self.times(silence=3, grace=1)
        for word in "breaks=", "mute=":
            with self.subTest(word):
                seconds, note = long(), self.folder / word
                self.plan(word + seconds)
                self.lost(self.host.program, farwork.much, {"path": str(note), "seconds": seconds})
                # At this moment the next try may start. So nothing gets any time to end now.
                self.assertEqual(([], "yes"), (running(seconds), note.read_text()))

    def test_a_silent_network_is_waited_out(self):
        self.times(silence=3, grace=1)
        seconds = long()
        self.plan("mute=" + seconds)
        self.assertGreater(self.lost(self.host.run, ["sleep", seconds]), ssh.LOST)
        self.assertEqual(["No answer from store-01. Waiting until nothing works there any more"], self.call.steps)
        # A look at it changes nothing there. So the next one needs no wait.
        seconds = long()
        self.plan("mute=" + seconds)
        self.lost(self.host._execute, ["sleep", seconds], b"", None, "sleep", True, reads=True)
        seconds = long()
        self.plan("mute=" + seconds)
        self.lost(self.host.run, ["sleep", seconds], reads=True)
        seconds = long()
        self.plan("mute=" + seconds)
        self.lost(self.host.program, farwork.much, {"path": str(self.folder / "note"), "seconds": seconds}, reads=True)
        self.assertEqual(1, len(self.call.steps))
        # Without a sign of life of this side, it ends there too, and says so. Then there is nothing to wait for.
        ssh.BEAT = 100
        self.lost(self.host.run, ["sleep", long()])
        self.assertEqual(1, len(self.call.steps))

    def test_a_quiet_command_lives_as_long_as_its_connection(self):
        self.times(silence=6, grace=1)
        self.assertEqual("done\n", self.host.run(["sh", "-c", "sleep 9; echo done"]).out)

    def test_the_next_command_waits_for_an_earlier_one(self):
        """A call that is stopped does not wait until its work on a silent machine has ended. So the next command does."""
        note, seconds, one = self.folder / "note", long(), "Waiting until nothing of an earlier try works on store-01 any more"
        ssh.COMMAND = "1.1"
        first = threading.Thread(daemon=True, target=lambda: self.assertRaises(Failure, self.host.run, [
            "sh", "-c", "trap '' TERM; sleep %s & while :; do echo first >> %s; sleep 0.1; done" % (seconds, note)]))
        self.times(silence=30, grace=1)
        first.start()
        self.appears(seconds)
        client = running(self.host._configuration())
        # Another call of the same command, and what changes nothing.
        self.host.run(["true"])
        ssh.COMMAND = "2.2"
        self.assertTrue(self.host._answers())
        look = FakeCall("read", hosts=self.call.hosts, mark=self.call.mark)
        look.host("store-01").run(["true"])
        self.assertEqual([], self.call.steps + look.steps)
        ssh.LOST = 1
        with self.assertRaises(Failure) as raised:
            self.host.run(["sh", "-c", "echo second >> %s" % note])
        self.assertEqual("build.failed", raised.exception.code)
        self.assertRegex(raised.exception.message, r"^store-01: An earlier command still works here after 1 seconds: .*sleep \(\d+\)")
        self.assertEqual(([one], first.is_alive()), (self.call.steps, True))
        ssh.LOST = 600
        second = threading.Thread(daemon=True, target=self.host.run, args=(["sh", "-c", "echo second >> %s" % note],))
        second.start()
        while len(self.call.steps) < 2:
            time.sleep(0.05)
        self.assertNotIn("second", note.read_text())
        ssh.LOST = 5
        for pid in client:
            os.kill(pid, signal.SIGKILL)
        second.join()
        self.assertEqual([], running(seconds))
        first.join()
        self.assertEqual("second", note.read_text().split()[-1])

    def far(self, command):
        """`guard` of a command that did not get its request yet."""
        settings = json.dumps(self.host._settings(0, "mark", str(self.folder / "place"), command))
        process = subprocess.Popen([sys.executable, "-I", ssh.guard.__file__, settings], stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.addCleanup(process.wait)
        for stream in process.stdin, process.stdout, process.stderr:
            self.addCleanup(stream.close)
        self.assertEqual(b"\nmark ready\n", process.stderr.read(12))
        return process

    @staticmethod
    def ask(process, *argv):
        about = json.dumps({"argv": argv, "input": 0}).encode()
        process.stdin.write(b"%d\n%s" % (len(about), about))
        process.stdin.flush()

    def test_two_commands_that_start_together(self):
        """Only the later one waits. Else both would wait until their limit is over."""
        ssh.LOST = 5
        first = self.far("1.1")
        time.sleep(0.05)  # the kernel counts in hundredths of a second
        second = self.far("2.2")
        self.ask(second, "echo", "second")
        self.assertEqual(b"\n", second.stderr.readline())
        self.assertEqual(b"mark waits\n", second.stderr.readline())
        self.ask(first, "echo", "first")
        self.assertEqual((0, b"first\n", b""), (first.wait(), first.stdout.read(), first.stderr.read()))
        self.assertEqual((0, b"second\n", b""), (second.wait(), second.stdout.read(), second.stderr.read()))

    def test_a_number_that_belongs_to_another_process_now(self):
        """What a killed `guard` left names a process that ended long ago. The kernel gives its number again."""
        ssh.LOST = 2
        left = self.folder / "place" / ("private-%s-9.9-1-%d-%s" % (self.host.context, os.getpid(), "0" * 32))
        left.mkdir(parents=True)
        process = self.far("2.2")
        self.ask(process, "echo", "done")
        self.assertEqual((0, b"done\n", b""), (process.wait(), process.stdout.read(), process.stderr.read()))
        self.assertFalse(left.exists())

    def test_only_the_whole_word_of_a_leftover_counts(self):
        """The processes of another context, or of another command that works, have a word too."""
        word, seconds = secrets.token_hex(16), long()
        for text in word, secrets.token_hex(16), word + "0", word[1:]:
            other = subprocess.Popen(["sleep", seconds], env={"BOOTWRIGHT_GUARD": text})
            self.addCleanup(other.wait)
            self.addCleanup(other.kill)
        self.assertEqual(4, len(self.appears(seconds)))
        (self.folder / "place" / ("private-%s-9.9-1-%d-%s" % (self.host.context, os.getpid(), word))).mkdir(parents=True)
        process = self.far("2.2")
        self.ask(process, "echo", "done")
        self.assertEqual((0, b"done\n", b"\nmark waits\n"), (process.wait(), process.stdout.read(), process.stderr.read()))
        self.assertEqual(3, len(running(seconds)))

    def test_one_that_starts_while_the_others_are_looked_for(self):
        """Only the second look that finds nothing counts."""
        looks = [{7: 0}, {}, {8: 0}, {}, {}]
        with mock.patch.object(ssh.guard, "tell"):
            ssh.guard.end(lambda: looks.pop(0), 10, sleep=lambda _: None)
        self.assertEqual([], looks)

    def test_the_time_to_wait_is_not_that_of_the_command(self):
        process = ssh._Process(self.host, ["true"], b"", 5, "true", False, False, False)
        end = process.end
        process.line("err", process.mark + " waits")
        self.assertEqual(end + ssh.LOST, process.end)

    def test_half_a_request_starts_nothing(self):
        """What the network still delivers when nobody waits for it any more."""
        ssh.SILENCE = 1
        process = ssh._Process(self.host, ["touch", str(self.folder / "made")], b"1234", None, "touch", False, False, False)
        program, request = process.source.getvalue(), process.request.getvalue()
        begin, lost, end = "%s\n" % process.mark, "\n%s lost\n" % process.mark, "\n%s\n" % process.mark
        for data, ready, silent in ((b"", False, False), (program[:-1], False, False), (program[:-1], False, True), (program, True, True),
                                    (program + request[:-1], True, False), (program + request[:9], True, True)):
            with self.subTest(length=len(data), silent=silent):
                far = subprocess.Popen(["/bin/sh", "-c", process.argv[-1]], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                far.stdin.write(data)
                far.stdin.flush()
                if not silent:
                    far.stdin.close()
                said = begin + ("\n%s ready\n" % process.mark if ready else "") + lost + end
                self.assertEqual((1, said), (far.wait(), far.stderr.read().decode()))
                for stream in far.stdin, far.stdout, far.stderr:
                    stream.close()
        self.assertFalse((self.folder / "made").exists())

    def test_the_request_waits_until_the_guard_is_ready(self):
        """Its folder is there then. So a later command sees everything that can still start, also after a silent network."""
        process = ssh._Process(self.host, ["true"], b"a secret", None, "true", False, False, False)
        self.assertEqual(b"", process.more())
        process.line("err", process.mark)
        self.assertEqual((ssh._source(ssh.guard).encode(), b""), (process.more(), process.more()))
        process.line("err", process.mark + " ready")
        self.assertTrue(process.more().endswith(b"a secret"))

    def test_life_before_the_request(self):
        """A machine with much work is not ready at once, and the signs of life go on."""
        process = self.far("1.1")
        process.stdin.write(b"\n\n")
        self.ask(process, "echo", "done")
        self.assertEqual((0, b"done\n"), (process.wait(), process.stdout.read()))

    def test_a_private_place(self):
        """The names in it hold the random words, so nobody else may read them."""
        place = self.folder / "place"
        subprocess.run([sys.executable, "-I", ssh.guard.__file__, json.dumps(self.host._settings(place=str(place)))],
                       stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.assertEqual((0o700, []), (os.stat(place).st_mode & 0o777, os.listdir(place)))

    def test_what_sudo_writes_to_the_log(self):
        self.host.run(["true"], input="x" * 9000)
        self.assertLess(len(self.connections()[0]["command"]), 1500)

    def test_an_output_that_is_cut(self):
        """The end mark of one stream can overtake the other stream."""
        whole = "".join("line %d\n" % number for number in range(500))
        (self.folder / "list").write_text(whole)
        for size in (0, 10, len(whole) - 1, len(whole), len(whole) + 5):
            self.plan("cut%d" % size)
            self.lost(self.host.run, ["cat", self.folder / "list"])
        self.plan("cut%d" % (len(whole) + 100))
        self.assertEqual(whole, self.host.run(["cat", self.folder / "list"]).out)
        # Without its end, the answer of a function is none.
        self.plan("cut5")
        self.lost(self.host.program, farwork.limits)

    def test_a_time_limit_ends_the_work_there(self):
        seconds = long()
        for function, *arguments in ((self.host.run, ["setsid", "--wait", "sleep", seconds]),
                                     (self.host.program, farwork.much, {"seconds": seconds, "path": str(self.folder / "note")}),
                                     (self.host.run, ["sh", "-c", "trap '' TERM; while :; do echo %s; done" % seconds])):
            with self.assertRaises(Failure) as raised:
                function(*arguments, timeout=3)
            self.assertEqual("calls.time-limit", raised.exception.code)
            self.assertEqual([], running(seconds))
        self.assertEqual([], self.call.steps)

    def test_who_waits_for_a_child_can_clean_up(self):
        """Like the one that removes a container after its end. It has as much time for that as the child had."""
        seconds, note = long(), self.folder / "note"
        self.times(silence=30, grace=4)
        self.plan("breaks=" + seconds)
        code = "trap '' TERM; sleep $0; sleep 1.5; echo clean > $1"
        self.lost(self.host._execute, ["sh", "-c", code, seconds, str(note)], b"", None, "sh", True, reads=True)
        self.assertTrue(gone(seconds, 60))
        self.assertEqual("clean\n", note.read_text())

    @unittest.skipIf(not os.path.exists("/dev/fuse") or subprocess.run([*OWN_MOUNTS, "true"], stderr=subprocess.DEVNULL).returncode,
                     "this account cannot mount")
    def test_what_nobody_can_end(self):
        """The command fails, and so does each later one, until the machine has started again."""
        found = subprocess.run([*OWN_MOUNTS, sys.executable, "-I", str(HERE / "modules/dead_storage.py"), ssh.guard.__file__, str(self.folder)],
                               stdout=subprocess.PIPE, text=True, check=True)
        first, second, third = json.loads(found.stdout)
        text = r"\nmark These processes cannot be ended: stat \(\d+\)\. Restart the machine, and then run the command again\.\n$"
        self.assertEqual([1, "first\n", 1, "", 0, "third\n", "\nmark ready\n"], [*first[:2], *second[:2], *third])
        self.assertRegex(first[2], "^\nmark ready\n" + text)
        self.assertRegex(second[2], "^\nmark ready\n\nmark waits\n" + text)

    def test_wait(self):
        self.plan("refused", "denied", "works")
        self.host.wait(limit=30)
        self.assertEqual(3, len(self.connections()))


@unittest.skipUnless(os.path.exists("/usr/sbin/sshd") and os.geteuid(), "needs sshd and a normal account")
class RealServer(Case):
    """The `ssh` of the controller with a server of OpenSSH that this account started."""

    def setUp(self):
        super().setUp()
        ssh.SSH, ssh.KEYSCAN = "/usr/bin/ssh", "/usr/bin/ssh-keyscan"
        for name in ("host", "other", "login"):
            subprocess.run(["ssh-keygen", "-q", "-t", "ecdsa", "-N", "", "-f", str(self.folder / name)], check=True)
        config, self.server = self.folder / "sshd_config", None
        for left in range(5, 0, -1):
            with socket.socket() as probe:
                probe.bind(("127.0.0.1", 0))
                port = probe.getsockname()[1]
            config.write_text("ListenAddress 127.0.0.1:%d\nHostKey %s\nAuthorizedKeysFile %s\nStrictModes no\nUsePAM no\nPidFile none\n" % (
                port, self.folder / "host", self.folder / "login.pub"))
            said = self.serve(config)
            if "listening" in said:
                break
            self.assertGreater(left, 1, said)  # somebody else took the port between the two
        self.host.login.update(address="127.0.0.1", port=port, user=getpass.getuser(), keyFile=str(self.folder / "login"),
                               hostKey=(self.folder / "host.pub").read_text())

    def serve(self, config):
        if self.server:
            self.server.kill()
            self.server.wait()
        self.server = subprocess.Popen(["/usr/sbin/sshd", "-D", "-e", "-f", str(config)], stderr=subprocess.PIPE, start_new_session=True)
        self.addCleanup(self.server.stderr.close)
        self.addCleanup(self.server.wait)
        self.addCleanup(self.server.kill)
        return self.server.stderr.readline().decode()

    def test_program_and_code(self):
        self.assertEqual("HELLO!", self.host.program(farwork.facts, {"word": "hello", "secret": "s"})["word"])
        self.assertEqual(255, self.host.run(["sh", "-c", "exit 255"], check=False).code)
        self.host.wait(limit=10)

    def test_a_server_that_refuses_this_address_for_some_time(self):
        """What it does after a login that nobody ended."""
        config = self.folder / "sshd_config"
        config.write_text(config.read_text() + "LoginGraceTime 1\nPerSourcePenalties grace-exceeded:10s min:1s\n")
        if "listening" not in self.serve(config):
            self.skipTest("This server knows no penalties")
        ssh.CLOSED = (1,) * 60
        with socket.create_connection(("127.0.0.1", self.host.login["port"])) as half:
            while half.recv(100):
                pass
        self.assertEqual("once\n", self.host.run(["echo", "once"]).out)
        self.assertEqual(["store-01 closes each connection. Trying again for 60 seconds"], self.call.steps)

    def test_another_host_key(self):
        self.host.login["hostKey"] = (self.folder / "other.pub").read_text()
        with self.assertRaises(Failure) as raised:
            self.host.run(["true"])
        self.assertEqual("calls.host-key", raised.exception.code)
        # In the form of the input, and as `ssh-keygen` shows it.
        shown = subprocess.run(["ssh-keygen", "-l", "-f", str(self.folder / "host.pub")], capture_output=True, text=True).stdout.split()[1]
        self.assertEqual("store-01 shows another SSH host key than the declared or recorded one: `%s` with the fingerprint %s." % (
            " ".join((self.folder / "host.pub").read_text().split()[:2]), shown), raised.exception.message)

    def test_another_host_key_without_a_scan(self):
        """What cannot be shown does not hide why the call ended."""
        self.host.login["hostKey"] = (self.folder / "other.pub").read_text()
        for tool in ("/nothing/ssh-keyscan", "/usr/bin/false"):
            ssh.KEYSCAN = tool
            with self.assertRaises(Failure) as raised:
                self.host.run(["true"])
            self.assertEqual("calls.host-key", raised.exception.code)

    def test_a_banner(self):
        """The text that a server shows before the login is no output of the command and no reason."""
        (self.folder / "banner").write_text("Permission denied to strangers.\nHost key verification failed.\n")
        config = self.folder / "sshd_config"
        config.write_text(config.read_text() + "Banner %s\n" % (self.folder / "banner"))
        self.serve(config)
        result = self.host.run(["sh", "-c", "echo out; echo err >&2"])
        self.assertEqual(("out", "err"), (result.out.strip(), result.err.strip()))
        self.host.login["keyFile"] = str(self.folder / "other")
        self.host._config = None
        with self.assertRaises(ssh.Refused):
            self.host.run(["true"])

    def test_a_host_key_of_another_type(self):
        subprocess.run(["ssh-keygen", "-q", "-t", "rsa", "-N", "", "-f", str(self.folder / "rsa")], check=True)
        self.host.login["hostKey"] = (self.folder / "rsa.pub").read_text()
        with self.assertRaises(Failure) as raised:
            self.host.run(["true"])
        self.assertEqual("calls.host-key", raised.exception.code, raised.exception.detail)
        self.assertIn(": `ecdsa-sha2-nistp256 ", raised.exception.message)

    def test_an_rsa_host_key(self):
        """Only with SHA-2, also when the policy allows more."""
        subprocess.run(["ssh-keygen", "-q", "-t", "rsa", "-b", "3072", "-N", "", "-f", str(self.folder / "rsa")], check=True)
        config = self.folder / "sshd_config"
        config.write_text(config.read_text().replace(str(self.folder / "host"), str(self.folder / "rsa")))
        self.serve(config)
        self.host.login["hostKey"] = (self.folder / "rsa.pub").read_text()
        self.assertEqual(0, self.host.run(["true"]).code)
        shown = subprocess.run(["/usr/bin/ssh", "-G", "-F", self.host._configuration(), "store-01"], capture_output=True, text=True).stdout
        self.assertIn("\nhostkeyalgorithms rsa-sha2-512,rsa-sha2-256\n", shown)

    def test_a_refused_key(self):
        self.host.login["keyFile"] = str(self.folder / "other")
        with self.assertRaises(ssh.Refused):
            self.host.run(["true"])

    def test_nothing_listens(self):
        self.server.kill()
        self.server.wait()
        with self.assertRaises(ssh.NotConnected) as raised:
            self.host.run(["true"])
        self.assertIn("Connection refused", raised.exception.message)

    def test_a_program_ends_when_the_client_is_killed(self):
        path, seconds = str(self.folder / "far"), long()
        self.times(silence=5, grace=1)
        far = threading.Thread(daemon=True, target=lambda: self.assertRaises(
            ssh.Lost, self.host.program, farwork.lingers, {"path": path, "seconds": seconds}))
        far.start()
        while not running(seconds):
            time.sleep(0.05)
        for number in running(self.host._configuration()):
            os.kill(number, signal.SIGKILL)
        far.join()
        self.assertEqual([], running(seconds))
        self.assertEqual("yes", pathlib.Path(path + ".stopped").read_text())


class Both:
    """What works the same over SSH and on the controller itself."""

    def test_program(self):
        secret = "xylophone with ' and \n in it"
        found = self.host.program(farwork.facts, {"word": "hello", "secret": secret})
        self.assertEqual({"word": "HELLO!", "length": len(secret), "root": os.geteuid() == 0, "arguments": ["-c"], "echo": True}, found)
        self.assertIn("facts] a line for the log\n", self.log.getvalue())
        self.assertNotIn(secret[:8], self.log.getvalue() + json.dumps(self.connections()))

    def test_failure_in_a_program(self):
        with self.assertRaises(Failure) as raised:
            self.host.program(farwork.fails)
        self.assertEqual(("demo.far", "It is broken there.", "evidence"),
                         (raised.exception.code, raised.exception.message, raised.exception.detail))
        with self.assertRaises(Failure) as raised:
            self.host.program(farwork.defect)
        self.assertEqual("build.failed", raised.exception.code)
        self.assertIn("KeyError: 'missing'", raised.exception.message)

    def test_a_program_that_dies(self):
        with self.assertRaises(run.Failed) as raised:
            self.host.program(farwork.dies)
        self.assertEqual(7, raised.exception.result.code)
        place = self.call.private if self.local else unit.base()
        self.assertEqual([], [name for name in os.listdir(place) if name.startswith("private-%s-" % self.host.context)])

    def test_nothing_outlives_a_command(self):
        """What would end by itself gets a moment for it."""
        seconds, note, ssh.ALONE = long(), self.folder / "note", 6
        self.assertEqual("done\n", self.host.run(["sh", "-c", "setsid sleep %s & setsid sh -c 'sleep 0.7; echo late > %s' & echo done"
                                                  % (seconds, note)]).out)
        self.assertEqual(([], "late\n"), (running(seconds), note.read_text()))
        ssh.ALONE = 2
        self.assertEqual(0, self.host.program(farwork.orphans, {"count": 5}))

    def test_no_core_dump(self):
        self.assertEqual([0, 0], self.host.program(farwork.limits))

    def test_a_quiet_failure(self):
        with self.assertRaises(run.Failed) as raised:
            self.host.run(["sh", "-c", "echo new-secret; echo new-secret >&2; exit 3"], quiet=True)
        self.assertEqual((3, "", ""), tuple(raised.exception.result))
        self.assertNotIn("new-secret", raised.exception.message + raised.exception.detail)
        self.assertNotIn("] new-secret", self.log.getvalue())

    def test_write(self):
        target = self.folder / "place/a file"
        target.parent.mkdir()
        # Somebody else made the file that is easy to guess, and has it open.
        for name in (".a file.bootwright", "a file.new", ".a file.new"):
            (target.parent / name).write_text("planted")
        before = os.listdir(target.parent)
        with open(target.parent / ".a file.bootwright", encoding="utf-8") as planted:
            self.host.write(str(target), "new é", 0o640)
            self.assertEqual("planted", planted.read())
        self.assertEqual(("new é", 0o640), (target.read_text(encoding="utf-8"), os.stat(target).st_mode & 0o777))
        self.host.write(str(target), "newer")
        self.assertEqual(0o600, os.stat(target).st_mode & 0o777)
        self.assertEqual(sorted(before + ["a file"]), sorted(os.listdir(target.parent)))
        with self.assertRaises(Failure):
            self.host.write(str(target.parent), "a folder is there")
        self.assertEqual(sorted(before + ["a file"]), sorted(os.listdir(target.parent)))

    @unittest.skipUnless(os.path.isdir(unit.base().rpartition("/")[0]), "no private folder of this account")
    def test_a_private_folder(self):
        note = self.folder / "note"
        far = threading.Thread(daemon=True, target=lambda: self.assertRaises(Failure, self.host.program, farwork.makes, {"path": str(note)}))
        far.start()
        while not note.exists() or not note.read_text():
            time.sleep(0.02)
        folder = pathlib.Path(note.read_text())
        whole = folder.parent
        self.addCleanup(shutil.rmtree, whole, True)
        # The core removes the private files of a call on the controller, so it has to lie there.
        self.assertEqual(self.call.private if self.local else unit.base(), str(whole.parent))
        self.assertEqual([0o700, 0o700, "left"], [*(os.stat(one).st_mode & 0o777 for one in (whole, folder)), (folder / "key").read_text()])
        self.host.program(farwork.limits)
        self.assertTrue(folder.exists(), "the next call has removed a folder that is in use")
        os.kill(int(whole.name.split("-")[4]), signal.SIGKILL)
        if not self.local:
            FakeCall(hosts=self.call.hosts, mark=secrets.token_hex(8) + "/Machine/other").host("store-01").run(["true"])
            self.assertTrue(folder.exists(), "it belongs to another context")
            self.host = FakeCall(hosts=self.call.hosts, mark=self.call.mark.split("/")[0] + "/Machine/other").host("store-01")
        self.host.run(["true"])
        self.assertFalse(whole.exists())
        far.join()

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_nothing_outlives_a_unit(self):
        """Not even what is in no cgroup of it."""
        work, seconds = self.host.unit("escapes"), long()
        self.addCleanup(work.stop)
        work.start(farwork.escapes, {"argv": ["sleep", seconds]})
        self.appears(seconds)
        work.stop()
        self.assertEqual([], running(seconds))
        work.start(farwork.escapes, {"argv": ["sleep", seconds], "seconds": 1})
        folder = work.wait("it ended", limit=60)
        self.assertEqual([], running(seconds))
        # The files that a tool leaves are gone too, and were never on a disk.
        self.assertEqual((unit.base(), False), (os.path.dirname(folder), os.path.exists(folder)))

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_the_next_call_ends_what_a_killed_guard_left(self):
        work, seconds = self.host.unit("killed"), long()
        self.addCleanup(work.stop)
        work.start(farwork.escapes, {"argv": ["sleep", seconds]})
        left = self.appears(seconds)
        self.kill(work)
        other = FakeCall(hosts=self.call.hosts, mark=secrets.token_hex(8) + "/Machine/other").host("store-01")
        other.run(["true"])
        self.assertEqual(left, running(seconds), "it belongs to another context")
        self.assertEqual("ended", work.state())
        self.assertEqual([], running(seconds))

    def test_the_environment_of_others_decides_nothing(self):
        """Any account can put any text there."""
        seconds = long()
        for text in "%s-1-5" % self.host.context, "%s-../../tmp-1" % self.host.context, "":
            other = subprocess.Popen(["sleep", seconds], env={"BOOTWRIGHT_GUARD": text})
            self.addCleanup(other.wait)
            self.addCleanup(other.kill)
        self.assertEqual(3, len(self.appears(seconds)))
        self.host.run(["true"])
        self.assertEqual(3, len(running(seconds)))
        self.assertEqual([], self.call.steps)

    def kill(self, work):
        """Like the kernel does it when the memory is full."""
        def shown(what):
            return subprocess.run(["systemctl", "--user", "show", work.name, "--property=" + what, "--value"],
                                  stdout=subprocess.PIPE, text=True).stdout
        os.kill(int(shown("MainPID")), signal.SIGKILL)
        while shown("ActiveState") != "failed\n":
            time.sleep(0.05)

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_a_unit_that_does_not_start_leaves_no_secret(self):
        work = self.host.unit("never")
        self.addCleanup(shutil.rmtree, os.path.join(unit.base(), work.name), True)
        with self.assertRaises(Failure):
            work.start(farwork.slow, {"value": "a-secret"}, limit=-5)
        self.assertFalse(os.path.exists(os.path.join(unit.base(), work.name)))

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_unit(self):
        work = self.host.unit("work")
        self.addCleanup(work.stop)
        self.assertRegex(work.name, "^bootwright-storagecluster-main-1-[0-9a-f]{8}-work$")
        self.assertEqual("absent", work.state())
        work.start(farwork.slow, {"value": "é", "until": str(self.folder / "enough")})
        self.assertEqual("running", work.state())
        with self.assertRaises(Failure):
            work.start(farwork.slow, {"value": 2})
        # The unit of an earlier command is no reason to wait.
        ssh.COMMAND = "2.2"
        self.host.run(["true"])
        self.assertEqual([], self.call.steps)
        if not self.local:
            self.plan("refused", "works", "breaks0.05", "works")

        def enough():
            while not self.local and (self.folder / "plan").read_text():
                time.sleep(0.05)
            (self.folder / "enough").touch()
        thread = threading.Thread(target=enough)
        thread.start()
        # A later call finds the unit by its name.
        self.assertEqual({"value": "é"}, self.call.host("store-01").unit("work").wait("the work is done"))
        thread.join()
        self.assertIn("] begins\n", self.log.getvalue())
        self.assertEqual(1, self.log.getvalue().count("] ends\n"))
        self.assertEqual("absent", work.state())
        self.assertFalse(os.path.exists(os.path.join(unit.base(), work.name)))

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_unit_that_fails_dies_or_is_late(self):
        work = self.host.unit("bad")
        self.addCleanup(work.stop)
        for function, limit, code, text in ((farwork.fails, 60, "demo.far", "broken there"), (farwork.dies, 60, "build.failed", "exit-code"),
                                            (None, 1, "calls.time-limit", "passed its time limit")):
            arguments = {} if function else {"value": 1}
            work.start(function or farwork.slow, arguments, limit)
            with self.assertRaises(Failure) as raised:
                work.wait("it ended", limit=60)
            self.assertEqual(code, raised.exception.code)
            self.assertIn(text, raised.exception.message)

    @unittest.skipUnless(USER_UNITS, "this account has no systemd")
    def test_stop_ends_every_process_of_a_unit(self):
        work, seconds = self.host.unit("long"), long()
        self.addCleanup(work.stop)
        work.start(farwork.lingers, {"path": str(self.folder / "unit"), "seconds": seconds})
        self.appears(seconds)
        work.stop()
        self.assertEqual([], running(seconds))
        self.assertEqual("absent", work.state())
        work.stop()


class BothRemote(Both, Case):
    @unittest.skipUnless(USER_UNITS and IMAGE, "this account has no container engine with an image")
    def test_nothing_outlives_a_container(self):
        """With an own storage, so that nothing of a test comes into that of the account."""
        engine = ["podman", "--root", str(self.folder / "root"), "--runroot", str(self.folder / "run"), "--storage-opt",
                  "additionalimagestore=" + STORE]
        # Under much load, the engine needs seconds to remove a container.
        ssh.GRACE = 10
        stubborn, polite = "exec sleep %s", "trap 'exit 1' TERM; sleep %s & wait"
        for killed, clean, code in (False, True, stubborn), (False, True, polite), (True, True, stubborn), (True, False, stubborn):
            with self.subTest(killed=killed, clean=clean, code=code):
                work, seconds = self.host.unit("container"), long()
                self.addCleanup(work.stop)
                work.start(farwork.contains, {"clean": clean, "argv": [
                    *engine, "run", "--rm", "--network=none", "--pull=never", IMAGE, "sh", "-c", code % seconds]})
                self.appears(seconds)
                if killed:
                    self.kill(work)
                    self.assertEqual(1, len(running(seconds)), "nothing was left, so this proves nothing")
                work.stop()
                self.assertEqual([], running(seconds))
                listed = subprocess.run([*engine, "ps", "--all", "--quiet"], stdout=subprocess.PIPE, text=True, check=True)
                self.assertEqual("", listed.stdout, "the engine still knows the container")


class BothLocal(Both, Case):
    local = True


if __name__ == "__main__":
    unittest.main()
