"""What is played. Each scenario goes on with the world as the one before left it, and begins with `build` when it is the first."""

import json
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
from cluster import newer
from stage import BOOTWRIGHT, Stage, Wrong
from trouble import corners, cuts


def build(stage):
    """The whole build, and then nothing is left to do."""
    stage.prepare()
    stage.run("plan")
    stage.run("runbook", "--to", "/root/runbook")
    stage.apply()
    stage.whole()
    if not stage.only:
        person.save_volumes(stage)


def change(stage):
    """People change in Git what the input has a field for, and what it has not. And they update a cluster. `capture` takes all of it."""
    pools = [pool for values in stage.inputs.bound("metallb") for pool in values["pools"] if "-" in pool["addresses"][0]]
    old = pools[0]["addresses"][0]
    new, added = re.sub(r"\d+$", lambda found: str(int(found[0]) - 1), old), {}
    (balancer, _), (content, places) = (next((spec, names) for spec, names in stage.inputs.bindings(addon) if len(names) > 1 and
                                             spec["targets"]["kind"] != "ClusterGroup" and "perCluster" not in spec["gitOps"])
                                        for addon in ("metallb", "git-content"))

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
    cluster = places[0]
    release = newer(stage.inputs.spec("KubernetesCluster", cluster)["version"])
    person.oc(stage, cluster, "patch", "clusterversions", "version", "--type", "merge", "-p", json.dumps({"spec": {"desiredUpdate": {"version": release}}}))
    person.wait("the update of " + cluster, lambda: stage.world.platforms[cluster].release == release)
    stage.calm()
    stage.run("capture", "--check", code=3)
    stage.run("capture", "--yes")
    stage.inputs.load()
    if stage.inputs.spec("KubernetesCluster", cluster)["version"] != release:
        raise Wrong("`capture` did not take the new release into the input")
    if new not in [pool["addresses"][0] for values in stage.inputs.bound("metallb") for pool in values["pools"]]:
        raise Wrong("`capture` did not take the new address into the input")
    stage.whole()


def move(stage):
    """GitLab moves to the other member of its group while both work, and Git goes on with it."""
    stage.calm()
    binding, members = next(stage.inputs.bindings("gitlab"))
    group = binding["targets"]["names"][0]
    old = stage.inputs.spec("ClusterGroup", group)["primaryRef"]
    new = next(name for name in members if name != old)
    person.stop_gitlab(stage, old, group)
    before = stage.picture()
    person.start_gitlab(stage, new)
    person.lead(stage, group, new)
    stage.run("capture", "--yes")
    stage.apply()
    stage.calm()
    stage.whole()
    stage.compare(before, person.Loss(stage.inputs, []))


# --- Losses --------------------------------------------------------------------------------------------------------------------------------

def lose(stage, machines):
    """Machines burn, and new ones take their places. The way back is that of specs/lifecycle/copies.md and, when something goes that exists
    only once, that of knowledge_base/operations/metro-dr.md."""
    stage.calm()
    before = stage.picture()
    loss = person.burn(stage, machines)
    person.tidy(stage, loss)
    old = rescue(stage, loss)
    forget(stage, loss)
    if old:
        person.fence(stage, old, "rm <address>/32")
    stage.apply()
    person.rejoin(stage, loss)
    stage.calm()
    stage.whole()
    stage.compare(before, loss)


def forget(stage, loss):
    """What is lost has no records any more, each group has a primary that lives, and the content comes from Git or its copies."""
    stage.run("forget", "--name", ",".join("Machine/" + name for name in loss.named), "--confirm", stage.inputs.context)
    person.follow(stage, loss)
    stage.run("capture", "--yes", code=(0, 1))  # what needs a lost thing gives no answer


def rescue(stage, loss):
    """What exists only once goes on somewhere else. Gives the cluster whose nodes the storage blocks now."""
    old = next((name for name, _ in stage.inputs.once("gitlab") if name in loss.clusters), None)
    if old:
        person.cut_gitlab(stage, old)
        person.start_gitlab(stage, next(name for name in next(stage.inputs.bindings("gitlab"))[1] if name not in loss.clusters))
    if loss.has(stage.inputs, "acm-backup-schedule"):
        person.take_over(stage, loss)
    return old


def cluster(stage):
    """A physical cluster burns, with the clusters on it. It is one without the active hub."""
    names = [name for name, _ in stage.inputs.all("KubernetesCluster") if not stage.inputs.below(stage.inputs.members(name)[0])]
    losses = [person.Loss(stage.inputs, stage.inputs.members(name)) for name in names]
    lose(stage, next(one.named for one in losses if active(stage) not in one.clusters))


def hub(stage):
    """The active hub is lost."""
    lose(stage, stage.inputs.members(active(stage)))


def active(stage):
    """The hub that makes the backups."""
    return next(name for name, _ in stage.inputs.once("acm-backup-schedule"))


def of_site(stage):
    """The machines of the site that has the active hub."""
    place = stage.inputs.spec("Machine", stage.inputs.members(active(stage))[0])["siteRef"]
    return [name for name, spec in stage.inputs.all("Machine") if spec.get("siteRef") == place and name in stage.world.machines]


def fire(stage):
    """The site of the active hub burns, with everything there."""
    lose(stage, of_site(stage))


def blackout(stage):
    """A site has no power for a while. Nobody does anything, and then all is as before."""
    stage.calm()
    before, names = stage.picture(), of_site(stage)
    ran = person.darken(stage, names)
    stage.run("status", code=(0, 1))
    stage.run("capture", "--check", code=1)
    person.light(stage, names, ran)
    stage.calm()
    stage.whole()
    stage.compare(before, person.Loss(stage.inputs, []))


def site(stage):
    """A site is lost, and the other one takes over: examples/cloud-platform/README.md, "When site 1 is lost". It lives alone for a while. Then the
    power is back: the storage hosts still have their data, and the clusters are built again."""
    stage.calm()
    before, names = stage.picture(), of_site(stage)
    storage = [one["machineRef"] for _, spec in stage.inputs.all("StorageCluster") for one in spec["nodes"]]
    ran, loss = person.darken(stage, names), person.Loss(stage.inputs, set(names).difference(storage))
    home = loss.clusters[0]  # it runs the hub
    if not rescue(stage, loss):
        person.fence(stage, home)  # GitLab was at the other site, but the hub must not come back either
    forget(stage, loss)
    stage.run("apply", "--confirm", stage.inputs.context, code=1)
    person.light(stage, names, ran)
    person.wait("the lost cluster", lambda: stage.world.platforms[home].up)
    for name in loss.named:
        stage.world.machines[name].erase()
    person.fence(stage, home, "rm <address>/32")
    stage.apply()
    stage.calm()
    stage.whole()
    stage.compare(before, loss)


def controller(stage):
    """The controller burns. A new one goes on with the last export."""
    stage.calm()
    before = stage.picture()
    forget(stage, person.Loss(stage.inputs, [person.replace_controller(stage)]))
    stage.apply()
    stage.whole()
    stage.compare(before, person.Loss(stage.inputs, []))


def everything(stage):
    """Only the input repository and the last export are left."""
    stage.calm()
    before, new = stage.picture(), person.replace_controller(stage)
    loss = person.burn(stage, stage.world.machines)
    for name in stage.provided:
        rhel.provide(stage.world.machines[name])
        stage.know(name)
        stage.enter(name)
    stage.inputs.commit("New machines of others")
    forget(stage, person.Loss(stage.inputs, [*loss.named, new]))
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


SCENARIOS = {one.__name__: one for one in (build, change, move, cluster, hub, blackout, site, fire, controller, everything, destroy, cuts, corners, hand)}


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
