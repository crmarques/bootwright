"""The program of the add-on against a fake TuneD that prints what the real one prints.

Proves: ADDONS-37, ADDONS-44 (tuned-profile), SAFETY-2, RUNBOOK-7, RUNBOOK-14, RUNBOOK-38, RUNBOOK-43.
"""

import importlib.util
import io
import json
import os
import pathlib
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime"))

from bootwright.call import Failure, NoAnswer  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

described = importlib.util.spec_from_file_location("main", str(HERE.parent / "programs" / "set-profile.py"))
main = sys.modules["main"] = importlib.util.module_from_spec(described)
described.loader.exec_module(main)

# `state` holds the active profile, whether the service runs, and what it does wrong.
TUNED = """#!%s
import json, sys
state = json.load(open(%r))
state["calls"].append(" ".join(sys.argv[0].split("/")[-1:] + sys.argv[1:]))
name, words, code = sys.argv[0].split("/")[-1], sys.argv[1:], 0
active = "Current active profile: " + state["active"] if state["active"] else "No current active profile."
if name == "systemctl":
    if words[0] == "enable":
        state["runs"] = True
    code = 0 if state["runs"] else 3
elif state.get("broken"):
    print("Cannot talk to TuneD daemon via DBus. Is TuneD daemon running?", file=sys.stderr)
    code = 1
elif words[0] == "active":
    late = state.get("late", 0)
    state["late"] = max(0, late - 1)
    print(active if not late else "Current active profile: balanced")
    code = 0 if state["active"] else 1
elif words[0] == "list":
    print("Available profiles:\\n- balanced                    - General non-specialized tuned profile")
    print("- throughput-performance      - Broadly applicable tuning\\n" + active)
elif words[0] == "profile":
    state["active"] = words[1]
elif words[0] == "off":
    state["active"] = ""
elif words[0] == "verify":
    code = state.get("verify", 0)
json.dump(state, open(%r, "w"))
sys.exit(code)
"""


class Profile(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        self.state, self.note = self.folder / "state", self.folder / "etc" / "note.json"
        self.set(active="balanced", runs=True, calls=[])
        for name in ("tuned-adm", "systemctl"):
            program = self.folder / name
            program.write_text(TUNED % (sys.executable, str(self.state), str(self.state)))
            program.chmod(0o755)
        for patch in (mock.patch.dict(os.environ, PATH="%s:/usr/bin" % self.folder), mock.patch.object(sys, "stderr", io.StringIO()),
                      mock.patch.multiple(main, NOTE=str(self.note), EVERY=0.01)):
            patch.start()
            self.addCleanup(patch.stop)

    def set(self, **values):
        old = json.loads(self.state.read_text()) if self.state.exists() else {}
        self.state.write_text(json.dumps(dict(old, **values)))

    def get(self, name):
        return json.loads(self.state.read_text())[name]

    def call(self, profile="throughput-performance", unit="AddonBinding/tuning on Machine/store-01"):
        return FakeCall("program", unit, hosts={"store-01": {"local": True}},
                        inputs={"values": {"profile": profile}, "target": "Machine/store-01"})

    def effects(self):
        return [one for one in self.get("calls") if one.split()[1] in ("enable", "profile", "off")]

    def test_the_whole_life(self):
        self.assertEqual("absent", main.read(self.call()).name)
        self.set(runs=False, late=3)
        main.program(self.call())
        self.assertEqual("present", main.read(self.call()).name)
        self.assertEqual(["systemctl enable --now tuned.service", "tuned-adm profile throughput-performance"], self.effects())
        main.program(self.call())
        self.assertEqual(2, len(self.effects()))
        main.remove(self.call())
        self.assertEqual("balanced", self.get("active"))
        self.assertEqual("absent", main.read(self.call()).name)
        main.remove(self.call())

    def test_a_profile_that_was_active_before_stays(self):
        self.set(active="throughput-performance")
        main.program(self.call())
        self.assertEqual("present", main.read(self.call()).name)
        main.remove(self.call())
        self.assertEqual("absent", main.read(self.call()).name)
        self.assertEqual([], self.effects())

    def test_no_profile_before_and_none_after(self):
        self.set(active="")
        main.program(self.call())
        main.remove(self.call())
        self.assertEqual("", self.get("active"))

    def test_an_interruption_keeps_the_former_profile(self):
        with mock.patch.object(main.wait, "until", side_effect=KeyboardInterrupt), self.assertRaises(KeyboardInterrupt):
            main.program(self.call())
        main.program(self.call())
        self.assertEqual("balanced", json.loads(self.note.read_text())["former"])

    def test_remove_leaves_the_choice_of_a_person(self):
        main.program(self.call())
        self.set(active="powersave")
        self.assertEqual("partial", main.read(self.call()).name)
        main.remove(self.call())
        self.assertEqual("powersave", self.get("active"))

    def test_an_unknown_profile_changes_nothing(self):
        self.set(runs=False)
        with self.assertRaises(Failure) as raised:
            main.program(self.call("throughput"))
        self.assertEqual("input.invalid", raised.exception.code)
        self.assertIn("balanced, throughput-performance", raised.exception.message)
        self.assertEqual([], self.effects())
        self.assertFalse(self.note.exists())

    def test_what_another_context_set_is_foreign(self):
        main.program(self.call(unit="AddonBinding/other on Machine/store-01"))
        before = self.effects()
        self.assertEqual("foreign", main.read(self.call()).name)
        for function in (main.program, main.remove):
            with self.assertRaises(Failure) as raised:
                function(self.call())
            self.assertEqual("safety.foreign", raised.exception.code)
        self.assertEqual(before, self.effects())

    def test_no_answer_is_never_absent(self):
        main.program(self.call())
        self.set(broken=True)
        for function in (main.read, main.remove):
            with self.assertRaises(NoAnswer) as raised:
                function(self.call())
            self.assertIn("Cannot talk to TuneD", raised.exception.message)
        self.note.write_text("{")
        with self.assertRaises(NoAnswer):
            main.read(self.call())

    def book(self, profile="throughput-performance"):
        book = Runbook(programs=self.folder, machines={"store-01": "local"}, visible=("target",))
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, "AddonBinding/tuning on Machine/store-01",
                     inputs={"values": {"profile": profile}, "target": "Machine/store-01"})
        return book

    def refused(self, **given):
        """What the first block says. The check after it cannot succeed, so it tries only once."""
        book = self.book(**given)
        book.blocks = [(title, run.replace("retry 60", "retry 0"), *rest) for title, run, *rest in book.blocks]
        failed = book.follow()
        self.assertEqual(["Set the TuneD profile", "Check the TuneD profile"], [title for title, _ in failed])
        return failed[0][1]

    def test_by_hand(self):
        self.set(runs=False, late=3)
        book = self.book()
        for how in ({}, {"times": 2, "shells": True}):
            self.assertEqual([], book.follow(**how), book.printed)
            self.assertEqual("present", main.read(self.call()).name)
            self.assertEqual({"owner": self.call().mark, "former": "balanced"}, json.loads(self.note.read_text()))
        main.remove(self.call())
        self.assertEqual("balanced", self.get("active"))
        self.assertFalse(self.note.exists())
        self.set(active="")
        self.assertEqual([], book.follow())
        self.assertEqual("", json.loads(self.note.read_text())["former"])

    def test_by_hand_what_must_not_be(self):
        self.assertEqual(self.book().blocks, self.book("powersave").blocks)
        self.assertIn("TuneD has no such profile", self.refused(profile="throughput"))
        self.set(broken=True)
        self.assertIn("Cannot talk to TuneD", self.refused())
        self.set(broken=False)
        self.assertEqual(([], False), (self.effects(), self.note.exists()))
        main.program(self.call(unit="AddonBinding/other on Machine/store-01"))
        before = self.effects()
        self.assertIn("Somebody else has set the profile", self.refused())
        self.assertEqual(before, self.effects())

    def test_a_difference_of_the_hardware_is_a_note(self):
        self.set(verify=1)
        call = self.call()
        main.program(call)
        self.assertIn("Some settings of store-01 differ", str(call.notes))
        book = self.book()
        self.assertEqual([], book.follow())
        self.assertIn("Some settings differ from the profile.", book.printed[1][1])
        self.set(runs=False)
        self.assertEqual("partial", main.read(self.call()).name)


if __name__ == "__main__":
    unittest.main()
