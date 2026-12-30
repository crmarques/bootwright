"""What goes wrong while the platform is built: the controller dies, people make mistakes, and products make trouble."""

import collections
import contextlib
import os
import random
import re
import signal
import threading

import box
from stage import Wrong

from bootwright import guard

STATE = "/var/lib/bootwright"  # what the controller must not lose
BUSY, MINUTE = (503, {}, b"busy"), 60


def sort(stage, unit):
    """What kind of unit this is: each add-on is one of its own, and a machine depends on who gives it and what installs it."""
    kind, _, name = unit.partition("@")[0].partition("/")
    if kind != "Machine":
        return unit.partition("@")[0] if kind == "AddonBinding" else kind
    spec = stage.inputs.spec(kind, name)
    return " ".join([kind, *spec.get("hardware", {"provided": 0}), *spec.get("os", {})])


def calls():
    """The processes of calls on the controller."""
    found = []
    for pid in filter(str.isdigit, os.listdir("/proc")):
        with contextlib.suppress(OSError), open("/proc/%s/cmdline" % pid) as stream:
            words = stream.read().split("\0")
            found += [" ".join(words)] if any(word.endswith("/launcher.py") for word in words) else []
    return found


def cuts(stage):
    """`apply` ends in each kind of unit, right after its start and once more some time later, and the next one goes on from there."""
    stage.prepare()
    dice, known = random.Random(4), collections.Counter()

    def strike(line, process):
        found = re.match(r"[\d:]{8} (\w+/\S+): (?!Waiting|still)", line)
        kind = found and sort(stage, found[1])
        if not kind or known[kind] == 2 or process in struck:
            return
        known[kind] += 1
        struck.append(process)
        # In turn the program is killed, somebody interrupts it, or the whole controller loses its power.
        way = sum(known.values()) % 3

        def end():
            if process.poll() is not None:
                return
            victims = sorted(guard.below({process.pid})) if way == 0 else []
            stage.world.say("--- in %s, %s" % (kind, ["the controller dies", "`apply` is killed", "`apply` is interrupted"][way]))
            for one in [process.pid, *victims]:
                with contextlib.suppress(ProcessLookupError):
                    os.kill(one, signal.SIGINT if way == 2 else signal.SIGKILL)
        threading.Timer(dice.uniform(0, 4) if known[kind] == 1 else dice.uniform(5, 40), end).start()
    while True:
        struck = []
        stage.apply(code=(0, 130, -signal.SIGKILL), watch=strike)
        if stage.code == 0:
            break
        if stage.code == 130 and calls():
            raise Wrong("after the interrupt, calls still run: %s" % calls())  # BUILD-17
    stage.world.say("--- it ended in %s" % ", ".join(sorted(known)))
    stage.whole()


def room(more):
    """From now on, this is all that the controller can still store, in bytes."""
    seen = os.statvfs(STATE)
    box.do("mount", "-t", "tmpfs", "-o", "remount,size=%d" % ((seen.f_blocks - seen.f_bfree) * seen.f_frsize + more), "tmpfs", STATE)


def expect(stage, units):
    """`apply` ends with an error, and these units are the ones that it could not do."""
    said = stage.apply(code=1)
    found = {unit: code for code, unit in re.findall(r"^error (\S+): ([A-Z]\w+/[^\s:]+)", said, re.M)}
    stage.world.say("--- errors: %s" % ", ".join(sorted(set(found.values()))))
    if set(found) != set(units):
        raise Wrong("`apply` failed at %s and not at %s" % (sorted(found), sorted(units)))


def corners(stage):
    """People make mistakes and products make trouble. What a person must repair fails alone, and what passes by itself ends nothing."""
    os.makedirs(STATE)
    box.do("mount", "-t", "tmpfs", "-o", "mode=755", "tmpfs", STATE)
    stage.prepare()
    inputs = stage.inputs
    hosts = {name: inputs.spec("BareMetalHost", inputs.spec("Machine", name)["hardware"]["hostRef"]) for name in stage.world.bmcs}
    cluster = next(name for name, _ in inputs.all("KubernetesCluster") if inputs.members(name)[0] in hosts)
    provider = hosts[inputs.members(cluster)[0]]["providerRef"]
    behind = [name for name, one in hosts.items() if one["providerRef"] == provider]
    mistakes(stage, provider, behind, next(name for name in hosts if name not in behind))
    full(stage)
    weather(stage, behind, cluster)
    stage.whole()


def mistakes(stage, provider, behind, other):
    """A wrong password for the hardware controllers of one provider, and one more controller has a certificate of somebody else."""
    login = stage.inputs.spec("MachineProvider", provider)["defaults"]["bmc"]["credentialsRef"]
    stage.secret(login, dict(stage.inputs.secrets[login], password="wrong-password-1"))
    stage.world.bmcs[other].show("somebody")
    expect(stage, ["Machine/" + name for name in [*behind, other]])
    stage.secret(login, stage.inputs.secrets[login])
    stage.world.bmcs[other].show()


def full(stage):
    """Some seconds after the start, nothing more fits on the disk of the controller. When there is room again, `apply` goes on."""
    def fill(line, process, started=[]):
        if not started and re.match(r"[\d:]{8} Machine/", line):
            started.append(stage.world.soon(5, room, 1 << 18))
    said = stage.apply(code=1, watch=fill)
    room(1 << 32)
    if "no space left on device" not in said.lower():
        raise Wrong("`apply` did not say that the disk is full")


def weather(stage, behind, cluster):
    """Hardware is busy or breaks connections, a server needs minutes to start, and a cluster has a bad hour."""
    world = stage.world
    for name in behind:
        world.bmcs[name].faults += [("GET", "", BUSY), ("GET", "", "lost"), ("POST", "InsertMedia", BUSY), ("PATCH", "", "lost after"),
                                    ("POST", "Reset", "lost after")]
    world.machines[behind[0]].firmware = 2 * MINUTE

    def spoil(line, process, spoiled=[]):
        if not spoiled and re.match(r"[\d:]{8} AddonBinding/\S+@%s: " % cluster, line):
            here = world.platforms[cluster]
            here.slow, here.silent = MINUTE, {"certified-operators"}
            world.soon(2 * MINUTE, here.silent.clear)
            world.soon(MINUTE / 2, here.rest, MINUTE)
            spoiled.append(here)
    stage.apply(watch=spoil)
