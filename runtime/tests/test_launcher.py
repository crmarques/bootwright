"""Proves: CALLS-7, CALLS-10, CALLS-11, CALLS-15, CALLS-17, CALLS-30, EXTENSIONS-29, RUNBOOK-6, SAFETY-3 (the part of the launcher). Each test starts the real one."""

import json
import os
import pathlib
import re
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import RUNTIME, Server, certificate, gone, long, running

from bootwright.testing import FakeCall


class Launcher(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        (self.folder / "call/private").mkdir(parents=True)

    def module(self, text, extension="own", interface="Machine", name="main.py"):
        file = self.folder / extension / interface / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text)
        return str(file)

    def start(self, operation, *files, **fields):
        """Starts the launcher with the modules, best first."""
        call = FakeCall(operation, **fields)
        self.addCleanup(call._folder.cleanup)
        request = {name: getattr(call, name) for name in call.FIELDS}
        (self.folder / "call/request.json").write_text(json.dumps(request))
        (self.folder / "call/launch.json").write_text(json.dumps(
            {"files": files, "folders": [str(pathlib.Path(file).parent.parent) for file in files]}))
        process = subprocess.Popen([sys.executable, "-I", "-B", "-u", str(RUNTIME / "launcher.py"), str(self.folder / "call")],
                                   stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        self.addCleanup(self.end, process)
        limit = threading.Timer(90, process.kill)  # so that a test that reads from it fails and does not hang
        limit.start()
        self.addCleanup(limit.cancel)
        return process

    @staticmethod
    def end(process):
        process.kill()
        process.wait()
        for stream in (process.stdin, process.stdout, process.stderr):
            stream.close()

    def call(self, operation, *files, saved="saved\n", **fields):
        """Runs one call to its end. It gives the result, the events and the log."""
        process = self.start(operation, *files, **fields)
        out, err = process.communicate(saved * 9, timeout=30)
        file = self.folder / "call/result.json"
        self.assertEqual(0 if file.exists() else 1, process.returncode, err)
        return json.loads(file.read_text()) if file.exists() else None, [json.loads(line) for line in out.splitlines()], err

    def test_an_operation(self):
        file = self.module("""
import os
from bootwright import run
from lib import names
def create(call):
    print("from print")
    run.command(["echo", "from echo"], quiet=False)
    os.system("echo from system")
    call.step("Makes it")
    call.keep(started=True)
    return {"id": names.of(call)}
""")
        self.module("def of(call):\n    return call.unit.lower()\n", interface="lib", name="names.py")
        result, events, log = self.call("create", file)
        # The core has the kept output already.
        self.assertEqual({"ok": True, "outputs": {"id": "machine/store-01"}}, result)
        self.assertEqual([{"step": "Makes it"}, {"output": {"started": True}}], events)
        for text in ("from print", "from echo", "from system"):
            self.assertIn(text, log)

    def test_notes(self):
        file = self.module("""
from bootwright.call import Failure
def create(call):
    call.note("The proof is weaker.", code="machines.weak-proof")
    call.note("It is slow.")
    raise Failure("x.y", "It broke")
def validate(call):
    call.note("no")
def runbook(call):
    call.note("no")
""")
        # The core answers nothing: a note does not wait.
        result, events, _ = self.call("create", file, saved="")
        self.assertEqual([{"note": {"message": "The proof is weaker.", "code": "machines.weak-proof"}}, {"note": {"message": "It is slow."}}], events)
        self.assertEqual("x.y", result["error"]["code"])
        result, events, _ = self.call("validate", file)
        self.assertEqual((True, [{"note": {"message": "no"}}]), (result["ok"], events))
        result, events, _ = self.call("runbook", file)
        self.assertEqual([], events)
        self.assertIn("`runbook` gives no note", result["error"]["message"])

    def test_a_fake_call_collects_what_it_was_told(self):
        call = FakeCall()
        self.addCleanup(call._folder.cleanup)
        call.step("a")
        call.note("b")
        call.note("c", code="d.e")
        call.keep(f=1)
        self.assertEqual((["a"], [{"message": "b"}, {"message": "c", "code": "d.e"}], {"f": 1}), (call.steps, call.notes, call.kept))

    def test_every_form_of_the_deadline(self):
        file = self.module("def create(call):\n    return {'left': call.remaining()}\n")
        for form in ("2126-12-24T23:00:00Z", "2126-12-24T23:00:00.123456789Z", "2126-12-24T23:00:00.1+01:00"):
            self.assertLess(3e9, self.call("create", file, deadline=form)[0]["outputs"]["left"])
        self.assertEqual(0, self.call("create", file, deadline="2026-12-01T00:00:00Z")[0]["outputs"]["left"])

    def test_no_return_is_no_output(self):
        self.assertEqual({"ok": True, "outputs": {}}, self.call("remove", self.module("def remove(call):\n    pass\n"))[0])

    def test_a_program_of_an_add_on(self):
        file = self.module("def program(call):\n    return {'x': 1}\n", interface="programs", name="approve.py")
        self.assertEqual({"ok": True, "outputs": {"x": 1}}, self.call("program", file)[0])

    def test_extends(self):
        base = self.module("""
from lib import both, base
def create(call):
    return {"by": "base", "lib": both.NAME + base.NAME}
def remove(call):
    return {"by": "base"}
""", "base")
        self.module("NAME = 'base'\n", "base", "lib", "both.py")
        self.module("NAME = 'base'\n", "base", "lib", "base.py")
        own = self.module("def create(call):\n    return dict(call.inherited(), own=True)\n")
        self.module("NAME = 'own'\n", "own", "lib", "both.py")
        self.assertEqual({"by": "base", "lib": "ownbase", "own": True}, self.call("create", own, base)[0]["outputs"])
        self.assertEqual({"by": "base"}, self.call("remove", own, base)[0]["outputs"])
        self.assertEqual({"by": "base"}, self.call("remove", str(self.folder / "own/Other/main.py"), base)[0]["outputs"])
        self.assertIn("no extension that this one extends", self.call("create", own)[0]["error"]["message"])

    def test_failure(self):
        file = self.module("from bootwright.call import Failure\ndef create(call):\n    raise Failure('x.full', 'The disk\\nis full.', 'evidence')\n")
        result, _, log = self.call("create", file)
        self.assertEqual({"ok": False, "error": {"code": "x.full", "message": "The disk\nis full.", "detail": "evidence"}}, result)
        self.assertIn("Traceback", log)

    def test_no_core_dump(self):
        body = "import resource\ndef create(call):\n    return {'x': resource.getrlimit(resource.RLIMIT_CORE)}\n"
        self.assertEqual({"x": [0, 0]}, self.call("create", self.module(body))[0]["outputs"])

    def test_a_module_without_instructions(self):
        error = self.call("runbook", self.module("def create(call):\n    pass\n"))[0]["error"]
        self.assertEqual({"code": "runbook.unsupported", "message": "It has no instructions for a person who builds this by hand."}, error)

    def test_defects(self):
        for body, words in (("1 / 0", "A defect in `main.py`, line 3: ZeroDivisionError"), ("raise SystemExit(0)", "SystemExit"),
                            ("return {'x': object()}", "not JSON serializable"), ("return [1]", "TypeError"),
                            ("return call.answer('present')", "nothing else, must return"), ("import yaml", "ModuleNotFoundError")):
            with self.subTest(body):
                result, _, log = self.call("create", self.module("import sys\ndef create(call):\n    %s\n" % body))
                self.assertEqual((False, "build.failed"), (result["ok"], result["error"]["code"]))
                self.assertIn(words, result["error"]["message"])
                self.assertIn("Traceback", log)
        self.assertIn("no module has a function `wait`", self.call("wait", self.module(""))[0]["error"]["message"])
        self.assertIn("SyntaxError", self.call("wait", self.module("def"))[0]["error"]["message"])

    def test_only_the_standard_library_can_be_imported(self):
        result = self.call("create", self.module("import sys\ndef create(call):\n    return {'path': sys.path}\n"))[0]
        self.assertEqual([str(RUNTIME), str(self.folder / "own")], result["outputs"]["path"][:2])
        self.assertEqual([], [path for path in result["outputs"]["path"] if "-packages" in path])

    def test_read(self):
        head = "from bootwright.call import Failure, NoAnswer\ndef read(call):\n    "
        for body, answer, code in (
                ("return call.answer('absent')", "absent", None), ("return call.answer('present', size=1)", "present", None),
                ("return call.answer('partial', 'No boot')", "partial", "build.failed"),
                ("return call.answer('foreign', 'Of others')", "foreign", "safety.foreign"),
                ("return call.answer('unknown', 'No answer')", "unknown", "safety.unknown"),
                ("raise NoAnswer('No answer')", "unknown", "safety.unknown"), ("raise Failure('x.y', 'No')", "unknown", "x.y"),
                ("return None", "unknown", "build.failed"), ("return call.answer('gone')", "unknown", "build.failed"),
                ("raise KeyError('x')", "unknown", "build.failed")):
            with self.subTest(body):
                result = self.call("read", self.module(head + body))[0]
                self.assertEqual((answer, code, code is None), (result["answer"], result.get("error", {}).get("code"), result["ok"]))
        self.assertEqual({"size": 1}, self.call("read", self.module(head + "return call.answer('present', size=1)"))[0]["outputs"])

    def test_validate(self):
        file = self.module("def validate(call):\n    call.finding('spec.x', 'No')\n    call.finding('spec.y', 'No', 'x.y', 'Machine/b')\n")
        self.assertEqual({"ok": True, "findings": [{"object": "Machine/store-01", "path": "spec.x", "message": "No"},
                                                   {"object": "Machine/b", "path": "spec.y", "message": "No", "code": "x.y"}]},
                         self.call("validate", file)[0])

    def test_secrets(self):
        file = self.module("""
def create(call):
    call.output_secret("token", "secret-1")
    call.output_secret("admin-login", {"username": "a", "password": "secret-2"})
    return {"same": call.secret("login", "password") + call.secret("only")}
""")
        result, events, log = self.call("create", file, secrets={"login": {"username": "x", "password": "é\r\n"}, "only": {"token": "t"}})
        self.assertEqual({"same": "é\r\nt"}, result["outputs"])
        outputs = {name: value for event in events for name, value in event["output"].items()}
        self.assertEqual(["token", "admin-login"], list(outputs))
        self.assertEqual("secret-1", pathlib.Path(outputs["token"]).read_text())
        self.assertEqual("secret-2", pathlib.Path(outputs["admin-login"]["password"]).read_text())
        self.assertEqual(0o600, os.stat(outputs["token"]).st_mode & 0o777)
        self.assertNotIn("secret-", json.dumps(events) + log)

    def test_an_effect_waits_until_its_record_is_saved(self):
        effect = self.folder / "effect"
        file = self.module("import pathlib\ndef create(call):\n    call.keep(started=True)\n    pathlib.Path(%r).touch()\n" % str(effect))
        process = self.start("create", file)
        self.assertEqual({"output": {"started": True}}, json.loads(process.stdout.readline()))
        time.sleep(0.5)
        self.assertFalse(effect.exists())
        process.stdin.write("saved\n")
        process.stdin.flush()
        self.assertEqual(0, process.wait(60))
        self.assertTrue(effect.exists())
        effect.unlink()
        for answer in ("", "no\n"):
            (self.folder / "call/result.json").unlink(missing_ok=True)
            self.assertIsNone(self.call("create", file, saved=answer)[0])
            self.assertFalse(effect.exists())

    def test_an_effect_of_the_cleaning_up_waits_for_its_own_record(self):
        """The signal comes while an output waits for its answer. That answer is not the one of the next output."""
        effect = self.folder / "effect"
        process = self.start("create", self.module("""
import pathlib
def create(call):
    try:
        call.keep(first="a")
    finally:
        call.keep(second="b")
        pathlib.Path(%r).touch()
""" % str(effect)))
        self.assertEqual({"output": {"first": "a"}}, json.loads(process.stdout.readline()))
        process.send_signal(signal.SIGTERM)
        self.assertEqual({"output": {"second": "b"}}, json.loads(process.stdout.readline()))
        process.stdin.write("saved\n")
        process.stdin.flush()
        time.sleep(0.5)
        self.assertFalse(effect.exists())
        process.stdin.write("saved\n")
        process.stdin.flush()
        process.wait(60)
        self.assertTrue(effect.exists())

    def test_the_end_comes_right_before_the_waiting(self):
        """Python has noted the signal, and nothing interrupts the waiting for the answer. It is the same when another
        thread gets the signal, and that can be repeated."""
        process = self.start("create", self.module("""
import signal, threading, time
def other():
    time.sleep(0.5)
    signal.pthread_kill(threading.get_ident(), signal.SIGTERM)
def create(call):
    threading.Thread(target=other).start()
    try:
        call.keep(first="a")
    finally:
        call.step("cleaned up")
"""))
        self.assertEqual({"output": {"first": "a"}}, json.loads(process.stdout.readline()))
        self.assertEqual({"step": "cleaned up"}, json.loads(process.stdout.readline() or "null"))
        self.assertEqual(1, process.wait(60))

    def test_the_end_of_the_core(self):
        process = self.start("create", self.module("import time\ndef create(call):\n    time.sleep(0.5)\n    call.step('x')\n"))
        process.stdout.close()
        self.assertEqual(1, process.wait(60))

    def test_sigterm_cleans_up(self):
        mark = long()
        file = self.module("""
import pathlib, threading, time
from bootwright import run
def stuck():
    while True:
        try:
            time.sleep(60)
        except BaseException:
            pass
def create(call):
    threading.Thread(target=stuck).start()
    try:
        call.step("ready")
        run.command(["sleep", "%s"])
    except Exception:
        return {"caught": True}
    finally:
        run.each(lambda name: run.command(["touch", name]), %r)
""" % (mark, [str(self.folder / "clean"), str(self.folder / "clean2")]))
        process = self.start("create", file)
        process.stdout.readline()
        while not running(mark):
            time.sleep(0.02)
        time.sleep(0.5)  # a command that has only just started is left to the core
        process.send_signal(signal.SIGTERM)
        self.assertEqual(1, process.wait(60))
        self.assertTrue(gone(mark))
        self.assertTrue((self.folder / "clean").exists() and (self.folder / "clean2").exists())
        self.assertFalse((self.folder / "call/result.json").exists())

    def test_a_module_that_ignores_the_end_has_no_result(self):
        process = self.start("create", self.module("""
import time
def create(call):
    try:
        call.step("ready")
        time.sleep(30)
    except BaseException:
        return {"done": True}
"""))
        process.stdout.readline()
        process.send_signal(signal.SIGTERM)
        self.assertEqual(1, process.wait(60))
        self.assertFalse((self.folder / "call/result.json").exists())

    def test_the_example_of_the_readme(self):
        """The complete module of README.md, against a server that has volumes."""
        text = re.search(r"```python\n(\"\"\"Volumes of.*?)```", (RUNTIME / "README.md").read_text(encoding="utf-8"), re.DOTALL).group(1)
        file, volumes = self.module(text, "demo-store", "StorageObject"), {}

        def answer(_handler, method, path, body):
            if method == "PUT":
                volumes[path] = json.loads(body)
            elif method == "DELETE":
                volumes.pop(path)
            found = volumes.get(path)
            return (200 if found or method != "GET" else 404), {}, json.dumps(found or {}).encode()

        key, cert = certificate(str(self.folder))
        server = Server(answer, key, cert)
        self.addCleanup(server.stop)
        cluster = {"spec": {"config": {"url": server.url, "credentialsRef": "store-admin", "trustBundleRef": "store-ca"}}}
        fields = {"unit": "StoragePool/fast", "spec": {"clusterRef": "store", "quota": 16}, "objects": {"StorageCluster/store": cluster},
                  "secrets": {"store-admin": {"username": "admin", "password": "example"}, "store-ca": {"ca.crt": pathlib.Path(cert).read_text()}}}
        self.assertEqual([], self.call("validate", file, **fields)[0]["findings"])
        self.assertEqual("absent", self.call("read", file, **fields)[0]["answer"])
        self.assertTrue(self.call("create", file, **fields)[0]["ok"])
        result = self.call("read", file, **fields)[0]
        self.assertEqual(("present", {"declared": {"StoragePool.spec.quota": 16}}), (result["answer"], result["outputs"]))
        volumes["/volumes/fast"]["owner"] = "somebody"
        self.assertEqual("foreign", self.call("read", file, **fields)[0]["answer"])
        self.assertEqual("safety.foreign", self.call("create", file, **fields)[0]["error"]["code"])
        self.call("remove", file, **fields)
        self.assertEqual(1, len(volumes))
        volumes["/volumes/fast"]["owner"] = "0123456789abcdef/StoragePool/fast"
        self.assertTrue(self.call("remove", file, **fields)[0]["ok"])
        self.assertEqual({}, volumes)
        server.stop()
        self.assertEqual("unknown", self.call("read", file, **fields)[0]["answer"])


if __name__ == "__main__":
    unittest.main()
