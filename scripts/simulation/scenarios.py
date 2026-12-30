"""What is played. Each scenario goes on with the world as the one before left it, and begins with `build` when it is the first."""

import re
import shlex
import subprocess
import sys
import threading
import traceback

import box
import person
import rhel
import yaml
from stage import BOOTWRIGHT, Stage, Wrong
from trouble import corners, cuts


def build(stage):
    """The whole build, and then nothing is left to do."""
    stage.prepare()
    stage.run("plan")
    stage.run("runbook", "--to", "/root/runbook")
    stage.apply()
    stage.whole()


def change(stage):
    """People change in Git what the input has a field for, and what it has not. `capture` takes both."""
    pools = [pool for values in stage.inputs.bound("metallb") for pool in values["pools"] if "-" in pool["addresses"][0]]
    old = pools[0]["addresses"][0]
    new, added = re.sub(r"\d+$", lambda found: str(int(found[0]) - 1), old), {}
    (balancer, _), (content, places) = (next((spec, names) for spec, names in stage.inputs.bindings(addon)
                                             if len(names) > 1 and "perCluster" not in spec["gitOps"]) for addon in ("metallb", "git-content"))

    def fewer(folder):
        file = next(file for file in folder.rglob("*.yaml") if old in file.read_text())
        file.write_text(file.read_text().replace(old, new))

    def more(folder):
        place = folder / content["gitOps"]["path"]
        added.update(yaml.safe_load(next(file for file in place.glob("*.yaml") if file.name != "kustomization.yaml").read_text()))
        added["metadata"]["name"] = "more"
        (place / "more.yaml").write_text(yaml.safe_dump(added))
        with open(place / "kustomization.yaml", "a") as stream:
            stream.write("  - more.yaml\n")
    person.push(stage, balancer["gitOps"]["repositoryRef"], "One address less", fewer)
    person.push(stage, content["gitOps"]["repositoryRef"], "One more object", more)
    person.wait("the new object", lambda: all(stage.world.platforms[name].find(
        added["apiVersion"], added["kind"], "more", added["metadata"].get("namespace")) for name in places))
    stage.calm()
    stage.run("capture", "--check", code=3)
    stage.run("capture", "--yes")
    stage.inputs.load()
    if new not in [pool["addresses"][0] for values in stage.inputs.bound("metallb") for pool in values["pools"]]:
        raise Wrong("`capture` did not take the new address into the input")
    stage.whole()


# --- Losses --------------------------------------------------------------------------------------------------------------------------------

def lose(stage, machines):
    """Machines burn, and new ones take their places. The way back is that of specs/lifecycle/copies.md and, when something goes that exists
    only once, that of knowledge_base/operations/metro-dr.md."""
    stage.calm()
    before = stage.picture()
    loss = person.burn(stage, machines)
    person.tidy(stage, loss)
    if loss.has(stage.inputs, "acm-backup-schedule"):
        person.take_over(stage, loss)
    left = person.leave(stage, loss)
    stage.run("forget", "--name", ",".join("Machine/" + name for name in loss.named), "--confirm", stage.inputs.context)
    stage.run("capture", "--yes", code=(0, 1))  # what needs a lost thing gives no answer
    stage.apply()
    if left:
        person.come_back(stage, left)
        stage.apply()
    person.rejoin(stage, loss)
    stage.calm()
    stage.whole()
    stage.compare(before, loss)


def cluster(stage):
    """A physical cluster is lost, with the clusters on it. Nothing that exists only once was there."""
    names = [name for name, _ in stage.inputs.all("KubernetesCluster")]
    losses = [person.Loss(stage.inputs, stage.inputs.members(name)) for name in names if not stage.inputs.below(stage.inputs.members(name)[0])]
    first = {spec.get("primaryRef") for _, spec in stage.inputs.all("ClusterGroup")} | {name for name, _ in stage.inputs.once("gitlab")}
    lose(stage, next(one.named for one in losses if not first.intersection(one.clusters)))


def hub(stage):
    """The active hub is lost."""
    lose(stage, stage.inputs.members(next(name for name, _ in stage.inputs.once("acm-backup-schedule"))))


def site(stage):
    """The site of the active hub is lost, with everything there."""
    machine = stage.inputs.members(next(name for name, _ in stage.inputs.once("acm-backup-schedule")))[0]
    place = stage.inputs.spec("Machine", machine)["siteRef"]
    lose(stage, [name for name, spec in stage.inputs.all("Machine") if spec.get("siteRef") == place and name in stage.world.machines])


def everything(stage):
    """Only the controller is left, with its copies of the repositories."""
    stage.calm()
    before, loss = stage.picture(), person.burn(stage, stage.world.machines)
    person.tidy(stage, loss)
    for name in stage.provided:
        rhel.provide(stage.world.machines[name])
        stage.know(name)
        stage.enter(name)
    stage.inputs.commit("New machines of others")
    stage.run("destroy", "--all", "--confirm", stage.inputs.context, code=(0, 1))
    if set(stage.chosen().values()) != {"build"}:
        stage.run("forget", "--all", "--confirm", stage.inputs.context)
    stage.run("capture", "--yes")
    stage.apply()
    stage.whole()
    stage.compare(before, loss)


def destroy(stage):
    """Everything goes. Only what others brought stays, and nothing of the platform is on it."""
    world, inputs = stage.world, stage.inputs
    stage.run("destroy", "--all", "--confirm", inputs.context)
    found = ["%s is still known" % unit for unit, action in stage.chosen().items() if action != "build"]
    found += ["the cluster %s still answers" % one.name for one in world.platforms.values() if one.up]
    found += ["%s is still registered" % name for name in world.satellite["systems"]]
    for name, machine in world.machines.items():
        controller, host, signed = world.bmcs.get(name), world.hosts.get(name, {}), [disk["name"] for disk in machine.disks if machine.signed(disk["name"])]
        if controller and (machine.on or controller.image):
            found.append("%s is %s, with the medium `%s`" % (name, controller.power, controller.image))
        if controller and "clusterInstalled" not in inputs.spec("Machine", name)["os"] and signed:  # DESTROY-88
            found.append("%s has something on the disks %s" % (name, signed))
        if not controller and (not machine.enters or host["containers"] or host["volumes"]):
            found.append("%s is not as before" % name)
    if found:
        raise Wrong("Something is left:\n  " + "\n  ".join(found))


# --- By hand -------------------------------------------------------------------------------------------------------------------------------

def hand(stage):
    """The world stands, and a person types the commands of `bootwright`, one in each line. What follows a `!` is Python, for
    example `!stage.world.machines["ocp-east-01"].power_off()`. A line that ends with `&` runs beside the next one."""
    if not stage.took:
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


SCENARIOS = {one.__name__: one for one in (build, change, cluster, hub, site, everything, destroy, cuts, corners, hand)}


def play(given):
    stage, code, names = None, 0, given.scenarios.split(",")
    try:
        stage = Stage()
        stage.only = [pattern for pattern in given.only.split(",") if pattern]
        for name in names:
            stage.world.say("=== %s: %s" % (name, SCENARIOS[name].__doc__.partition(".")[0]))
            SCENARIOS[name](stage)
    except Wrong as wrong:
        print("\nWRONG: %s" % wrong, flush=True)
        for unit, target in sorted(set(re.findall(r"^error \S+: ([A-Z]\w+/[^\s:]+)(?: on \w+/([^\s:]+))?", str(wrong), re.M))):
            subprocess.run("%s logs --name %s | tail -n 60" % (BOOTWRIGHT, unit + ("@" + target if target else "")), shell=True)
        code = 1
    except Exception:
        traceback.print_exc()
        code = 1
    if stage:
        if code and names[-1] == "hand":
            hand(stage)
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
