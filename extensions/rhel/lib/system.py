"""What runs on the installed system, as root. Bootwright sends it over SSH, and nothing of it stays there."""

import ipaddress
import json
import os
import re
import tempfile
import urllib.parse

from bootwright import run
from bootwright.call import Failure
from lib import installer, nmstate

MARK = "/etc/bootwright/owner.json"
CONSUMER = "/etc/pki/consumer/cert.pem"
REJECT = 'rule priority="-100" service name="ssh" reject'
OWN_RULE = re.compile(r'rule priority="-200" family="ipv[46]" source address="[^"]*" service name="ssh" accept')


def look():
    """What `read` needs: whose system it is, and its real settings."""
    text = installer.read(MARK)
    return {"mark": json.loads(text)["owner"] if text else None, "bootID": boot(), "settings": settings()}


def boot():
    return installer.read("/proc/sys/kernel/random/boot_id")


def settings():
    release, locale, console = (values(path) for path in ("/etc/os-release", "/etc/locale.conf", "/etc/vconsole.conf"))
    zone = os.readlink("/etc/localtime").split("/zoneinfo/")[-1] if os.path.islink("/etc/localtime") else "UTC"
    server = re.search(r"^\s*hostname\s*=\s*(\S+)", installer.read("/etc/rhsm/rhsm.conf"), re.M)
    return {"version": release.get("VERSION_ID"), "language": locale.get("LANG"),
            "formats": locale.get("LC_TIME", locale.get("LANG")), "keyboard": console.get("KEYMAP"), "timezone": zone,
            "fips": installer.read("/proc/sys/crypto/fips_enabled") == "1",
            "firewall": said("systemctl", "is-active", "firewalld") == "active",
            "satellite": server and server[1].replace("not-satellite:", "")}


def values(path):
    """The lines `NAME=value` of a file."""
    return {name.strip(): value.strip().strip("\"'") for name, found, value in (
        line.partition("=") for line in installer.lines(path)) if found and not name.startswith("#")}


def said(*argv):
    """What a program prints, whatever its exit code is."""
    return run.command(argv, check=False).out.strip()


def asking(function, *arguments):
    """Calls a function of the installer. Its refusal is a failure here."""
    try:
        return function(*arguments)
    except installer.Stop as stop:
        raise Failure(stop.code, stop.message) from None


def prove_machine(uuid, nics, mark):
    """That this is the declared machine and not the system of somebody else (OS-94)."""
    asking(installer.prove_machine, {"uuid": uuid, "nics": nics})
    found = look()["mark"]
    if found not in (None, mark):
        raise Failure("safety.foreign", "The system on this machine belongs to somebody else: `%s`." % found)


def view():
    """The content view of the registration, or an empty text."""
    found = re.search(r"^environment name:\s*(.+)$", said("subscription-manager", "identity"), re.M)
    return found[1] if found else ""


# --- What `create` sets ---------------------------------------------------------------------------------------------

def apply_network(state):
    """Applies the document and gives the checkpoint. NetworkManager goes back by itself when nobody commits it."""
    # One that an earlier call left open would block a new one.
    run.command(["nmstatectl", "rollback"], check=False)
    with tempfile.NamedTemporaryFile("w", suffix=".json") as file:
        json.dump(state, file)
        file.flush()
        done = run.command(["nmstatectl", "apply", "--no-commit", "--timeout=180", file.name])
    found = re.findall(r"/org/freedesktop/NetworkManager/Checkpoint/\d+", done.err + done.out)
    if not found:
        raise Failure("build.failed", "`nmstatectl` names no checkpoint, so the network cannot be kept.")
    return found[-1]


def commit_network(checkpoint):
    run.command(["nmstatectl", "commit", checkpoint])


def register(proxy, repositories):
    """The proxy, and the repositories beside those of the activation key (RHEL-79)."""
    run.command(["subscription-manager", "config", *proxy_options(proxy)])
    run.command(["subscription-manager", "refresh"])
    if repositories:
        run.command(["subscription-manager", "repos"] + ["--enable=" + name for name in repositories])


def proxy_options(proxy):
    where = urllib.parse.urlsplit(proxy)
    return ["--server.proxy_scheme=http", "--server.proxy_hostname=%s" % (where.hostname or ""),
            "--server.proxy_port=%s" % ((where.port or 3128) if proxy else "")]


def limit_ssh(sources):
    """Accepts SSH from the sources and from the present connection, and rejects the rest (RHEL-5)."""
    wanted = accepting(dict.fromkeys([client()] + sources)) + [REJECT]
    permanent = ["firewall-cmd", "--permanent"]
    present = run.command(permanent + ["--list-rich-rules"]).out.splitlines()
    for rule in wanted:
        if rule not in present:
            run.command(permanent + ["--add-rich-rule=" + rule])
    for rule in present:
        if OWN_RULE.fullmatch(rule) and rule not in wanted:
            run.command(permanent + ["--remove-rich-rule=" + rule])
    run.command(["firewall-cmd", "--reload"])


def accepting(sources):
    return ['rule priority="-200" family="ipv%d" source address="%s" service name="ssh" accept' % (
        ipaddress.ip_network(source).version, source) for source in sources]


def client():
    """The address from which this connection comes. `sudo` drops the variable, so a process above it says it."""
    process = os.getppid()
    while process > 1:
        with open("/proc/%d/environ" % process, "rb") as stream:
            found = re.search(rb"(?:^|\0)SSH_CONNECTION=([0-9a-fA-F.:]+) ", stream.read())
        if found:
            return found[1].decode("ascii")
        process = int(re.search(r"^PPid:\s*(\d+)", installer.read("/proc/%d/status" % process), re.M)[1])
    raise Failure("build.failed", "The system does not say from which address Bootwright comes, so SSH is not limited.")


def set_release(version):
    """The minor release, when the Satellite offers it. Else the content view alone decides (RHEL-58)."""
    offered = version in said("subscription-manager", "release", "--list").split()
    run.command(["subscription-manager", "release", "--set=" + version if offered else "--unset"])
    return offered


def update():
    # The usual place is in memory, and dracut writes whole boot images there.
    run.command(["dnf", "-y", "upgrade", "--refresh"], env={"TMPDIR": "/var/tmp"})


def set_units(enabled, disabled):
    """The installer did it already. But its add-ons come later, and a package of the update can bring a preset."""
    run.command(["systemctl", "enable", *enabled])
    for name in disabled:
        # `disable` fails for a unit that does not exist, and that one is off.
        if said("systemctl", "is-enabled", name).startswith("enabled"):
            run.command(["systemctl", "disable", name])


# --- The proof (OS-45, RHEL-13) -------------------------------------------------------------------------------------

def differences(want):
    """Each difference between the declared and the real system, as part of a sentence."""
    real, found = settings(), []

    def same(what, value, declared):
        if value != declared:
            found.append("%s is `%s` instead of `%s`" % (what, value, declared))

    for name, declared in want["settings"].items():
        same("`%s`" % name, real[name], declared)
    same("the host name", installer.read("/proc/sys/kernel/hostname"), want["fqdn"])
    same("SELinux", said("getenforce"), "Enforcing")
    if want["settings"]["fips"]:
        same("the crypto policy", said("update-crypto-policies", "--show"), "FIPS")
    running = json.loads(run.command(["nmstatectl", "show", "--json"], quiet=True).out)
    found += nmstate.differences(want["network"], running)
    found += disk_differences(want["rootDisk"], want["encrypted"])
    found += login_differences(want["sources"])
    if want["servers"]:
        lines = [line.split() for line in installer.lines("/etc/chrony.conf")]
        real_servers = sorted(line[1] for line in lines if line[0] in ("server", "pool"))
        same("the list of time servers", real_servers, sorted(want["servers"]))
    for name in want["packages"]:
        if not installed(name):
            found.append("the package `%s` is missing" % name)
    for name in want["enabled"]:
        if said("systemctl", "is-enabled", name) not in ("enabled", "static", "alias", "indirect", "generated"):
            found.append("the unit `%s` is not enabled" % name)
    for name in want["disabled"]:
        if said("systemctl", "is-enabled", name).startswith("enabled") or said("systemctl", "is-active", name) == "active":
            found.append("the unit `%s` is not disabled" % name)
    found += registration_differences(want["organization"], want["repositories"])
    return found


def disk_differences(root, encrypted):
    disks, devices = asking(installer.below, "/")
    if len(disks) != 1 or not installer.same(asking(installer.describe, os.path.basename(disks[0])), root):
        yield "the system does not run from the disk that the installer took"
    slots = [said("clevis", "luks", "list", "-d", device) for device in devices] if encrypted else []
    if encrypted and not any(re.search(r"^\d+: tpm2 ", slot, re.M) for slot in slots):
        yield "the TPM does not open the root disk"


def login_differences(sources):
    """That the key is the only way in (OS-26), and only from the sources (OS-9)."""
    effective = said("sshd", "-T").splitlines()
    for line in ("passwordauthentication no", "kbdinteractiveauthentication no", "permitrootlogin no"):
        if line not in effective:
            yield "SSH does not have the setting `%s`" % line
    if said("passwd", "--status", "root").split()[1:2] not in (["L"], ["LK"]):
        yield "the account `root` is not locked"
    active = said("firewall-cmd", "--list-rich-rules").splitlines() if sources else []
    for rule in accepting(sources) + ([REJECT] if sources else []):
        if rule not in active:
            yield "the firewall lacks the rule `%s`" % rule


def installed(name):
    if not name.startswith("@"):
        return run.command(["rpm", "--quiet", "-q", "--whatprovides", name], check=False).code == 0
    group = name.lstrip("@^")
    return re.search(r"^\s*(.* \(%s\)|%s( \(.*\))?)\s*$" % (re.escape(group), re.escape(group)),
                     said("dnf", "--cacheonly", "group", "list", "hidden", "installed", "ids"), re.M)


def registration_differences(organization, repositories):
    """`identity` asks the Satellite. The name of the organization is a secret, so no message has it."""
    shown = run.command(["subscription-manager", "identity"], check=False, quiet=True)
    if shown.code != 0:
        yield "the Satellite does not know this system"
    elif organization not in re.findall(r"^org ID:\s*(\S+)", shown.out, re.M):
        yield "the system is registered in another organization"
    shown = said("subscription-manager", "repos", "--list-enabled") if repositories else ""
    enabled = re.findall(r"^Repo ID:\s*(\S+)", shown, re.M)
    for name in repositories:
        if name not in enabled:
            yield "the repository `%s` is not enabled" % name


def finish(mark, key):
    """From here on this is no disk of an earlier try, but a finished system (DISKS-16). An installer reads the file in
    `/boot` without the log of its file system. So the new text goes into the same blocks, with blanks up to the old size."""
    text = json.dumps({"installed": key}).encode("ascii")
    try:
        with open(installer.MARK, "r+b") as stream:
            size = len(stream.read())
            stream.seek(0)
            stream.write(text.ljust(size - 1) + b"\n")
            stream.flush()
            os.fsync(stream.fileno())
    except FileNotFoundError:
        raise Failure("os.not-proved", "The system lacks `%s`, which its installer left there." % installer.MARK) from None
    installer.write(MARK, json.dumps({"owner": mark}) + "\n", 0o644)
    os.sync()


# --- Removal --------------------------------------------------------------------------------------------------------

def prove_root(root):
    """The name of the disk below `/`, when it is the one that the record names."""
    disks, _ = asking(installer.below, "/")
    if len(disks) != 1 or not installer.same(asking(installer.describe, os.path.basename(disks[0])), root):
        raise Failure("safety.identity", "The system runs from %s, and the record names another root disk." % (
            ", ".join(disks) or "no disk"))
    return os.path.basename(disks[0])


def not_blank(declared):
    """The declared data disks that still hold something, with the reason. One that is gone is no matter here."""
    found = [disk for disk in asking(installer.scan) if any(installer.fits(disk, one) for one in declared)]
    return [installer.shown(disk, reason) for disk in found for reason in [asking(installer.content, disk)] if reason]


def unregister():
    """What counts is that no identity is left. The Satellite can have forgotten the system before (RHEL-81). Without
    its registration the system is not complete, so its owner mark goes at once (OS-98)."""
    if os.path.exists(CONSUMER):
        done = run.command(["subscription-manager", "unregister"], check=False)
        if os.path.exists(CONSUMER):
            raise Failure("rhel.unregister", "The system keeps its registration on the Satellite: %s" % (
                (done.err.strip() or done.out.strip() or "no message").splitlines()[-1]))
    if os.path.exists(MARK):
        os.unlink(MARK)
        os.sync()


def clear(root):
    """Takes every signature off the root disk, below the running system. Its programs still work: the file system itself
    is not touched."""
    disk = {"name": prove_root(root)}
    # A file system writes its signature again when it is unmounted later.
    for place in ("/boot/efi", "/boot"):
        if os.path.ismount(place):
            run.command(["umount", place])
    for device in asking(installer.below, "/")[1]:
        # 1 says that it is no LUKS device: a former try cleared it already.
        if run.command(["cryptsetup", "isLuks", device], check=False).code != 1:
            run.command(["cryptsetup", "erase", "--batch-mode", device])
    paths = ["/dev/" + name for name in reversed(installer.nodes(disk))]
    for path in paths:
        run.command(["wipefs", "--all", "--force", path])
    os.sync()
    for path in paths:
        if run.command(["wipefs", "--no-act", "--noheadings", "--output", "TYPE", path]).out.strip():
            raise Failure("build.failed", "`wipefs` left a signature on `%s`." % path)
