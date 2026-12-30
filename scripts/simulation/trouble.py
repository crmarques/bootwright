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


def cuts(stage):
    """`apply` dies in each kind of unit, right after its start and once more some time later, and the next one goes on from there."""
    stage.prepare()
    dice, known, code = random.Random(4), collections.Counter(), -9

    def strike(line, process):
        found = re.match(r"[\d:]{8} (\w+/\S+): (?!Waiting|still)", line)
        kind = found and sort(stage, found[1])
        if not kind or known[kind] == 2 or process in struck:
            return
        known[kind] += 1
        struck.append(process)
        # Every second time the whole controller loses its power, and not only the program.
        everything = sum(known.values()) % 2 == 0

        def die():
            if process.poll() is not None:
                return
            victims = sorted(guard.below({process.pid})) if everything else []
            stage.world.say("--- %s dies in %s" % ("the controller" if everything else "`apply`", kind))
            for one in [process.pid, *victims]:
                with contextlib.suppress(ProcessLookupError):
                    os.kill(one, signal.SIGKILL)
        threading.Timer(dice.uniform(0, 4) if known[kind] == 1 else dice.uniform(5, 40), die).start()
    while code == -9:
        struck = []
        stage.apply(code=(0, -9), watch=strike)
        code = stage.code
    stage.world.say("--- it died in %s" % ", ".join(sorted(known)))
    stage.whole()


def room(more):
    """From now on, this is all that the controller can still store, in bytes."""
    seen = os.statvfs(STATE)
    box.do("mount", "-o", "remount,size=%d" % ((seen.f_blocks - seen.f_bfree) * seen.f_frsize + more), STATE)


def expect(stage, units):
    """`apply` ends with an error, and these units are the ones that it could not do."""
    said = stage.apply(code=1)
    found = {unit: code for code, unit in re.findall(r"^error (\S+): ([A-Z]\w+/[^\s:]+)", said, re.M)}
    stage.world.say("--- errors: %s" % ", ".join(sorted(set(found.values()))))
    if set(found) != set(units):
        raise Wrong("`apply` failed at %s and not at %s" % (sorted(found), sorted(units)))


def corners(stage):
    """People make mistakes and products make trouble. What a person must repair fails alone, and what passes by itself ends nothing."""
    world, inputs = stage.world, stage.inputs
    os.makedirs(STATE)
    box.do("mount", "-t", "tmpfs", "-o", "mode=755", "tmpfs", STATE)
    stage.prepare()
    controllers = {name: inputs.spec("BareMetalHost", inputs.spec("Machine", name)["hardware"]["hostRef"]) for name in world.bmcs}
    cluster = next(name for name, _ in inputs.all("KubernetesCluster") if inputs.members(name)[0] in controllers)
    storage = [one["machineRef"] for _, spec in inputs.all("StorageCluster") for one in spec["nodes"] if one["machineRef"] in controllers]

    # A wrong password for the hardware controllers of one provider, and one controller with a certificate of somebody else.
    provider = controllers[inputs.members(cluster)[0]]["providerRef"]
    login = inputs.spec("MachineProvider", provider)["defaults"]["bmc"]["credentialsRef"]
    behind = [name for name, one in controllers.items() if one["providerRef"] == provider]
    stage.secret(login, dict(inputs.secrets[login], password="wrong-password-1"))
    world.bmcs[storage[0]].show("somebody")
    expect(stage, ["Machine/" + name for name in [*behind, storage[0]]])
    stage.secret(login, inputs.secrets[login])
    world.bmcs[storage[0]].show()

    # The disk of the controller is full, some seconds after the start.
    def fill(line, process, started=[]):
        if not started and re.match(r"[\d:]{8} Machine/", line):
            started.append(world.soon(5, room, 0))
    stage.apply(code=1, watch=fill)
    room(1 << 32)

    # Hardware that is busy or breaks connections, a server that needs minutes to start, and a cluster in a bad hour.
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
    stage.whole()
