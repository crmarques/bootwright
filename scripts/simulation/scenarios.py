"""What is played, and the program that is tried."""

import fnmatch
import json
import pathlib
import re
import shlex
import subprocess
import sys
import threading
import time
import traceback

import box
import controller
import machines
import openshift
import outside
import rhel
import storage
from inputs import Inputs
from world import World

BOOTWRIGHT = box.REPOSITORY / "bin/bootwright"


class Wrong(Exception):
    """The program did not do what the specs say."""


class Stage:
    """The world, and the person who uses the program."""

    def __init__(self, example="cloud-platform"):
        self.inputs = Inputs(box.REPOSITORY / "examples" / example)
        self.world = world = World(self.inputs)
        controller.furnish(world, self.inputs)
        machines.rack(world, self.inputs)
        openshift.furnish(world, self.inputs)
        outside.furnish(world, self.inputs)
        rhel.satellite(world, self.inputs)
        self.provided = [name for name, spec in self.inputs.all("Machine") if "ssh" in spec.get("access", {})]
        for name in self.provided:
            rhel.provide(machines.Machine(world, name, self.inputs))
        self.inputs.invent(world)
        storage.furnish(world, self.inputs)
        for name, _ in self.inputs.all("MachineOS"):
            self.inputs.image(name)
        self.names()
        self.took = []

    def names(self):
        for name, spec in self.inputs.all("Machine"):
            network = spec["network"]
            self.world.name((network.get("addresses") or network["contacts"])[0]["address"], self.inputs.fqdn(name))
        for name, spec in self.inputs.all("KubernetesCluster"):
            for kind, names in (("api", ["api", "api-int"]), ("ingress", ["*.apps"])):
                self.world.name(spec["endpoints"][kind]["address"], *(self.inputs.endpoint(name, one) for one in names))
        for values in self.inputs.bound("ingress-controller"):
            self.world.name(values["address"], "*." + values["domain"])
        for values in self.inputs.bound("global-load-balancer"):
            self.world.name(values["address"], *(one["host"] for one in values["applications"]))
        first = self.inputs.spec("KubernetesCluster", self.inputs.spec("ClusterGroup", "hubs")["primaryRef"])
        for addon in "gitlab", "acs-central":
            self.world.name(first["endpoints"]["ingress"]["address"], *(values["host"] for values in self.inputs.bound(addon)))

    def run(self, *words, code=0, input=None, quiet=False):
        """One command of the program, as a person types it. Its output comes at once."""
        start = time.monotonic()
        self.world.say("$ bootwright " + " ".join(map(str, words)))
        process = subprocess.Popen([BOOTWRIGHT, *map(str, words)], env={"PATH": "/usr/bin", "LANG": "C.UTF-8", "HOME": "/root"}, stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        process.stdin.write(input or "")
        process.stdin.close()
        said = []
        for line in process.stdout:
            said.append(line)
            if not quiet:
                sys.stdout.write("         | " + line)
                sys.stdout.flush()
        found = process.wait()
        self.took.append((" ".join(map(str, words)), time.monotonic() - start))
        if code is not None and found != code:
            if quiet:
                sys.stdout.write("".join(said))
            errors = [line for line in said if line.startswith("error ")]
            raise Wrong("`bootwright %s` ended with %d and not with %d:\n%s" % (" ".join(map(str, words)), found, code, "".join(errors)))
        return "".join(said)

    def prepare(self):
        """Everything of the README before `apply`."""
        repository, context = self.inputs.folder, self.inputs.context
        for name in self.provided:
            self.know(name)
        self.inputs.commit("The platform")
        self.run("controller", "install", "--yes")
        self.run("validate", "--repository", repository)
        self.run("context", "init", "--name", context, "--repository", repository, "--yes")
        self.run("context", "use", "--name", context, "--yes")
        for name, parts in self.inputs.secrets.items():
            words = ["secret", "set", "--name", name, "--yes"]
            for part, value in parts.items():
                file = pathlib.Path("/root/value-" + part)
                file.write_text(value)
                words += (["--part", part] if len(parts) > 1 else []) + ["--from-file", file]
            self.run(*words, quiet=True)
        self.run("secret", "generate", "--yes", quiet=True)
        self.run("secret", "list")
        for name in self.provided:
            self.enter(name)

    def know(self, name):
        """A machine that somebody else installed has its keys since its first start. The input names one of them."""
        machine = self.world.machines[name]
        while not machine.addresses:
            time.sleep(0.1)
        key = next(key for key in machine.host_keys() if key.startswith("ssh-ed25519"))
        self.inputs.replace("Machine", name, self.inputs.spec("Machine", name)["access"]["ssh"]["hostKey"], key)

    def enter(self, name):
        """The account of such a machine lets the key pair of the input in."""
        login = self.inputs.spec("Machine", name)["access"]["ssh"]
        key = self.run("secret", "reveal", "--name", login["keyPairRef"], "--part", "ssh-publickey", quiet=True)
        self.world.machines[name].write("home/%s/.ssh/authorized_keys" % login["user"], key, 0o600)

    def chosen(self):
        """The units that this run is about, with what `apply` does with each one."""
        said = self.run("plan", "-o", "json", quiet=True)
        units = json.loads(said[said.index("{\n"):])["result"]["units"]
        return {one["unit"]: one["action"] for one in units if not self.only or any(fnmatch.fnmatch(one["unit"], pattern) for pattern in self.only)}

    def apply(self, **more):
        only = ["--only", ",".join(self.chosen())] if self.only else []
        return self.run("apply", "--confirm", self.inputs.context, *only, **more)

    def whole(self):
        """What holds after a build that came to its end: nothing is left to do, and what stands is what the input says."""
        left = {unit: action for unit, action in self.chosen().items() if action != "skip"}
        if left:
            raise Wrong("after `apply`, `plan` still has something to do: %s" % left)
        self.run("status")
        if not self.only:
            self.run("capture", "--yes")  # The first one after the hand-over takes the content of the repositories.
        self.run("capture", "--check")

    def end(self):
        for machine in self.world.machines.values():
            machine.end()
        self.world.end()


def build(stage):
    """The whole build, and then nothing is left to do."""
    stage.prepare()
    stage.run("plan")
    stage.run("runbook", "--to", "/root/runbook")
    stage.apply()
    stage.whole()


def hand(stage):
    """The world stands, and a person types the commands of `bootwright`, one in each line. What follows a `!` is Python, for
    example `!stage.world.machines["ocp-east-01"].power_off()`. A line that ends with `&` runs beside the next one."""
    stage.prepare()
    stage.world.say("ready")

    def play(line):
        try:
            exec(line[1:], {"stage": stage}) if line.startswith("!") else stage.run(*shlex.split(line), code=None)
        except Exception:
            traceback.print_exc()
        stage.world.say("ready: " + line)
    for line in map(str.strip, sys.stdin):
        if line.endswith("&"):
            threading.Thread(target=play, args=[line.rstrip("& ")], daemon=True).start()
        else:
            play(line)


SCENARIOS = {"build": build, "hand": hand}


def play(given):
    stage, code = None, 0
    try:
        stage = Stage()
        stage.only = [pattern for pattern in given.only.split(",") if pattern]
        SCENARIOS[given.scenario](stage)
    except Wrong as wrong:
        print("\nWRONG: %s" % wrong, flush=True)
        for unit, cluster in sorted(set(re.findall(r"^error \S+: ([A-Z]\w+/[^\s:]+)(?: on \w+/([^\s:]+))?", str(wrong), re.M))):
            subprocess.run("%s logs --name %s | tail -n 60" % (BOOTWRIGHT, unit + ("@" + cluster if cluster else "")), shell=True)
        code = 1
    except Exception:
        traceback.print_exc()
        code = 1
    if stage:
        for name, seconds in stage.took:
            print("%7.1f s  %s" % (seconds, name[:120]))
        if stage.world.unknown:
            print("asked for in vain: %s" % ", ".join(sorted(stage.world.unknown)))
        for text in stage.world.odd:
            print("ODD: %s" % text)
            code = 1
        if given.keep:
            keep(stage)
        stage.end()
    print("Good." if not code else "Not good.", flush=True)
    return code


def keep(stage):
    """The logs of the program, and the files of the machines."""
    for source, name in (("/var/lib/bootwright/contexts", "contexts"), (box.WORLD, "world")):
        subprocess.run(["cp", "--archive", "--sparse=always", "--no-target-directory", source, box.KEEP / name], capture_output=True)
