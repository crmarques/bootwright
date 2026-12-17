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
            # A root that Go matched to an unidentified drive matches no identified one.
            unmatched = (not matches and current.get("unidentified") and not volume
                         and not any(d["serialNumber"] == serial or d["wwn"] and d["wwn"] == wwn for d in drives))
            if (drives and len(matches) != 1 and not unmatched) or (not drives and volume):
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


class InventoryRefused(Refused):
    """A fixed issue code can accompany an otherwise valid host observation."""

    def __init__(self, issue, status=None, evidence=None):
        super().__init__(REFUSAL)
        self.issue = issue
        self.status = status
        self.evidence = evidence


# Unproved fixed evidence on a cold, state-pending drive defers to the Linux
# inventory. Contradicting evidence always refuses.
DEFERRABLE = ("protocol-unproved", "media-unproved", "chassis-link-missing", "chassis-reverse-missing")
# A cold, state-pending drive without a usable serial or capacity is counted,
# not identified, and the Linux inventory must account for it.
UNIDENTIFIED = ("identity-unproved", "capacity-unproved")
CONTRADICTING = ("removable-true", "removable-unrecognized", "network-attached", "protocol-nonlocal",
                 "chassis-link-conflict", "chassis-link-ambiguous")


def _fixed(client, drive, reverse):
    """Return None for a proved fixed local drive, else the first contradicting or unproved evidence.

    Standard Redfish Drive has no Removable property, so require positive
    local evidence. A contradiction outranks unproved evidence.
    """
    links = drive.get("Links", {})
    if (links.get("NetworkDeviceFunctions") or links.get("NetworkDeviceFunctions@odata.count")
            or "NetworkDeviceFunctions@odata.nextLink" in links):
        return "network-attached"
    if "Removable" in drive:
        if drive["Removable"] is False:
            return None
        return "removable-true" if drive["Removable"] is True else "removable-unrecognized"
    protocol = redfish_storage.enum_value(drive.get("Protocol"), redfish_storage.PROTOCOLS)
    if protocol in redfish_storage.NONLOCAL_PROTOCOLS:
        return "protocol-nonlocal"
    missing = []
    if protocol not in redfish_storage.LOCAL_PROTOCOLS:
        missing.append("protocol-unproved")
    if redfish_storage.enum_value(drive.get("MediaType"), redfish_storage.MEDIA_TYPES) not in redfish_storage.MEDIA_TYPES:
        missing.append("media-unproved")
    linked = _chassis(client, drive, links, reverse)
    if linked in CONTRADICTING:
        return linked
    if linked:
        missing.append(linked)
    return missing[0] if missing else None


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
        redfish_storage.check_spare(drive)
        serial = drive.get("SerialNumber")
        name = redfish_storage.naa(drive)
        back = drive.get("Links", {})
        if (not isinstance(back, dict) or drive.get("Protocol") not in redfish_storage.LOCAL_PROTOCOLS
                or _fixed(client, drive, reverse) is not None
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
    deferred, unidentified = [], []
    try:
        drives = inventory(client, pending=pending, deferred=deferred, unidentified=unidentified)
    except InventoryRefused as failure:
        result = {"diskIssue": failure.issue}
        if failure.status or pending:
            result["driveStatus"] = failure.status or pending[0][1]
        if failure.evidence:
            result["fixedEvidence"] = [failure.evidence]
        return result
    result = {"drives": drives}
    if pending:
        bound = [sorted(pending), drives]
        if deferred or unidentified:
            # Bind which drive lacked which evidence, so a changed BMC answer is a new proof.
            bound.append(sorted(deferred))
            reasons = {reason for _serial, reason in deferred}
            if unidentified:
                bound.append(sorted(unidentified))
                reasons.update(reason for _ref, missing in unidentified for reason in missing)
                result["unidentified"] = len(unidentified)
            named = [reason for reason in UNIDENTIFIED if reason in reasons]
            result["fixedEvidence"] = named + sorted(reasons.difference(named))
        encoded = json.dumps(bound, sort_keys=True).encode()
        result.update(diskIssue="state-pending", driveStatus=pending[0][1], diskProof=hashlib.sha256(encoded).hexdigest())
    return result


def _cold(drive, pending):
    status = drive.get("Status")
    return pending is not None and (not isinstance(status, dict) or status.get("State") in (None, "StandbyOffline"))


def _identity(drive, cold, unidentified):
    """Return the reasons a cold drive is unidentified, or refuse invalid identity."""
    serial = redfish_storage.serial_state(drive.get("SerialNumber"))
    capacity = redfish_storage.capacity_state(drive.get("CapacityBytes"))
    model = drive.get("Model")
    if "invalid" in (serial, capacity) or model is not None and (
            not isinstance(model, str) or len(model) > 256 or not model.isprintable()):
        raise InventoryRefused("identity")
    reasons = [reason for reason, state in (("identity-unproved", serial), ("capacity-unproved", capacity))
               if state != "reported"]
    if reasons and (not cold or unidentified is None):
        raise InventoryRefused("identity")
    return reasons


def inventory(client, *, pending=None, deferred=None, unidentified=None):
    """An inventory reports identities only. It cannot certify an empty disk.

    A cold inventory may defer missing fixed evidence of a state-pending
    drive to the Linux inventory only when the caller collects it in
    deferred, and a missing or placeholder identity only when the caller
    collects the drive in unidentified. Contradicting evidence and a
    malformed identity always refuse.
    """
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
            cold = deferred is not None and _cold(drive, pending)
            missing = _fixed(client, drive, reverse)
            if missing and (not cold or missing not in DEFERRABLE):
                raise InventoryRefused("fixed", redfish_storage.status_summary(drive), missing)
            reasons = _identity(drive, cold, unidentified)
            wwn = redfish_storage.naa(drive, cold=cold)
            if reasons:
                # A cold drive is always pending, so its reference is the last one recorded.
                unidentified.append((pending[-1][0], reasons + ([missing] if missing else [])))
                continue
            serial = drive["SerialNumber"].strip()
            model = drive.get("Model") or ""
            if missing:
                deferred.append((serial, missing))
            result.append({"serialNumber": serial, "wwn": wwn, "sizeBytes": drive["CapacityBytes"],
                           "model": "" if redfish_storage.placeholder(model) else model.strip()})
    except redfish_storage.Unqualified as failure:
        raise InventoryRefused(failure.issue, failure.status, failure.evidence) from None
    if any(item["serialNumber"] in reserved_serials or item["wwn"] in reserved_names for item in result):
        raise InventoryRefused("members")
    result.extend(volume)
    if not result and not pending:
        raise InventoryRefused("empty")
    return sorted(result, key=lambda disk: disk["serialNumber"])
