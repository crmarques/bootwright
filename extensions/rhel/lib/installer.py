"""What runs inside the installer of RHEL, where nobody can log in. The Kickstart carries this file as it is (RHEL-61).

The installer has few programs and only the standard library. Every value comes from `data.json`. No line may begin with
a percent sign, because that ends a script of the Kickstart. On the installed system `system` uses the same functions
to find machine and disks.
"""

import concurrent.futures
import contextlib
import email.utils
import fcntl
import glob
import json
import os
import re
import ssl
import subprocess
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request
import uuid

SYS, PROC, DEV, LOGS = "/sys", "/proc", "/dev", "/tmp"
ROOT = ""  # the system of the installer itself
RUN = "/run/bootwright"
PROFILES = "/run/NetworkManager/system-connections"
SYSTEM = "/mnt/sysimage"  # where the installed system is mounted
AUTHORITY = "/etc/rhsm/ca/satellite-ca.pem"
MARK = "/boot/bootwright-owner.json"  # whose install wrote the disk, and with which host key it ended
FREEZE, THAW = 0xC0045877, 0xC0045878  # FIFREEZE and FITHAW of `linux/fs.h`
PAUSE, HOLD = 5, 60
# Of a report: characters of its query, of one line of a log in it, and of the reason. What is longer is left out as a
# whole and never cut, because one half of a secret value looks like no secret (OS-90).
QUERY, LINE, REASON = 6000, 2000, 4500
LEFT_OUT = "(left out: this line can name a secret)"
USB_LINK = ("cdc_ether", "cdc_eem", "cdc_ncm", "rndis_host")  # the internal link to the hardware controller
SHOWN = ("name", "model", "serialNumber", "wwn", "sizeBytes")
MIB, GIB = 1 << 20, 1 << 30
LABEL = 128 * MIB  # the room that a storage product uses for one copy of its label
COPIES = (1, 10, 100, 1000)  # GiB: where BlueStore keeps the copies
REFUSALS = "/var/log/rhsm/rhsm.log"  # what the Satellite answered. Other lines of it hold the activation key
# These are in the log of every good install too: the boot medium has no packages.
HARMLESS = re.compile(r"'anaconda'|\bCDROM/|\[\.\]treeinfo")


class Stop(Exception):
    """The install must not go on. `disks` are the ones that did not fit, with the reason."""

    def __init__(self, code, message, disks=()):
        super().__init__(message)
        self.code, self.message, self.disks = code, message, disks


def main(part):
    with open(RUN + "/data.json", encoding="utf-8") as stream:
        data = json.load(stream)
    try:
        {"pre": before, "pre-install": divided, "post": after, "on-error": failed}[part](data)
        return 0
    except Stop as stop:
        reason = stop
    except Exception as error:
        traceback.print_exc()
        reason = Stop("rhel.installer", "The part `%s` of the install met an unexpected error: %s: %s" % (
            part, type(error).__name__, error))
    stopped(data, reason)
    hold(data, reason)
    return 1


# --- The parts ----------------------------------------------------------------------------------------------------

def before(data):
    """Nothing is written to a disk until the disk lines exist, and they are the last act."""
    network_up(data["network"], data["nics"])
    report(data, "started", tries=60)
    prove_machine(data)
    prove_names(data)
    if data["encryption"]:
        prove_tpm()
    root, cleared = choose(data, scan(data["virtual"]))
    refuse_second_start(data, root)
    link = name_of(root)
    report(data, "proved", **{key: root[key] for key in ("serialNumber", "wwn", "sizeBytes") if root[key]})
    write(RUN + "/root", root["path"])

    write(RUN + "/partitions.ks", partitions(data))
    write(RUN + "/rhsm.ks", registration(data))
    prepare_registration(data)
    prove_time(data)
    clear_all(cleared)
    write(RUN + "/disk.ks", "ignoredisk --only-use=%s\nclearpart --all --initlabel --drives=%s\n" % (link, link))


def divided(data):
    leave_mark(data)
    for name in ("rhsm.ks", "partitions.ks"):
        os.unlink(os.path.join(RUN, name))
    report(data, "installing")


def after(data):
    report(data, "configuring")
    if data["encryption"]:
        bind_to_tpm(data)
    host_key(data)
    login(data)
    write(SYSTEM + AUTHORITY, data["satellite"]["authority"], 0o644)
    write(SYSTEM + "/etc/locale.conf", locale(data), 0o644)
    for name in ("/root/anaconda-ks.cfg", "/root/original-ks.cfg"):
        if os.path.lexists(SYSTEM + name):
            os.unlink(SYSTEM + name)
    leave_mark(data, installed=data["hostKey"])
    run("restorecon", "-RF", "/etc/ssh", "/etc/sudoers.d", "/etc/rhsm", "/etc/locale.conf", MARK, inside=True)
    os.sync()
    report(data, "finished", tries=60)


def failed(data):
    """A failure of the installer itself, or a report of `stopped` that did not arrive."""
    if os.path.exists(RUN + "/stopped"):
        with open(RUN + "/stopped", encoding="utf-8") as stream:
            code, message = json.load(stream)
        raise Stop(code, message)
    # The Satellite answers in the language of the install. Nothing of this file goes into a report.
    answers, known = read(ROOT + REFUSALS), read(SYS + "/class/dmi/id/product_uuid").lower()
    if known and re.search(r"HTTP error \(422\b.*" + re.escape(known), answers, re.I):
        raise Stop("rhel.already-registered", "The Satellite `%s` knows the UUID `%s` of this machine from an earlier "
                   "system." % (data["satellite"]["hostname"], known))
    try:
        found = clean(data, [line for name in ("anaconda.log", "packaging.log") for error in errors(name)[-1:]
                             for line in (name + ": " + error).splitlines() if line.strip()])
    except Stop:
        found = []
    text = "The installer stopped." if found else "The installer stopped, and its logs name no error."
    # The sentence of the Satellite can name the activation key, but the status cannot. An error of another request can be
    # in this file too, so it counts only when the installer says that the registration failed.
    status = re.findall(r"HTTP error \((\d{3})\b", answers)
    if status and "RegistrationError:" in read(LOGS + "/anaconda.log"):
        text = "The Satellite `%s` refused the registration with HTTP %s.%s" % (
            data["satellite"]["hostname"], status[-1],
            " Check the organization and the activation key." if status[-1] == "404" else "")
    for line in found:
        if size(text + line) < REASON:
            text += "\n" + line
    raise Stop("rhel.installer", text)


def errors(name):
    """The errors in a log of the installer. Of a Python error only its end counts. That a repository cannot be read is
    only a warning there, with the cause in the lines below it."""
    entries = re.split(r"^(?=\d\d:\d\d:\d\d,\d+ )", read(LOGS + "/" + name), flags=re.M)
    found = [entry.split(" ", 2)[2] for entry in entries if re.match(
        r"\S+ ((ERR|CRT) \S+ *\S|WRN dnf: Errors during downloading metadata)", entry) and not HARMLESS.search(entry)]
    return [re.split(r"^[ \t].*\n", text, flags=re.M)[-1].strip() if ": Traceback" in text else text for text in found]


# --- What it says -------------------------------------------------------------------------------------------------

def report(data, stage, tries=12, **members):
    """One request for the access log (RHEL-70). It returns only when the server took it."""
    query = encode(members)
    status = get(data, "report/" + stage + ("?" + query if query else ""), tries)[0]
    if status != 204:
        raise Stop("rhel.fetch", "The artifact server answers the report `%s` with %d." % (stage, status))


def encode(members):
    query = urllib.parse.quote(json.dumps(members, ensure_ascii=False), safe="") if members else ""
    if len(query) <= QUERY:
        return query
    longest = max((key for key in members if isinstance(members[key], str)), key=lambda key: len(members[key]))
    return encode({**members, longest: "(left out: too long for a report)"})


def size(text):
    """How long a text is in a report."""
    return len(urllib.parse.quote(json.dumps(text, ensure_ascii=False), safe=""))


def stopped(data, stop):
    """Says why, on the console and through the artifact server, once."""
    print("The install stopped (%s): %s" % (stop.code, stop.message), file=sys.stderr, flush=True)
    with contextlib.suppress(OSError), open(DEV + "/console", "w") as console:
        console.write("\r\nThe install stopped (%s): %s\r\n" % (stop.code, stop.message.replace("\n", "\r\n")))
    if os.path.exists(RUN + "/told"):
        return
    write(RUN + "/stopped", json.dumps([stop.code, stop.message]))
    try:
        for disk in stop.disks[:20]:
            report(data, "disk", tries=2, **disk)
        for part in [] if stop.disks else evidence(data):
            report(data, "log", tries=2, **part)
    except Exception as error:
        print("The evidence was not sent: %s" % error, file=sys.stderr)
    try:
        report(data, "stopped", code=stop.code, message=stop.message)
        write(RUN + "/told", "")
    except Exception as error:
        print("The reason was not sent: %s" % error, file=sys.stderr)


def hold(data, stop):
    """A stopped install never goes on (OS-2): the installer would now ask a question, or end. The kernel writes over the
    reason when the medium is gone, so it comes again, also to an artifact server that did not take it."""
    while True:
        time.sleep(HOLD)
        stopped(data, stop)


def logs():
    return [LOGS + "/" + name for name in ("anaconda.log", "packaging.log", "storage.log", "program.log", "dnf.librepo.log")]


def evidence(data, each=4):
    """The last lines of each log in at most `each` parts, each short enough for one request."""
    for path in logs():
        parts = [""]
        for line in clean(data, lines(path)[-60:]):
            if size(parts[-1] + line) > QUERY - 200:
                parts.append("")
            parts[-1] += line + "\n"
        for number, text in enumerate(filter(None, parts[-each:]), 1):
            yield {"file": os.path.basename(path), "part": number, "text": text}


def clean(data, found):
    """Lines without secret values (OS-90). To know them it needs them, so only a proved machine gives any line. The
    organization is part of each address on the Satellite, so only the value is left out of a line."""
    if not found or not os.path.exists(RUN + "/root"):
        return []
    secrets = [line for name in data["files"] for line in fetch(data, name).splitlines() if line]
    secrets = sorted({form for line in secrets for form in (line, urllib.parse.quote(line))}, key=len, reverse=True)
    names = re.compile(r"organi[sz]ation|activation.?key|passphrase|\borg\b(?![./])", re.I)
    values = re.compile("|".join(map(re.escape, secrets)))
    found = [LEFT_OUT if names.search(line) else values.sub("(secret)", line) for line in found]
    return [LEFT_OUT if size(line) > LINE else line for line in found]


def fetch(data, name):
    status, body, _ = get(data, name)
    if status != 200:
        raise Stop("rhel.fetch", "The artifact server answers with %d for the private file `%s`." % (status, name))
    return body.decode("ascii").rstrip("\n")


def get(data, path, tries=12):
    """Asks the artifact server and nobody else: verified with the authority of the medium (OS-14), without a proxy."""
    try:
        return ask(data["baseURL"].rstrip("/") + "/" + path, data["authority"], tries)
    except OSError as error:
        raise Stop("rhel.fetch", "The artifact server %s does not answer: %s. Check the route, the firewall and the clock: "
                   "this machine has the time %s." % (urllib.parse.urlsplit(data["baseURL"]).netloc, error, now())) from None


def ask(url, authority, tries, proxy=""):
    """The status, the body and the date. An answer counts, whatever it says; no answer is tried again."""
    context = ssl.create_default_context(cadata=authority)
    context.verify_flags |= getattr(ssl, "VERIFY_X509_PARTIAL_CHAIN", 0x80000)  # the authority can be an intermediate one
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({"https": proxy} if proxy else {}), urllib.request.HTTPSHandler(context=context))
    for left in reversed(range(tries)):
        try:
            with opener.open(url, timeout=15) as answer:
                return answer.status, answer.read(), answer.headers["Date"]
        except urllib.error.HTTPError as error:
            return error.code, b"", error.headers["Date"]
        except OSError:
            if not left:
                raise
        time.sleep(PAUSE)


def now(seconds=None):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(seconds))


def prove_time(data):
    """A medium that somebody left in the machine does nothing days later (OS-100). The clock of the machine can be
    wrong, so the artifact server says the time."""
    if data["end"] is None:
        return
    name = data["files"][0]
    status, _, date = get(data, name)
    if status != 200:  # somebody took the files back, so nobody waits for this install any more
        raise Stop("rhel.fetch", "The artifact server answers with %d for the private file `%s`." % (status, name))
    try:
        date = email.utils.parsedate_to_datetime(date).timestamp()
    except (TypeError, ValueError):
        raise Stop("rhel.fetch", "The artifact server gives no date, so nobody knows whether this medium is still "
                   "good.") from None
    if date > data["end"]:
        raise Stop("os.medium-expired", "This medium was good until %s, and the artifact server has the time %s." % (
            now(data["end"]), now(date)))


# --- The network --------------------------------------------------------------------------------------------------

def network_up(network, nics):
    """Brings up what the install address needs, before the installer does it itself (RHEL-62)."""
    os.makedirs(PROFILES, 0o700, exist_ok=True)
    files = []
    for name, text in profiles(network, nics):
        files.append(os.path.join(PROFILES, "install-%s.nmconnection" % name))
        write(files[-1], text)
    run("nmcli", "connection", "load", *files)
    base, vlan = network["bond"], network["vlan"]
    for name in [base["name"] if base else network["ports"][0]] + ([vlan["name"]] if vlan else []):
        run("nmcli", "--wait", "90", "connection", "up", "uuid", identifier(name))


def profiles(network, nics):
    """The text of one NetworkManager file for each interface. A NIC is known only by its permanent address."""
    bond, vlan, macs = network["bond"], network["vlan"], {nic["name"]: nic["macAddress"] for nic in nics}
    base = bond["name"] if bond else network["ports"][0]
    top = vlan["name"] if vlan else base

    def profile(name, kind, more=(), **sections):
        connection = {"id": "install-" + name, "uuid": identifier(name), "type": kind, "autoconnect": "false", **dict(more)}
        if "master" not in connection:
            gateway = "," + network["gateway"] if network["gateway"] else ""
            sections["ipv4"] = {"method": "disabled"} if name != top else {
                "method": "manual", "address1": "%s/%d%s" % (network["address"], network["prefix"], gateway),
                "dns": "".join(server + ";" for server in network["dns"] if ":" not in server)}
            sections["ipv6"] = {"method": "disabled"}
        return name, "\n".join("[%s]\n%s" % (section, "".join("%s=%s\n" % pair for pair in values.items()))
                               for section, values in {"connection": connection, **sections}.items())

    for port in network["ports"]:
        yield profile(port, "ethernet", {"master": identifier(base), "slave-type": "bond"} if bond else {},
                      ethernet={"mac-address": macs[port]})
    if bond:
        yield profile(base, "bond", {"interface-name": base, "autoconnect-slaves": "1"}, bond=bond["options"])
    if vlan:
        yield profile(top, "vlan", {"interface-name": top}, vlan={"id": vlan["id"], "parent": identifier(base)})


def identifier(name):
    return str(uuid.uuid5(uuid.NAMESPACE_DNS, "install-" + name))


# --- The machine --------------------------------------------------------------------------------------------------

def nics():
    """The permanent MAC address of each Ethernet port, by the name of the port (MACHINES-100)."""
    found = {}
    for name in sorted(os.listdir(SYS + "/class/net")):
        base = os.path.join(SYS, "class/net", name)
        # 1 is Ethernet. A virtual function of a port (SR-IOV) has the port as `physfn`.
        if read(base + "/type") != "1" or not os.path.exists(base + "/device") or os.path.exists(base + "/device/physfn"):
            continue
        if os.path.basename(os.path.realpath(base + "/device/driver")) not in USB_LINK:
            found[name] = (read(base + "/bonding_slave/perm_hwaddr") or read(base + "/address")).lower()
    return found


def prove_machine(data):
    """That this is the declared machine (SAFETY-6). The UUID of a virtual machine is not declared."""
    found = read(SYS + "/class/dmi/id/product_uuid").lower()
    if data["uuid"] and found != data["uuid"].strip().lower():
        raise Stop("safety.identity", "This machine has the UUID `%s`, and the declared one has `%s`." % (
            found, data["uuid"]))
    has, declared = sorted(nics().values()), sorted(nic["macAddress"] for nic in data["nics"])
    if has != declared:
        raise Stop("safety.identity", "This machine has the MAC addresses %s, and the declared one has %s." % (
            ", ".join(has) or "(none)", ", ".join(declared)))


def prove_names(data):
    real = {mac: name for name, mac in nics().items()}
    wrong = ["%s is `%s` and not `%s`" % (nic["macAddress"], real[nic["macAddress"]], nic["name"])
             for nic in data["nics"] if real[nic["macAddress"]] != nic["name"]]
    if wrong:
        raise Stop("rhel.nic-name", "The input names a NIC wrong: %s." % ", ".join(wrong))


def prove_tpm():
    if not os.path.exists(DEV + "/tpmrm0") or read(SYS + "/class/tpm/tpm0/tpm_version_major") != "2":
        raise Stop("rhel.no-tpm", "The machine shows no TPM 2.0, and its disk must be opened by one.")


# --- The disks ----------------------------------------------------------------------------------------------------

def scan(virtual=False):
    """Every whole disk. The disk of a virtual machine can have the name `vda`."""
    names = r"sd[a-z]+|nvme\d+n\d+" + (r"|vd[a-z]+" if virtual else "")
    blocks = SYS + "/class/block"
    return [describe(name) for name in sorted(os.listdir(blocks))
            if re.fullmatch(names, name) and read(blocks + "/" + name + "/hidden") != "1"]


def describe(name):
    base, path = os.path.join(SYS, "class/block", name), os.path.join(DEV, name)
    links = DEV + "/disk/by-id"
    links = [link for link in (sorted(os.listdir(links)) if os.path.isdir(links) else [])
             if os.path.realpath(os.path.join(links, link)) == os.path.realpath(path)]
    wwns = [re.sub(r"^naa\.", "0x", read(base + "/" + place)).lower() for place in ("wwid", "device/wwid")]
    wwns = [wwn for wwn in wwns if re.fullmatch(r"(0x|eui\.|uuid\.)[0-9a-f-]+", wwn)] + [
        link.split("-", 1)[1].lower() for link in links if re.match(r"wwn-|nvme-(eui|uuid)\.", link)]
    serial = read(base + "/device/serial") or read(base + "/serial")
    if not serial:
        page = read(base + "/device/vpd_pg80", binary=True)
        serial = page[4:4 + int.from_bytes(page[2:4], "big")].decode("ascii", "replace").strip(" \0")
    size = run("blockdev", "--getsize64", path, check=False).stdout.strip()
    return {"name": name, "path": path, "links": links, "wwns": wwns, "model": read(base + "/device/model"),
            "serialNumber": serial, "wwn": next(iter(wwns), ""), "sizeBytes": int(size or 0)}


def fits(disk, declared):
    """Whether this is the disk that the input or a record names. It needs more than a size."""
    return bool(declared.get("wwn") or declared.get("serialNumber")) and same(disk, declared)


def same(disk, named):
    """Whether each identity that is given is equal to what Linux reports (DISKS-1)."""
    wwn, serial, size = (named.get(key) for key in ("wwn", "serialNumber", "sizeBytes"))
    return (not wwn or wwn.lower() in disk["wwns"]) and (not serial or serial.strip() == disk["serialNumber"]) and (
        size in (None, disk["sizeBytes"]))


def below(place):
    """The whole disks that carry the file system mounted at `place`, and the encrypted devices between them."""
    source = run("findmnt", "-nvo", "SOURCE", place).stdout.split()[-1]
    rows = [line.split() for line in run("lsblk", "-srpno", "NAME,TYPE,FSTYPE", source).stdout.splitlines()]
    return (list(dict.fromkeys(row[0] for row in rows if row[1] == "disk")),
            list(dict.fromkeys(row[0] for row in rows if row[2:] == ["crypto_LUKS"])))


def choose(data, disks):
    """The root disk, and the data disks to clear. All of them are proved, and nothing is written."""
    others = []
    for declared in data["dataDisks"]:
        disk = the_one(disks, declared, "data disk")
        if declared["onInstall"] != "overwrite":
            must_be_blank(disk)
        others.append((disk, declared["onInstall"] == "overwrite"))
    names = [disk["name"] for disk, _ in others]
    root = root_disk(data, disks, names)
    if len(set(names)) != len(names):
        raise Stop("safety.identity", "Two entries of `dataDisks` name the same disk.")
    return root, [disk for disk, overwrite in others if overwrite]


def root_disk(data, disks, others):
    declared = data["rootDisk"]
    if "wwn" in declared or "serialNumber" in declared:
        root = the_one([disk for disk in disks if disk["name"] not in others], declared, "root disk")
        if unfit(root):
            raise Stop("safety.identity", "The declared root disk `%s` cannot be used: it is %s." % (
                root["name"], unfit(root)), [shown(root, unfit(root))])
        if declared["onInstall"] != "overwrite" and not ours(data, root):
            must_be_blank(root)
        return root

    def reason(disk):
        return "one of `dataDisks`" if disk["name"] in others else unfit(disk) or outside(disk, declared)

    fit = [disk for disk in disks if not reason(disk)]
    marked = [disk for disk in fit if ours(data, disk)]
    left = marked or [disk for disk in fit if not content(disk)]
    if len(left) != 1:
        found = "%d hold the mark of an earlier try" if marked else "%d fit" if left else "none does%.0s"
        raise Stop("safety.identity", "The root disk must be the one blank disk that fits, and %s." % (found % len(left)),
                   [shown(disk, reason(disk) or ("fits, but not alone" if disk in left else content(disk) or "blank"))
                    for disk in disks])
    return left[0]


def the_one(disks, declared, what):
    found = [disk for disk in disks if fits(disk, declared)]
    if len(found) == 1:
        return found[0]
    text = ", ".join("%s `%s`" % (key, declared[key]) for key in ("wwn", "serialNumber", "sizeBytes") if declared.get(key))
    raise Stop("safety.identity", "The machine has %s with %s, and the input declares it as %s." % (
        "%d disks" % len(found) if found else "no disk", text, what),
        [shown(disk, "fits" if disk in found else "differs") for disk in disks])


def shown(disk, reason):
    return {**{key: disk[key] for key in SHOWN}, "reason": reason}


def unfit(disk):
    """Why the disk can never be a root disk, or an empty text (DISKS-4)."""
    base = os.path.join(SYS, "class/block", disk["name"])
    where = os.path.realpath(base)
    # With several paths to one NVMe disk, `device` is the subsystem, and its controllers are below it.
    transports = {read(path) for path in glob.glob(base + "/device/transport") + glob.glob(base + "/device/nvme*/transport")}
    if not disk["serialNumber"] and not disk["wwn"] and not disk["name"].startswith("vd"):
        return "without a readable serial number or WWN"
    if read(base + "/removable") != "0":
        return "removable"
    if read(base + "/ro") != "0":
        return "read-only"
    if re.search(r"/usb\d", where):
        return "connected over USB"
    if re.search(r"/session\d|/rport-", where) or transports - {"pcie"}:
        return "connected over a network"
    return "of unknown size" if not disk["sizeBytes"] else ""


def outside(disk, declared):
    """Why the disk does not fit the bounds of `discover`, or is not the disk of a virtual machine."""
    bounds = declared["discover"] if "discover" in declared else {
        "minSizeBytes": declared["sizeBytes"], "maxSizeBytes": declared["sizeBytes"]}
    if bounds.get("model") and bounds["model"].strip() != disk["model"]:
        return "of another model"
    if disk["sizeBytes"] < (bounds.get("minSizeBytes") or 0):
        return "too small"
    return "too large" if disk["sizeBytes"] > (bounds.get("maxSizeBytes") or disk["sizeBytes"]) else ""


def must_be_blank(disk):
    reason = content(disk)
    if reason:
        raise Stop("safety.disk-not-empty", "The disk `%s` with the serial number `%s` is not blank: it %s." % (
            disk["name"], disk["serialNumber"], reason), [shown(disk, reason)])


def nodes(disk):
    """The disk and its partitions, as names."""
    base = os.path.join(SYS, "class/block", disk["name"])
    return [disk["name"]] + sorted(
        name for name in os.listdir(base) if os.path.exists(os.path.join(base, name, "partition")))


def content(disk):
    """Why the disk is not blank, or an empty text (DISKS-5)."""
    for name in nodes(disk):
        found = run("wipefs", "--no-act", "--noheadings", "--output", "TYPE", os.path.join(DEV, name), check=False)
        if found.returncode != 0:
            return "cannot be read (%s)" % name
        if found.stdout.strip():
            return "holds the signature `%s` (%s)" % (found.stdout.split()[0], name)
    return in_use(disk)


def in_use(disk):
    """What the running system does with the disk, or an empty text."""
    for name in nodes(disk):
        base = os.path.join(SYS, "class/block", name)
        used = os.listdir(base + "/holders")
        if used:
            return "is in use by `%s`" % used[0]
        if any(line.split()[2] == read(base + "/dev") for line in lines(PROC + "/self/mountinfo")):
            return "is mounted (%s)" % name
        if any(line.split()[0] == os.path.join("/dev", name) for line in lines(PROC + "/swaps")):
            return "holds active swap (%s)" % name
    return ""


def name_of(disk):
    """A path below `/dev/disk/by-id` for the Kickstart, the most lasting one first (RHEL-65)."""
    for start in ("wwn-", "nvme-eui.", "nvme-", "scsi-", "ata-", "virtio-", ""):
        for link in disk["links"]:
            if link.startswith(start) and re.fullmatch(r"[A-Za-z0-9._:+-]+", link):
                return "disk/by-id/" + link
    raise Stop("safety.identity", "The disk `%s` has no name below /dev/disk/by-id." % disk["name"],
               [shown(disk, "without a lasting name")])


def mark_of(disk):
    """The mark that an install left on the disk, or nothing. `norecovery` keeps this look from writing."""
    place = RUN + "/look"
    os.makedirs(place, exist_ok=True)
    for name in nodes(disk)[1:]:
        if run("mount", "-o", "ro,norecovery", os.path.join(DEV, name), place, check=False).returncode == 0:
            text = read(os.path.join(place, os.path.basename(MARK)))
            run("umount", place)
            with contextlib.suppress(ValueError):
                if text and isinstance(json.loads(text), dict):
                    return json.loads(text)
    return {}


def ours(data, disk):
    """Whether an earlier try of this context for this Machine wrote the disk (SAFETY-84). Only the disk can prove it."""
    return mark_of(disk).get("owner") == data["owner"]


def leave_mark(data, **more):
    """The owner mark in `/boot` (DISKS-14). A frozen file system has everything in its place on the disk, so a later
    try can read the mark without the log of the file system, also after a loss of power."""
    place = SYSTEM + os.path.dirname(MARK)
    if not any(line.split()[4] == place for line in lines(PROC + "/self/mountinfo")):
        raise Stop("rhel.installer", "`/boot` of the new system is no file system of its own, so it cannot hold the owner "
                   "mark.")
    write(SYSTEM + MARK, json.dumps({"owner": data["owner"], **more}) + "\n", 0o644)
    settle(place)


def settle(place):
    folder = os.open(place, os.O_RDONLY)
    try:
        fcntl.ioctl(folder, FREEZE, 0)
        fcntl.ioctl(folder, THAW, 0)
    finally:
        os.close(folder)


def refuse_second_start(data, root):
    """The machine can start again from this medium after the install ended. Then the system on the disk stays."""
    if mark_of(root).get("installed") == data["hostKey"]:
        raise Stop("rhel.installer", "This medium already installed the system on the disk `%s`. Take the medium out and "
                   "start the machine from its disk." % root["name"])


def clear_all(disks):
    """Linux gives the name of an open disk to no other one. So each is opened once, proved again, and stays open until
    the last write (DISKS-15). All are proved before the first is written."""
    with contextlib.ExitStack() as held:
        streams = [held.enter_context(open(disk["path"], "r+b", buffering=0)) for disk in disks]
        for disk, stream in zip(disks, streams):
            name = name_behind(stream)
            if name != disk["name"] or stream.seek(0, os.SEEK_END) != disk["sizeBytes"] or not fits(describe(name), disk):
                raise Stop("safety.identity", "The data disk `%s` is no longer the disk that was proved." % disk["name"])
        with concurrent.futures.ThreadPoolExecutor(len(disks) or 1) as pool:
            list(pool.map(clear, disks, streams))


def name_behind(stream):
    """The name that Linux gives to an open disk."""
    number = os.fstat(stream.fileno()).st_rdev
    return os.path.basename(os.path.realpath("%s/dev/block/%d:%d" % (SYS, os.major(number), os.minor(number))))


def clear(disk, stream):
    """Takes every label off a data disk, also the copies inside it, and reads that they are gone (DISKS-3)."""
    release(disk)
    if in_use(disk):
        raise Stop("safety.disk-not-empty", "The data disk `%s` cannot be cleared: it %s." % (disk["name"], in_use(disk)),
                   [shown(disk, in_use(disk))])
    for name in reversed(nodes(disk)):
        run("wipefs", "--all", "--force", os.path.join(DEV, name))
    size, zeros = disk["sizeBytes"], bytes(MIB)
    starts = [0] + [copy * GIB for copy in COPIES if copy * GIB < size] + [max(0, size - LABEL)]
    blocks = [(at, min(MIB, size - at)) for start in starts for at in range(start, min(start + LABEL, size), MIB)]
    for start, length in blocks:
        os.pwrite(stream.fileno(), zeros[:length], start)
    os.fsync(stream.fileno())
    os.posix_fadvise(stream.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)  # so that the disk answers, not the memory
    dirty = any(os.pread(stream.fileno(), length, start) != zeros[:length] for start, length in blocks)
    run("blockdev", "--rereadpt", disk["path"], check=False)
    run("udevadm", "settle", check=False)
    if dirty or content(disk):
        raise Stop("safety.disk-not-empty", "The data disk `%s` is not blank after it was cleared." % disk["name"],
                   [shown(disk, content(disk) or "still holds data")])


def release(disk):
    """Removes old logical volumes above a data disk that nothing has open. `dmsetup` refuses the others."""
    def above(name):
        for holder in os.listdir(os.path.join(SYS, "class/block", name, "holders")):
            if holder.startswith("dm-"):
                yield from above(holder)
                yield read(os.path.join(SYS, "class/block", holder, "dm/name"))
    for volume in dict.fromkeys(volume for name in nodes(disk) for volume in above(name)):
        run("dmsetup", "remove", volume, check=False)


# --- What the installer reads ---------------------------------------------------------------------------------------

def partitions(data):
    line = "autopart --type=lvm --nohome"
    if data["encryption"]:
        pbkdf = " --pbkdf=pbkdf2" if data["encryption"]["fips"] else ""
        line += ' --encrypted --luks-version=luks2%s --passphrase="%s"' % (pbkdf, fetch(data, "recovery"))
    return line + "\n"


def registration(data):
    """The prefix `not-satellite:` keeps the installer from running a script of the Satellite (OS-30)."""
    name, proxy = data["satellite"]["hostname"], data["satellite"]["proxy"]
    way = ' --proxy="%s"' % proxy if proxy else ""
    return ('rhsm --organization="%s" --activation-key="%s" --server-hostname="not-satellite:%s" '
            '--rhsm-baseurl="https://%s/pulp/content"%s\n' % (
                fetch(data, "organization"), fetch(data, "activation-key"), name, name, way))


def prepare_registration(data):
    """What the script of the Satellite would do: the authority, path and port, and the release to ask for."""
    satellite = data["satellite"]
    write(ROOT + AUTHORITY, satellite["authority"], 0o644)
    write(ROOT + "/etc/dnf/vars/releasever", data["release"] + "\n", 0o644)
    try:
        ask("https://%s/rhsm/status" % satellite["hostname"], satellite["authority"], 12, satellite["proxy"])
    except OSError as error:
        raise Stop("rhel.fetch", "The Satellite `%s` does not answer: %s. Check the route, the name servers and the clock: "
                   "this machine has the time %s." % (satellite["hostname"], error, now())) from None
    run("systemctl", "start", "rhsm.service")
    set_rhsm({"server.prefix": "/rhsm", "server.port": "443", "server.insecure": "0", "rhsm.repo_ca_cert": AUTHORITY})


def set_rhsm(settings):
    from dasbus.connection import SystemMessageBus
    from dasbus.typing import Str, get_variant
    # Without the name of the interface, `Get` is that of the D-Bus properties.
    config = SystemMessageBus().get_proxy(
        "com.redhat.RHSM1", "/com/redhat/RHSM1/Config", interface_name="com.redhat.RHSM1.Config")
    config.SetAll({key: get_variant(Str, value) for key, value in settings.items()}, "")
    for key, value in settings.items():
        if config.Get(key, "").unpack() != value:
            raise Stop("rhel.installer", "The registration service does not keep the setting `%s`." % key)


# --- The installed system, before its first start -----------------------------------------------------------------

def bind_to_tpm(data):
    """The TPM opens the disk through a slot of its own, which is tried once (RHEL-75)."""
    disks, encrypted = below(SYSTEM)
    if disks != [read(RUN + "/root")]:
        raise Stop("rhel.installer", "The installed system does not lie on the proved root disk alone.")
    if not encrypted:
        raise Stop("rhel.installer", "The installed system does not lie on an encrypted device.")
    passphrase = fetch(data, "recovery")
    for device in encrypted:
        run("clevis", "luks", "bind", "-y", "-d", device, "-k", "-", "tpm2", "{}", input=passphrase, inside=True)
        slot = re.search(r"^(\d+): tpm2 ", run("clevis", "luks", "list", "-d", device, inside=True).stdout, re.M)
        if not slot:
            raise Stop("rhel.installer", "`clevis` made no TPM slot on `%s`." % device)
        key = run("clevis", "luks", "pass", "-d", device, "-s", slot[1], inside=True).stdout
        run("cryptsetup", "open", "--test-passphrase", "--key-slot", slot[1], "--key-file", "-", device, input=key,
            inside=True)
    run("dracut", "-f", "--regenerate-all", inside=True)


def host_key(data):
    path = "/etc/ssh/ssh_host_ecdsa_key"
    write(SYSTEM + path, fetch(data, "identity") + "\n")
    public = run("ssh-keygen", "-y", "-f", path, inside=True).stdout.split()[:2]
    if public != data["hostKey"].split()[:2]:
        raise Stop("rhel.installer", "The private host key that was fetched does not belong to this medium.")
    write(SYSTEM + path + ".pub", " ".join(public) + "\n", 0o644)  # other tools look for the host key here
    # The first file that sets an option wins.
    write(SYSTEM + "/etc/ssh/sshd_config.d/00-lifecycle.conf",
          "HostKey %s\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin no\n" % path)


def login(data):
    write(SYSTEM + "/etc/sudoers.d/lifecycle", "lifecycle ALL=(ALL) NOPASSWD: ALL\n", 0o440)


def locale(data):
    formats = "".join("LC_%s=%s\n" % (name, data["formats"]) for name in (
        "TIME", "NUMERIC", "MONETARY", "PAPER", "MEASUREMENT", "ADDRESS", "TELEPHONE", "NAME", "IDENTIFICATION"))
    return "LANG=%s\n%s" % (data["language"], formats if data["formats"] != data["language"] else "")


# --- Small things ---------------------------------------------------------------------------------------------------

def enter():
    os.chroot(SYSTEM)
    os.chdir("/")


def run(*argv, input=None, check=True, inside=False):
    """Runs a program of the installer, or with `inside` one of the installed system."""
    found = subprocess.run(argv, input=input or "", stdout=subprocess.PIPE, stderr=subprocess.PIPE, encoding="utf-8",
                           errors="replace", timeout=1800, preexec_fn=enter if inside else None,
                           env={**os.environ, "LC_ALL": "C.UTF-8"})
    if check and found.returncode != 0:
        # The input is a secret.
        said = [LEFT_OUT if input and input.strip() in line else line.strip()
                for line in found.stderr.splitlines() if line.strip()] or ["no message"]
        raise Stop("rhel.installer", "`%s` ended with exit code %d: %s" % (" ".join(argv[:3]), found.returncode, said[-1]))
    return found


def read(path, binary=False):
    """The content without blanks at both ends, and nothing when there is no such file."""
    try:
        with open(path, "rb") as stream:
            data = stream.read()
    except OSError:
        return b"" if binary else ""
    return data if binary else data.decode("utf-8", "replace").strip()


def lines(path):
    return [line for line in read(path).splitlines() if line.strip()]


def write(path, text, mode=0o600):
    """A whole file or none: a part of an include must never be read."""
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(os.open(path + ".new", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, mode), "w", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), mode)
        stream.write(text)
    os.replace(path + ".new", path)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1]))
