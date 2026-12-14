"""All controller I/O in these tests uses simulated Bootwright replies."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import signal
import tempfile
import unittest
from unittest.mock import MagicMock, patch


source = Path(__file__).resolve().parents[1] / "scripts/acceptance.py"
spec = importlib.util.spec_from_file_location("acceptance", source)
suite = importlib.util.module_from_spec(spec)
spec.loader.exec_module(suite)
OWNER = "ctx-" + "a" * 32
HEAD = "b" * 40


def status():
    return {"state": {"records": {}, "last": {"complete": True, "id": "old"}},
            "context": {"id": OWNER, "name": "lab"}, "operationLockHeld": False,
            "desired": {"private": "never-emit-this"}}


def preview(decision):
    return {"result": {"plan": {"objects": [{"steps": [{"decision": decision}]}]}}}


class Acceptance(unittest.TestCase):
    def run_for(self, phase, *args):
        with tempfile.TemporaryDirectory() as folder:
            output = Path(folder) / "report.json"
            with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
                result = suite.main([phase, "--context", "lab", "--evidence", str(output), *args])
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)
            self.assertNotIn("never-emit-this", output.read_text())
            return result, json.loads(output.read_text())["result"]

    def test_preview_has_no_writes(self):
        with patch.object(suite.Run, "call", side_effect=[{"result": status()}, preview("create")]) as call:
            self.assertEqual(self.run_for("provision"), (0, "preview"))
            self.assertEqual(call.call_args.args[0], ["apply", "--dry-run"])

    def test_loss_requires_separate_approval(self):
        selector = ["--kind", "NTPServer", "--name", "time"]
        for flags in ([], ["--disposable"], ["--disposable", "--authorize-loss", "disk"]):
            with patch.object(suite.Run, "call", return_value={"result": status()}) as call:
                self.assertEqual(self.run_for("retire", *selector, "--execute", "retire:"+OWNER,
                                             *flags), (1, "failed"))
                self.assertEqual(call.call_count, 1)

    def test_disk_initialization_needs_separate_consent(self):
        review = preview("create")
        review["result"]["plan"]["sensitiveEffects"] = [{"class": "data-loss"}]
        review["operation"] = {"acceptanceId": "a"*12}
        with patch.object(suite.Run, "call", side_effect=[{"result": status()}, review]) as call:
            result = self.run_for("provision", "--execute", "provision:"+OWNER,
                                  "--disposable", "--accept", "a"*12)
            self.assertEqual(result, (1, "failed"))
            self.assertEqual(call.call_count, 2)

    def test_decline_stale_approval_or_changed_context(self):
        review = preview("create")
        review["operation"] = {"acceptanceId": "a"*12}
        for identity, accept in ((OWNER, "b"*12), ("ctx-"+"b"*32, "a"*12)):
            with patch.object(suite.Run, "call", side_effect=[{"result": status()}, review]) as call:
                self.assertEqual(self.run_for("provision", "--execute", "provision:"+identity,
                                             "--disposable", "--accept", accept), (1, "failed"))
                self.assertLessEqual(call.call_count, 2)

    def test_repeat_refuses_drift(self):
        for decision in ("create", "blocked", "record", "update", "prepare"):
            with patch.object(suite.Run, "call", side_effect=[{"result": status()}, preview(decision)]):
                self.assertEqual(self.run_for("repeat"), (1, "failed"))
        results = [{"result": status()}, preview("unchanged"), {"result": status()},
                   {"result": {"objects": [{"outcome": "unchanged"}]}}, {"result": status()}, {}]
        with patch.object(suite.Run, "call", side_effect=results) as call:
            self.assertEqual(self.run_for("repeat", "--execute", "repeat:"+OWNER,
                                         "--disposable"), (0, "verified"))
            self.assertEqual(call.call_args.args[0], ["diff", "--observe", "--exit-code"])

    def test_rotation_uses_grant_journal(self):
        pending = status()
        pending["state"]["rotation"] = {"newIDs": {"reader": 3, "writer": 4}}
        for start, end, outcome in [(status(), pending, "incomplete"), (pending, status(), "verified")]:
            review = {"result": {"verifiedConsumers": 4}, "operation": {"acceptanceId": "a"*12}}
            replies = [{"result": start}, review, {"result": start}, {"pending": outcome == "incomplete"},
                       {"result": end}, {}]
            with patch.object(suite.Run, "call", side_effect=replies):
                result = self.run_for("rotate", "--name", "owner", "--disposable",
                                      "--accept", "a"*12, "--execute", "rotate:"+OWNER)
                self.assertEqual(result[1], outcome)

    def test_handover_requires_same_child_root_and_publication(self):
        current = status()
        project = "GitRepository/apps"
        current["state"]["records"] = {
            project: dict(action="publish", outcome="done", receipts=[dict(kind="GitBranch", basis=HEAD)]),
            "app": dict(action="adopt", outcome="done", identity="uid",
                        recipe=dict(binding=dict(repositoryRef="apps")),
                        receipts=[dict(kind="Revision", uid=HEAD)]),
            "root": dict(action="activate", outcome="done", needs=["app", project],
                         receipts=[dict(kind="Root", basis=HEAD), dict(kind="Child", uid="uid", basis=HEAD)])}
        for value, expected in ((HEAD, 0), ("c"*40, 1)):
            current["state"]["records"]["root"]["receipts"][0]["basis"] = value
            replies = [{"result": current}, {"result": {"commits": {"apps": HEAD}}}, {}, {"result": current}]
            with patch.object(suite.Run, "call", side_effect=replies):
                self.assertEqual(self.run_for("handover")[0], expected)

    def test_interrupt_requires_a_new_recorded_attempt(self):
        current = status()
        current["state"]["last"] = dict(id="new", command="apply", complete=False)
        current["operationLockHeld"] = True
        process = MagicMock()
        process.__enter__.return_value = process
        process.poll.side_effect = [None, 1]
        process.wait.return_value = 1
        run = suite.Run(suite.arguments(["interrupt", "--context", "lab", "--evidence", "unused"]))
        with patch.object(suite.subprocess, "Popen", return_value=process), \
                patch.object(run, "status", return_value=current):
            self.assertEqual(run.interrupt(["apply"], "old"), "interrupted")
        process.send_signal.assert_called_once_with(signal.SIGINT)


if __name__ == "__main__":
    unittest.main()
