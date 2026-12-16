"""Read-only proof of one serial-selected whole drive before agent boot."""

from __future__ import annotations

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

    def __init__(self, issue):
        super().__init__(REFUSAL)
        self.issue = issue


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


def inventory(client):
    """An inventory reports identities only. It cannot certify an empty disk."""
    result = []
    reverse = {}
    try:
        for drive in redfish_storage.plain_drives(client, "reading the machine disk inventory"):
            if not _available(drive):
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
        raise InventoryRefused(failure.issue) from None
    if not result:
        raise InventoryRefused("empty")
    return sorted(result, key=lambda disk: disk["serialNumber"])
