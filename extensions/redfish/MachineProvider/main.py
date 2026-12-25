"""Physical machines behind a hardware controller (BMC) that speaks Redfish: specs/extensions/redfish/redfish.md.

Nothing here believes the status of a request. Each step reads what became of it. Each effect goes through
`Bmc.post` or `choose_boot`, which look at the machine again right before it.
"""

import datetime
import hashlib
import pathlib
import re
import time
import urllib.parse

from bootwright import http, wait
from bootwright.call import Failure, NoAnswer, pause
from lib.bmc import OCCUPIED, Bmc, Rejected, listed, message_ids, part, split_address
from lib.byhand import runbook  # noqa: F401
from lib.host import access, host_of, media_verification

# How old the proof of the machine can be when an effect follows it, in seconds.
PROOF_LIMIT = 30
# The pauses before a BMC that could not fetch the medium tries it again. Often it is only busy for a while.
FETCH_PAUSES = (15, 30, 60, 120)
# How long a machine can take to turn itself off, in seconds (MACHINES-113).
OFF_BY_ITSELF = 300
# How long our medium in the drive proves that our installer runs, in seconds. Later it can be a forgotten one.
INSTALL_LIMIT = 6 * 3600
UTC_TIME = "%Y-%m-%dT%H:%M:%SZ"
# Per state of `power`: the `PowerState` that must come, the reset types that do exactly this, and the seconds.
RESETS = {
    "on": ("On", ("ForceOn", "On"), 120),
    "stop": ("Off", ("GracefulShutdown",), 300),
    "off": ("Off", ("ForceOff",), 120),
}
UNSET_UUID = re.compile(r"[0-]*|[f-]*|03000200-0400-0500-0006-000700080009")
# iBMC: when a manager has this switch, it decides, and the flag of the medium device means nothing.
FETCH_SWITCH = "HttpsTransferCertVerification"
NOT_REPORTED = "not reported"
SYS = pathlib.Path("/sys/class")


# --- The operations ---------------------------------------------------------------------------------------

def validate(call):
    for name, thing in call.objects.items():
        if name.startswith("BareMetalHost/") and not split_address(thing["spec"]["bmc"]["address"]):
            call.finding("spec.bmc.address", object=name,
                         message="it must name one system: `https://<host>[:<port>]/redfish/v1/Systems/<id>`")


def read(call):
    bmc = connect(call)
    system, uuid, macs, problem = identify(call, bmc)
    device = cd_device(bmc, system)
    if not device and call.record.get("medium"):
        raise lost_device(call, bmc)
    medium = holds(bmc.read(device), {call.record.get("medium")}) if device else "empty"
    found = {"nativeID": uuid, "macAddresses": macs, "power": power_of(bmc, system), "medium": medium,
             "disks": disks(bmc, system)}
    if problem:
        answer, _, text = problem
        return call.answer(answer, text, **found)
    if medium == "ours":
        return call.answer("partial", "The install medium of Bootwright is still in the machine.", **found)
    return call.answer("present", **found)


def create(call):
    call.step("Proves the identity of the machine")
    _, uuid, macs, problem = identify(call, connect(call))
    refuse(problem)
    return {"nativeID": uuid, "macAddresses": macs}


def start(call):
    medium = call.inputs["medium"]
    # The record can still say so from an earlier try, and somebody else can have turned the machine on since.
    call.keep(started="")
    call.step("Checks that the artifact server gives the medium")
    check_medium_server(medium["url"], medium.get("trustBundle"))

    call.step("Proves the identity of the machine, and that it is off")
    bmc = connect(call)
    system = prove(call, bmc, off=True)
    device = cd_device(bmc, system)
    if not device:
        raise no_device(bmc)
    mark = mark_of(medium["url"])
    ours = {call.record.get("medium"), mark}
    if take_out(call, bmc, device, ours) == "foreign":
        raise foreign_medium(bmc)
    check_verification(call, bmc, system, device)

    call.keep(medium=mark)
    put_in(call, bmc, device, medium["url"], ours)
    call.step("Selects the CD for the next start")
    choose_boot(call, bmc, "Cd")

    def ready():
        # Saved first, so that no machine runs without a record of it.
        now = datetime.datetime.fromtimestamp(time.time(), datetime.timezone.utc)
        call.keep(started=now.strftime(UTC_TIME))
        if not chosen(prove(call, bmc, off=True), "Cd"):
            raise Failure("redfish.no-boot-choice", bmc.name + " forgot the CD for the next start.")
        return True

    try:
        reset(call, bmc, "on", system, ready)
    except Failure as error:
        # Taken back when nothing was sent, or when the BMC refused it and the machine is still off.
        if not bmc.answered or error.code != "redfish.refused" and surely_off(bmc):
            call.keep(started="")
        raise
    wait_power(call, bmc, "on")


def eject(call):
    mark = call.record.get("medium")
    if not mark:
        call.step("Ejects nothing: the record names no medium of Bootwright")
        return
    bmc = connect(call)
    device = cd_device(bmc, prove(call, bmc))
    if not device:
        raise lost_device(call, bmc)
    if take_out(call, bmc, device, {mark}) == "foreign":
        call.note("The machine holds a medium of others, or does not say which. It stays there.")
        return
    choose_disk(call, bmc)


def power(call):
    state = call.inputs["state"]
    if state == "on":
        turn_on(call, connect(call))
    else:
        turn_off(call, connect(call), state, call.inputs.get("proved", False))


def remove(call):
    if call.record.get("started"):
        turn_off(call, connect(call), "off")
        call.keep(started="")
    elif call.record.get("medium"):
        if prove(call, connect(call)).get("PowerState") not in ("Off", None):
            call.note("The machine is on and stays so, because Bootwright did not turn it on.")
    eject(call)


# --- Which machine it is ----------------------------------------------------------------------------------

def connect(call):
    login, trust, verification = access(call)
    return Bmc(host_of(call)["bmc"]["address"], uuid=call.record.get("nativeID"), verification=verification,
               ca=call.secret(trust) if trust else None,
               user=call.secret(login, "username"), password=call.secret(login, "password"))


def identify(call, bmc, end=None):
    """The system, its UUID, its MAC addresses, and what is wrong with them.

    That is `None` for the declared machine. Else it is the answer of `read`, the code and a sentence.
    """
    system = bmc.read(bmc.system, end)
    uuid = uuid_of(system)
    macs, silent = addresses(bmc, system, end)
    declared = {nic["macAddress"] for nic in host_of(call)["nics"]}
    missing, more = ", ".join(sorted(declared - set(macs))), ", ".join(sorted(set(macs) - declared))
    problem = None
    # What the BMC leaves out proves nothing, neither the machine nor another one (MACHINES-23).
    if silent:
        problem = "unknown", "safety.unknown", "%s gives no MAC address for %s." % (bmc.name, ", ".join(silent))
    elif more:
        problem = "foreign", "safety.identity", (
            "The machine has other MAC addresses than declared. More: %s. Missing: %s." % (more, missing or "none"))
    elif missing:
        problem = "unknown", "safety.unknown", "%s does not report the declared MAC address %s." % (bmc.name, missing)
    elif not uuid:
        problem = "unknown", "safety.unknown", bmc.name + " gives no system UUID."
    elif UNSET_UUID.fullmatch(uuid):
        problem = "unknown", "safety.identity", "The system UUID `%s` only says that none is set." % uuid
    elif bmc.uuid and uuid != bmc.uuid:
        problem = "foreign", "safety.identity", "The system UUID is %s, but the record has %s." % (uuid, bmc.uuid)
    elif own_identity() & {uuid, *macs}:
        problem = "foreign", "safety.identity", "This machine is the controller host itself."
    return system, uuid, macs, problem


def refuse(problem):
    if problem:
        raise Failure(problem[1], problem[2])


def prove(call, bmc, off=False):
    """The system, when it is the declared machine and, with `off`, turned off. It precedes every effect."""
    end = time.monotonic() + PROOF_LIMIT
    system, uuid, _, problem = identify(call, bmc, end)
    refuse(problem)
    bmc.uuid = uuid
    if off:
        # To read the ports took some seconds, so the power is read once more.
        system, _ = read_again(bmc, end)
        if power_of(bmc, system) != "off":
            raise machine_on(call)
    return system


def read_again(bmc, end=None):
    """The system and its ETag. It must still be the one that `prove` saw."""
    system, etag = bmc.fetch(bmc.system, end)
    if uuid_of(system) != bmc.uuid:
        raise Failure("safety.identity", bmc.name + " shows another machine than a moment ago.")
    return system, etag


def uuid_of(system):
    return str(system.get("UUID") or "").strip().lower()


def addresses(bmc, system, end):
    """The permanent MAC address of each Ethernet port, and the ports without one (MACHINES-100)."""
    macs, silent = set(), []
    for path in bmc.members(system.get("EthernetInterfaces"), end):
        port = bmc.read(path, end)
        if not is_own(port):
            continue
        mac = mac_address(port.get("PermanentMACAddress")) or mac_address(port.get("MACAddress"))
        if mac:
            macs.add(mac)
        else:
            silent.append("the port " + path.rpartition("/")[2])
    return sorted(macs), silent


def is_own(port):
    """Not the internal link to the BMC, an InfiniBand port (20 bytes) or a virtual function."""
    infiniband = any(len(digits_of(port.get(name))) == 40 for name in ("PermanentMACAddress", "MACAddress"))
    return not (part(port, "Links", "HostInterface") or infiniband or port.get("EthernetInterfaceType") == "Virtual")


def digits_of(address):
    return re.sub(r"[^0-9a-f]", "", str(address or "").lower())


def mac_address(value):
    digits = digits_of(value)
    if len(digits) != 12 or len(set(digits)) == 1:
        return ""
    return ":".join(digits[place:place + 2] for place in range(0, 12, 2))


def own_identity():
    """The UUID and the MAC addresses of the controller host. Only root can read the UUID. One address is enough."""
    found = set()
    for pattern in ("dmi/id/product_uuid", "net/*/address", "net/*/bonding_slave/perm_hwaddr"):
        for file in SYS.glob(pattern):
            try:
                found.add(file.read_text().strip().lower())
            except OSError:
                pass
    return found


def machine_on(call):
    return Failure("safety.machine-on", "The machine is on, and nothing proves that an install of Bootwright runs "
                   "there. First look what runs there. When others use the machine now, run `bootwright forget "
                   "--name %s`. Else shut it down, or run `bootwright machine power --name %s --off`." % (
                       call.unit, call.object["metadata"]["name"]))


# --- The medium -------------------------------------------------------------------------------------------

def mark_of(url):
    """What marks a medium as ours: the digest of its random path. A BMC can give host and port back changed."""
    try:
        return hashlib.sha256(urllib.parse.urlsplit(url).path.encode()).hexdigest()
    except ValueError:
        return ""


def managers(bmc, system):
    return [bmc.read(bmc.link(manager)) for manager in listed(part(system, "Links", "ManagedBy"))]


def only_here(bmc, manager):
    """Whether the manager has no other system. The medium could go into that one (REDFISH-19)."""
    links = manager.get("Links") or {}
    managed = listed(links.get("ManagerForServers"))
    if links.get("ManagerForServers@odata.count", len(managed)) != len(managed):
        return False
    # One that does not say what it manages can have every system of this BMC.
    managed = managed or bmc.entries(bmc.system.rpartition("/")[0])
    try:
        return len(managed) == 1 and bmc.link(managed[0]).rstrip("/").lower() == bmc.system.lower()
    except Failure:
        return False


def cd_device(bmc, system):
    """The path of the first CD or DVD device of the system and of the managers that it has for itself, or `None`.

    Sorted, so that each call takes the same one. iBMC shows one device below the system and again below the
    manager. The second comes first, and is the one that was used on real hardware.
    """
    owners = [system] if system.get("VirtualMedia") else []
    owners += [one for one in managers(bmc, system) if one.get("VirtualMedia") and only_here(bmc, one)]
    views = [owner["VirtualMedia"] for owner in owners]
    for path in sorted({path for view in views for path in bmc.members(view)}):
        if {"CD", "DVD"} & {str(kind).upper() for kind in listed(bmc.read(path).get("MediaTypes"))}:
            return path
    return None


def holds(device, ours):
    """`empty`, `ours` for a medium with one of these marks, or `foreign`, also when the device is not clear."""
    inserted, image = device.get("Inserted"), device.get("Image")
    # An empty device can lack `Inserted`, or give null.
    if inserted is False or inserted is None and not image and device.get("ConnectedVia") == "NotConnected":
        return "empty"
    return "ours" if isinstance(image, str) and mark_of(image) in ours else "foreign"


def no_device(bmc):
    return Failure("redfish.no-device", bmc.name + " offers no CD or DVD as virtual medium for this system alone.")


def lost_device(call, bmc):
    """The record names a medium of ours, and nobody can say any more whether it is still in the machine."""
    return Failure("redfish.no-device", no_device(bmc).message + " So nobody knows whether the medium of Bootwright "
                   "is still in it. Turn virtual media on in the BMC again. When that is not possible, look at the "
                   "machine, then run `bootwright forget --name %s`." % call.unit)


def foreign_medium(bmc):
    return Failure("redfish.foreign-medium", "%s holds a medium of others, or does not say which." % bmc.name)


def check_medium_server(url, ca):
    """Reads one byte at exactly the address that the BMC gets. After that, a failed fetch is a problem of the BMC."""
    server = urllib.parse.urlsplit(url).netloc
    try:
        client = http.Client("https://" + server, ca=ca)
        status = client.get(url, headers={"Range": "bytes=0-0"}, expect=range(100, 600)).status
    except Failure as error:
        raise Failure("redfish.medium-server", "The artifact server fails: " + error.message) from None
    if status not in (200, 206):
        raise Failure("redfish.medium-server",
                      "The artifact server %s answered with status %d for the medium." % (server, status))


def check_verification(call, bmc, system, device):
    """The BMC checks the certificate of the media server or not, as declared (REDFISH-22). It changes nothing."""
    said = []
    for manager in managers(bmc, system):
        # iBMC links its security service only below `Oem.<vendor>`.
        for owner in [manager, *(manager.get("Oem") or {}).values()]:
            if part(owner, "SecurityService"):
                service = bmc.read(bmc.link(owner["SecurityService"]))
                said += [service[FETCH_SWITCH]] if FETCH_SWITCH in service else []
    said = said or [bmc.read(device).get("VerifyCertificate")]
    declared = media_verification(call)
    if declared == "verified" and any(value is not True for value in said):
        raise Failure("redfish.media-verification", bmc.name + " does not say that it checks the certificate of "
                      "the media server, but `virtualMedia.verification` is `verified`.")
    if declared == "unverified" and any(value not in (False, None) for value in said):
        raise Failure("redfish.media-verification", bmc.name + " checks the certificate of the media server, "
                      "but `virtualMedia.verification` is `unverified`.")


def take_out(call, bmc, device, ours):
    """Ejects a medium of ours and waits until it is out. Gives what the device holds then: `empty` or `foreign`."""
    found = bmc.read(device)
    if holds(found, ours) != "ours":
        return holds(found, ours)

    def out():
        now = bmc.read(device)
        state = holds(now, ours)
        # iBMC still shows the medium right after its answer. On its way out, a device can also say nothing clear.
        if state == "ours" or state == "foreign" and not now.get("Image"):
            raise wait.NotYet("the device does not say that it is empty")
        return state

    call.step("Ejects the medium of Bootwright")
    target = part(found, "Actions", "#VirtualMedia.EjectMedia", "target")
    bmc.post(bmc.link(target), {}, ready=lambda: holds(bmc.read(device), ours) == "ours")
    return wait.until(call, "the medium is out", out, limit=120, passes=(NoAnswer,), code="redfish.failed")


def put_in(call, bmc, device, url, ours):
    """Inserts the medium into the empty device. It tries up to five times, until the BMC shows it."""
    for delay in (*FETCH_PAUSES, None):
        call.step("Inserts the medium")
        reason = insert(call, bmc, device, url, ours)
        if not reason:
            return
        if take_out(call, bmc, device, ours) == "foreign":
            raise foreign_medium(bmc)
        if delay is None:
            raise Failure("redfish.no-medium", "%s did not get the medium in five tries. %s" % (bmc.name, reason))
        call.step("Tries again in %d seconds. %s" % (delay, reason))
        pause(delay)


def insert(call, bmc, device, url, ours):
    """One try. Gives nothing when the BMC shows the medium, else the reason why it does not."""
    def ready():
        prove(call, bmc, off=True)
        state = holds(bmc.read(device), ours)
        if state == "foreign":
            raise foreign_medium(bmc)
        return state == "empty"

    target = part(bmc.read(device), "Actions", "#VirtualMedia.InsertMedia", "target")
    if not target:
        raise no_device(bmc)
    # iBMC needs the protocol. It refuses `VerifyCertificate` here, although the device shows it.
    body = {"Image": url, "Inserted": True, "TransferProtocolType": "HTTPS"}
    task = task_of(bmc, bmc.post(bmc.link(target), body, ready, timeout=300))

    def shown():
        # The device can already show what the BMC still fetches. So the task must end too, when there is one.
        return ended(bmc, task) and holds(bmc.read(device), {mark_of(url)}) == "ours"

    try:
        wait.until(call, "the BMC shows the medium", shown, limit=240, passes=(NoAnswer,), code="redfish.no-medium")
    except Failure as error:
        if error.code != "redfish.no-medium":
            raise
        return error.message
    return None


def task_of(bmc, answer):
    """The path of the task that an answer names, or `None`. One that leads elsewhere is not asked."""
    if not answer:
        return None
    document, headers = answer
    try:
        path = bmc.link(document if "TaskState" in document else headers.get("location"))
    except Failure:
        return None
    # The monitor of a task gives no reason. The task itself does.
    return re.sub(r"/Monitor/?$", "", path.replace("/TaskService/TaskMonitors/", "/TaskService/Tasks/"))


def ended(bmc, task):
    """Whether the BMC no longer works on it. A task that failed raises `redfish.no-medium`."""
    if not task:
        return True
    try:
        document = bmc.read(task)
    except Rejected:
        # The task is gone. The device decides.
        return True
    state = document.get("TaskState")
    if state in ("Exception", "Killed", "Cancelled"):
        raise Failure("redfish.no-medium", "Its task ended with `%s` (%s)." % (
            state, ", ".join(message_ids(document)) or "no message id"))
    return state == "Completed" or state is None and document != {}


# --- Boot and power ---------------------------------------------------------------------------------------

def chosen(system, target):
    return (part(system, "Boot", "BootSourceOverrideTarget") == target
            and part(system, "Boot", "BootSourceOverrideEnabled") == "Once")


def choose_boot(call, bmc, target):
    """Selects the device for one start, only while the machine is off.

    The firmware reads the choice minutes after `On`. An iBMC that got `Hdd` in that time started the old system.
    """
    for delay in (5, 10, None):
        system, etag = read_again(bmc)
        if power_of(bmc, system) != "off":
            raise machine_on(call)
        if chosen(system, target):
            return
        try:
            bmc.patch_boot({"BootSourceOverrideEnabled": "Once", "BootSourceOverrideTarget": target}, etag)
            break
        except (http.Unreachable, Rejected) as error:
            if delay is None or isinstance(error, Rejected) and error.status not in (412, *OCCUPIED):
                raise
        pause(delay)
    wait.until(call, "the BMC shows `%s` for the next start" % target, lambda: chosen(read_again(bmc)[0], target),
               limit=60, passes=(NoAnswer,), code="redfish.no-boot-choice")


def choose_disk(call, bmc):
    """Selects the disk for the next start, or says why not: without the medium, the disk comes next anyway."""
    try:
        system, _ = read_again(bmc)
        offered = listed(part(system, "Boot", "BootSourceOverrideTarget@Redfish.AllowableValues"))
        if power_of(bmc, system) == "off" and "Hdd" in offered:
            call.step("Selects the disk for the next start")
            choose_boot(call, bmc, "Hdd")
    except Failure as error:
        if error.code == "safety.identity":
            raise
        call.note("The disk is not selected for the next start. " + error.message)


def power_of(bmc, system):
    """`off` only when the machine is really off. On its way from one state to the other it counts as on."""
    state = system.get("PowerState")
    if state not in ("On", "Off", "PoweringOn", "PoweringOff", "Paused"):
        raise NoAnswer(bmc.name + " gives no power state.")
    return "off" if state == "Off" else "on"


def surely_off(bmc):
    try:
        return power_of(bmc, read_again(bmc)[0]) == "off"
    except Failure:
        return False


def turn_on(call, bmc):
    system = prove(call, bmc)
    # One that is just coming up is not turned on a second time.
    if power_of(bmc, system) == "off":
        reset(call, bmc, "on", system, lambda: power_of(bmc, prove(call, bmc)) == "off")
    wait_power(call, bmc, "on")


def turn_off(call, bmc, state, proved=False):
    """Turns the machine off with `stop` or `off`, but only when what runs there is proved to be ours (MACHINES-106).

    A record alone does not prove it: others can have installed the machine since. It does with our medium still in,
    and only as long as an install can last. `proved` means that the operator asks. Else it can only stop by itself.
    """
    system = prove(call, bmc)
    if system.get("PowerState") == "Off":
        return
    device = cd_device(bmc, system) if just_started(call) and not proved else None

    def ours():
        return proved or (device and just_started(call)
                          and holds(bmc.read(device), {call.record.get("medium")}) == "ours")

    def ready():
        if power_of(bmc, prove(call, bmc)) == "off":
            return False
        if not ours():
            raise machine_on(call)
        return True

    if ours():
        reset(call, bmc, state, system, ready)
        wait_power(call, bmc, state)
    elif call.record.get("started"):
        wait_off(call, bmc)
    else:
        raise machine_on(call)


def just_started(call):
    """Whether our install can still run. A time that nobody can read, or one in the future, does not say so."""
    try:
        began = datetime.datetime.strptime(str(call.record.get("started")), UTC_TIME)
    except ValueError:
        return False
    return 0 <= time.time() - began.replace(tzinfo=datetime.timezone.utc).timestamp() < INSTALL_LIMIT


def wait_off(call, bmc):
    """Waits until the machine is off by itself. So the last writes reach the disks that stay (MACHINES-113)."""
    why = call.inputs.get("reason")
    try:
        wait.until(call, "the machine turns itself off" + (" (%s)" % why if why else ""),
                   lambda: power_of(bmc, bmc.read(bmc.system)) == "off", limit=OFF_BY_ITSELF, every=OFF_BY_ITSELF / 60,
                   passes=(NoAnswer,), code="redfish.no-power-change")
    except Failure as error:
        if error.code != "redfish.no-power-change":
            raise
    if power_of(bmc, prove(call, bmc)) != "off":
        raise machine_on(call)


def reset(call, bmc, state, system, ready):
    """Sends one reset, right after `ready` proved that it is needed and allowed."""
    goal, kinds, _ = RESETS[state]
    target, offered = reset_action(bmc, system)
    kind = next((kind for kind in kinds if kind in offered), None)
    if not kind:
        raise Failure("redfish.no-power-change", "%s offers no reset `%s`, only: %s." % (
            bmc.name, "` or `".join(kinds), ", ".join(map(str, offered)) or "none"))
    call.step("Turns the machine %s with `%s`" % (goal.lower(), kind))
    bmc.post(bmc.link(target), {"ResetType": kind}, ready)


def wait_power(call, bmc, state):
    goal, _, limit = RESETS[state]

    def reached():
        now = bmc.read(bmc.system).get("PowerState")
        if now != goal:
            raise wait.NotYet("it is `%s`" % now)
        return True

    wait.until(call, "the machine is `%s`" % goal, reached, limit=limit, every=limit / 60, passes=(NoAnswer,),
               code="redfish.no-power-change")


def reset_action(bmc, system):
    """Where a reset goes, and the types that the BMC offers. They stand in the action or in its description."""
    action = part(system, "Actions", "#ComputerSystem.Reset") or {}
    offered = action.get("ResetType@Redfish.AllowableValues")
    if offered is None and action.get("@Redfish.ActionInfo"):
        for parameter in listed(bmc.read(bmc.link(action["@Redfish.ActionInfo"])).get("Parameters")):
            if part(parameter, "Name") == "ResetType":
                offered = part(parameter, "AllowableValues")
    return action.get("target"), listed(offered)


# --- Disks, for people ------------------------------------------------------------------------------------

def disks(bmc, system):
    """What the BMC lists. It proves nothing: iBMC leaves most of it out, and shows a RAID volume as its drives."""
    found = []
    try:
        # Some firmware calls it `Storages`.
        collection = system.get("Storage") or system.get("Storages")
        for path in bmc.members(collection) if collection else []:
            storage = bmc.read(path)
            found += [disk("drive", bmc.read(bmc.link(drive))) for drive in listed(storage.get("Drives"))]
            if storage.get("Volumes"):
                found += [disk("volume", bmc.read(volume)) for volume in bmc.members(storage["Volumes"])]
    except Failure as error:
        found.append({"kind": NOT_REPORTED, "problem": error.message})
    return found


def disk(kind, document):
    names = [part(entry, "DurableName") for entry in listed(document.get("Identifiers"))
             if part(entry, "DurableNameFormat") == "NAA"]
    return {"kind": kind, "name": reported(document.get("Name")), "model": reported(document.get("Model")),
            "serialNumber": reported(document.get("SerialNumber")), "wwn": reported(names[0] if names else None),
            "sizeBytes": reported(document.get("CapacityBytes")), "media": reported(document.get("MediaType")),
            "state": reported(part(document, "Status", "State"))}


def reported(value):
    if not isinstance(value, (str, int)) or str(value).strip().lower() in ("", "0", "unknown", "n/a", "na"):
        return NOT_REPORTED
    return value if isinstance(value, int) else value.strip()[:128]
