"""Proves: CALLS-13, CALLS-16 (the part of the helpers)."""

import contextlib
import io
import os
import pathlib
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import gone, long, running

from bootwright import call as calls
from bootwright import run, wait
from bootwright.call import Failure, Stopped
from bootwright.testing import FakeCall


@contextlib.contextmanager
def log():
    text, before = io.StringIO(), sys.stderr
    sys.stderr = text
    try:
        yield text
    finally:
        sys.stderr = before


class Command(unittest.TestCase):
    def test_streams_code_and_input(self):
        with log() as text:
            found = run.command(["sh", "-c", "cat; echo problem >&2; exit 3"], input="één line\n", check=False)
        self.assertEqual((3, "één line\n", "problem\n"), tuple(found))
        self.assertIn("[sh] één line\n", text.getvalue())
        self.assertIn("[sh] problem\n", text.getvalue())

    def test_failed_names_the_last_line(self):
        with log(), self.assertRaises(run.Failed) as raised:
            run.command(["sh", "-c", "echo first >&2; echo the cause >&2; exit 4"], code="demo.bad")
        self.assertEqual("demo.bad", raised.exception.code)
        self.assertEqual("`sh` ended with exit code 4: the cause", raised.exception.message)
        self.assertEqual("first\nthe cause", raised.exception.detail)

    def test_missing_program(self):
        with log(), self.assertRaises(Failure) as raised:
            run.command(["/no/such/program"])
        self.assertIn("cannot be started", raised.exception.message)

    def test_clean_environment(self):
        os.environ["BOOTWRIGHT_TEST_LEAK"] = "1"
        self.addCleanup(os.environ.pop, "BOOTWRIGHT_TEST_LEAK")
        with log():
            found = run.command(["env"], env={"OWN": "2"}).out
        self.assertNotIn("LEAK", found)
        self.assertIn("OWN=2", found)

    def test_quiet_keeps_output_out_of_log_and_message(self):
        with log() as text, self.assertRaises(Failure) as raised:
            run.command(["sh", "-c", "echo new-secret; sleep 5"], quiet=True, timeout=0.5)
        self.assertNotIn("new-secret\n", text.getvalue().replace("$ sh -c echo new-secret; sleep 5", ""))
        self.assertEqual("", raised.exception.detail)

    def test_a_quiet_failure_shows_nothing(self):
        script = "echo 'token: new-secret'; echo 'new-secret is not stored' >&2; exit 3"
        with log() as text, self.assertRaises(run.Failed) as raised:
            run.command(["sh", "-c", script], quiet=True)
        self.assertEqual((3, "", ""), tuple(raised.exception.result))
        self.assertEqual("`sh` ended with exit code 3: its output can hold a secret, so it is not shown", raised.exception.message)
        self.assertEqual("", raised.exception.detail)
        self.assertEqual("[sh] $ sh -c %s\n" % script, text.getvalue())

    def test_a_failure_is_whole(self):
        """The core replaces the secret values. It does not find one that was cut or joined before."""
        secret = "first-line-of-a-key\n" + "x" * 3000
        with log(), self.assertRaises(run.Failed) as raised:
            run.command(["sh", "-c", "cat; exit 3"], input="\n".join([secret] + ["more"] * 30 + ["y" * 3000 + secret]))
        self.assertIn("x" * 3000, raised.exception.message)
        self.assertEqual(2, raised.exception.detail.count(secret))

    def test_a_failure_without_an_end(self):
        found = Failure("x.y", "m" * 300000, "dropped\n" + "a line\n" * 50000)
        self.assertEqual("The reason is too long to be shown.", found.message)
        self.assertEqual({"a line"}, set(found.detail.splitlines()))
        self.assertLess(250000, len(found.detail))
        self.assertEqual("", Failure("x.y", "m", "d" * 300000).detail)

    def test_a_long_output(self):
        self.addCleanup(setattr, run, "MAX_OUTPUT", run.MAX_OUTPUT)
        run.MAX_OUTPUT, start = 32 << 20, time.process_time()
        with log():
            # One line, as the API of a cluster gives a list.
            found = run.command(["sh", "-c", "head -c %d /dev/zero | tr '\\0' x" % (30 << 20)], quiet=True)
            self.assertEqual(30 << 20, len(found.out))
            self.assertLess(time.process_time() - start, 1.5)
            with self.assertRaises(Failure) as raised:
                run.command(["yes"], quiet=True)
        self.assertEqual("`yes` printed more than 32 MiB.", raised.exception.message)

    def test_the_log_can_break_while_it_cleans_up(self):
        read, write = os.pipe()
        os.close(read)
        self.addCleanup(setattr, sys, "stderr", sys.stderr)
        with open(write, "w", encoding="utf-8") as broken:
            sys.stderr = broken
            self.assertEqual("x\n", run.command(["echo", "x"]).out)
            sys.stderr = sys.__stderr__
            with contextlib.suppress(BrokenPipeError):
                broken.close()

    def test_output_is_logged_while_it_works(self):
        with log() as text, tempfile.TemporaryDirectory() as folder:
            enough = pathlib.Path(folder, "enough")
            code = "echo early; until [ -e %s ]; do sleep 0.05; done; echo late" % enough
            thread = threading.Thread(target=run.command, args=(["sh", "-c", code],), kwargs={"timeout": 60})
            thread.start()
            while "[sh] early\n" not in text.getvalue() and thread.is_alive():
                time.sleep(0.02)
            seen = text.getvalue()
            enough.touch()
            thread.join()
        self.assertIn("[sh] early\n", seen)
        self.assertNotIn("[sh] late", seen)
        self.assertIn("[sh] late\n", text.getvalue())

    def test_large_input_and_output(self):
        data = b"0123456789abcdef" * (1 << 17)
        with log():
            self.assertEqual(data.decode(), run.command(["cat"], input=data, quiet=True).out)

    def test_input_that_nobody_reads(self):
        with log():
            self.assertEqual(0, run.command(["true"], input=b"x" * (1 << 20)).code)

    def test_time_limit_ends_the_children(self):
        self.addCleanup(setattr, run, "GRACE", run.GRACE)
        run.GRACE = 0.3
        seconds = long()
        with log(), self.assertRaises(Failure) as raised:
            run.command(["sh", "-c", "echo err >&2; echo out; trap '' TERM; sleep %s & sleep %s" % (seconds, seconds)], timeout=3)
        self.assertEqual(("calls.time-limit", ["out", "err"]), (raised.exception.code, raised.exception.detail.split()))
        self.assertTrue(gone(seconds), running(seconds))

    def test_the_check_sees_a_survivor(self):
        seconds = long()
        with log():
            run.command(["sh", "-c", "sleep %s & exit 0" % seconds])
        while not running(seconds):
            time.sleep(0.02)
        self.addCleanup(os.kill, running(seconds)[0], 9)
        self.assertFalse(gone(seconds, 0.2))

    def test_a_child_that_holds_the_output_does_not_block(self):
        seconds, start = long(), time.monotonic()
        with log():
            self.assertEqual("done\n", run.command(["sh", "-c", "sleep %s & echo done" % seconds]).out)
        for number in running(seconds):
            os.kill(number, 9)
        self.assertLess(time.monotonic() - start, 60)

    def test_carriage_returns_show_progress(self):
        with log() as text:
            run.command(["printf", "10%%\\r20%%\\r\\nend"])
        self.assertIn("[printf] 10%\n[printf] 20%\n[printf] end\n", text.getvalue())


class Each(unittest.TestCase):
    def test_order(self):
        self.assertEqual([0, 1, 4, 9], run.each(lambda n: time.sleep((4 - n) / 100) or n * n, range(4)))

    def test_all_failures_are_named(self):
        done = []

        def work(n):
            if n in (1, 2):
                raise Failure("demo.bad", "number %d" % n)
            done.append(n)

        with self.assertRaises(Failure) as raised:
            run.each(work, range(4))
        self.assertEqual([0, 3], sorted(done))
        self.assertEqual("number 1", raised.exception.message)
        self.assertEqual("number 2", raised.exception.detail)

    def test_a_defect_comes_first(self):
        def work(n):
            raise Failure("demo.bad", "expected") if n == 0 else ZeroDivisionError("defect")

        with self.assertRaises(ZeroDivisionError):
            run.each(work, range(2))

    def test_threads_stop_with_the_call(self):
        self.addCleanup(calls.stopping.clear)
        self.addCleanup(calls.told, False)
        threading.Timer(0.3, calls.stopping.append, [True]).start()
        seconds, start = long(), time.monotonic()
        with log(), self.assertRaises(Stopped):
            run.each(lambda n: run.command(["sleep", seconds]), range(3))
        self.assertLess(time.monotonic() - start, 60)
        self.assertTrue(gone(seconds))


class Until(unittest.TestCase):
    def test_gives_what_look_found(self):
        call, found = FakeCall(), iter([None, None, "it"])
        self.assertEqual("it", wait.until(call, "it is there", lambda: next(found), every=0.01))
        self.assertEqual(["Waiting: it is there"], call.steps)

    def test_only_named_errors_are_passed_over(self):
        call, tries = FakeCall(), []

        def look():
            tries.append(1)
            if len(tries) == 1:
                raise ConnectionError("later")
            if len(tries) == 2:
                raise wait.NotYet("1 of 2")
            raise PermissionError("never")

        with self.assertRaises(PermissionError):
            wait.until(call, "both joined", look, every=0.01, passes=(ConnectionError,))
        self.assertEqual(["Waiting: both joined", "Waiting: both joined (later)", "Waiting: both joined (1 of 2)"], call.steps)

    def test_the_limit_names_the_last_reason(self):
        def look():
            raise wait.NotYet("1 of 2")

        with self.assertRaises(Failure) as raised:
            wait.until(FakeCall(), "both joined", look, every=0.01, limit=0.1, code="demo.late")
        self.assertEqual("demo.late", raised.exception.code)
        self.assertIn("both joined. Last seen: 1 of 2", raised.exception.message)

    def test_the_looks_take_time_too(self):
        """With the real clock, because that of `testing` goes on only with the pauses."""
        looks = []
        with mock.patch.object(wait, "time", time), self.assertRaises(Failure):
            wait.until(FakeCall(), "never", lambda: looks.append(time.sleep(0.2)), every=0.01, limit=0.5)
        self.assertLess(len(looks), 5)

    def test_the_deadline_of_the_call_limits_it(self):
        start = time.monotonic()
        with self.assertRaises(Failure):
            wait.until(FakeCall(limit=0.2), "never", lambda: None, every=0.05, limit=60)
        self.assertLess(time.monotonic() - start, 30)


class Secrets(unittest.TestCase):
    def test_parts(self):
        call = FakeCall(secrets={"login": {"username": "admin", "password": "two\nlines\r\n"}, "one": {"token": "t"}})
        self.assertEqual("two\nlines\r\n", call.secret("login", "password"))
        self.assertEqual("t", call.secret("one"))
        self.assertEqual(0o600, os.stat(call.secret_file("one")).st_mode & 0o777)
        for wrong in (("login",), ("login", "token"), ("other",)):
            with self.assertRaises(KeyError) as raised:
                call.secret(*wrong)
            self.assertNotIn("admin", str(raised.exception))

    def test_output(self):
        call = FakeCall()
        call.output_secret("kubeconfig", "a")
        call.output_secret("login", {"username": "u", "password": "p"})
        self.assertEqual("a", pathlib.Path(call.kept["kubeconfig"]).read_text())
        self.assertEqual("p", pathlib.Path(call.kept["login"]["password"]).read_text())
        self.assertEqual(call.private, os.path.dirname(call.kept["kubeconfig"]))


if __name__ == "__main__":
    unittest.main()
