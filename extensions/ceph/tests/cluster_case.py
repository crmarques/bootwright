"""A world for a test: hosts in namespaces of this machine, with the programs of `cluster_fake.py`.

The way there is the real one of `bootwright.ssh`: only the program `ssh` is replaced. A host has no network, only
its own addresses. What the module sends there runs for real, against the files and the programs of that host.
"""

import concurrent.futures
import copy
import difflib
import inspect
import io
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest

import cluster_fake as fake
import cluster_input as given
from bootwright import ssh, wait
from bootwright.call import Failure, Stopped

from StorageCluster import main

SPACE = ["unshare", "--map-root-user", "--mount", "--uts", "--net", "--propagation", "private"]
POSSIBLE = subprocess.run([*SPACE, "true"], capture_output=True).returncode == 0
REAL = ["sh", "python3", "env", "timeout", "wipefs", "ssh-keygen", "openssl"]  # the only real programs of a host
AT_FIRST = ["dnf", "firewall-cmd", "restorecon", "rpm", "ss", "ssh", "sshd", "systemctl", "systemd-run",
            "timedatectl", "useradd"]
OFF = "the power is off"
SSH = r"""#!/bin/sh
# `ssh -F <config> <host> <command>`
while read -r name value; do [ "$name" != IdentityFile ] || world=${value%/key}; done <"$2"
if [ -e "$world/$3/off" ]; then echo "ssh: connect to host $3 port 22: No route to host" >&2; exit 255; fi
read -r pid <"$world/$3/pid"
exec nsenter --target "$pid" --user --mount --uts --net --preserve-credentials --wd=/ \
    env -i PATH="$world/$3/bin" HOME=/root LANG=C.UTF-8 /bin/sh -c "$4"
"""
MACHINE = r"""
for place in null zero urandom; do mount --bind /dev/$place dev/$place; done
for place in etc root run home sys dev var/lib var/log; do mount --rbind $place /$place; done
mount --bind fips /proc/sys/crypto/fips_enabled
hostname "$(cat name)"
ip link set lo up
for address in $(cat addresses); do ip address add $address dev lo; done
if [ -e gateway ]; then /usr/bin/python3 -ISB gateway "$PWD/bin/gateway" >/dev/null 2>&1 & fi
echo ready
read end
[ -z "$!" ] || kill $!
"""
# Runs on a member before the function: each file that this writes counts as an effect, and a file that plays a disk
# has the number of its name.
HOOK = "import fcntl, os, sys, types\n" + inspect.getsource(fake.power) + r"""
def _number(file, real=os.fstat):
    name = os.readlink("/proc/self/fd/%d" % file)
    try:
        with open("/sys/class/block/%s/dev" % name.partition("/dev/")[2]) as stream:
            return types.SimpleNamespace(st_rdev=os.makedev(*map(int, stream.read().split(":"))))
    except (OSError, ValueError):
        return real(file)
os.fstat = _number
def _watch():
    world, host = os.environ["PATH"].rsplit("/", 2)[:2]
    busy = []
    def seen(event, arguments):
        writes = event in ("os.rename", "os.remove", "os.mkdir") or event == "open" and arguments[2] & 3
        if writes and not busy and str(arguments[0]).startswith(("/etc/", "/home/", "/var/")):
            busy.append(True)
            if not power(world, "%s: %s %s" % (host, event, arguments[0])):
                os.killpg(0, 9)
            busy.pop()
    sys.addaudithook(seen)
_watch()
"""


class Hosts:
    """The hosts of an input. `read`, `create`, `remove` and `apply` do what the core does with the record."""

    def __init__(self, cleanup, objects, functions=(main,), source=None, **state):
        self.folder = pathlib.Path(tempfile.mkdtemp(prefix="ceph-world-"))
        cleanup(shutil.rmtree, self.folder)
        self.cleanup, self.objects, self.functions, self.record, self.calls = cleanup, objects, functions, {}, []
        self.tried = bool(source)  # whether there was a `create` before
        self.secrets = given.secrets()
        (self.folder / "program").write_text(fake.CLIENT)
        (self.folder / "program").chmod(0o755)
        for name in "cut", "effects":
            (self.folder / name).write_text("")
        names = sorted(name.split("/")[1] for name in objects if name.startswith("Machine/"))
        if source:
            with source.world:
                trees = [source.folder / name for name in names]
                subprocess.run(["cp", "--archive", "--sparse=always", *trees, self.folder], check=True)
                state = copy.deepcopy(source.world.state)
            self.record = dict(source.record)
        else:
            state = {"hosts": {name: self.host(name) for name in names}, "clusters": {}, "faults": {},
                     "registry": {image: "%064x" % number for number, image in enumerate(given.images(objects), 1)},
                     "login": ["robot", given.PASSWORDS["robot"]], "licence": False, "template": fake.TEMPLATE,
                     "own": [given.text("tls.crt"), given.text("tls.key")], **state}
        self.world = fake.World(self.folder, state)
        cleanup(self.world.end)
        for name in names:
            self.start(name)

    # --- The machines ---

    def host(self, name):
        """The files of a machine after its installation, and the rest of its state."""
        machine, tree = self.objects["Machine/" + name], self.folder / name
        spec, facts = machine["spec"], machine["facts"]
        others = [one["facts"] for key, one in self.objects.items() if key.startswith("Machine/")]
        files = {
            "etc/hosts": "".join("%s %s\n" % (one["address"], one["fqdn"]) for one in others),
            "etc/nsswitch.conf": "hosts: files\npasswd: files\n", "etc/passwd": "root:x:0:0::/root:/bin/bash\n",
            "etc/group": "root:x:0:\n", "etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem": given.text("ca.crt"),
            # The only key that `sshd` offers, and the other one that every RHEL makes at its first start.
            "etc/ssh/ssh_host_ecdsa_key": given.text("host"), "etc/ssh/ssh_host_ed25519_key": given.text("old"),
            "etc/ssh/ssh_host_ed25519_key.pub": given.text("old.pub"),
            "name": facts["fqdn"], "addresses": " ".join(one + "/32" for one in given.addresses(spec)),
            "dev/null": "", "dev/zero": "", "dev/urandom": "", "sys/class/net/lo/address": "00:00:00:00:00:00\n"}
        cluster = self.objects["StorageCluster/ceph"]["spec"]
        files["fips"] = "%d\n" % ("security" in cluster)
        if "oidc" in cluster["config"].get("dashboard", {}):
            files["gateway"] = pathlib.Path(fake.__file__).read_text()
        root = {"serialNumber": "ROOT-" + name, "sizeBytes": 1 << 30}
        for place in "dev/disk/by-id", "sys/dev/block":
            (tree / place).mkdir(parents=True)
        for number, disk in enumerate([root] + spec.get("hardware", {}).get("dataDisks", [])):
            path = given.link(disk) if "wwn" in disk else ""
            node = "nvme0n1" if "nvme" in path else "sd" + "abcdef"[number]
            block = "sys/class/block/%s/" % node
            files.update({block + "size": "%d\n" % (disk["sizeBytes"] // 512), block + "dev": "240:%d\n" % number})
            (tree / block / "holders").mkdir(parents=True)
            (tree / "dev" / node).touch()
            os.truncate(tree / "dev" / node, 8 << 20)
            (tree / "sys/dev/block" / ("240:%d" % number)).symlink_to("../../class/block/" + node)
            self.serial_number(name, node, disk["serialNumber"])
            if path:
                (tree / path[1:]).symlink_to("../../" + node)
        for nic in self.objects.get("BareMetalHost/" + name, {"spec": {"nics": []}})["spec"]["nics"]:
            files["sys/class/net/%s/address" % nic["name"]] = nic["macAddress"] + "\n"
            files["sys/class/net/%s/device/driver/name" % nic["name"]] = ""
        for path, text in files.items():
            (tree / path).parent.mkdir(parents=True, exist_ok=True)
            (tree / path).write_text(text)
        for path in (tree / "etc/ssh").glob("*_key"):
            path.chmod(0o600)
        for place in "bin", "root", "run", "home", "var/lib", "var/log":
            (tree / place).mkdir(parents=True, exist_ok=True)
        for tool in AT_FIRST + ["gateway"]:
            (tree / "bin" / tool).symlink_to("../../program")
        for tool in REAL:
            (tree / "bin" / tool).symlink_to(shutil.which(tool))
        firewall = True
        if "install" in spec["os"]:
            system = self.objects["MachineOS/" + spec["os"]["install"]["osRef"]]["spec"]
            firewall = system["security"]["firewall"]["enabled"]
        return {"fqdn": facts["fqdn"], "address": facts["address"], "units": {}, "containers": [], "images": {},
                "volumes": [], "packages": {}, "ports": [22], "firewall": [] if firewall else None, "kernel": {}}

    def serial_number(self, name, node, text):
        """What the kernel shows: a line for an NVMe disk, else a page that has a head of four bytes."""
        folder = self.folder / name / "sys/class/block" / node / "device"
        folder.mkdir(exist_ok=True)
        if node.startswith("nvme"):
            (folder / "serial").write_text(text + "\n")
        else:
            (folder / "vpd_pg80").write_bytes(b"\0\x80\0" + bytes([len(text) + 2]) + b"  " + text.encode())

    def disk(self, name, serial):
        """The file that plays the disk with this serial number, whatever its name is now."""
        pages = (self.folder / name / "sys/class/block").glob("*/device/*")
        node = next(page for page in pages if page.read_bytes().strip().endswith(serial.encode())).parent.parent.name
        return self.folder / name / "dev" / node

    def start(self, name):
        """The namespaces of a machine live as long as this program, which waits for its input to end."""
        machine = subprocess.Popen([*SPACE, "sh", "-c", MACHINE], cwd=self.folder / name, stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.cleanup(machine.communicate)
        if machine.stdout.readline() != b"ready\n":
            raise RuntimeError(machine.stderr.read().decode())
        (self.folder / name / "pid").write_text(str(machine.pid))

    @property
    def cluster(self):
        return next(iter(self.world.clusters.values()))

    # --- The core ---

    def call(self, operation, record):
        login = {"address": "192.0.2.1", "user": "root", "keyFile": str(self.folder / "key"),
                 "hostKey": given.text("host.pub")}
        hosts = {name.split("/")[1]: login for name in self.objects if name.startswith("Machine/")}
        call = given.call_for(operation, self.objects, hosts, record=record, secrets=self.secrets)
        self.cleanup(call._folder.cleanup)
        # Like the launcher: the first module that has the function, and then those that it extends.
        call.functions = [getattr(module, operation) for module in self.functions if hasattr(module, operation)]
        self.calls.append(call)
        return call

    def read(self):
        return self.call("read", dict(self.record)).inherited()

    def read_after(self, change):
        """What `read` gives when somebody changed the cluster, and no manager puts it right."""
        with self.world as world:
            world.faults["manager-stands"] = True
            change(world, self.cluster)
        return self.read()

    def create(self, before=lambda text: None):
        """`before` gets each step before the module does it."""
        self.tried = True
        call = self.call("create", {name: value for name, value in self.record.items() if name == "clusterID"})
        self.record, keep, step = dict(call.record), call.keep, call.step

        def kept(**outputs):
            if not fake.power(str(self.folder), "keep " + " ".join(outputs)):
                raise Stopped(OFF)
            keep(**outputs)
            self.record.update(outputs)
        call.keep, call.step = kept, lambda text: (before(text), step(text))
        call.inherited()

    def remove(self):
        self.call("remove", dict(self.record)).inherited()
        self.record = {name: value for name, value in self.record.items() if name == "clusterID"}

    def apply(self):
        """Builds what does not stand yet. What an earlier try left goes first, also when `read` finds nothing."""
        found = self.read()
        if found.name == "present" and not self.changed(found):
            return found
        if self.tried:
            self.remove()
        self.create()
        found = self.read()
        if found.name == "present" and self.changed(found):
            raise AssertionError("It is not as declared: %s" % self.changed(found))
        return found

    def changed(self, found):
        """The real values that are not those of the input. The core compares them after `present` (CALLS-4)."""
        real = found.outputs["declared"]
        return {path.split(".", 2)[2]: real.get(path) for path, value in given.declared(self.objects).items()
                if real.get(path) != value}

    # --- What happened ---

    def interrupt(self, operation, before):
        """Runs an operation until the power goes, before one of its effects: a number, or a part of its text."""
        (self.folder / "cut").write_text(str(len(self.effects()) + before) if isinstance(before, int) else before)
        try:
            operation()
        except Stopped:
            self.world.kill()
            (self.folder / "cut").write_text("")
            (self.folder / "off").unlink()
            return
        raise AssertionError("The power did not go before `%s`." % before)

    def leave(self, operation, at):
        """Runs an operation until somebody ends the controller. Then a unit hangs at this effect, and works on."""
        self.world.faults["hangs at"] = at
        try:
            operation()
        except Stopped:
            (self.folder / "left").unlink()
            return
        raise AssertionError("Nothing hangs at `%s`." % at)

    def effects(self):
        return (self.folder / "effects").read_text().splitlines()

    def said(self, program):
        """The arguments of each call of a program."""
        return [line[2:] for line in self.world.calls if line[1] == program]

    def commands(self):
        """The commands of Ceph."""
        return [" ".join(line[line.index("--") + 1:]) for line in self.said("cephadm") if "shell" in line]

    def after_restart(self, name):
        """What the files of a host set in its kernel for the daemons of Ceph. The last file counts."""
        found = {}
        for path in sorted((self.folder / name).glob("etc/sysctl.d/*.conf")):
            found.update(line.split(" = ") for line in path.read_text().splitlines() if line[0] != "#")
        # Nothing needs the third one, `net.ipv4.ip_forward`.
        return {key: found.get(key) for key in ("fs.aio-max-nr", "net.ipv4.ip_nonlocal_bind")}

    def picture(self):
        """What there is, without what differs from one build to the next."""
        found = {}
        for path in sorted(self.folder.glob("*/*/**/*")):
            place = str(path.relative_to(self.folder))
            if place.split("/")[1] in ("etc", "home", "var") and path.is_file() and not path.is_symlink():
                if "/sysctl.d/90-ceph-" not in place and not place.endswith(fake.LOG):
                    found[place] = path.read_text()
        for name, host in self.world.hosts.items():
            found[name] = {"images": host["images"], "packages": host["packages"], "firewall": host["firewall"],
                           "units": sorted(host["units"]), "volumes": [one["disk"] for one in host["volumes"]],
                           "containers": sorted(one["name"] for one in host["containers"]),
                           "kernel": self.after_restart(name)}
        changing = "arguments", "gid", "osds", "sleeps", "version"
        for name, one in self.world.clusters.items():
            found[name] = {key: value for key, value in one.items() if key not in changing}
        text = json.dumps(found, indent=1).replace(self.record.get("clusterID", "none"), "FSID")
        text = re.sub(r"(ceph-\d\d[.-])[0-9a-f]{6}\b", r"\1ID", re.sub(r"(osd[.-])\d", r"\1N", text))
        return json.dumps(json.loads(text), indent=1, sort_keys=True).splitlines()


def write(path, text):
    def change(hosts):
        (hosts.folder / path).parent.mkdir(parents=True, exist_ok=True)
        (hosts.folder / path).write_text(text)
    return change


def differences(wanted, found):
    return "\n".join(list(difflib.unified_diff(wanted, found, lineterm="", n=0))[:30])


@unittest.skipUnless(POSSIBLE, "a normal account cannot make a namespace on this host, so there are no machines")
class Case(unittest.TestCase):
    """Waits are short, and a cluster that a test begins with is built only once for all tests of a class."""

    @classmethod
    def setUpClass(cls):
        cls.whole, cls.building = {}, threading.Lock()
        given.made()  # two cases at the same time would make two pairs of keys
        folder = pathlib.Path(tempfile.mkdtemp(prefix="ceph-ssh-"))
        cls.addClassCleanup(shutil.rmtree, folder)
        (folder / "ssh").write_text(SSH)
        (folder / "ssh").chmod(0o755)
        sources, execute, until = ssh.sources, ssh.Host._execute, wait.until

        def with_hook(name):
            found = sources(name)
            found["bootwright"] += HOOK
            return {name: text.replace("\nPAUSE = 5\n", "\nPAUSE = 0.01\n") for name, text in found.items()}

        def while_power(host, *arguments, **options):
            """When the power goes, or a unit hangs for `leave`, the controller ends too."""
            world = pathlib.Path(host.login["keyFile"]).parent

            def check():
                if (world / "off").exists() or (world / "left").exists():
                    raise Stopped(OFF)
            try:
                check()
                return execute(host, *arguments, **options)
            finally:
                check()

        def soon(call, what, look, limit=None, passes=(), code="calls.time-limit", **_):
            """Gives up when several looks in a row say the same, and not after a time: the machine can be slow."""
            seen = []

            def once():
                try:
                    return look()
                except (wait.NotYet, *passes) as error:
                    seen.append(str(error))
                    if len(seen) > 8 and len(set(seen[-8:])) == 1:
                        raise Failure(code, "Not true: %s. Last seen: %s." % (what, error)) from None
                    raise
            return until(call, what, once, limit=60, every=0.01, passes=passes, code=code)
        for place, name, value in (
                (ssh, "SSH", str(folder / "ssh")), (ssh, "PAUSES", (0.01,)), (ssh, "EVERY", 0.1), (ssh, "LOST", 0),
                (ssh, "sources", with_hook), (ssh.Host, "_execute", while_power), (wait, "until", soon),
                (main, "pause", lambda seconds: None), (sys, "stderr", Log())):
            cls.addClassCleanup(setattr, place, name, getattr(place, name))
            setattr(place, name, value)

    def hosts(self, objects=None, **more):
        return Hosts(self.addCleanup, objects or given.small(given.platform()), **more)

    def standing(self, change=given.small, stretch=False, **more):
        """A copy of a cluster that nothing disturbed. The first case builds it, and the others wait for that."""
        key = change.__name__, stretch
        with self.building:
            if key not in self.whole:
                whole = Hosts(self.addClassCleanup, change(given.platform(stretch)), **more)
                found = whole.apply()
                self.assertEqual(("present", ""), (found.name, found.reason))
                self.whole[key] = whole
        return self.hosts(self.whole[key].objects, source=self.whole[key])

    def together(self, function, cases):
        """Tries all cases at the same time. The function gives what must be true, as arguments of `assertEqual`."""
        with concurrent.futures.ThreadPoolExecutor(16) as pool:
            for case, found in zip(cases, pool.map(function, cases)):
                with self.subTest(case=case):
                    self.assertEqual(*found)

    def fails(self, code, function, *arguments):
        with self.assertRaises(Failure) as raised:
            function(*arguments)
        self.assertEqual(code, raised.exception.code, "%s %s" % (raised.exception, raised.exception.detail))
        return raised.exception.message


class Log(io.StringIO):
    """The log of all threads."""

    def __init__(self):
        super().__init__()
        self.own = threading.Lock()

    def write(self, text):
        with self.own:
            return super().write(text)
