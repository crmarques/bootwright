"""Read-only Redfish drive inventory and the pre-boot proof of the root drive.

Redfish storage is an optional shortcut (DEC-140). Only a complete inventory of
qualified drives can stand in for the RAM-only Linux inventory. Evidence this
reader cannot prove asks for that inventory and never refuses; only a positive
contradiction refuses.
"""

from __future__ import annotations

import hashlib
import json
import re

# Exact integer types reject bool in controller data and frozen requests.
# pylint: disable=unidiomatic-typecheck

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_storage


REFUSAL = "the root disk identity and any declared exact capacity could not be proved uniquely from the complete drive inventory"
LINUX = "linux-required"
# Positive contradictions of a fixed local drive.
CONTRADICTING = ("removable-true", "network-attached", "protocol-nonlocal", "chassis-link-conflict", "chassis-link-ambiguous")
# The issues that refuse before any boot.
REFUSING = ("fixed", "available", "drive-health", "volume-health")
# What Redfish could not prove, in the order it is named.
UNPROVED = ("identity-unproved", "capacity-unproved", "state-unproved", "health-unproved", "spare-unproved",
            "protocol-unproved", "media-unproved", "chassis-unproved", "removable-unproved", "volume-unproved",
            "storage-unproved", "drives-unproved")
SPARES = ("Dedicated", "Global", "Chassis")


class Refused(redfish_control.ControllerError):
    """An incomplete or ambiguous inventory proves no root disk."""


class InventoryRefused(Refused):
    """A fixed issue code can accompany an otherwise valid host observation."""

    def __init__(self, issue, status=None, evidence=None):
        super().__init__(REFUSAL)
        self.issue = issue
        self.status = status
        self.evidence = evidence


class Unproved(Refused):
    """Redfish could not prove the inventory, so the Linux inventory decides."""

    def __init__(self, reasons, status, drives):
        super().__init__(REFUSAL)
        self.reasons = [reason for reason in UNPROVED if reason in reasons]
        self.status = status
        self.drives = drives


def _selector(expected):
    if not isinstance(expected, dict):
        raise Refused(REFUSAL)
    wwn = expected.get("wwn", "")
    if "wwn" in expected and (not isinstance(wwn, str) or not wwn.startswith("0x")
                              or redfish_storage.NAA.fullmatch(wwn[2:]) is None or not int(wwn, 16)):
        raise Refused(REFUSAL)
    fields = set(expected)
    if fields == {"wwn"}:
        return wwn, "", None
    if fields not in ({"serialNumber", "sizeBytes"}, {"wwn", "serialNumber", "sizeBytes"}):
        raise Refused(REFUSAL)
    serial, size = expected["serialNumber"], expected["sizeBytes"]
    if (not isinstance(serial, str) or redfish_storage.SERIAL.fullmatch(serial) is None
            or type(size) is not int or not 4096 <= size <= redfish_storage.MAX_SIZE or size % 4096):
        raise Refused(REFUSAL)
    return wwn, serial, size


def prove(client, expected):
    """Prove each authored selector uniquely and require all to name the same drive.

    A root that Go admitted from the bound Linux report carries linuxProof. It
    needs only that Redfish does not contradict it: no refusal, and no drive
    Redfish identified by the same serial number or WWN with another size.
    """
    if isinstance(expected, dict) and "linuxProof" in expected:
        selector = dict(expected)
        proof = selector.pop("linuxProof")
        wwn, serial, size = _selector(selector)
        if not isinstance(proof, str) or re.fullmatch(r"[0-9a-f]{64}", proof) is None or not serial:
            raise Refused(REFUSAL)
        try:
            drives = inventory(client)
        except Unproved as unproved:
            drives = unproved.drives
        if any((disk["serialNumber"] == serial or wwn and disk["wwn"] == wwn) and disk["sizeBytes"] != size for disk in drives):
            raise Refused(REFUSAL)
        return
    if isinstance(expected, dict) and set(expected) == {"volumeProof", "wwn", "sizeBytes"}:
        for disk in inventory(client):
            if disk.get("volumeProof") and all(disk[key] == value for key, value in expected.items()):
                return
        raise Refused(REFUSAL)
    wwn, serial, size = _selector(expected)
    by_wwn, by_serial = [], []
    try:
        for index, drive in enumerate(redfish_storage.plain_drives(client, "reading the root disk inventory")):
            if wwn:
                reported = redfish_storage.naa(drive)
                if not reported:
                    raise Refused(REFUSAL)
                if reported == wwn:
                    if drive.get("Protocol") not in ("SAS", "SATA"):
                        raise Refused(REFUSAL)
                    by_wwn.append(index)
            if serial:
                reported = drive.get("SerialNumber")
                if not isinstance(reported, str) or redfish_storage.SERIAL.fullmatch(reported.strip()) is None:
                    raise Refused(REFUSAL)
                if reported.strip() == serial:
                    capacity = drive.get("CapacityBytes")
                    if type(capacity) is not int or capacity != size:
                        raise Refused(REFUSAL)
                    by_serial.append(index)
    except redfish_storage.Unqualified:
        raise Refused(REFUSAL) from None
    if (wwn and len(by_wwn) != 1 or serial and len(by_serial) != 1
            or wwn and serial and by_wwn != by_serial):
        raise Refused(REFUSAL)


def _fixed(client, drive, reverse):
    """Return the contradiction, if any, and the unproved fixed-drive evidence.

    Standard Redfish Drive has no Removable property, so without an explicit
    false a drive needs local protocol, media type and chassis evidence.
    """
    links = drive.get("Links", {})
    if (links.get("NetworkDeviceFunctions") or links.get("NetworkDeviceFunctions@odata.count")
            or "NetworkDeviceFunctions@odata.nextLink" in links):
        return "network-attached", []
    removable = drive.get("Removable")
    if removable is True:
        return "removable-true", []
    protocol = redfish_storage.enum_value(drive.get("Protocol"), redfish_storage.PROTOCOLS)
    if protocol in redfish_storage.NONLOCAL_PROTOCOLS:
        return "protocol-nonlocal", []
    try:
        linked = _chassis(client, drive, links, reverse)
    except redfish_storage.Unqualified:
        linked = "chassis-link-missing"
    if linked in CONTRADICTING:
        return linked, []
    if removable is False:
        return None, []
    unproved = [] if removable is None else ["removable-unproved"]
    if protocol not in redfish_storage.LOCAL_PROTOCOLS:
        unproved.append("protocol-unproved")
    if redfish_storage.enum_value(drive.get("MediaType"), redfish_storage.MEDIA_TYPES) not in redfish_storage.MEDIA_TYPES:
        unproved.append("media-unproved")
    if linked:
        unproved.append("chassis-unproved")
    return None, unproved


def _chassis(client, drive, links, reverse):
    system_links = client.system().get("Links")
    if not isinstance(system_links, dict) or not system_links.get("Chassis"):
        return "chassis-link-missing"
    doing = "checking the drive chassis"
    chassis = redfish_storage.references(client, system_links, redfish_storage.MAX_STORAGE, doing, "Chassis")
    if "Chassis" in links:
        return None if client._own(redfish_storage.link(links["Chassis"]), doing) in chassis else "chassis-link-conflict"
    if "@odata.id" not in drive:
        return "chassis-reverse-missing"
    ref = client._own(redfish_storage.link(drive), doing)
    for case in chassis:
        if case in reverse:
            continue
        body, _headers = client._read(case, doing=doing)
        linked = body.get("Links", {})
        if not isinstance(linked, dict):
            return "chassis-link-conflict"
        drives = set()
        if "Drives" in linked:
            drives.update(redfish_storage.references(client, linked, redfish_storage.MAX_DRIVES, doing, "Drives"))
        if "Drives" in body:
            drives.update(redfish_storage.collection(client, redfish_storage.link(body["Drives"]), redfish_storage.MAX_DRIVES, doing))
        reverse[case] = drives
    count = sum(ref in reverse[case] for case in chassis)
    return None if count == 1 else "chassis-reverse-missing" if count == 0 else "chassis-link-ambiguous"


def _classify(client, drive, reverse):
    """Return the drive's identity, if Redfish reported it, and what Redfish left unproved.

    A contradiction raises InventoryRefused.
    """
    summary = redfish_storage.status_summary(drive)
    health = redfish_storage.health_state(drive)
    if health == "failed":
        raise InventoryRefused("drive-health", summary)
    spare = redfish_storage.hotspare_type(drive)
    if spare in SPARES:
        raise InventoryRefused("available", summary)
    contradiction, unproved = _fixed(client, drive, reverse)
    if contradiction:
        raise InventoryRefused("fixed", summary, contradiction)
    status = drive.get("Status")
    if not isinstance(status, dict) or status.get("State") != "Enabled":
        unproved.append("state-unproved")
    if health != "ok":
        unproved.append("health-unproved")
    if spare == "unrecognized":
        unproved.append("spare-unproved")
    serial = redfish_storage.serial_state(drive.get("SerialNumber"))
    capacity = redfish_storage.capacity_state(drive.get("CapacityBytes"))
    if serial != "reported":
        unproved.append("identity-unproved")
    if capacity != "reported":
        unproved.append("capacity-unproved")
    try:
        wwn = redfish_storage.naa(drive)
    except redfish_storage.Unqualified:
        wwn = ""
        unproved.append("identity-unproved")
    if serial != "reported" or capacity != "reported":
        return None, unproved
    model = drive.get("Model")
    if not isinstance(model, str) or len(model) > 256 or not model.isprintable() or redfish_storage.placeholder(model):
        model = ""
    return {"serialNumber": drive["SerialNumber"].strip(), "wwn": wwn, "sizeBytes": drive["CapacityBytes"],
            "model": model.strip()}, unproved


def _healthy(client, resource, ref, kind):
    if redfish_storage.health_state(resource) == "failed":
        raise InventoryRefused("volume-health", redfish_storage.status_summary(resource))
    datatype = resource.get("@odata.type")
    status = resource.get("Status")
    if (not isinstance(datatype, str) or not datatype.startswith("#" + kind + ".")
            or not datatype.endswith("." + kind) or client._own(resource.get("@odata.id", ref), "checking the RAID resource") != ref
            or not isinstance(status, dict) or status.get("State") != "Enabled"
            or status.get("Health") != "OK" or status.get("HealthRollup", "OK") != "OK"):
        raise InventoryRefused("volume")


def _local_volume(client, controller, ref, refs, reverse):
    """Bind a healthy logical unit to its local members without exposing their selectors."""
    doing = "checking local RAID membership"
    volume, _headers = client._read(ref, doing=doing)
    _healthy(client, volume, ref, "Volume")
    raid = volume.get("RAIDType")
    wwn = redfish_storage.naa(volume)
    size = volume.get("CapacityBytes")
    links = volume.get("Links")
    if (not wwn or type(size) is not int or not 4096 <= size <= redfish_storage.MAX_SIZE or size % 4096
            or not isinstance(raid, str) or not re.fullmatch(r"RAID[0-9]+", raid)
            or volume.get("ReadOnly") or not isinstance(links, dict) or not links.get("Drives")):
        raise InventoryRefused("volume")
    members = redfish_storage.references(client, links, redfish_storage.MAX_DRIVES, doing, "Drives")
    if not members or not set(members).issubset(refs):
        raise InventoryRefused("members")
    identities = []
    serials, names = set(), {wwn}
    for member in sorted(members):
        drive, _headers = client._read(member, doing=doing)
        _healthy(client, drive, member, "Drive")
        if redfish_storage.hotspare_type(drive) in SPARES:
            raise InventoryRefused("available", redfish_storage.status_summary(drive))
        contradiction, unproved = _fixed(client, drive, reverse)
        if contradiction:
            raise InventoryRefused("fixed", redfish_storage.status_summary(drive), contradiction)
        serial = drive.get("SerialNumber")
        name = redfish_storage.naa(drive)
        back = drive.get("Links", {})
        if (not isinstance(back, dict) or drive.get("Protocol") not in redfish_storage.LOCAL_PROTOCOLS or unproved
                or redfish_storage.hotspare_type(drive) not in ("missing", "None")
                or not isinstance(serial, str) or not redfish_storage.SERIAL.fullmatch(serial.strip())
                or serial.strip() in serials or name and name in names):
            raise InventoryRefused("members")
        if any(key.startswith("Volumes") for key in back):
            if redfish_storage.references(client, back, redfish_storage.MAX_DRIVES, doing, "Volumes") != [ref]:
                raise InventoryRefused("members")
        serials.add(serial.strip())
        if name:
            names.add(name)
        identities.append((member, serial.strip(), name))
    proof = hashlib.sha256(json.dumps([controller, ref, raid, wwn, size, identities]).encode()).hexdigest()
    return {"serialNumber": "", "wwn": wwn, "sizeBytes": size, "volumeProof": proof}, members, serials, names


def observe_inventory(client):
    """A qualified inventory, the Redfish drives that Linux must decide, or a contradiction."""
    try:
        return {"drives": inventory(client)}
    except Unproved as unproved:
        result = {"diskIssue": LINUX, "drives": unproved.drives, "driveEvidence": unproved.reasons}
        if unproved.status:
            result["driveStatus"] = unproved.status
        return result
    except InventoryRefused as failure:
        result = {"diskIssue": failure.issue}
        if failure.status:
            result["driveStatus"] = failure.status
        if failure.evidence:
            result["driveEvidence"] = [failure.evidence]
        return result


def inventory(client):
    """Every present drive, when Redfish proves all of them.

    Otherwise Unproved carries the reasons and the drives Redfish identified,
    and a contradiction raises InventoryRefused. Every readable drive is
    checked for a contradiction first. An inventory reports identities only.
    It cannot certify an empty disk.
    """
    result, reasons, status = [], [], []
    reverse = {}
    volume = []
    reserved_serials, reserved_names = set(), set()

    def gap(issue):
        reasons.append("volume-unproved" if issue in ("volume", "members", "naa") else "storage-unproved")

    def qualify(controller, ref, refs):
        if volume:
            gap("volume")
            return None
        try:
            item, members, serials, names = _local_volume(client, controller, ref, refs, reverse)
        except InventoryRefused as failure:
            if failure.issue in REFUSING:
                raise
            gap("volume")
            return None
        except redfish_storage.Unqualified:
            gap("volume")
            return None
        volume.append(item)
        reserved_serials.update(serials)
        reserved_names.update(names)
        return members

    try:
        for drive in redfish_storage.plain_drives(client, "reading the machine disk inventory", raid=qualify, strict=False, unproved=gap):
            record, unproved = _classify(client, drive, reverse)
            if unproved and not status:
                status.append(redfish_storage.status_summary(drive))
            reasons.extend(unproved)
            if record:
                result.append(record)
    except redfish_storage.Unqualified as failure:
        gap(failure.issue)
    if any(item["serialNumber"] in reserved_serials or item["wwn"] in reserved_names for item in result):
        reasons.append("volume-unproved")
    result.extend(volume)
    if not result and not reasons:
        reasons.append("drives-unproved")
    result.sort(key=lambda disk: disk["serialNumber"])
    if reasons:
        raise Unproved(reasons, status[0] if status else None, result)
    return result
