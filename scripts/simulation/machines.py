"""The physical machines: their hardware as files, the firmware, and the controller that turns them on and off.

What runs on a machine is a namespace of its own. Its folders `/etc`, `/dev`, `/sys` and so on are the files that this makes,
and its first process lives as long as the machine is on. Each address of it is there only so long.
"""

import base64
import contextlib
import json
import os
import re
import shutil
import signal
import subprocess
import threading
import time
import urllib.error
import uuid

import box
from world import End, fake, fetch

redfish = fake("extensions/redfish", "fake")
NONE = {"BootSourceOverrideEnabled": "Disabled", "BootSourceOverrideTarget": "None"}
FIRMWARE = 1  # seconds from `On` until the firmware reads the boot choice. Real servers need minutes
PLACES = ["etc", "root", "run", "home", "boot", "tmp", "var", "sys", "dev"]
ROOT_BYTES = 480103981056
# The first process. Python gets `hook/`, because no file can play a disk or a frozen file system alone.
FIRST = r"""
set -e
cd "$1"
for place in etc root run home boot tmp var sys dev; do mount --rbind $place /$place; done
mount --bind proc/boot_id /proc/sys/kernel/random/boot_id
mount --bind proc/fips /proc/sys/crypto/fips_enabled
mount --bind proc/swaps /proc/swaps
mount -t overlay overlay -o lowerdir=/mnt/bootwright/scripts/simulation/hook:$2 $2
hostname "$(cat etc/hostname)"
echo ready
exec sleep infinity
"""
SITE = "/usr/lib/python%d.%d/site-packages" % __import__("sys").version_info[:2]


class Computer:
    """What can be turned on. Then its firmware starts a medium when somebody chose it, and else what the root disk holds."""

    def __init__(self, world, name):
        self.world, self.name, self.on, self.life, self.firmware = world, name, False, None, FIRMWARE
        self.system = None  # what the root disk starts: a function that gets this computer
        self.runs = None  # the cluster that it is a node of now
        self.addresses = []

    def choice(self):
        """The medium that starts instead of the disk, as such a function."""

    def hold(self, system):
        """An installer wrote this system on the root disk."""
        self.system = system

    def answer_at(self, *addresses):
        """From now on it is there, at these addresses."""
        box.address("add", *addresses)
        self.addresses += [one for one in addresses if one not in self.addresses]

    def power_on(self):
        if self.on:
            return
        self.on, life = True, threading.Event()
        self.life = life

        def start():
            if life.wait(self.firmware):
                return
            medium = self.choice()
            run = medium or self.system
            self.world.say("%s starts %s" % (self.name, "the medium" if medium else "its disk" if run else "nothing: no system"))
            if run:
                try:
                    run(self)
                except urllib.error.HTTPError as error:  # nobody publishes the medium any more
                    self.world.say("%s stands still, because it cannot read the medium: %s" % (self.name, error))
                except Exception as error:
                    if not life.is_set():
                        self.world.wrong("%s: %r" % (self.name, error))
        threading.Thread(target=start, daemon=True).start()

    def power_off(self):
        if self.on:
            self.life.set()
            with self.world.lock:
                self.on = False
                self.stopped()
                self.end()
            self.world.say("%s is off" % self.name)

    def stopped(self):
        """What a kind of computer does before its processes end."""

    def end(self):
        """The power goes: every process ends at once, and nobody answers any more."""
        box.address("del", *self.addresses)
        self.addresses, self.runs = [], None

    def shut_down(self):
        """Its own system turns it off."""
        self.power_off()

    def restart(self):
        self.power_off()
        self.world.soon(1, self.power_on)


class Machine(Computer):
    """One physical machine."""

    def __init__(self, world, name, inputs):
        super().__init__(world, name)
        self.inputs, self.folder = inputs, box.WORLD / name
        self.spec = inputs.spec("Machine", name)
        self.host = inputs.spec("BareMetalHost", self.spec["hardware"]["hostRef"]) if "hostRef" in self.spec.get("hardware", {}) else {}
        self.uuid, self.first = str(uuid.uuid5(uuid.NAMESPACE_DNS, name)), None
        self.enters, self.host_keys = None, list  # why a login over SSH is refused, or nothing when nobody listens
        self.nics, self.disks = [nic["macAddress"] for nic in self.host.get("nics", [])], []
        self.hardware()
        world.machines[name] = self

    # The hardware.

    def write(self, path, content, mode=0o644):
        file = self.folder / path.lstrip("/")
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_bytes(content if isinstance(content, bytes) else content.encode())
        file.chmod(mode)

    def read(self, path):
        return self.world.read(path, self.name)

    def hardware(self):
        for place in [*PLACES, "sys/class/net", "sys/class/block", "sys/dev/block", "dev/disk/by-id", "dev/shm", "dev/pts", "var/tmp", "var/lib", "var/log",
                      "run/systemd/system"]:
            (self.folder / place).mkdir(parents=True, exist_ok=True)
        for name in "null", "zero", "urandom", "random", "full", "tty":
            self.write("dev/" + name, "")
            box.do("mount", "--bind", "/dev/" + name, self.folder / "dev" / name)
        (self.folder / "dev/fd").symlink_to("/proc/self/fd")
        self.write("sys/class/dmi/id/product_uuid", self.uuid.upper() + "\n")
        self.write("sys/class/tpm/tpm0/tpm_version_major", "2\n")
        for name in "dev/tpmrm0", "dev/console", "proc/swaps":
            self.write(name, "")
        self.write("proc/fips", "0\n")
        # Everything that this machine stores goes through one encrypted device.
        number = os.stat(box.WORLD).st_dev
        self.write("sys/dev/block/%d:%d/dm/uuid" % (os.major(number), os.minor(number)), "CRYPT-LUKS2-0000-luks\n")
        for nic in self.host.get("nics", []):
            self.write("sys/class/net/%s/address" % nic["name"], nic["macAddress"] + "\n")
            self.write("sys/class/net/%s/type" % nic["name"], "1\n")
            self.write("sys/bus/drivers/ice/module", "")
            (self.folder / "sys/class/net" / nic["name"] / "device").mkdir()
            (self.folder / "sys/class/net" / nic["name"] / "device/driver").symlink_to("../../../../bus/drivers/ice")
        declared = self.spec.get("hardware", {})
        root = {"serialNumber": self.name.upper() + "-ROOT", "sizeBytes": ROOT_BYTES,
                "wwn": "0x5000c5%010x" % (int(self.uuid[:8], 16)), **declared.get("rootDisk", {})}
        for number, disk in enumerate([root, *declared.get("dataDisks", [])]):
            self.disk("sd" + chr(ord("a") + number), number, disk)

    def disk(self, name, number, disk):
        """A file with holes that has the declared size."""
        block = "sys/class/block/%s/" % name
        for path, text in {"size": "%d" % (disk["sizeBytes"] // 512), "dev": "240:%d" % (16 * number), "removable": "0", "ro": "0", "hidden": "0",
                           "device/model": "EXAMPLE SSD", "device/wwid": disk.get("wwn", "").replace("0x", "naa.")}.items():
            self.write(block + path, text + "\n")
        (self.folder / block / "holders").mkdir()
        (self.folder / "sys/dev/block" / ("240:%d" % (16 * number))).symlink_to("../../class/block/" + name)
        self.blank("dev/" + name, disk["sizeBytes"])
        if disk.get("wwn"):
            (self.folder / "dev/disk/by-id" / ("wwn-" + disk["wwn"])).symlink_to("../../" + name)
        self.disks.append({"name": name, "number": number, **disk})
        self.label(self.disks[-1])

    def label(self, disk):
        serial = disk["serialNumber"].encode()
        self.write("sys/class/block/%s/device/vpd_pg80" % disk["name"], b"\0\x80" + len(serial).to_bytes(2, "big") + serial)

    def blank(self, path, size):
        with open(self.folder / path, "wb") as stream:
            stream.truncate(size)

    def divide(self, name, count):
        """New partitions, each with a real signature."""
        number = next(disk["number"] for disk in self.disks if disk["name"] == name)
        for part in range(1, count + 1):
            block = "sys/class/block/%s/%s%d/" % (name, name, part)
            self.write(block + "partition", "%d\n" % part)
            self.write(block + "dev", "240:%d\n" % (16 * number + part))
            (self.folder / block / "holders").mkdir(exist_ok=True)
            if not os.path.lexists(self.folder / "sys/class/block" / (name + str(part))):
                (self.folder / "sys/class/block" / (name + str(part))).symlink_to("%s/%s%d" % (name, name, part))
            self.blank("dev/%s%d" % (name, part), 1 << 30)
            self.sign(name + str(part))
        self.sign(name)

    def sign(self, name):
        subprocess.run(["mkswap", str(self.folder / "dev" / name)], check=True, capture_output=True)

    @property
    def system(self):
        """The root disk starts nothing any more once somebody cleared it."""
        return self.held if self.signed("sda") else None

    @system.setter
    def system(self, system):
        self.held = system

    def hold(self, system):
        super().hold(system)
        self.sign("sda")

    def erase(self):
        """Nothing is on its disks any more."""
        self.power_off()
        block = self.folder / "sys/class/block"
        for disk in self.disks:
            for part in block.glob(disk["name"] + "[0-9]*"):
                (self.folder / "dev" / part.name).unlink()
                part.unlink()
                shutil.rmtree(block / disk["name"] / part.name)
            self.blank("dev/" + disk["name"], disk["sizeBytes"])
        for volume in block.glob("dm-*"):
            shutil.rmtree(volume)
        for holder in block.glob("*/holders/*"):
            holder.unlink()

    def burn(self):
        """It is lost, and a new one takes its place, with the same address of its controller. Gives the numbers on its parts by the old ones. The
        data disks keep theirs: a finished storage cluster names them (extensions/ceph/README.md, "Replace a host")."""
        self.erase()
        root, others = self.disks[0], {}
        others[root["serialNumber"]] = root["serialNumber"] = root["serialNumber"].partition("-NEW")[0] + "-NEW%d" % time.monotonic()
        self.label(root)
        for nic in self.host.get("nics", []):
            old = nic["macAddress"]
            others[old] = nic["macAddress"] = "%02x%s" % (int(old[:2], 16) + 4 | 2, old[2:])
            self.write("sys/class/net/%s/address" % nic["name"], nic["macAddress"] + "\n")
        self.nics = [nic["macAddress"] for nic in self.host.get("nics", [])]
        self.uuid = str(uuid.uuid4())
        self.write("sys/class/dmi/id/product_uuid", self.uuid.upper() + "\n")
        return others

    def signed(self, name):
        path = self.folder / "dev" / name
        return path.exists() and bool(subprocess.run(["wipefs", "--no-act", "--noheadings", path], capture_output=True).stdout.strip())

    # What runs on it.

    def enter(self, *command, environment=(), **more):
        """A command in the namespace of what runs now."""
        return ["nsenter", "--target", str(self.first.pid), "--mount", "--uts", "--wd=/", "env", "-i", "PATH=" + str(self.folder / "bin"), "HOME=/root",
                "LANG=C.UTF-8", *environment, *command]

    def begin(self, tree=None):
        """The first process, with the files of `tree` in place of those of the machine."""
        self.write("proc/boot_id", str(uuid.uuid4()) + "\n")
        self.first = subprocess.Popen(["unshare", "--mount", "--uts", "--propagation", "private", "sh", "-c", FIRST, "sh", str(tree or self.folder), SITE],
                                      stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        if self.first.stdout.readline() != b"ready\n":
            raise RuntimeError("%s does not start: %s" % (self.name, self.first.stderr.read().decode()))

    def inside(self):
        """Every process of what runs now."""
        space, found = os.readlink("/proc/%d/ns/mnt" % self.first.pid), []
        for pid in filter(str.isdigit, os.listdir("/proc")):
            with contextlib.suppress(OSError):
                if os.readlink("/proc/%s/ns/mnt" % pid) == space:
                    found.append(int(pid))
        return found

    def end(self):
        super().end()
        if self.first and self.first.poll() is None:
            for _ in range(3):
                for pid in self.inside() if self.first.poll() is None else []:
                    if pid != self.first.pid:
                        with contextlib.suppress(ProcessLookupError):
                            os.kill(pid, signal.SIGKILL)
            self.first.kill()
            self.first.wait()
        self.first = None


class Bmc(redfish.FakeBmc):
    """A hardware controller, as the tests of `redfish` know it, with one of these machines behind it."""

    def __init__(self, world, machine):
        self.world, self.machine, self.address, self.kind = world, machine, None, ""
        machine.choice = self.choice
        super().__init__(redfish.Clock())
        self.power_delay, self.eject_delay, self.fetch_delay = 1, 1, 1
        self.show()
        threading.Thread(target=self.live, daemon=True).start()

    def show(self, authority=None):
        """It answers for the machine as that is now, with a certificate of this authority, or of the one that the input trusts."""
        self.uuid = self.machine.uuid
        self.ports = {str(number): {"MACAddress": address.upper()} for number, address in enumerate(self.machine.nics, 1)}
        world, provider, at = self.world, self.machine.inputs.spec("MachineProvider", self.machine.host["providerRef"]), self.name
        world.listen(world.names.get(at) or world.outside(at), 443, lambda handler, *request: self.answer(*request[:2], handler.headers, request[2]),
                     *world.certificate(authority or provider["defaults"]["bmc"]["tls"]["trustBundleRef"], at))

    def hide(self):
        """It has no power."""
        self.world.close(self.world.names[self.name], 443)

    @property
    def name(self):
        return self.machine.host["bmc"]["address"].split("/")[2]

    def live(self):
        while True:
            time.sleep(0.5)
            with self.lock:
                self.settle()

    @property
    def power(self):
        return "On" if self.machine.on else "Off"

    @power.setter
    def power(self, goal):
        if "machine" in self.__dict__ and goal != self.power:
            threading.Thread(target=self.machine.power_on if goal == "On" else self.machine.power_off, daemon=True).start()

    def choice(self):
        """Every start reads the boot choice anew, and `Once` counts only once."""
        with self.lock:
            target, self.boot = self.boot["BootSourceOverrideTarget"], dict(NONE)
            self.version += 1
            if target != "Cd":
                return None
            if not self.image:
                self.world.wrong("%s starts from an empty drive" % self.machine.name)
                return None
            return self.medium

    def medium(self, machine):
        """What the medium does. Its first bytes say it."""
        with fetch(self.address) as answer:
            content = json.loads(answer.read())
        self.world.media[content["kind"]](machine, content)

    def insert(self, sent):
        """The controller looks once whether the file is there."""
        try:
            fetch(sent["Image"], Range="bytes=0-0").close()
        except OSError as error:
            self.world.say("%s cannot fetch the medium: %s" % (self.machine.name, error))
            self.failed_fetches = 1
        if not self.image:
            self.address = sent["Image"]
        return super().insert(sent)

    def system(self):
        machine = self.machine
        drives = ["/redfish/v1/Chassis/1/Drives/Disk%d" % number for number in range(len(machine.disks))]
        self.more = {redfish.SYSTEM + "/Storages": {"Members": [{"@odata.id": redfish.SYSTEM + "/Storages/1"}]},
                     redfish.SYSTEM + "/Storages/1": {"Drives": [{"@odata.id": path} for path in drives]},
                     # An iBMC leaves the WWN out, and rounds the size.
                     **{path: {"Name": path.rpartition("/")[2], "SerialNumber": one["serialNumber"], "MediaType": "SSD",
                               "CapacityBytes": one["sizeBytes"] // 10 ** 9 * 10 ** 9, "Status": {"State": "Enabled"}}
                        for path, one in zip(drives, machine.disks)}}
        return dict(super().system(), SerialNumber=machine.name.upper(), Storages={"@odata.id": redfish.SYSTEM + "/Storages"})


def rack(world, inputs):
    """Every machine that has a hardware controller, switched off."""
    world.media, world.bmcs = {}, {}
    for name, spec in inputs.all("Machine"):
        if "hostRef" in spec.get("hardware", {}):
            world.bmcs[name] = Bmc(world, Machine(world, name, inputs))


# Programs that every machine has.

def systemd_run(world, *arguments):
    """It does not wait. What it starts is no child of the caller, and does not end with it or its connection."""
    name, command = arguments[arguments.index("--unit") + 1], arguments[arguments.index("/usr/bin/python3"):]
    machine, folder = world.machines.get(world.host), command[-1]
    space = machine.enter() if machine else ["env", "PATH=/usr/sbin:/usr/bin"]
    with open((str(machine.folder) if machine else "") + folder + "/output", "w") as output:
        world.units[world.host, name + ".service"] = subprocess.Popen(
            [*space, *command], stdin=subprocess.DEVNULL, stdout=output, stderr=output, start_new_session=True)


def login(world, config):
    """Whether `ssh` of the controller may enter: gives the process whose namespaces are the machine, its folder and the user."""
    with open(config) as stream:
        said = dict(line.split(None, 1) for line in stream.read().splitlines() if len(line.split(None, 1)) == 2)
    said = {name: value.strip() for name, value in said.items()}
    address, user = said["HostName"], said["User"]
    machine = next((one for one in world.machines.values() if address in one.addresses and one.first), None)
    if not machine or not machine.enters:
        raise End(255, err="ssh: connect to host %s port 22: %s" % (address, "Connection refused" if machine else "No route to host"))
    with open(said["UserKnownHostsFile"]) as stream:
        known = stream.read().split()[1:3]
    refusal = machine.enters(user, said["IdentityFile"], known)
    if refusal:
        raise End(255, err=refusal)
    return "%d %s %s %s\n" % (machine.first.pid, machine.folder, user, address)


def keyscan(world, *arguments):
    machine = next((one for one in world.machines.values() if arguments[-1] in one.addresses), None)
    return "".join("%s %s\n" % (arguments[-1], key) for key in machine.host_keys()) if machine else ""


def basic(user, password):
    return "Basic " + base64.b64encode(("%s:%s" % (user, password)).encode()).decode()


def tidy(folder):
    """Empties a folder that others have mounted."""
    for name in os.listdir(folder):
        path = os.path.join(folder, name)
        shutil.rmtree(path) if os.path.isdir(path) and not os.path.islink(path) else os.unlink(path)


def words(text):
    """The options `--name=value` of a line of the answers for an installer."""
    return dict(re.findall(r'--([a-z0-9-]+)(?:=("[^"]*"|\S+))?', text))
