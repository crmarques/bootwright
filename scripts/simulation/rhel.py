"""Red Hat Enterprise Linux on the machines: its installer, the system that it leaves, and the Satellite.

The scripts of the Kickstart run for real, in the namespace of the machine. Between them, this does what the installer reads in
the other lines. The words of each program are those of `extensions/rhel/tests/running.py`.
"""

import ipaddress
import json
import os
import re
import subprocess
import time

import box
from machines import PLACES, systemd_run, tidy, words
from world import End, ceph

# The only real programs of an installed system, and those of the world. So what is not there is missed.
REAL = ["awk", "bash", "cat", "env", "getent", "grep", "mkdir", "mv", "openssl", "python3", "rm", "sed", "sh", "ssh-keygen", "timeout", "wipefs"]
PROGRAMS = ["blockdev", "clevis", "cryptsetup", "dnf", "firewall-cmd", "findmnt", "getenforce", "lsblk", "nmstatectl", "passwd", "restorecon",
            "rpm", "ss", "ssh", "sshd", "subscription-manager", "systemctl", "systemd-run", "timedatectl", "tuned-adm", "umount",
            "update-crypto-policies", "useradd"]
INSTALLER = ["blockdev", "clevis", "cryptsetup", "dmsetup", "dracut", "findmnt", "lsblk", "mount", "nmcli", "restorecon", "systemctl",
             "udevadm", "umount"]
MINIMAL = ["@^minimal-environment", "bash", "coreutils", "cryptsetup", "dnf", "rpm", "systemd", "util-linux"]
SUDO = r"""#!/bin/sh
[ "$1" = -n ] && shift
/usr/bin/grep -qsx "$LOGNAME ALL=(ALL) NOPASSWD: ALL" /etc/sudoers.d/* || { echo "sudo: a password is required" >&2; exit 1; }
[ "$1" = -- ] && shift
exec /usr/bin/env -i PATH="$PATH" HOME=/root LANG=C.UTF-8 "$@"
"""
RELEASE = 'NAME="Red Hat Enterprise Linux"\nID="rhel"\nVERSION_ID="%s"\n'


class System:
    """RHEL on the root disk of a machine. Calling it starts the system."""

    def __init__(self, machine, fqdn, version, packages, encrypted=True):
        self.machine, self.fqdn = machine, fqdn
        machine.world.state["hosts"][machine.name] = {
            "fqdn": fqdn, "address": "", "units": {}, "containers": [], "images": {}, "volumes": [], "ports": [22], "firewall": None, "kernel": {},
            "packages": dict.fromkeys(packages, "1.0-1.el9"), "enabled": ["sshd"], "active": [], "rules": [], "network": {}, "encrypted": encrypted,
            "tpm": encrypted, "repositories": [], "resting": []}
        for place in PLACES[:-2]:
            if place != "run":
                tidy(machine.folder / place)
        for place in "var/tmp", "var/lib", "var/log", "etc/sudoers.d", "etc/ssh/sshd_config.d", "etc/systemd/system", "root", "home":
            (machine.folder / place).mkdir(parents=True, exist_ok=True)
        for name, text in {
                "passwd": "root:x:0:0::/root:/bin/bash\n", "group": "root:x:0:\n", "nsswitch.conf": "passwd: files\ngroup: files\nhosts: files dns\n",
                "hosts": "127.0.0.1 localhost\n", "hostname": fqdn + "\n", "os-release": RELEASE % version,
                "rhsm/rhsm.conf": "[server]\nhostname = subscription.rhsm.redhat.com\n",
                "pki/ca-trust/extracted/pem/tls-ca-bundle.pem": machine.world.trust("internet")}.items():
            machine.write("etc/" + name, text)
        (machine.folder / "etc/localtime").symlink_to("../usr/share/zoneinfo/Etc/UTC")
        machine.system, machine.enters, machine.host_keys, machine.stopped = self, self.enters, self.host_keys, self.stop

    @property
    def state(self):
        return self.machine.world.hosts[self.machine.name]

    def account(self, name, key):
        self.machine.world.host = self.machine.name
        ceph.useradd(self.machine.world, "--create-home", name)
        self.machine.write("home/%s/.ssh/authorized_keys" % name, key + "\n", 0o600)

    def programs(self):
        tidy_programs(self.machine, REAL, PROGRAMS)
        self.machine.write("bin/sudo", SUDO, 0o755)

    def network(self, document):
        """The addresses of a document of `nmstate`."""
        self.state["network"] = document
        found = [one["ip"] for port in document["interfaces"] for one in port.get("ipv4", {}).get("address", [])]
        self.state["address"] = self.state["address"] or found[0]
        resolve(self.machine.folder, document.get("dns-resolver", {}).get("config", {}).get("server", []))
        return found

    def __call__(self, machine):
        for kind in "rsa", "ecdsa", "ed25519":  # `sshd-keygen` makes those that are missing
            if not (machine.folder / ("etc/ssh/ssh_host_%s_key" % kind)).exists():
                subprocess.run(["ssh-keygen", "-q", "-t", kind, "-N", "", "-C", "", "-f", machine.folder / ("etc/ssh/ssh_host_%s_key" % kind)], check=True)
        tidy(machine.folder / "run")
        (machine.folder / "run/systemd/system").mkdir(parents=True)
        machine.begin()
        with machine.world.lock:
            state = self.state
            state["active"] = [name for name in state["enabled"] if name != "tuned"] + [name for name in state["enabled"] if name == "tuned"]
            state["firewall"] = ceph_rules(machine) if "firewalld" in state["enabled"] else None
            state["running rules"] = list(state["rules"])
            state["containers"] += [dict(one, started=int(time.time())) for one in state["resting"]]
            state["resting"] = []
            state["units"].update({one["unit"]: "active" for one in state["containers"] if one["unit"]})
            machine.answer_at(*self.network(state["network"]))
        machine.world.settle()
        machine.world.say("%s runs its system" % machine.name)

    def stop(self):
        """Its containers come back with the next start, when a unit wants them."""
        state, world = self.state, self.machine.world
        state["resting"] += [one for one in state["containers"] if one["unit"]]
        state["containers"] = []
        for host, unit in list(world.units):
            if host == self.machine.name:
                process = world.units.pop((host, unit))
                process.kill()
                process.wait()
        world.settle()

    def host_keys(self):
        return [key for key in map(ceph.public_half, offered(self.machine)) if key]

    def enters(self, user, key_file, known, source=None):
        """Why a login is refused, in the words of `ssh`."""
        source = source or "192.0.2.10"
        if self.state["firewall"] is not None and not allowed(self.state["running rules"], source):
            return "ssh: connect to host %s port 22: Connection refused" % self.state["address"]
        if " ".join(known) not in self.host_keys():
            return "Host key verification failed."
        keys = [" ".join(line.split()[:2]) for line in self.machine.read("/home/%s/.ssh/authorized_keys" % user).splitlines()]
        if ceph.public_half(key_file) not in keys:
            return "%s@%s: Permission denied (publickey)." % (user, self.state["address"])
        return ""


def resolve(tree, servers):
    """What the network says about name servers."""
    (tree / "etc/resolv.conf").write_text("".join("nameserver %s\n" % server for server in servers))


def tidy_programs(machine, real, programs):
    folder = machine.folder / "bin"
    folder.mkdir(exist_ok=True)
    tidy(folder)
    for name in real:
        (folder / name).symlink_to("/usr/bin/" + name)
    machine.world.give(machine.name, *programs)


def ceph_rules(machine):
    return [line for line in machine.read("/etc/firewalld/policies/ceph-cluster.xml").splitlines() if line]


def allowed(rules, source):
    """The rich rules for SSH, by their priority."""
    if not any("reject" in rule for rule in rules):
        return True
    places = [re.search('source address="([^"]*)"', rule) for rule in rules if rule.endswith("accept")]
    return any(ipaddress.ip_address(source) in ipaddress.ip_network(place[1]) for place in places if place)


def offered(machine):
    """The host keys of `sshd`: those of its settings, or its usual ones."""
    texts = [machine.read("/etc/ssh/sshd_config.d/" + name) for name in ceph.listed(machine.folder / "etc/ssh/sshd_config.d")]
    named = re.findall(r"^HostKey (\S+)", "\n".join(texts), re.M)
    return [str(machine.folder) + path for path in named or ["/etc/ssh/ssh_host_%s_key" % kind for kind in ("rsa", "ecdsa", "ed25519")]]


# --- The installer --------------------------------------------------------------------------------------------------------------

class Broken(Exception):
    """The installer cannot go on."""


def sections(text):
    """The lines of the Kickstart, and each part between `%name` and `%end`."""
    lines, parts, open_part = [], [], None
    for line in text.splitlines():
        if open_part is None and line.startswith("%") and not line.startswith("%include"):
            open_part = [line, []]
        elif open_part and line == "%end":
            parts.append((open_part[0], "\n".join(open_part[1]) + "\n"))
            open_part = None
        elif open_part:
            open_part[1].append(line)
        else:
            lines.append(line)
    return lines, parts


def install(machine, medium):
    """The whole install. Only a hardware controller ends one that stopped, because its script holds the machine."""
    world, tree = machine.world, machine.folder / "installer"
    for place in [*PLACES, "var/tmp", "var/log"]:
        (tree / place).mkdir(parents=True, exist_ok=True)
    for place in "run", "tmp", "etc":
        tidy(tree / place)
    for name in "nsswitch.conf", "passwd", "group", "hosts", "hostname":
        (tree / "etc" / name).write_text({"nsswitch.conf": "hosts: files dns\npasswd: files\n", "hostname": "localhost\n"}.get(name, ""))
    tidy_programs(machine, REAL, INSTALLER)
    world.state["hosts"][machine.name] = {"address": "", "fqdn": "", "firewall": None, "encrypted": False, "tpm": False, "volumes": [], "units": {}}
    for place in "sys", "dev", "proc":
        (tree / place).mkdir(exist_ok=True)
        if not os.listdir(tree / place):
            box.do("mount", "--rbind", machine.folder / place, tree / place)
    machine.system, machine.enters, machine.stopped = None, None, lambda: None
    machine.begin(tree)
    lines, parts = sections(medium["kickstart"])

    def script(name):
        for number, (head, text) in enumerate(parts):
            if head.split()[0] == name:
                (tree / "tmp" / ("ks-script-%d" % number)).write_text(text)
                with open(tree / "tmp" / ("ks-script-%d.log" % number), "w") as log:
                    done = subprocess.run(machine.enter("/bin/sh", "/tmp/ks-script-%d" % number), stdin=subprocess.DEVNULL, stdout=log, stderr=log)
                if done.returncode:
                    raise Broken("%s ended with %d: %s" % (name, done.returncode, (tree / "tmp" / ("ks-script-%d.log" % number)).read_text()[-2000:]))
    try:
        script("%pre")
        lines = [more for line in lines for more in (included(tree, line) if line.startswith("%include") else [line]) if more.strip()]
        found = {line.split()[0]: line for line in lines if not line.startswith("#")}
        register(machine, tree, words(found["rhsm"]))
        divide(machine, found)
        packages = [name for head, text in parts if head.startswith("%packages") for name in text.splitlines() if name]
        system = System(machine, words(found["network"])["hostname"], medium["version"], MINIMAL + packages, "encrypted" in words(found["autopart"]))
        mount_system(machine)
        script("%pre-install")
        set_up(system, lines, found)
        script("%post")
    except Broken as broken:
        if machine.on:
            world.say("The install of %s stops: %s" % (machine.name, broken))
            (tree / "tmp/anaconda.log").write_text("00:00:00,000 ERR anaconda: %s\n" % broken)
            try:
                script("%onerror")
            except Broken:
                pass
        return
    system.programs()
    world.say("%s is installed" % machine.name)
    if "poweroff" in found:
        world.soon(0, machine.power_off)
    else:
        world.wrong("the answers for %s do not turn it off" % machine.name)


def included(tree, line):
    path = tree / line.split()[1].lstrip("/")
    if not path.exists():
        raise Broken("%s is not there" % line)
    return path.read_text().splitlines()


def register(machine, tree, options):
    """The Satellite takes a host once, with the right organization and key."""
    world, given = machine.world, {name: value.strip('"') for name, value in options.items()}
    answers = tree / "var/log/rhsm/rhsm.log"
    answers.parent.mkdir(parents=True, exist_ok=True)
    problem = ""
    if (given["organization"], given["activation-key"]) != world.satellite["login"]:
        problem = "HTTP error (404 - Not Found): Couldn't find activation key"
    elif machine.uuid in world.satellite["systems"]:
        problem = "HTTP error (422 - Unprocessable Entity): the DMI UUID of this host (%s) matches other registered hosts" % machine.uuid
    if json.loads((tree / "run/rhsm.json").read_text()).get("server.prefix") != "/rhsm":
        problem = "HTTP error (404 - Not Found): no such path"
    if problem:
        answers.write_text(problem + "\n")
        (tree / "tmp/anaconda.log").write_text("00:00:00,000 ERR RegistrationError: it failed\n")
        raise Broken(problem)
    world.satellite["systems"][machine.uuid] = machine.name


def divide(machine, found):
    """Only the disk that the answers name, and only when `clearpart` allows it."""
    link, root = words(found["ignoredisk"])["only-use"], words(found["clearpart"])
    name = os.path.basename(os.readlink(machine.folder / "dev" / link))
    if root["drives"] != link or "all" not in root:
        machine.world.wrong("%s: the installer clears `%s` and uses `%s`" % (machine.name, root["drives"], link))
    if name != "sda":
        machine.world.wrong("%s: the installer takes the disk `%s`" % (machine.name, name))
    machine.divide(name, 3)


def mount_system(machine):
    """The new system as the scripts see it: a tree with what a program needs, and `/boot` as a mount of its own."""
    steps = ["mkdir -p /mnt/sysimage", "mount -t tmpfs -o mode=755 tmpfs /mnt/sysimage"]
    for place in "bin", "sbin", "lib", "lib64":
        steps.append("ln -s usr/%s /mnt/sysimage/%s" % (place, place))
    for place in "etc", "root", "home", "var", "boot", "tmp":
        steps += ["mkdir /mnt/sysimage/" + place, "mount --bind %s/%s /mnt/sysimage/%s" % (machine.folder, place, place)]
    for place in "/usr", "/proc", "/sys", "/dev", "/mnt/world", "/run":
        steps += ["mkdir -p /mnt/sysimage" + place, "mount --rbind %s /mnt/sysimage%s" % (place, place)]
    box.do("nsenter", "--target", machine.first.pid, "--mount", "/bin/sh", "-ec", "\n".join(steps))


def set_up(system, lines, found):
    """What the other lines say about the new system."""
    machine, state = system.machine, system.state
    user = words(found["user"])
    key = re.search(r'^sshkey --username=(\S+) "(.*)"$', "\n".join(lines), re.M)
    if user["name"] != key[1]:
        machine.world.wrong("%s: the login key is not for the account" % machine.name)
    with machine.world.lock:
        system.account(user["name"], key[2])
    services = words(found["services"])
    state["enabled"] = services["enabled"].strip('"').split(",")
    network = words(found["network"])
    top = network.get("interfacename", network["device"])
    address = {"ip": network["ip"], "prefix-length": sum(bin(int(part)).count("1") for part in network["netmask"].split("."))}
    state["network"] = {"dns-resolver": {"config": {"server": network["nameserver"].split(",")}}, "interfaces": [
        {"name": top, "type": "vlan" if "vlanid" in network else "bond", "ipv4": {"address": [address]}}]}
    state["address"] = network["ip"]
    machine.write("etc/vconsole.conf", 'KEYMAP="%s"\n' % words(found["keyboard"])["vckeymap"].strip('"'))
    zone = found["timezone"].split()[1].strip('"')
    os.unlink(machine.folder / "etc/localtime")
    (machine.folder / "etc/localtime").symlink_to("../usr/share/zoneinfo/" + zone)
    servers = [words(line)["ntp-server"].strip('"') for line in lines if line.startswith("timesource")]
    machine.write("etc/chrony.conf", "".join("server %s iburst\n" % server for server in servers))
    host = words(found["rhsm"])["server-hostname"].strip('"')
    machine.write("etc/rhsm/rhsm.conf", "[server]\nhostname = %s\n" % host)
    machine.write("etc/pki/consumer/cert.pem", "a certificate\n")
    machine.write("etc/shadow", "root:!locked::0:99999:7:::\n" if "--lock" in found["rootpw"] else "root:$6$open::0:99999:7:::\n")
    state["selinux"] = "Enforcing" if "--enforcing" in found.get("selinux", "") else "Permissive"


# --- Programs ------------------------------------------------------------------------------------------------------------------

def systemctl(world, action, *rest):
    machine, state = world.machines[world.host], world.here
    names = [name.removesuffix(".service") for name in rest if not name.startswith("-")]
    if action == "--no-block":
        world.soon(0.5, machine.power_off if rest[0] == "poweroff" else machine.restart)
    elif action == "is-active" and not rest[-1].startswith("ceph-"):
        there = names[0] in state["active"]
        raise End(0 if there else 3, "" if "--quiet" in rest else "active\n" if there else "inactive\n")
    elif action == "is-enabled":
        there = names[0] in state["enabled"]
        raise End(0 if there else 1, "" if "--quiet" in rest else "enabled\n" if there else "disabled\n")
    elif action == "enable":
        missing = [name for name in names if name not in state["packages"] and name not in ("sshd", "chronyd", "firewalld")]
        if missing:
            raise End(1, err="Failed to enable unit: Unit file %s.service does not exist." % missing[0])
        state["enabled"] += [name for name in names if name not in state["enabled"]]
        state["active"] += [name for name in names if "--now" in rest and name not in state["active"]]
    elif action == "disable" and not rest[0].startswith("ceph-"):
        state["enabled"] = [name for name in state["enabled"] if name not in names]
        state["active"] = [name for name in state["active"] if name not in names or "--now" not in rest]
    elif action == "start" and names == ["rhsm"]:
        return
    else:
        return ceph.systemctl(world, action, *rest)


def nmcli(world, *arguments):
    """The profiles that the installer wrote. The one with an address brings it up."""
    machine = world.machines[world.host]
    folder = machine.folder / "installer/run/NetworkManager/system-connections"
    if arguments[:2] == ("connection", "load"):
        return
    for name in ceph.listed(folder):
        text = (folder / name).read_text()
        address = re.search(r"^address1=([0-9.]+)/", text, re.M)
        if arguments[-1] in text and address:
            resolve(machine.folder / "installer", re.search(r"^dns=(.*)", text, re.M)[1].strip(";").split(";"))
            machine.answer_at(address[1])


def nmstatectl(world, action, *rest):
    machine, state = world.machines[world.host], world.here
    if action == "rollback":
        raise End(1, err="there is no checkpoint")
    if action == "apply":
        with open(world.path(rest[-1])) as stream:
            state["waiting network"] = json.load(stream)
        machine.answer_at(*[one["ip"] for port in state["waiting network"]["interfaces"] for one in port.get("ipv4", {}).get("address", [])])
        raise End(0, "", "[INFO] Created checkpoint /org/freedesktop/NetworkManager/Checkpoint/7")
    if action == "commit":
        if rest[0][-1] != "7" or not state.get("waiting network"):
            raise End(1, err="no such checkpoint")
        machine.system.network(state.pop("waiting network"))
        return
    return json.dumps(state["network"])


def subscription_manager(world, action, *rest):
    machine, state = world.machines[world.host], world.here
    systems, consumer = world.satellite["systems"], "/etc/pki/consumer/cert.pem"
    if action in ("identity", "refresh", "unregister") and not (world.read(consumer) and machine.uuid in systems):
        raise End(1, err="This system is not yet registered.")
    if action == "identity":
        return "system identity: %s\nname: %s\norg name: Example\norg ID: %s\nenvironment name: Library/rhel-9\n" % (
            machine.uuid, state["fqdn"], world.satellite["login"][0])
    if action == "repos" and rest[0] == "--list-enabled":
        return "".join("Repo ID:   %s\n" % name for name in state["repositories"])
    if action == "repos":
        state["repositories"] += [one.partition("=")[2] for one in rest if one.partition("=")[2] not in state["repositories"]]
    if action == "release" and rest[0] == "--list":
        return "Available Releases\n9.7\n9.8\n9\n"
    if action == "unregister":
        world.effect("subscription-manager unregister")
        del systems[machine.uuid]
        world.remove(consumer)


def firewall_cmd(world, *arguments):
    state, permanent = world.here, arguments[0] == "--permanent"
    if state["firewall"] is None:
        raise End(252, err="FirewallD is not running")
    rule = arguments[-1].partition("=")[2]
    if arguments[-1] == "--list-rich-rules":
        return "".join(one + "\n" for one in state["rules" if permanent else "running rules"])
    if permanent and len(arguments) == 2 and arguments[1].startswith("--add-rich-rule="):
        state["rules"].append(rule)
        return "success\n"
    if permanent and len(arguments) == 2 and arguments[1].startswith("--remove-rich-rule="):
        state["rules"].remove(rule)
        return "success\n"
    if arguments == ("--reload",):
        state["running rules"] = list(state["rules"])
    return ceph.firewall_cmd(world, *arguments)


def dnf(world, *arguments):
    return None if "upgrade" in arguments else ceph.dnf(world, *arguments)


def rpm(world, *arguments):
    if "--whatprovides" in arguments:
        raise End(0 if arguments[-1] in world.here["packages"] else 1)
    return ceph.rpm(world, *arguments)


def sshd(world, *_):
    machine = world.machines[world.host]
    texts = [world.read("/etc/ssh/sshd_config.d/" + name) for name in ceph.listed(world.path("/etc/ssh/sshd_config.d"))]
    said = dict(line.lower().split()[:2] for text in texts for line in text.splitlines() if len(line.split()) == 2 and "HostKey" not in line)
    usual = {"passwordauthentication": "yes", "kbdinteractiveauthentication": "yes", "permitrootlogin": "prohibit-password"}
    keys = [path.removeprefix(str(machine.folder)) for path in offered(machine)]
    return "port 22\n" + "".join("hostkey %s\n" % path for path in keys) + "".join("%s %s\n" % one for one in {**usual, **said}.items())


def tuned_adm(world, action, *rest):
    """The list needs no daemon."""
    state = world.here
    if action == "list":
        return "Available profiles:\n- balanced  - General non-specialized tuned profile\n- throughput-performance  - Broadly applicable tuning\n"
    if "tuned" not in state["active"]:
        raise End(1, err="Cannot talk to TuneD daemon via DBus. Is TuneD daemon running?")
    if action == "active":
        name = state.get("profile", "balanced")
        raise End(0 if name else 1, "Current active profile: %s\n" % name if name else "No current active profile.\n")
    if action in ("profile", "off"):
        state["profile"] = rest[0] if action == "profile" else ""


def findmnt(world, *_):
    return "/dev/mapper/rhel-root\n"


def lsblk(world, *arguments):
    """What carries the root file system. Everything else is the answer for Ceph."""
    if "NAME,TYPE,FSTYPE" not in arguments:
        return ceph.lsblk(world, *arguments)
    machine, encrypted = world.machines[world.host], world.here["encrypted"]
    luks = " crypto_LUKS" if encrypted and machine.signed("sda3") else ""
    rows = ["/dev/mapper/rhel-root lvm xfs"] + (["/dev/mapper/luks-1 crypt LVM2_member"] if encrypted else [])
    return "".join(row + "\n" for row in rows + ["/dev/sda3 part" + luks, "/dev/sda disk"])


def clevis(world, _, action, *rest):
    if action == "bind":
        world.here.update(tpm=True, passphrase=world.given())
    if action == "pass":
        return "slot-key"
    if action == "list" and world.here["tpm"]:
        return "1: tpm2 '{\"hash\":\"sha256\"}'\n"


def cryptsetup(world, action, *rest):
    machine = world.machines[world.host]
    if action == "isLuks":
        raise End(0 if machine.signed(os.path.basename(rest[0])) else 1)
    if action == "open" and world.given() != "slot-key":
        raise End(2, err="No key available with this passphrase.")
    if action in ("open", "erase"):
        return
    return ceph.cryptsetup(world, action, *rest)


def mount(world, *arguments):
    """A look at a partition of an earlier try: only `/boot` can be read."""
    machine, mark = world.machines[world.host], world.read("/boot/bootwright-owner.json")
    if not machine.signed(os.path.basename(arguments[-2])) or not arguments[-2].endswith("sda2") or not mark:
        raise End(32, err="mount: wrong fs type")
    (machine.folder / "installer" / arguments[-1].lstrip("/") / "bootwright-owner.json").write_text(mark)


def umount(world, place):
    path = world.machines[world.host].folder / "installer" / place.lstrip("/") / "bootwright-owner.json"
    path.unlink(missing_ok=True)


ceph.PROGRAMS.update({
    "blockdev": lambda world, action, path: "%d\n" % os.stat(world.path(path)).st_size if action == "--getsize64" else None,
    "clevis": clevis, "cryptsetup": cryptsetup, "dmsetup": lambda *_: None, "dnf": dnf, "dracut": lambda *_: None, "findmnt": findmnt,
    "firewall-cmd": firewall_cmd, "getenforce": lambda world: world.here.get("selinux", "Enforcing") + "\n", "lsblk": lsblk, "mount": mount,
    "nmcli": nmcli, "nmstatectl": nmstatectl, "rpm": rpm, "sshd": sshd,
    "passwd": lambda world, *_: "root %s 2026-01-01 0 99999 7 -1\n" % ("LK" if ":!" in world.read("/etc/shadow") else "PS"),
    "subscription-manager": subscription_manager, "systemctl": systemctl, "systemd-run": systemd_run, "tuned-adm": tuned_adm,
    "udevadm": lambda *_: None, "umount": umount, "update-crypto-policies": lambda *_: "DEFAULT\n"})


def satellite(world, inputs):
    """The server that the installer asks, and the systems that it knows."""
    spec = next(spec for _, spec in inputs.all("MachineOS"))["config"]["subscription"]
    name = spec["satellite"]["hostname"]
    world.satellite = {"systems": {}, "login": (inputs.secrets[spec["organizationRef"]]["token"], inputs.secrets[spec["activationKeyRef"]]["token"])}

    def answer(_, method, path, __):
        return (200, {}, b"{}") if (method, path) == ("GET", "/rhsm/status") else (404, {}, b"")
    world.listen(world.outside(name), 443, answer, *world.certificate(spec["satellite"]["trustBundleRef"], name))
    world.media["rhel"] = install


def arbiter(world, inputs):
    """The machines that others installed, with the accounts that the input names."""
    from machines import Machine
    for name, spec in inputs.all("Machine"):
        if "provided" in spec["os"] and "ssh" in spec.get("access", {}):
            machine = Machine(world, name, inputs)
            system = System(machine, inputs.fqdn(name), "9.8", MINIMAL + ["tuned", "nmstate", "python3", "sudo", "openssh-server"])
            address, servers = spec["network"]["contacts"][0]["address"], [one["address"] for _, one in inputs.all("DNSServer")]
            system.state.update(
                enabled=["sshd", "chronyd", "firewalld"], selinux="Enforcing", address=address,
                network={"dns-resolver": {"config": {"server": servers}}, "interfaces": [{"name": "eth0", "ipv4": {"address": [{"ip": address}]}}]})
            with world.lock:
                system.account(spec["access"]["ssh"]["user"], "")
            machine.write("etc/sudoers.d/account", "%s ALL=(ALL) NOPASSWD: ALL\n" % spec["access"]["ssh"]["user"], 0o440)
            machine.divide("sda", 3)
            system.programs()
            machine.power_on()
