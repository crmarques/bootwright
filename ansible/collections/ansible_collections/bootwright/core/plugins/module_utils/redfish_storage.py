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

    def __init__(self, message, issue="storage"):
        super().__init__(message)
        self.issue = issue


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


def health_state(resource):
    """failed, unproved or ok; Critical health or a predicted failure is a failure."""
    status = resource.get("Status")
    if status is None:
        status = {}
    if not isinstance(status, dict):
        return "unproved"
    values = (status.get("Health"), status.get("HealthRollup"))
    if "Critical" in values or resource.get("FailurePredicted") is True:
        return "failed"
    return "ok" if all(value in (None, "OK") for value in values) else "unproved"


def _drive_state(drive):
    """Only an enabled, healthy drive that is no spare qualifies; Redfish permits a null spare type."""
    status = drive.get("Status")
    if (health_state(drive) != "ok" or not isinstance(status, dict) or status.get("State") != "Enabled"
            or hotspare_type(drive) not in ("missing", "None")):
        raise Unqualified("drive state")


def plain_drives(client, doing, *, raid=None, strict=True, unproved=None):
    """Yield direct drives only. A caller may explicitly qualify one RAID root.

    A strict traversal refuses a drive that is not enabled, healthy and
    unassigned. Otherwise the caller classifies each drive itself. With
    unproved, a gap in a controller, volume or drive is reported by its issue
    and the walk goes on, so every readable drive reaches the caller. A raid
    callback returns None for a volume it could not qualify.
    """
    def gap(message, issue="storage"):
        if unproved is None:
            raise Unqualified(message, issue)
        unproved(issue)

    system = client.system()
    storage_link = system.get("Storage", system.get("Storages"))
    if not storage_link:
        raise Unqualified("missing system storage link", "storage-link")
    storage_refs = collection(client, link(storage_link), MAX_STORAGE, doing)
    seen = set()
    for storage_ref in storage_refs:
        storage, _headers = client._read(storage_ref, doing=doing)
        try:
            volumes = collection(client, link(storage["Volumes"]), MAX_DRIVES, doing) if "Volumes" in storage else []
        except Unqualified as failure:
            gap(str(failure), failure.issue)
            volumes = None
        # An unverified volume leaves every listed drive to the caller.
        unverified = volumes is None or bool(volumes) and (raid is None or len(volumes) != 1)
        if volumes and unverified:
            gap("logical volumes present", "volume")
        if "Drives" not in storage:
            # A partial list must not erase a known volume or direct drive
            # from the evidence used to decide whether a boot is safe.
            gap("missing drives", "members" if volumes else "incomplete" if seen or len(storage_refs) > 1 else "drives")
            continue
        try:
            refs = references(client, storage, MAX_DRIVES, doing, "Drives")
        except Unqualified as failure:
            gap(str(failure), failure.issue)
            continue
        if seen.intersection(refs):
            gap("shared controller drive", "incomplete")
            refs = [reference for reference in refs if reference not in seen]
        members = set()
        if volumes and not unverified:
            members = raid(storage_ref, volumes[0], refs)
            if members is None:
                unverified, members = True, set()
        for reference in refs:
            seen.add(reference)
            if len(seen) > MAX_DRIVES:
                raise Unqualified("drive bound")
            if reference in members:
                continue
            drive, _headers = client._read(reference, doing=doing)
            try:
                own = "@odata.id" not in drive or client._own(link(drive), doing) == reference
            except Unqualified:
                own = False
            if not own:
                gap("conflicting drive reference")
            kind = drive.get("@odata.type")
            if not isinstance(kind, str) or not kind.startswith("#Drive.") or not kind.endswith(".Drive"):
                gap("drive type", "drive-type")
                continue
            if isinstance(drive.get("Status"), dict) and drive["Status"].get("State") == "Absent":
                continue
            links = drive.get("Links", {})
            if not isinstance(links, dict):
                gap("unreadable drive links")
                continue
            if volumes and not unverified and links.get("Volumes") != []:
                gap("unverified nonmember drive", "volume")
            if links.get("Volumes") or links.get("Volumes@odata.count") or "Volumes@odata.nextLink" in links:
                gap("drive backs a logical volume", "volume")
            if strict:
                _drive_state(drive)
            yield drive


def naa(body):
    """Read the single NAA durable identifier, if it is reported.

    An absent, null or placeholder identifier reports nothing.
    """
    identifiers = body.get("Identifiers", [])
    if identifiers is None:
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
        if name is None or name == "" or placeholder(name):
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
