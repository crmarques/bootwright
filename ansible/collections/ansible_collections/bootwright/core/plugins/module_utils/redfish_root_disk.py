"""Read-only proof of one serial-selected whole drive before agent boot."""

from __future__ import annotations

import hashlib
import json
import re

# Exact integer types reject bool in controller data and frozen requests.
# pylint: disable=unidiomatic-typecheck

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_storage


REFUSAL = "the root disk identity and any declared exact capacity could not be proved uniquely from the complete drive inventory"


class Refused(redfish_control.ControllerError):
    """An incomplete or ambiguous inventory proves no root disk."""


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
    """Prove each authored selector uniquely and require all to name the same drive."""
    if isinstance(expected, dict) and ("linuxIssue" in expected or "volumeProof" in expected and "serialNumber" in expected):
        # Go has verified the OS-visible serial in the bound RAM report.
        # Re-read BMC evidence immediately before boot. Never compare that
        # serial with the serial of a backing SSD.
        selector = dict(expected)
        issue = selector.pop("linuxIssue", None)
        volume = selector.pop("volumeProof", None)
        if issue == "state-pending":
            proof = selector.pop("diskProof", None)
            wwn, serial, size = _selector(selector)
            current = observe_inventory(client)
            if (not proof or proof != current.get("diskProof") or not wwn or not serial or not size
                    or current.get("diskIssue") != issue):
                raise Refused(REFUSAL)
            drives = current["drives"]
            matches = [d for d in drives if d["sizeBytes"] == size and d.get("volumeProof") == volume
                       and (not d["wwn"] or d["wwn"] == wwn) and (d["serialNumber"] == serial or volume and not d["serialNumber"])]
            if (drives and len(matches) != 1) or (not drives and volume):
                raise Refused(REFUSAL)
            return
        wwn, serial, size = _selector(selector)
        if not wwn or not serial or not size:
            raise Refused(REFUSAL)
        if issue is not None:
            if volume is not None or issue not in ("storage-link", "empty", "drives"):
                raise Refused(REFUSAL)
            try:
                inventory(client)
            except InventoryRefused as failure:
                if failure.issue == issue:
                    return
            raise Refused(REFUSAL)
        expected = {"volumeProof": volume, "wwn": wwn, "sizeBytes": size}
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
                    if drive.get("Protocol") not in ("SAS", "SATA") or not _available(drive):
                        raise Refused(REFUSAL)
                    by_wwn.append(index)
            if serial:
                reported = drive.get("SerialNumber")
                if not isinstance(reported, str) or redfish_storage.SERIAL.fullmatch(reported.strip()) is None:
                    raise Refused(REFUSAL)
                if reported.strip() == serial:
                    capacity = drive.get("CapacityBytes")
                    if type(capacity) is not int or capacity != size or not _available(drive):
                        raise Refused(REFUSAL)
                    by_serial.append(index)
    except redfish_storage.Unqualified:
        raise Refused(REFUSAL) from None
    if (wwn and len(by_wwn) != 1 or serial and len(by_serial) != 1
            or wwn and serial and by_wwn != by_serial):
        raise Refused(REFUSAL)


def _available(drive):
    return drive["Status"]["State"] == "Enabled" and drive.get("HotspareType", "None") == "None"


class InventoryRefused(Refused):
    """A fixed issue code can accompany an otherwise valid host observation."""

    def __init__(self, issue, status=None):
        super().__init__(REFUSAL)
        self.issue = issue
        self.status = status


def _fixed(client, drive, reverse):
    """Standard Redfish Drive has no Removable property. Require positive local evidence."""
    links = drive.get("Links", {})
    if (links.get("NetworkDeviceFunctions") or links.get("NetworkDeviceFunctions@odata.count")
            or "NetworkDeviceFunctions@odata.nextLink" in links):
        return False
    if "Removable" in drive:
        return drive["Removable"] is False
    system_links = client.system().get("Links")
    if (drive.get("Protocol") not in ("SAS", "SATA", "NVMe") or drive.get("MediaType") not in ("HDD", "SSD")
            or not isinstance(system_links, dict) or not system_links.get("Chassis")):
        return False
    doing = "checking the drive chassis"
    chassis = redfish_storage.references(client, system_links, redfish_storage.MAX_STORAGE, doing, "Chassis")
    if "Chassis" in links:
        return client._own(redfish_storage.link(links["Chassis"]), doing) in chassis
    if "@odata.id" not in drive:
        return False
    ref = client._own(redfish_storage.link(drive), doing)
    for case in chassis:
        if case in reverse:
            continue
        body, _headers = client._read(case, doing=doing)
        linked = body.get("Links", {})
        if not isinstance(linked, dict):
            return False
        drives = set()
        if "Drives" in linked:
            drives.update(redfish_storage.references(client, linked, redfish_storage.MAX_DRIVES, doing, "Drives"))
        if "Drives" in body:
            drives.update(redfish_storage.collection(client, redfish_storage.link(body["Drives"]), redfish_storage.MAX_DRIVES, doing))
        reverse[case] = drives
    return sum(ref in reverse[case] for case in chassis) == 1


def _healthy(client, resource, ref, kind):
    datatype = resource.get("@odata.type")
    status = resource.get("Status")
    if (not isinstance(datatype, str) or not datatype.startswith("#" + kind + ".")
            or not datatype.endswith("." + kind) or client._own(resource.get("@odata.id", ref), "checking the RAID resource") != ref
            or resource.get("FailurePredicted") is True or not isinstance(status, dict) or status.get("State") != "Enabled"
            or status.get("Health") != "OK" or status.get("HealthRollup", "OK") != "OK"):
        raise InventoryRefused("volume-health")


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
        serial = drive.get("SerialNumber")
        name = redfish_storage.naa(drive)
        back = drive.get("Links", {})
        if (not isinstance(back, dict) or not _available(drive) or drive.get("Protocol") not in ("SAS", "SATA", "NVMe")
                or not _fixed(client, drive, reverse)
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
    """Return either a complete result, a bound cold inventory, or a refusal."""
    pending = [] if client.power_state() == "Off" else None
    try:
        drives = inventory(client, pending=pending)
    except InventoryRefused as failure:
        result = {"diskIssue": failure.issue}
        if failure.status or pending:
            result["driveStatus"] = failure.status or pending[0][1]
        return result
    result = {"drives": drives}
    if pending:
        encoded = json.dumps([sorted(pending), drives], sort_keys=True).encode()
        result.update(diskIssue="state-pending", driveStatus=pending[0][1], diskProof=hashlib.sha256(encoded).hexdigest())
    return result


def inventory(client, *, pending=None):
    """An inventory reports identities only. It cannot certify an empty disk."""
    result = []
    reverse = {}
    volume = []
    reserved_serials, reserved_names = set(), set()

    def qualify(controller, ref, refs):
        if volume:
            raise InventoryRefused("volume")
        item, members, serials, names = _local_volume(client, controller, ref, refs, reverse)
        volume.append(item)
        reserved_serials.update(serials)
        reserved_names.update(names)
        return members

    try:
        for drive in redfish_storage.plain_drives(client, "reading the machine disk inventory", raid=qualify, pending=pending):
            if drive.get("HotspareType", "None") != "None":
                raise InventoryRefused("available")
            if not _fixed(client, drive, reverse):
                raise InventoryRefused("fixed")
            size = drive.get("CapacityBytes")
            serial = drive.get("SerialNumber")
            model = drive.get("Model", "")
            if (not isinstance(serial, str) or not redfish_storage.SERIAL.fullmatch(serial.strip())
                    or type(size) is not int or not 4096 <= size <= redfish_storage.MAX_SIZE
                    or not isinstance(model, str) or len(model) > 256 or not model.isprintable() and model):
                raise InventoryRefused("identity")
            result.append({"serialNumber": serial.strip(), "wwn": redfish_storage.naa(drive),
                           "model": model.strip(), "sizeBytes": size})
    except redfish_storage.Unqualified as failure:
        raise InventoryRefused(failure.issue, failure.status) from None
    if any(item["serialNumber"] in reserved_serials or item["wwn"] in reserved_names for item in result):
        raise InventoryRefused("members")
    result.extend(volume)
    if not result and not pending:
        raise InventoryRefused("empty")
    return sorted(result, key=lambda disk: disk["serialNumber"])
