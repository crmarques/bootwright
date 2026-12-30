"""The world of the made-up product `demo`. Each real thing is one file, so a test can look at it and change it.

A test also says in the file `disturb` where a call goes wrong. And the world watches the core: `watch` and `effect`
write what breaks a rule to the file `broken`."""

import fcntl
import hashlib
import json
import os
import signal
import time

from bootwright.call import Failure

HERE = os.path.dirname(os.path.abspath(__file__))
# These work on one Machine inside the flow of its cluster.
MEMBER = ("start", "eject", "power", "read")
# These change nothing, and what they give is not saved.
LOOKS = ("read", "validate", "render")


def load(path):
    try:
        with open(path, encoding="utf-8") as stream:
            return json.load(stream)
    except FileNotFoundError:
        return None


def place(machine):
    """The thing that a Machine is. A physical one is there under the name of its host, whoever uses it."""
    return "machine/" + machine["spec"]["hardware"].get("hostRef", machine["metadata"]["name"])


def identity():
    """An id that is another one in each world. A test replaces it before it compares two worlds."""
    return "~" + os.urandom(16).hex()


def moment(hours=0):
    """The time now, or some hours ago, as `started` has it."""
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - hours * 3600))


class World:
    def __init__(self, call, module=""):
        self.core = os.getppid()
        self.call, self.module = call, module  # a Machine has two modules, and each one proves its own part
        with open(os.path.join(HERE, "root"), encoding="utf-8") as stream:
            self.folder = os.path.join(stream.read().strip(), call.context)
        self.about = load(self.path("about"))
        self.rules = load(self.path("disturb")) or []
        self.last = self.path("last", call.unit)
        self.watch()
        self.point("begin")

    def path(self, folder, name=""):
        return os.path.join(self.folder, folder, name.replace("/", "_").replace(" ", "_")).rstrip("/")

    def thing(self, name):
        return load(self.path("things", name))

    def write(self, name, value):
        """Changes a thing. What stands on it, as its field `on` says, goes with it."""
        path = self.path("things", name)
        if value is None:
            os.remove(path)
            for file in os.listdir(self.path("things")):
                if (load(self.path("things", file)) or {}).get("on", "").replace("/", "_") == name.replace("/", "_"):
                    self.write(file, None)
            return
        self.whole(path, value)

    def whole(self, path, value):
        """Writes a file in one step. So nobody reads a half of it."""
        new = self.path("new-%d" % os.getpid())
        with open(new, "w", encoding="utf-8") as stream:
            json.dump(value, stream, indent=1, sort_keys=True)
        os.rename(new, os.path.realpath(path))  # two worlds can share a thing

    def note(self, kind, text):
        with open(self.path(kind), "a", encoding="utf-8") as stream:
            stream.write(text + "\n")

    def record(self, unit):
        """The record of a unit as it is on the disk now, or None."""
        name = unit.replace("/", "_").replace(" ", "_")[:120]
        return load(os.path.join(self.about["records"], "%s-%s.json" % (name, hashlib.sha256(unit.encode()).hexdigest()[:12])))

    # What a test asks for

    def point(self, where):
        """A place in a call after which the world is another one. Here a rule of the test can end the call."""
        record = self.record(self.call.unit) or {}
        here = {"unit": self.call.unit, "operation": self.call.operation, "at": where, "state": record.get("state", "new")}
        for rule in self.rules:
            if "do" not in rule or any(rule.get(name, value) != value for name, value in here.items()):
                continue
            if os.urandom(1)[0] >= 2.56 * rule.get("chance", 100):
                continue
            if rule["do"] == "kill" and where.startswith("kept"):
                continue  # the core dies by itself when it wrote this output (dieAfterWrites)
            if not rule.get("always"):
                if not self.first(" ".join(here.values())):
                    continue
                self.note("disturbed", "%s %s" % (rule["do"], " ".join(here.values())))
            if rule["do"] == "fail":
                raise Failure(rule.get("code", "demo.failed"), "The test ends `%s` at `%s`." % (self.call.operation, where))
            if rule["do"] == "die":
                os._exit(7)
            if rule["do"] == "slow":
                time.sleep(0.3)
                continue
            if rule["do"] == "lock":  # from now on, the core cannot write a record
                os.chmod(self.about["records"], 0o500)
                continue
            if rule["do"] == "change":  # somebody else changes a thing now
                self.write(rule["thing"], dict(self.thing(rule["thing"]), **rule["fields"]))
                continue
            if rule["do"] == "hold":  # until the test takes this file away
                while os.path.exists(self.path("hold-" + self.call.operation)):
                    time.sleep(0.01)
                continue
            if rule["do"] == "note":
                self.call.note("The test has\na note.", "demo.note")
                continue
            if rule["do"] == "kill":
                if self.core != load(self.path("core")):
                    self.broken("the test must run the core as a program of its own")
                if os.getppid() == self.core:  # else it has just died by itself (dieAfterWrites)
                    os.kill(self.core, signal.SIGKILL)
            try:
                time.sleep(600)
            finally:  # an interrupt takes the publications away before it waits for a call
                end = time.time() + 3
                while self.published() and time.time() < end:
                    time.sleep(0.01)
                if self.published():
                    self.broken("the interrupt left a publication")

    def first(self, scar):
        try:
            os.close(os.open(self.path("scars", hashlib.sha256(scar.encode()).hexdigest()), os.O_CREAT | os.O_EXCL))
            return True
        except FileExistsError:
            return False

    def published(self):
        try:
            return os.listdir(os.path.join(self.folder, "services", "media", "served"))
        except FileNotFoundError:
            return []

    # What the core must keep to

    def watch(self):
        """Before a call does anything: its flow has a record that says so, and no output is lost."""
        call, before = self.call, load(self.last) or {}
        self.note("calls", "%s %s" % (call.unit, call.operation))
        gets = {name: sorted(getattr(call, name)) for name in ("inputs", "secrets", "hosts", "tools", "record", "objects")}
        gets["tools"] = ["%s of %s" % (name, os.path.basename(call.tools[name])) for name in gets["tools"]]
        self.note("requests", "%s: %s %dm%s" % (call.unit, call.operation, round(call.remaining() / 60), "".join(
            "; %s %s" % (name, ", ".join(names)) for name, names in gets.items() if names)))
        if call.mark != self.about["id"] + "/" + call.unit:
            self.broken("it gets the mark %s" % call.mark)
        if any(set(one["metadata"]) != {"name"} for one in (call.object, *call.objects.values())):
            self.broken("it gets a label of an object")
        record = self.record(call.unit) or {}
        if before.get("core") != os.getppid() or not record:  # without one, `destroy` took it away with its cluster
            before = {}
        outputs, secrets = record.get("outputs", {}), record.get("secrets", [])
        for name, value in before.get("given", {}).items():
            if value == "secret":
                kept = any(key.endswith("/" + name) or key in self.about["into"] for key in secrets)
            else:
                kept = any(value == other for key, other in outputs.items() if ("/" + key).endswith("/" + name))
            if not kept:
                self.broken("the output `%s` is not in the record" % name)
        if call.operation in LOOKS or os.path.exists(self.path("by-hand")):  # `bootwright machine` needs no record
            return
        if record.get("owner") != call.mark:
            self.broken("its record has no owner")
        if record.get("state") != "working" and not (call.operation in MEMBER and self.in_a_cluster()) and not self.connects(record):
            self.broken("nothing says that somebody works on it")

    def connects(self, record):
        """Whether a finished add-on or engine uses something that was built again since, or its cluster is new in a group. Then
        the core makes its links once more, and never says that somebody works on it (BUILD-21, BUILD-23)."""
        return (record.get("state") == "done" and self.call.unit.startswith(("AddonBinding/", "GitOpsEngine/")) and self.call.operation != "remove"
                and (any((self.record(need) or {}).get("made") != made for need, made in record.get("uses", {}).items()) or self.in_a_group()))

    def in_a_cluster(self):
        """Whether somebody works on a cluster whose record names this machine. A real provider does not know either which
        cluster may do that."""
        return any(one.get("state") == "working" and self.call.unit in one.get("needs", []) for one in self.records())

    def in_a_group(self):
        """Whether the record of a workload has the cluster of this engine as a member."""
        engine, _, cluster = self.call.unit.partition(" on KubernetesCluster/")
        return engine.startswith("GitOpsEngine/") and any(cluster in members.partition(" of ")[2].split(", ") for one in self.records()
                                                          for group, members in one.get("uses", {}).items() if group.startswith("ClusterGroup/"))

    def records(self):
        folder = self.about["records"]
        return [load(os.path.join(folder, name)) or {} for name in os.listdir(folder) if name.endswith(".json")]

    def broken(self, text):
        text = "%s %s: %s" % (self.call.unit, self.call.operation, text)
        self.note("broken", text)
        raise RuntimeError(text)

    def remember(self, answer=None, **given):
        """What the calls of this unit gave, for the next one of the same core."""
        now = load(self.last) or {}
        if now.get("core") != os.getppid():
            now = {"core": os.getppid(), "answers": {}, "given": {}}
        if answer:
            now["answers"][self.module], now["given"] = answer, {}
        now["given"].update(given)
        self.whole(self.last, now)

    # What a module does

    def effect(self, what, name, value):
        """Changes one thing, or takes it away."""
        old = self.thing(name)
        if old and old.get("owner") not in (None, self.call.mark):
            self.broken("it changes %s of %s" % (name, old["owner"]))
        if self.call.operation in LOOKS:
            self.broken("it changes %s" % name)
        # A program of an add-on looks itself (ADDONS-37). A system that this flow installed proves itself by its key.
        answer = (load(self.last) or {}).get("answers", {}).get(self.module)
        itself = self.call.unit.startswith("AddonBinding/") or self.module == "system" and self.call.operation == "create"
        if answer not in ("absent", "present", "partial") and not itself:
            self.broken("the last `read` said %s" % answer)
        self.write(name, value)
        self.note("effects", "%s %s: %s" % (self.call.unit, self.call.operation, what))
        self.point("after " + what)

    def alone(self, name):
        """Nobody else uses this thing until the call ends."""
        self.lock = open(self.path("scars", name), "w", encoding="utf-8")
        try:
            fcntl.flock(self.lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            self.broken("two calls use %s at the same time" % name)

    def keep(self, **outputs):
        self.call.keep(**outputs)
        self.remember(**outputs)
        self.point("kept " + " ".join(outputs))

    def secret(self, name, value):
        self.call.output_secret(name, value)
        self.remember(**{name: "secret"})
        self.point("kept " + name)

    def result(self, **outputs):
        """The end of an operation with an effect."""
        others = [rule["outputs"] for rule in self.rules if "outputs" in rule and rule.get("unit") == self.call.unit
                  and rule.get("operation") == self.call.operation]
        if self.call.operation == "remove":  # then the core drops what it knew, and looks again
            self.remember("removed")
        elif self.call.operation not in LOOKS and not others:
            self.remember(**outputs)
        for other in others:
            outputs.update(other)
        return outputs

    def answer(self, name, reason="", **outputs):
        """The end of `read`."""
        for rule in self.rules:
            if rule.get("unit") == self.call.unit and self.call.operation == "read" and "answer" in rule and rule.get("instead", name) == name:
                name, reason = rule["answer"], "The test says so."
                outputs.update(rule.get("outputs", {}))
                outputs = {name: value for name, value in outputs.items() if value is not None}
        if name not in ("absent", "present") and not reason:
            reason = "The demo finds it %s." % name
        self.remember(name)
        return self.call.answer(name, reason if name not in ("absent", "present") else "", **outputs)
