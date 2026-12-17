"""The state-pending disk proof keeps the bytes a recorded inspection holds.

Fixed-drive evidence is named from a bounded vocabulary. On a powered-off
host, unproved evidence of a state-pending drive defers to the Linux
inventory; contradicting evidence refuses at once.
"""

from __future__ import annotations

import copy

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk

PENDING = ("/redfish/v1/Systems/1/Storage/1/Drives/2", "Starting")
DRIVES = [{"serialNumber": "S1", "wwn": "", "model": "m", "sizeBytes": 4096}]
# sha256 of json.dumps([[PENDING], DRIVES], sort_keys=True) with json's default separators.
RECORDED = "f028f597709d475dd0d7acb6c7604c158dc5c93864e030e9b7514fe8b40b7e59"


class PoweredOff:
    def power_state(self):
        return "Off"


def test_the_pending_disk_proof_matches_the_recorded_digest(monkeypatch):
    def inventory(client, pending=None, deferred=None, unidentified=None):
        pending.append(PENDING)
        return list(DRIVES)

    monkeypatch.setattr(redfish_root_disk, "inventory", inventory)
    observed = redfish_root_disk.observe_inventory(PoweredOff())
    assert observed == {"drives": DRIVES, "diskIssue": "state-pending", "driveStatus": "Starting", "diskProof": RECORDED}


STORAGE = "/redfish/v1/Systems/1/Storage"
DRIVE = STORAGE + "/1/Drives/1"
CHASSIS = "/redfish/v1/Chassis/1"
OTHER = "/redfish/v1/Chassis/2"


class Bmc:
    """A synthetic Redfish system with one direct drive."""

    def __init__(self, power="Off", drive=None, system_links=None, resources=None):
        self.power = power
        self.system_links = {"Chassis": [{"@odata.id": CHASSIS}]} if system_links is None else system_links
        self.drive = {"@odata.id": DRIVE, "@odata.type": "#Drive.v1_17_0.Drive", "Protocol": "SAS", "MediaType": "SSD",
                      "Links": {"Chassis": {"@odata.id": CHASSIS}}, "SerialNumber": "alpha", "CapacityBytes": 8192}
        self.drive.update(drive or {})
        self.resources = {STORAGE: {"Members": [{"@odata.id": STORAGE + "/1"}]},
                          STORAGE + "/1": {"Drives": [{"@odata.id": DRIVE}]},
                          DRIVE: self.drive, CHASSIS: {"Links": {"Drives": []}}, OTHER: {"Links": {"Drives": []}}}
        self.resources.update(resources or {})

    def power_state(self):
        return self.power

    def system(self):
        return {"Storage": {"@odata.id": STORAGE}, "Links": self.system_links}

    def _own(self, link, _doing):
        return link

    def _read(self, ref, doing):
        return copy.deepcopy(self.resources[ref]), {}


REVERSE = {"Links": {"Drives": [{"@odata.id": DRIVE}]}}
NO_FORWARD = {"Links": {}}


# Proves: MACHINES-58.
@pytest.mark.parametrize("drive,system_links,resources,evidence", [
    ({"Removable": True}, None, None, "removable-true"),
    ({"Removable": None}, None, None, "removable-unrecognized"),
    ({"Links": {"Chassis": {"@odata.id": CHASSIS}, "NetworkDeviceFunctions": [{"@odata.id": "/nic"}]}}, None, None, "network-attached"),
    ({"Protocol": None}, None, None, "protocol-unproved"),
    ({"Protocol": "USB"}, None, None, "protocol-nonlocal"),
    ({"MediaType": None}, None, None, "media-unproved"),
    ({"MediaType": "Tape"}, None, None, "media-unproved"),
    ({}, {}, None, "chassis-link-missing"),
    ({"Links": {"Chassis": {"@odata.id": OTHER}}}, None, None, "chassis-link-conflict"),
    (NO_FORWARD, None, None, "chassis-reverse-missing"),
    (NO_FORWARD, {"Chassis": [{"@odata.id": CHASSIS}, {"@odata.id": OTHER}]}, {CHASSIS: REVERSE, OTHER: REVERSE}, "chassis-link-ambiguous"),
    (dict(NO_FORWARD, **{"@odata.id": None}), None, None, "chassis-reverse-missing"),
])
def test_each_fixed_evidence_value(drive, system_links, resources, evidence):
    client = Bmc(drive=drive, system_links=system_links, resources=resources)
    if drive.get("@odata.id", DRIVE) is None:
        del client.drive["@odata.id"]
    assert redfish_root_disk._fixed(client, client.drive, {}) == evidence
    assert evidence in redfish_root_disk.DEFERRABLE + redfish_root_disk.CONTRADICTING


NONLOCAL = ["USB", "UHCI", "FC", "FCoE", "FCP", "FICON", "iSCSI", "NVMeOverFabrics", "SMB", "NFSv3", "NFSv4", "HTTP",
            "HTTPS", "FTP", "SFTP", "TFTP", "iWARP", "RoCE", "RoCEv2", "InfiniBand", "Ethernet", "TCP", "UDP", "GenZ"]
UNPROVED = [None, "", "Unknown", "OEM", "MultiProtocol", "PCIe", "AHCI", "eMMC", "sas", "private text", 7, ["SAS"]]


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("protocol", NONLOCAL)
def test_a_network_or_removable_protocol_contradicts(protocol):
    client = Bmc(drive={"Protocol": protocol, "MediaType": None, "Links": {}})
    assert redfish_root_disk._fixed(client, client.drive, {}) == "protocol-nonlocal"


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("protocol", UNPROVED)
def test_any_other_protocol_is_unproved(protocol):
    client = Bmc(drive={"Protocol": protocol})
    assert redfish_root_disk._fixed(client, client.drive, {}) == "protocol-unproved"
    del client.drive["Protocol"]
    assert redfish_root_disk._fixed(client, client.drive, {}) == "protocol-unproved"


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("media", [None, "", "Unknown", "Tape", "hdd", "private text", 1])
def test_no_media_type_contradicts(media):
    client = Bmc(drive={"MediaType": media})
    assert redfish_root_disk._fixed(client, client.drive, {}) == "media-unproved"


# Proves: MACHINES-58.
@pytest.mark.parametrize("protocol", ["SAS", "SATA", "NVMe"])
@pytest.mark.parametrize("media", ["HDD", "SSD", "SMR"])
def test_local_protocol_and_media_prove_a_fixed_drive(protocol, media):
    client = Bmc(drive={"Protocol": protocol, "MediaType": media})
    assert redfish_root_disk._fixed(client, client.drive, {}) is None


# Proves: MACHINES-58.
@pytest.mark.parametrize("drive,resources", [
    ({}, None),
    ({"Removable": False, "Protocol": None, "MediaType": None, "Links": {}}, None),
    (NO_FORWARD, {CHASSIS: REVERSE}),
])
def test_positive_evidence_proves_a_fixed_drive(drive, resources):
    client = Bmc(drive=drive, resources=resources)
    assert redfish_root_disk._fixed(client, client.drive, {}) is None


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("drive,system_links,evidence", [
    ({"Protocol": None}, None, ["protocol-unproved"]),
    ({"Protocol": "Unknown"}, None, ["protocol-unproved"]),
    ({"Protocol": ""}, None, ["protocol-unproved"]),
    ({"Protocol": "OEM", "MediaType": "Unknown"}, None, ["protocol-unproved"]),
    ({"Protocol": "PCIe"}, None, ["protocol-unproved"]),
    ({"MediaType": None}, None, ["media-unproved"]),
    ({"MediaType": "Unknown"}, None, ["media-unproved"]),
    ({}, {}, ["chassis-link-missing"]),
    (NO_FORWARD, None, ["chassis-reverse-missing"]),
    ({"Protocol": None, "MediaType": None, "Links": {}}, None, ["protocol-unproved"]),
])
@pytest.mark.parametrize("status", [None, {}, {"State": None, "Health": "OK"}, {"State": "StandbyOffline"}])
def test_cold_missing_evidence_defers_to_linux(drive, system_links, evidence, status):
    client = Bmc(drive=dict(drive, Status=status), system_links=system_links)
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "state-pending"
    assert observed["fixedEvidence"] == evidence
    assert observed["drives"] == [{"serialNumber": "alpha", "wwn": "", "model": "", "sizeBytes": 8192}]
    assert len(observed["diskProof"]) == 64
    # The deferred evidence is part of the bound proof.
    fixed = Bmc(drive={"Status": status})
    assert redfish_root_disk.observe_inventory(fixed)["diskProof"] != observed["diskProof"]
    # Only the bound cold observation defers: a caller that does not collect
    # the deferred evidence still refuses, and a warm reading refuses the state.
    with pytest.raises(redfish_root_disk.InventoryRefused) as refusal:
        redfish_root_disk.inventory(client, pending=[])
    assert refusal.value.issue == "fixed" and refusal.value.evidence == evidence[0]
    with pytest.raises(redfish_root_disk.InventoryRefused) as refusal:
        redfish_root_disk.inventory(client)
    assert refusal.value.issue == "state"
    # The pre-boot proof re-reads the same evidence before it accepts the selector.
    selector = {"serialNumber": "alpha", "sizeBytes": 8192, "wwn": "0x5000000000000001", "linuxIssue": "state-pending",
                "diskProof": observed["diskProof"]}
    redfish_root_disk.prove(client, selector)
    client.drive["Protocol"] = "SAS"
    client.drive["MediaType"] = "SSD"
    client.drive["Links"] = {"Chassis": {"@odata.id": CHASSIS}}
    client.system_links = {"Chassis": [{"@odata.id": CHASSIS}]}
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(client, selector)


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("drive,system_links,resources,evidence", [
    ({"Removable": True}, None, None, "removable-true"),
    ({"Removable": "yes"}, None, None, "removable-unrecognized"),
    ({"Links": {"Chassis": {"@odata.id": CHASSIS}, "NetworkDeviceFunctions": [{"@odata.id": "/nic"}]}}, None, None, "network-attached"),
    ({"Protocol": "USB"}, None, None, "protocol-nonlocal"),
    ({"Protocol": "iSCSI", "MediaType": "private text", "Links": {}}, None, None, "protocol-nonlocal"),
    ({"Protocol": "private text", "Links": {"Chassis": {"@odata.id": OTHER}}}, None, None, "chassis-link-conflict"),
    ({"Protocol": None, "Links": {"Chassis": {"@odata.id": OTHER}}}, None, None, "chassis-link-conflict"),
    ({"MediaType": None, "Links": {}}, {"Chassis": [{"@odata.id": CHASSIS}, {"@odata.id": OTHER}]},
     {CHASSIS: REVERSE, OTHER: REVERSE}, "chassis-link-ambiguous"),
])
def test_cold_contradicting_evidence_refuses(drive, system_links, resources, evidence):
    client = Bmc(drive=dict(drive, Status={"Health": "OK"}), system_links=system_links, resources=resources)
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "fixed"
    assert observed["fixedEvidence"] == [evidence]
    assert observed["driveStatus"] == {"state": "missing", "health": "OK", "rollup": "missing"}
    assert "drives" not in observed and "diskProof" not in observed
    assert "private" not in str(observed)


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("power,status", [("On", {"State": "Enabled"}), ("Off", {"State": "Enabled"})])
@pytest.mark.parametrize("drive,system_links,evidence", [
    ({"Protocol": None}, None, "protocol-unproved"),
    ({"Protocol": "Unknown"}, None, "protocol-unproved"),
    ({"MediaType": None}, None, "media-unproved"),
    ({}, {}, "chassis-link-missing"),
    (NO_FORWARD, None, "chassis-reverse-missing"),
])
def test_missing_evidence_on_an_enabled_drive_refuses(power, status, drive, system_links, evidence):
    client = Bmc(power=power, drive=dict(drive, Status=status), system_links=system_links)
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "fixed"
    assert observed["fixedEvidence"] == [evidence]
    assert observed["driveStatus"]["state"] == "Enabled"
    assert "drives" not in observed


# Proves: MACHINES-58.
def test_a_powered_on_host_never_defers():
    client = Bmc(power="On", drive={"Protocol": None, "Status": {}})
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "state"
    assert "drives" not in observed and "fixedEvidence" not in observed


DRIVE2 = STORAGE + "/1/Drives/2"
LIVE = {"Protocol": "Unknown", "MediaType": None, "SerialNumber": None, "CapacityBytes": None, "Status": {"Health": "OK"}}


def two_drives(first, second, power="Off"):
    client = Bmc(power=power, drive=first)
    other = dict(copy.deepcopy(client.drive), **{"@odata.id": DRIVE2, "SerialNumber": "beta"})
    other.update(second)
    for key in [key for key, value in second.items() if value is KeyError]:
        del other[key]
    client.resources[DRIVE2] = other
    client.resources[STORAGE + "/1"] = {"Drives": [{"@odata.id": DRIVE}, {"@odata.id": DRIVE2}]}
    return client


UNREAD_SERIAL = [None, KeyError, "", "Unknown", "UNKNOWN", "N/A", "na", "0", "   ", " unknown "]
UNREAD_CAPACITY = [None, KeyError, 0, "", "Unknown", "N/A", "0", " "]


def _drive(**fields):
    drive = {"Status": {"Health": "OK"}}
    drive.update(fields)
    return drive


def _bmc(drive, power="Off"):
    client = Bmc(power=power, drive=drive)
    for key in [key for key, value in drive.items() if value is KeyError]:
        del client.drive[key]
    return client


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("field,value,reason", [("SerialNumber", v, "identity-unproved") for v in UNREAD_SERIAL]
                         + [("CapacityBytes", v, "capacity-unproved") for v in UNREAD_CAPACITY])
@pytest.mark.parametrize("status", [{"Health": "OK"}, {"State": "StandbyOffline"}, None])
def test_cold_unread_identity_is_an_unidentified_drive(field, value, reason, status):
    client = _bmc(_drive(**{field: value, "Status": status}))
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "state-pending"
    assert observed["drives"] == [] and observed["unidentified"] == 1
    assert observed["fixedEvidence"] == [reason]
    assert len(observed["diskProof"]) == 64
    assert "nknown" not in str(observed) and "N/A" not in str(observed)
    # The unidentified drive is part of the bound proof.
    assert redfish_root_disk.observe_inventory(Bmc(drive={"Status": status}))["diskProof"] != observed["diskProof"]
    # A caller that does not collect unidentified drives, a warm host and an enabled drive refuse.
    with pytest.raises(redfish_root_disk.InventoryRefused) as refusal:
        redfish_root_disk.inventory(client, pending=[], deferred=[])
    assert refusal.value.issue == "identity"
    assert redfish_root_disk.observe_inventory(_bmc(_drive(**{field: value, "Status": {"State": "Enabled"}})))["diskIssue"] == "identity"
    warm = _bmc(_drive(**{field: value, "Status": {"State": "Enabled"}}), power="On")
    assert redfish_root_disk.observe_inventory(warm)["diskIssue"] == "identity"


# Proves: MACHINES-58, MACHINES-S29.
def test_the_reported_cold_drive_defers_identity_and_fixed_evidence():
    client = two_drives(dict(LIVE, Links={}), dict(LIVE, Links={}))
    client.system_links = {}
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "state-pending" and observed["unidentified"] == 2
    assert observed["drives"] == []
    assert observed["fixedEvidence"] == ["identity-unproved", "capacity-unproved", "protocol-unproved"]
    assert observed["driveStatus"] == {"state": "missing", "health": "OK", "rollup": "missing"}
    # Before boot the proof re-reads the same unidentified inventory; Go matched the root in Linux.
    selector = {"serialNumber": "linux", "sizeBytes": 8192, "wwn": "0x5000000000000001", "linuxIssue": "state-pending",
                "diskProof": observed["diskProof"]}
    redfish_root_disk.prove(client, selector)
    client.resources[DRIVE2]["SerialNumber"] = "beta"
    client.resources[DRIVE2]["CapacityBytes"] = 8192
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(client, selector)


# Proves: MACHINES-58, MACHINES-S29.
def test_mixed_identified_and_unidentified_cold_drives():
    client = two_drives({"Status": {}}, {"SerialNumber": "Unknown", "Status": {}})
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["drives"] == [{"serialNumber": "alpha", "wwn": "", "model": "", "sizeBytes": 8192}]
    assert observed["unidentified"] == 1 and observed["fixedEvidence"] == ["identity-unproved"]
    pending = {"linuxIssue": "state-pending", "diskProof": observed["diskProof"], "wwn": "0x5000000000000001"}
    # The root is the identified drive, or a disk that shares no identity with it.
    redfish_root_disk.prove(client, dict(pending, serialNumber="alpha", sizeBytes=8192))
    redfish_root_disk.prove(client, dict(pending, serialNumber="linux", sizeBytes=8192))
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(client, dict(pending, serialNumber="alpha", sizeBytes=16384))
    # Without an unidentified drive a root outside the identified ones refuses.
    identified = two_drives({"Status": {}}, {"Status": {}})
    proof = redfish_root_disk.observe_inventory(identified)["diskProof"]
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(identified, dict(pending, diskProof=proof, serialNumber="linux", sizeBytes=8192))


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("fields", [
    {"SerialNumber": "bad serial"}, {"SerialNumber": "x" * 257}, {"SerialNumber": 7}, {"SerialNumber": ["alpha"]},
    {"SerialNumber": "unknown-ish\u0007"}, {"CapacityBytes": -4096}, {"CapacityBytes": 4097}, {"CapacityBytes": 512},
    {"CapacityBytes": (64 << 40) + 512}, {"CapacityBytes": True}, {"CapacityBytes": "8192"}, {"CapacityBytes": 8192.0},
    {"SerialNumber": None, "CapacityBytes": -1}, {"Model": 7}, {"Model": "x" * 257}, {"Model": "bad\u0007"},
])
@pytest.mark.parametrize("power,status", [("Off", {"Health": "OK"}), ("Off", {"State": "Enabled"}), ("On", {"State": "Enabled"})])
def test_a_malformed_identity_still_refuses(fields, power, status):
    observed = redfish_root_disk.observe_inventory(_bmc(_drive(Status=status, **fields), power=power))
    assert observed["diskIssue"] == "identity"
    assert "drives" not in observed and "unidentified" not in observed


# Proves: MACHINES-58.
@pytest.mark.parametrize("model", [None, KeyError, "", "Unknown", "N/A", " "])
def test_an_unread_model_reports_nothing(model):
    for power, status in (("Off", {}), ("On", {"State": "Enabled"})):
        observed = redfish_root_disk.observe_inventory(_bmc(_drive(Model=model, Status=status), power=power))
        assert observed["drives"][0]["model"] == ""


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("identifiers", [None, [{"DurableNameFormat": "NAA", "DurableName": "Unknown"}],
                                         [{"DurableNameFormat": "NAA", "DurableName": None}],
                                         [{"DurableNameFormat": "NAA", "DurableName": ""}],
                                         [{"DurableNameFormat": "NAA", "DurableName": "0"}]])
def test_a_cold_placeholder_naa_reports_no_wwn(identifiers):
    observed = redfish_root_disk.observe_inventory(_bmc(_drive(Identifiers=identifiers, Status={})))
    assert observed["diskIssue"] == "state-pending" and observed["drives"][0]["wwn"] == ""
    warm = redfish_root_disk.observe_inventory(_bmc(_drive(Identifiers=identifiers, Status={"State": "Enabled"}), power="On"))
    assert warm["diskIssue"] == "naa"


# Proves: MACHINES-58, MACHINES-S29.
def test_a_warm_drive_without_state_or_identity_hints_at_the_cold_inventory():
    client = two_drives(dict(LIVE, Links={}), dict(LIVE, Links={}), power="On")
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "state" and observed["fixedEvidence"] == ["identity-unproved"]
    assert observed["driveStatus"] == {"state": "missing", "health": "OK", "rollup": "missing"}
    assert "drives" not in observed and "unidentified" not in observed
    for fields in ({"SerialNumber": "alpha", "CapacityBytes": 8192}, {"SerialNumber": "bad serial"}, {"Status": {"State": "Disabled"}}):
        observed = redfish_root_disk.observe_inventory(two_drives(dict(LIVE, **fields), {}, power="On"))
        assert observed["diskIssue"] == "state" and "fixedEvidence" not in observed
