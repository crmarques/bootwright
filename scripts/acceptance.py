#!/usr/bin/python3 -I
"""Exercise one Bootwright acceptance phase. Default to a read-only check."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import time


COMMANDS = {
    "provision": ["apply"], "repeat": ["apply"], "day2": ["apply"],
    "interrupt": ["apply"], "resume": ["operation", "resume"],
    "rotate": ["secret", "rotate"], "replace": ["maintenance", "replace", "member"],
    "disk": ["maintenance", "replace", "disk"], "verify-replacement": ["maintenance", "resume"],
    "recover-maintenance": ["maintenance", "recover"], "restore": ["recovery", "activate"],
    "retire": ["destroy"],
}
READS = ("prerequisites", "handover")
LOSS = {"interrupt", "replace", "disk", "restore", "retire"}
ROOT = Path(__file__).resolve().parents[1]


class Refused(Exception):
    """Only fixed, public messages may be used for this exception."""


def require(value, reason):
    if not value:
        raise Refused(reason)


def arguments(argv):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("phase", choices=(*READS, *COMMANDS))
    parser.add_argument("--context", required=True)
    parser.add_argument("--evidence", type=Path, required=True)
    parser.add_argument("--binary", default="bootwright")
    parser.add_argument("--execute", metavar="PHASE:CONTEXT_ID")
    parser.add_argument("--disposable", action="store_true")
    parser.add_argument("--authorize-loss", metavar="PHASE")
    parser.add_argument("--accept", help="independently reviewed Bootwright acceptance ID")
    for key in ("name", "kind", "id", "point", "machine", "from", "to"):
        parser.add_argument("--"+key)
    return parser.parse_args(argv)


def selection(args):
    flags = {
        "rotate": ["name"], "resume": ["id"], "verify-replacement": ["id"],
        "recover-maintenance": ["id"], "restore": ["point"], "retire": ["kind", "name"],
        "replace": ["kind", "name", "from", "to"], "disk": ["name", "machine", "from", "to"],
    }
    if args.phase in ("provision", "interrupt") and (args.kind or args.name):
        flags[args.phase] = ["kind", "name"]
    needed = flags.get(args.phase, [])
    result = list(COMMANDS.get(args.phase, []))
    for key in ("name", "kind", "id", "point", "machine", "from", "to"):
        value = getattr(args, key)
        require((key in needed) == (value is not None), "check phase selection")
        if value is not None:
            require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", value), "invalid selection")
            result.extend(["--"+key, value])
    if args.phase == "retire" and args.kind == "AddonBinding":
        result.extend(["--disposition", "remove"])
    return result


class Run:
    def __init__(self, args):
        self.args = args
        self.calls = 0
        self.owner = None

    def line(self, cmd):
        return [self.args.binary, *cmd, "--context", self.args.context, "-o", "json"]

    def call(self, cmd):
        self.calls += 1
        p = subprocess.run(self.line(cmd), stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                           stderr=subprocess.DEVNULL, check=False)
        doc = json.loads(p.stdout)
        if (cmd[:2] == ["secret", "rotate"] and "--dry-run" not in cmd and p.returncode == 3
                and doc.get("exitCode") == 3 and doc.get("ok") is False
                and doc.get("schemaVersion") == "v1alpha1"
                and any(d.get("code") == "apply.pending-object" for d in doc["diagnostics"])):
            return {"pending": True}
        require(p.returncode == 0, "command failed or reported drift")
        require(doc["schemaVersion"] == "v1alpha1" and doc["ok"] is True and
                doc["exitCode"] == 0, "unverified CLI result")
        return doc

    def status(self):
        result = self.call(["status"])["result"]
        context = result["context"]
        require(context["name"] == self.args.context and re.fullmatch(r"ctx-[a-f0-9]{32}", context["id"])
                and self.owner in (None, context["id"]), "context identity changed")
        self.owner = context["id"]
        return result

    def handover(self, before):
        commits = self.call(["git", "check"])["result"]["commits"]
        self.call(["diff", "--observe", "--exit-code"])
        after = self.status()
        require(before["state"] == after["state"] and before["desired"] == after["desired"]
                and not after.get("recoveryRequired"), "unstable handover")
        records = after["state"]["records"]
        children = 0
        for key, record in records.items():
            if record["action"] not in ("adopt", "reconcile"):
                continue
            layer = record["recipe"]["binding"]["repositoryRef"]
            revisions = [r["uid"] for r in record["receipts"] if r["kind"] == "Revision"]
            require(record["outcome"] == "done" and revisions == [commits[layer]] and
                    re.fullmatch("[a-f0-9]{40}", commits[layer]), "child revision mismatch")
            project = "GitRepository/" + layer
            published = records[project]
            require(published["outcome"] == "done" and
                    [r["basis"] for r in published["receipts"] if r["kind"] == "GitBranch"] == revisions,
                    "publication mismatch")
            owners = [r for r in records.values() if r.get("action") == "activate" and
                      project in r["needs"] and key in r["needs"]]
            require(len(owners) == 1 and owners[0]["outcome"] == "done", "ambiguous root")
            receipts = owners[0]["receipts"]
            require([r["basis"] for r in receipts if r["kind"] == "Root"] == revisions and
                    [r["basis"] for r in receipts if r["kind"] == "Child" and
                     r["uid"] == record["identity"]] == revisions, "root revision mismatch")
            children += 1
        require(children, "no transferred child")
        return "verified"

    def interrupt(self, cmd, previous):
        # Signal only our process, never a PID obtained from an external record.
        with subprocess.Popen(self.line(cmd), stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL) as proc:
            try:
                deadline = time.monotonic() + 120
                while proc.poll() is None and time.monotonic() < deadline:
                    status = self.status()
                    last = status["state"].get("last") or {}
                    if (status["operationLockHeld"] and last.get("command") == "apply" and
                            last.get("id") and last["id"] != previous and last["complete"] is False):
                        proc.send_signal(signal.SIGINT)
                        require(proc.wait() != 0, "interruption missed")
                        stopped = self.status()["state"]["last"]
                        require(stopped["id"] == last["id"] and stopped["complete"] is False,
                                "missing unfinished operation")
                        return "interrupted"
                    time.sleep(0.5)
                raise Refused("no new running operation observed")
            finally:
                if proc.poll() is None:
                    proc.send_signal(signal.SIGINT)

    def exercise(self):
        a = self.args
        cmd = selection(a)
        before = self.status()
        require(not before["operationLockHeld"], "context busy")
        if a.execute is not None:
            require(a.phase in COMMANDS and a.disposable and a.execute == a.phase+":"+self.owner,
                    "execution requires the exact phase and disposable context ID")
            if a.phase in LOSS:
                require(a.authorize_loss == a.phase, "separate loss authorization required")
        else:
            require(a.accept is None and not a.authorize_loss, "unexpected approval")
        if a.phase == "prerequisites":
            self.call(["validate"])
            for mode in ("offline", "observe"):
                checks = self.call(["preflight", "--"+mode])["result"]["counts"]
                require(checks["blocked"] == 0 and checks["passed"] + checks["unverified"] > 0,
                        "blocked or empty preflight")
            return "incomplete" if checks["unverified"] else "verified"
        if a.phase == "handover":
            return self.handover(before)
        last = before["state"].get("last") or {}
        if last and not last["complete"]:
            require(a.phase == "resume" and last["id"] == a.id and last["command"] == "apply",
                    "unfinished work requires explicit apply resume")
        preview = self.call([*cmd, "--dry-run"])
        result = preview["result"]
        require(not result.get("blocked"), "review evidence required")
        steps = [s for obj in result.get("plan", {}).get("objects", []) for s in obj["steps"]]
        require(all(s["decision"] != "blocked" for s in steps), "blocked plan")
        if a.phase in ("provision", "repeat", "day2", "interrupt", "retire"):
            require(steps, "empty plan")
        if a.phase == "repeat":
            require(all(s["decision"] == "unchanged" for s in steps), "repeat would change resources")
        if a.phase in ("day2", "interrupt"):
            actions = ("update", "create") if a.phase == "interrupt" else ("update", "create", "record")
            require(any(s["decision"] in actions for s in steps),
                    "no change to exercise")
        if a.phase == "retire":
            require(any(s["decision"] == "remove" for s in steps), "no owned removal")
        if a.execute is None:
            return "preview"
        expected = (preview.get("operation") or {}).get("acceptanceId")
        effects = result.get("plan", {}).get("sensitiveEffects", []) + result.get("effects", [])
        if any(item["class"] == "data-loss" for item in effects):
            require(expected and a.authorize_loss == a.phase, "separate loss authorization required")
        require(expected == a.accept, "review the current Bootwright acceptance ID")
        if expected:
            require(re.fullmatch("[a-f0-9]{12}", expected), "invalid approval")
            cmd.extend(["--accept", expected])
        else:
            cmd.append("--yes")
        current = self.status()
        require(current["state"] == before["state"] and current["desired"] == before["desired"]
                and not current["operationLockHeld"], "review changed")
        if a.phase == "interrupt":
            return self.interrupt(cmd, last.get("id"))
        applied = self.call(cmd)
        after = self.status()
        state = after["state"]
        require(not after["operationLockHeld"] and state["last"]["complete"], "incomplete operation")
        if a.phase == "repeat":
            objects = applied["result"]["objects"]
            require(objects and all(o["outcome"] == "unchanged" for o in objects), "repeat wrote changes")
        if a.phase in ("day2", "resume", "repeat", "restore"):
            self.call(["diff", "--observe", "--exit-code"])
        if a.phase in ("replace", "disk"):
            require(state.get("replacement"), "hold missing")
        if a.phase in ("verify-replacement", "recover-maintenance"):
            require(not state.get("replacement"), "hold remains")
        if a.phase == "restore":
            require(not after.get("recoveryRequired"), "recovery hold remains")
        if a.phase == "retire":
            require(not any(r["object"] == a.kind+"/"+a.name for r in (state.get("records") or {}).values()),
                    "retirement incomplete")
        if a.phase == "rotate":
            if applied.get("pending") or state.get("rotation"):
                require(state.get("rotation"), "rotation was not recorded")
                return "incomplete"
            prior = before["state"].get("rotation") or {}
            require(set(prior.get("newIDs", {})) == {"reader", "writer"} and
                    result.get("verifiedConsumers", 0) > 0, "retirement was not exercised")
            self.call(["diff", "--observe", "--exit-code"])
        if a.phase == "day2":
            require(any(obj["outcome"] == "done" for obj in applied["result"]["objects"]),
                    "day-two change did not run")
        return "verified"


def main(argv):
    a = arguments(argv)
    run = Run(a)
    digest = hashlib.sha256((ROOT/"qualification.json").read_bytes()).hexdigest()
    report = {"format": 1, "phase": a.phase, "manifestSHA256": digest, "result": "failed"}
    # Reserve a new private file before invoking even the first read.
    try:
        fd = os.open(a.evidence, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except OSError:
        print("Choose a new private evidence file.", file=sys.stderr)
        return 2
    with os.fdopen(fd, "w") as output:
        try:
            report["result"] = run.exercise()
        except Refused as e:
            print(str(e), file=sys.stderr)
        except (OSError, ValueError, KeyError, TypeError, AttributeError, subprocess.SubprocessError):
            print("CLI unavailable or response invalid.", file=sys.stderr)
        report["calls"] = run.calls
        report["ended"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
        json.dump(report, output, sort_keys=True)
        output.write("\n")
        output.flush()
        os.fsync(output.fileno())
    print(report["result"])
    return 0 if report["result"] in ("preview", "verified", "interrupted") else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
