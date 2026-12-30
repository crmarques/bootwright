"""The world, the program that is tried, and what must hold when it came to its end."""

import fnmatch
import json
import pathlib
import re
import subprocess
import sys
import time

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
PERSON = {"PATH": "/usr/bin", "LANG": "C.UTF-8", "HOME": "/root"}  # the environment of who types


# What comes and goes by itself, or with a new registration. A former primary keeps the limits of the root of its group.
PASSING = re.compile("/(installplans|pods|backups|restores|schedules|persistentvolumes)/|/secrets/tls-cert-sensor$|/appprojects/root-")


def plain(path):
    """A name without what the API made up."""
    return re.sub(r"-[0-9a-f]{5,}$", "-…", path)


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
        """What a person writes into DNS. After the move of something that exists only once, they do it again."""
        for name, spec in self.inputs.all("Machine"):
            network = spec["network"]
            self.world.name((network.get("addresses") or network["contacts"])[0]["address"], self.inputs.fqdn(name))
        for name, spec in self.inputs.all("KubernetesCluster"):
            for kind, names in (("api", ["api", "api-int"]), ("ingress", ["*.apps"])):
                self.world.name(spec["endpoints"][kind]["address"], *(self.inputs.endpoint(name, one) for one in names))
        for values in self.inputs.bound("ingress-controller"):
            self.world.name(values["address"], "*." + values["domain"])
        for addon in "gitlab", "acs-central":
            for cluster, values in self.inputs.once(addon):
                self.world.name(self.inputs.spec("KubernetesCluster", cluster)["endpoints"]["ingress"]["address"], values["host"])
        # A name that the balancer of all clusters knows leads to its address, wherever the application runs.
        for values in self.inputs.bound("global-load-balancer"):
            self.world.name(values["address"], *(one["host"] for one in values["applications"]), *("*." + one["domain"] for one in values.get("domains", [])))

    def run(self, *words, code=0, input=None, quiet=False, watch=None):
        """One command of the program, as a person types it. Its output comes at once. `watch` gets each line, and the process."""
        start = time.monotonic()
        self.world.say("$ bootwright " + " ".join(map(str, words)))
        process = subprocess.Popen([BOOTWRIGHT, *map(str, words)], env=PERSON, stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        process.stdin.write(input or "")
        process.stdin.close()
        said = []
        for line in process.stdout:
            said.append(line)
            if watch:
                watch(line, process)
            if not quiet:
                sys.stdout.write("         | " + line)
                sys.stdout.flush()
        found = process.wait()
        self.took.append((" ".join(map(str, words)), time.monotonic() - start))
        self.code = found
        if code is not None and found not in (code if isinstance(code, tuple) else (code,)):
            if quiet:
                sys.stdout.write("".join(said))
            errors = [line for line in said if line.startswith("error ")]
            raise Wrong("`bootwright %s` ended with %d and not with %s:\n%s" % (" ".join(map(str, words)), found, code, "".join(errors)))
        return "".join(said)

    def bash(self, script):
        """Commands of a page, as a person starts them."""
        done = subprocess.run(["bash", "-c", script], env={**PERSON, "PATH": "%s:%s:/usr/bin" % (BOOTWRIGHT.parent, box.WORLD)}, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        if done.returncode:
            raise Wrong("these commands ended with %d:\n%s\n%s" % (done.returncode, script, done.stdout))
        return done.stdout

    def reveal(self, name, *part):
        """A secret value, as a person gets it."""
        return subprocess.run([BOOTWRIGHT, "secret", "reveal", "--name", name, *part], env=PERSON, check=True, stdout=subprocess.PIPE, text=True).stdout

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
            self.secret(name, parts)
        self.run("secret", "generate", "--yes", quiet=True)
        self.run("secret", "list")
        for name in self.provided:
            self.enter(name)

    def secret(self, name, parts):
        """Gives a secret, each part of it from a file."""
        words = ["secret", "set", "--name", name, "--yes"]
        for part, value in parts.items():
            file = pathlib.Path("/root/value-" + part)
            file.write_text(value)
            words += (["--part", part] if len(parts) > 1 else []) + ["--from-file", file]
        self.run(*words, quiet=True)

    def know(self, name):
        """A machine that somebody else installed has its keys since its first start. The input names one of them."""
        machine = self.world.machines[name]
        while not machine.addresses:
            time.sleep(0.1)
        key, file = next(key for key in machine.host_keys() if key.startswith("ssh-ed25519")), self.inputs.files["Machine", name]
        file.write_text(re.sub(r"hostKey:.*\n( +(ssh|ecdsa)-.*\n)*", "hostKey: %s\n" % key, file.read_text()))
        self.inputs.load()

    def enter(self, name):
        """The account of such a machine lets the key pair of the input in."""
        login = self.inputs.spec("Machine", name)["access"]["ssh"]
        key = self.reveal(login["keyPairRef"], "--part", "ssh-publickey")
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

    # What stands, for a comparison before and after.

    def picture(self):
        """Every object of every cluster that answers, with its identity."""
        with self.world.lock:
            return {one.name: {path: thing["metadata"]["uid"] for path, thing in one.objects.items()} for one in self.world.platforms.values() if one.up}

    def compare(self, before, loss):
        """What was not lost is the same object as before, and what was built again has the same objects as the first time, except what another
        cluster took over."""
        found, now = [], self.picture()
        moved = {plain(path) for name, new in now.items() for path in new if path not in before.get(name, {}) and name not in loss.clusters}
        for name, old in before.items():
            new = now.get(name, {})
            if name in loss.clusters:
                first, again = ({plain(path) for path in paths if not PASSING.search(path)} for paths in (old, new))
                found += ["%s: no %s any more" % (name, path) for path in sorted(first - again - moved)]
                found += ["%s: %s was not there the first time" % (name, path) for path in sorted(again - first)]
                found += ["%s: %s is still the old one" % (name, path) for path in sorted(old) if old[path] == new.get(path)]
            else:
                found += ["%s: %s is %s" % (name, path, "another one" if path in new else "gone") for path in sorted(old)
                          if new.get(path) != old[path] and not PASSING.search(path) and not loss.names(path)]
        if found:
            raise Wrong("Not as before:\n  " + "\n  ".join(found))

    def calm(self, limit=240):
        """Waits until every Argo CD has what is in Git, and everything of it is healthy."""
        end, left = time.monotonic() + limit, [""]
        while left:
            if time.monotonic() > end:
                raise Wrong("Argo CD does not come to an end:\n  " + "\n  ".join(left))
            time.sleep(2)
            with self.world.lock:
                left = ["%s: %s is %s" % (one.name, app["metadata"]["name"], json.dumps(app.get("status", {}))[:600])
                        for one in self.world.platforms.values() if one.up for app in one.every("argoproj.io/v1alpha1", "Application")
                        if [app.get("status", {}).get(part, {}).get("status") for part in ("sync", "health")] != ["Synced", "Healthy"]]

    def end(self):
        for machine in self.world.machines.values():
            if machine.on:
                machine.life.set()  # what still runs on it fails now, and that is no fault
            machine.end()
        self.world.end()
