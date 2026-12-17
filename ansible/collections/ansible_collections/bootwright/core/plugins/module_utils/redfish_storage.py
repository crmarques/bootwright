"""Bounded read-only Redfish Storage traversal and drive classification."""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.plugins.module_utils import redfish_discovery

MAX_STORAGE = 32
MAX_DRIVES = 256
MAX_SIZE = 64 << 40
SERIAL = re.compile(r"[A-Za-z0-9._:+/=-]{1,256}")
NAA = re.compile(r"[0-9a-f]{16}(?:[0-9a-f]{16})?")
STATES = ("Enabled", "StandbyOffline", "StandbySpare", "Disabled", "UnavailableOffline", "Absent",
          "Starting", "Deferring", "Quiesced", "Updating", "Testing", "InTest", "Qualified", "Discovery", "Quiescing")
HEALTH = ("OK", "Warning", "Critical")
# Redfish Protocol enum. Only the local set proves a fixed drive. The nonlocal
# set contradicts one. Every other value proves nothing either way.
LOCAL_PROTOCOLS = ("SAS", "SATA", "NVMe")
NONLOCAL_PROTOCOLS = ("USB", "UHCI", "FC", "FCoE", "FCP", "FICON", "iSCSI", "NVMeOverFabrics", "SMB", "NFSv3",
                      "NFSv4", "HTTP", "HTTPS", "FTP", "SFTP", "TFTP", "iWARP", "RoCE", "RoCEv2", "InfiniBand",
                      "Ethernet", "TCP", "UDP", "GenZ")
PROTOCOLS = LOCAL_PROTOCOLS + NONLOCAL_PROTOCOLS + (
    "PCIe", "AHCI", "I2C", "MultiProtocol", "OEM", "DisplayPort", "HDMI", "VGA", "DVI", "NVLink", "CXL", "UPI",
    "QPI", "eMMC")
MEDIA_TYPES = ("HDD", "SSD", "SMR")
# Text a BMC reports in place of an identity it has not read, compared
# case-insensitively after trimming. Never echoed.
PLACEHOLDERS = ("unknown", "n/a", "na", "0")


class Unqualified(ValueError):
    """The inventory cannot prove the requested storage facts."""

    def __init__(self, message, issue="storage", status=None, evidence=None):
        super().__init__(message)
        self.issue = issue
        self.status = status
        self.evidence = evidence


def link(value):
    reference = value.get("@odata.id") if isinstance(value, dict) else None
    if not isinstance(reference, str) or not 1 <= len(reference) <= 2048 or reference != reference.strip():
        raise Unqualified("unreadable link")
    return reference


def references(client, body, limit, doing, key="Members"):
    members = redfish_discovery.complete_members(body, limit, key)
    if members is None:
        raise Unqualified("incomplete collection", "incomplete")
    refs = [client._own(link(member), doing) for member in members]
    if len(set(refs)) != len(refs):
        raise Unqualified("duplicate member")
    return refs


def collection(client, reference, limit, doing):
    body, _headers = client._read(reference, doing=doing)
    return references(client, body, limit, doing)


def _reported(value, allowed):
    if value is None:
        return "missing"
    return value if value in allowed else "unrecognized"


def enum_value(value, known):
    """A known enum value, or missing, empty or unrecognized; never another BMC string."""
    if value == "":
        return "empty"
    return value if isinstance(value, str) and value in known else _reported(value, ())


def placeholder(value):
    """Blank text or a bounded placeholder string; never an empty string."""
    return isinstance(value, str) and value != "" and (not value.strip() or value.strip().lower() in PLACEHOLDERS)


def serial_state(value):
    """reported, missing, placeholder or invalid; never the serial itself."""
    if value is None or value == "":
        return "missing"
    if placeholder(value):
        return "placeholder"
    return "reported" if isinstance(value, str) and SERIAL.fullmatch(value.strip()) else "invalid"


def capacity_state(value):
    """reported, missing, placeholder or invalid; never the capacity itself."""
    if value is None or value == "":
        return "missing"
    if type(value) is int and value == 0 or placeholder(value):  # pylint: disable=unidiomatic-typecheck
        return "placeholder"
    if type(value) is not int or not 4096 <= value <= MAX_SIZE or value % 512:  # pylint: disable=unidiomatic-typecheck
        return "invalid"
    return "reported"


def identity_state(drive):
    """The worst of the serial and capacity states, never the values."""
    states = {serial_state(drive.get("SerialNumber")), capacity_state(drive.get("CapacityBytes"))}
    return next((state for state in ("invalid", "placeholder", "missing") if state in states), "reported")


def status_summary(resource):
    """Only recognized status codes may leave the controller adapter."""
    status = resource.get("Status")
    if not isinstance(status, dict):
        status = {}
    return {"state": _reported(status.get("State"), STATES), "health": _reported(status.get("Health"), HEALTH),
            "rollup": _reported(status.get("HealthRollup"), HEALTH)}


def hotspare_type(drive):
    return _reported(drive.get("HotspareType"), ("None", "Global", "Chassis", "Dedicated"))


def check_spare(drive):
    # Redfish permits null. Neither null nor omission proves an enabled drive.
    spare = hotspare_type(drive)
    if spare not in ("missing", "None"):
        issue = "spare-type" if spare == "unrecognized" else "available"
        raise Unqualified("spare drive designation", issue, status_summary(drive))


def _drive_state(drive, reference, pending):
    """Defer only absent state information on an explicitly cold inventory."""
    status = drive.get("Status")
    if status is None:
        status = {}
    if not isinstance(status, dict):
        raise Unqualified("malformed drive status", "state")
    state = status.get("State")
    summary = status_summary(drive)
    if any(status.get(key) not in (None, "OK") for key in ("Health", "HealthRollup")) or drive.get("FailurePredicted") is True:
        raise Unqualified("drive health", "drive-health", summary)
    if state != "Enabled" and (pending is None or state not in (None, "StandbyOffline")):
        # A warm drive without state or identity can only be confirmed powered off.
        states = {serial_state(drive.get("SerialNumber")), capacity_state(drive.get("CapacityBytes"))}
        unread = state is None and pending is None and "invalid" not in states and states != {"reported"}
        raise Unqualified("drive state", "state", summary, "identity-unproved" if unread else None)
    check_spare(drive)
    if state == "Enabled":
        return True
    if any(k.startswith("NetworkDeviceFunctions") for k in drive.get("Links", {})):
        raise Unqualified("nonlocal drive", "fixed", summary, "network-attached")
    if drive.get("Removable", False) is not False:
        evidence = "removable-true" if drive["Removable"] is True else "removable-unrecognized"
        raise Unqualified("removable drive", "fixed", summary, evidence)
    pending.append((reference, summary))
    # A slot with no drive attributes is not evidence of presence or absence.
    # Linux must still account for every whole disk and every known selector.
    if state is None and all(drive.get(k) in (None, "", [], 0) and drive.get(k) is not False for k in (
            "SerialNumber", "Identifiers", "CapacityBytes", "Model", "MediaType", "Protocol", "PartNumber")):
        return False
    return True


def plain_drives(client, doing, *, raid=None, pending=None):
    """Yield direct drives only. A caller may explicitly qualify one RAID root."""
    system = client.system()
    storage_link = system.get("Storage", system.get("Storages"))
    if not storage_link:
        raise Unqualified("missing system storage link", "storage-link")
    storage_refs = collection(client, link(storage_link), MAX_STORAGE, doing)
    seen = set()
    for storage_ref in storage_refs:
        storage, _headers = client._read(storage_ref, doing=doing)
        volumes = collection(client, link(storage["Volumes"]), MAX_DRIVES, doing) if "Volumes" in storage else []
        if volumes and (raid is None or len(volumes) != 1):
            raise Unqualified("logical volumes present", "volume")
        if "Drives" not in storage:
            # A partial list must not erase a known volume or direct drive
            # from the evidence used to decide whether a boot is safe.
            issue = "members" if volumes else "incomplete" if seen or len(storage_refs) > 1 else "drives"
            raise Unqualified("missing drives", issue)
        refs = references(client, storage, MAX_DRIVES, doing, "Drives")
        if seen.intersection(refs):
            raise Unqualified("shared controller drive", "incomplete")
        members = raid(storage_ref, volumes[0], refs) if volumes else set()
        for reference in refs:
            seen.add(reference)
            if len(seen) > MAX_DRIVES:
                raise Unqualified("drive bound")
            if reference in members:
                continue
            drive, _headers = client._read(reference, doing=doing)
            if "@odata.id" in drive and client._own(link(drive), doing) != reference:
                raise Unqualified("conflicting drive reference")
            kind = drive.get("@odata.type")
            if not isinstance(kind, str) or not kind.startswith("#Drive.") or not kind.endswith(".Drive"):
                raise Unqualified("drive type", "drive-type")
            if isinstance(drive.get("Status"), dict) and drive["Status"].get("State") == "Absent":
                continue
            links = drive.get("Links", {})
            if not isinstance(links, dict):
                raise Unqualified("unreadable drive links")
            if volumes and links.get("Volumes") != []:
                raise Unqualified("unverified nonmember drive", "volume")
            if links.get("Volumes") or links.get("Volumes@odata.count") or "Volumes@odata.nextLink" in links:
                raise Unqualified("drive backs a logical volume", "volume")
            if _drive_state(drive, reference, pending):
                yield drive


def naa(body, cold=False):
    """Read the single NAA durable identifier, if it is reported.

    On a cold drive an absent, null or placeholder identifier reports nothing.
    """
    identifiers = body.get("Identifiers", [])
    if cold and identifiers is None:
        identifiers = []
    if not isinstance(identifiers, list) or len(identifiers) > 32:
        raise Unqualified("unreadable identifiers", "naa")
    names = []
    for item in identifiers:
        if not isinstance(item, dict):
            raise Unqualified("unreadable identifier", "naa")
        if item.get("DurableNameFormat") != "NAA":
            continue
        name = item.get("DurableName")
        if cold and (name is None or name == "" or placeholder(name)):
            continue
        if not isinstance(name, str) or not name.isascii():
            raise Unqualified("invalid NAA", "naa")
        # Accept only complete hexadecimal identifiers or colon-delimited octets.
        name = re.sub(r"^(?:naa[.]|0x)", "", name.lower())
        if len(name) in (23, 47) and re.fullmatch(r"[0-9a-f]{2}(?::[0-9a-f]{2})+", name):
            name = name.replace(":", "")
        if NAA.fullmatch(name) is None or not int(name, 16):
            raise Unqualified("invalid NAA", "naa")
        names.append("0x" + name)
    if len(names) > 1:
        raise Unqualified("ambiguous NAA", "naa")
    return names[0] if names else ""
