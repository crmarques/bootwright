"""Redfish storage is an optional shortcut; Linux decides what it cannot prove.

A qualified inventory skips the RAM-only boot. Evidence that Redfish cannot
prove asks for the Linux inventory and is named from a bounded vocabulary.
Only a positive contradiction refuses.
"""

from __future__ import annotations

import copy

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk

STORAGE = "/redfish/v1/Systems/1/Storage"
DRIVE = STORAGE + "/1/Drives/1"
DRIVE2 = STORAGE + "/1/Drives/2"
VOLUME = STORAGE + "/1/Volumes/1"
CHASSIS = "/redfish/v1/Chassis/1"
OTHER = "/redfish/v1/Chassis/2"
ENABLED = {"State": "Enabled", "Health": "OK"}
ALPHA = {"serialNumber": "alpha", "wwn": "", "model": "", "sizeBytes": 8192}


class Bmc:
    """A synthetic Redfish system with one qualified direct drive."""

    def __init__(self, power="Off", drive=None, system_links=None, resources=None):
        self.power = power
        self.system_links = {"Chassis": [{"@odata.id": CHASSIS}]} if system_links is None else system_links
        self.drive = {"@odata.id": DRIVE, "@odata.type": "#Drive.v1_17_0.Drive", "Protocol": "SAS", "MediaType": "SSD",
                      "Links": {"Chassis": {"@odata.id": CHASSIS}}, "SerialNumber": "alpha", "CapacityBytes": 8192,
                      "Status": dict(ENABLED)}
        self.drive.update(drive or {})
        for key in [key for key, value in self.drive.items() if value is KeyError]:
            del self.drive[key]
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


def two_drives(first, second, power="Off"):
    client = Bmc(power=power, drive=first)
    other = dict(copy.deepcopy(client.drive), **{"@odata.id": DRIVE2, "SerialNumber": "beta"})
    other.update(second)
    for key in [key for key, value in second.items() if value is KeyError]:
        del other[key]
    client.resources[DRIVE2] = other
    client.resources[STORAGE + "/1"] = {"Drives": [{"@odata.id": DRIVE}, {"@odata.id": DRIVE2}]}
    return client


# What a powered-off iBMC reports: no identity, capacity, state, protocol, media or chassis link.
SPARSE = {"Protocol": "Unknown", "MediaType": None, "SerialNumber": None, "CapacityBytes": None, "Status": {"Health": "OK"},
          "Links": {}, "HotspareType": None}


# Proves: MACHINES-58, MACHINES-S29.
def test_a_sparse_powered_off_inventory_asks_for_linux():
    client = two_drives(SPARSE, SPARSE)
    client.system_links = {}
    observed = redfish_root_disk.observe_inventory(client)
    assert observed == {"diskIssue": "linux-required", "drives": [],
                        "driveEvidence": ["identity-unproved", "capacity-unproved", "state-unproved", "protocol-unproved",
                                          "media-unproved", "chassis-unproved"],
                        "driveStatus": {"state": "missing", "health": "OK", "rollup": "missing"}}
    assert "nknown" not in str(observed)


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("power", ["Off", "On"])
def test_a_powered_on_sparse_inventory_is_the_same_answer(power):
    # Power changes only the plan in Go: discovery refuses a running host with the power-off hint.
    observed = redfish_root_disk.observe_inventory(two_drives(SPARSE, SPARSE, power=power))
    assert observed["diskIssue"] == "linux-required" and observed["drives"] == []


# Proves: MACHINES-58.
@pytest.mark.parametrize("protocol", ["SAS", "SATA", "NVMe"])
@pytest.mark.parametrize("media", ["HDD", "SSD", "SMR"])
def test_a_qualified_inventory_skips_the_boot(protocol, media):
    observed = redfish_root_disk.observe_inventory(Bmc(drive={"Protocol": protocol, "MediaType": media}))
    assert observed == {"drives": [ALPHA]}


# Proves: MACHINES-58.
@pytest.mark.parametrize("drive,resources", [
    ({"Removable": False, "Protocol": None, "MediaType": None, "Links": {}}, None),
    ({"Links": {}}, {CHASSIS: {"Links": {"Drives": [{"@odata.id": DRIVE}]}}}),
    ({"Status": {"State": "Enabled"}}, None),
    ({"HotspareType": "None"}, None),
])
def test_positive_evidence_qualifies(drive, resources):
    assert redfish_root_disk.observe_inventory(Bmc(drive=drive, resources=resources)) == {"drives": [ALPHA]}


UNREAD_SERIAL = [None, KeyError, "", "Unknown", "UNKNOWN", "N/A", "na", "0", "   ", "bad serial", 7]
UNREAD_CAPACITY = [None, KeyError, 0, "", "Unknown", "N/A", "0", -4096, 4097, True, "8192", 8192.0]


# Proves: MACHINES-58, MACHINES-S29.
@pytest.mark.parametrize("drive,reason", [({"SerialNumber": value}, "identity-unproved") for value in UNREAD_SERIAL]
                         + [({"CapacityBytes": value}, "capacity-unproved") for value in UNREAD_CAPACITY] + [
    ({"Status": {}}, "state-unproved"),
    ({"Status": {"State": "StandbyOffline", "Health": "OK"}}, "state-unproved"),
    ({"Status": {"State": "Disabled"}}, "state-unproved"),
    ({"Status": {"State": "Enabled", "Health": "Warning"}}, "health-unproved"),
    ({"Status": "private text"}, "state-unproved"),
    ({"HotspareType": "private text"}, "spare-unproved"),
    ({"Protocol": None}, "protocol-unproved"),
    ({"Protocol": "Unknown"}, "protocol-unproved"),
    ({"Protocol": "PCIe"}, "protocol-unproved"),
    ({"MediaType": "Tape"}, "media-unproved"),
    ({"Links": {}}, "chassis-unproved"),
    ({"Removable": "yes"}, "removable-unproved"),
    ({"Identifiers": [{"DurableNameFormat": "NAA", "DurableName": "zz"}]}, "identity-unproved"),
])
def test_unproved_evidence_asks_for_linux(drive, reason):
    observed = redfish_root_disk.observe_inventory(Bmc(drive=drive))
    assert observed["diskIssue"] == "linux-required"
    assert reason in observed["driveEvidence"]
    assert set(observed["driveEvidence"]) <= set(redfish_root_disk.UNPROVED)
    assert "private" not in str(observed) and "nknown" not in str(observed)


# Proves: MACHINES-58.
def test_identified_drives_cross_with_the_linux_request():
    observed = redfish_root_disk.observe_inventory(two_drives({"Protocol": "Unknown"}, {"SerialNumber": None}))
    assert observed["diskIssue"] == "linux-required"
    assert observed["drives"] == [ALPHA]
    assert observed["driveEvidence"] == ["identity-unproved", "protocol-unproved"]


# Proves: MACHINES-58.
@pytest.mark.parametrize("model", [None, KeyError, "", "Unknown", "N/A", " ", 7, "x" * 257, "bad\u0007"])
def test_an_unread_model_reports_nothing(model):
    assert redfish_root_disk.observe_inventory(Bmc(drive={"Model": model}))["drives"][0]["model"] == ""


NONLOCAL = ["USB", "UHCI", "FC", "FCoE", "FCP", "FICON", "iSCSI", "NVMeOverFabrics", "SMB", "NFSv3", "NFSv4", "HTTP",
            "HTTPS", "FTP", "SFTP", "TFTP", "iWARP", "RoCE", "RoCEv2", "InfiniBand", "Ethernet", "TCP", "UDP", "GenZ"]
REVERSE = {"Links": {"Drives": [{"@odata.id": DRIVE}]}}


# Proves: MACHINES-58, MACHINES-S20.
@pytest.mark.parametrize("drive,system_links,resources,issue,evidence", [
    ({"Removable": True}, None, None, "fixed", "removable-true"),
    ({"Links": {"Chassis": {"@odata.id": CHASSIS}, "NetworkDeviceFunctions": [{"@odata.id": "/nic"}]}}, None, None, "fixed", "network-attached"),
    ({"Links": {"Chassis": {"@odata.id": OTHER}}}, None, None, "fixed", "chassis-link-conflict"),
    ({"Links": {}}, {"Chassis": [{"@odata.id": CHASSIS}, {"@odata.id": OTHER}]}, {CHASSIS: REVERSE, OTHER: REVERSE}, "fixed", "chassis-link-ambiguous"),
    ({"Status": {"Health": "Critical"}}, None, None, "drive-health", None),
    ({"Status": {"State": "Enabled", "HealthRollup": "Critical"}}, None, None, "drive-health", None),
    ({"FailurePredicted": True, "Status": {}}, None, None, "drive-health", None),
    ({"HotspareType": "Dedicated"}, None, None, "available", None),
    ({"HotspareType": "Global", "SerialNumber": None}, None, None, "available", None),
    ({"HotspareType": "Chassis"}, None, None, "available", None),
] + [({"Protocol": protocol, "MediaType": None, "Links": {}}, None, None, "fixed", "protocol-nonlocal") for protocol in NONLOCAL])
def test_a_contradiction_refuses_before_any_boot(drive, system_links, resources, issue, evidence):
    client = Bmc(drive=drive, system_links=system_links, resources=resources)
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == issue and "drives" not in observed
    assert observed.get("driveEvidence") == ([evidence] if evidence else None)
    with pytest.raises(redfish_root_disk.InventoryRefused):
        redfish_root_disk.inventory(client)


# Proves: MACHINES-58, MACHINES-S20.
def test_a_later_contradiction_wins_over_an_earlier_unproved_drive():
    client = two_drives(SPARSE, {"Status": {"Health": "Critical"}})
    assert redfish_root_disk.observe_inventory(client)["diskIssue"] == "drive-health"


BACKS_VOLUME = {"Links": {"Chassis": {"@odata.id": CHASSIS}, "Volumes": [{"@odata.id": VOLUME}]}}


# Proves: MACHINES-58, MACHINES-S20.
@pytest.mark.parametrize("later,issue", [
    ({"Removable": True}, "fixed"),
    ({"Status": {"Health": "Critical"}}, "drive-health"),
    ({"HotspareType": "Global"}, "available"),
])
@pytest.mark.parametrize("earlier", [BACKS_VOLUME, {"@odata.type": "#Other"}, {"Links": "private text"},
                                     {"@odata.id": STORAGE + "/9/Drives/9"}])
def test_a_gap_never_ends_the_walk_before_a_contradiction(earlier, later, issue):
    plain = {"@odata.id": DRIVE2, "@odata.type": "#Drive.v1_17_0.Drive", "Links": {"Chassis": {"@odata.id": CHASSIS}}}
    client = two_drives(earlier, dict(plain, **later))
    assert redfish_root_disk.observe_inventory(client)["diskIssue"] == issue
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(client, LINUX_ROOT)


# Proves: MACHINES-58.
def test_a_controller_gap_never_hides_the_next_controller():
    client = Bmc(drive={"Removable": True})
    client.resources[STORAGE] = {"Members": [{"@odata.id": STORAGE + "/0"}, {"@odata.id": STORAGE + "/1"}]}
    client.resources[STORAGE + "/0"] = {}
    assert redfish_root_disk.observe_inventory(client)["diskIssue"] == "fixed"
    client.resources[STORAGE + "/0"] = {"Drives": [{"@odata.id": DRIVE2}], "Drives@odata.count": 2}
    client.resources[DRIVE] = dict(client.drive, Removable=False)
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "linux-required" and observed["driveEvidence"] == ["storage-unproved"]
    assert observed["drives"] == [ALPHA]


# Proves: MACHINES-58, MACHINES-65.
def test_a_member_behind_an_unproved_volume_still_refuses():
    client = two_drives(BACKS_VOLUME, dict(BACKS_VOLUME, Status={"Health": "Critical"}))
    client.resources[STORAGE + "/1"]["Volumes"] = {"@odata.id": STORAGE + "/1/Volumes"}
    client.resources[STORAGE + "/1/Volumes"] = {"Members": [{"@odata.id": VOLUME}]}
    client.resources[VOLUME] = {"@odata.id": VOLUME, "@odata.type": "#Volume.v1_9_0.Volume", "Status": {"Health": "OK"},
                                "Links": {"Drives": [{"@odata.id": DRIVE}, {"@odata.id": DRIVE2}]}}
    assert redfish_root_disk.observe_inventory(client)["diskIssue"] == "drive-health"


# Proves: MACHINES-58, MACHINES-65.
def test_an_unproved_volume_asks_for_linux():
    client = two_drives(SPARSE, SPARSE)
    client.resources[STORAGE + "/1"]["Volumes"] = {"@odata.id": STORAGE + "/1/Volumes"}
    client.resources[STORAGE + "/1/Volumes"] = {"Members": [{"@odata.id": VOLUME}]}
    client.resources[VOLUME] = {"@odata.id": VOLUME, "@odata.type": "#Volume.v1_9_0.Volume", "Status": {"Health": "OK"},
                                "Links": {"Drives": [{"@odata.id": DRIVE}, {"@odata.id": DRIVE2}]}}
    observed = redfish_root_disk.observe_inventory(client)
    assert observed["diskIssue"] == "linux-required" and "volume-unproved" in observed["driveEvidence"]
    client.resources[VOLUME]["Status"] = {"Health": "Critical"}
    assert redfish_root_disk.observe_inventory(client)["diskIssue"] == "volume-health"


LINUX_ROOT = {"linuxProof": "a" * 64, "serialNumber": "01000000000000000000000000000060",
              "wwn": "0x60000000000000000000000000000001", "sizeBytes": 8192}


# Proves: MACHINES-58, MACHINES-65, MACHINES-S29.
def test_the_pre_boot_check_of_a_linux_root_reads_only_contradictions():
    sparse = two_drives(SPARSE, SPARSE)
    redfish_root_disk.prove(sparse, LINUX_ROOT)
    # A Redfish-identified drive that Linux never selected is no contradiction.
    redfish_root_disk.prove(Bmc(), LINUX_ROOT)
    redfish_root_disk.prove(Bmc(), {key: value for key, value in LINUX_ROOT.items() if key != "wwn"})
    for client in (two_drives(SPARSE, {"Removable": True}), two_drives(SPARSE, {"Status": {"Health": "Critical"}}),
                   Bmc(drive={"SerialNumber": LINUX_ROOT["serialNumber"], "CapacityBytes": 16384}),
                   Bmc(drive={"SerialNumber": "other", "Identifiers": [{"DurableNameFormat": "NAA", "DurableName": LINUX_ROOT["wwn"]}],
                              "CapacityBytes": 16384})):
        with pytest.raises(redfish_root_disk.Refused):
            redfish_root_disk.prove(client, LINUX_ROOT)
    for selector in (dict(LINUX_ROOT, linuxProof="short"), dict(LINUX_ROOT, serialNumber=""),
                     {key: value for key, value in LINUX_ROOT.items() if key != "serialNumber"},
                     dict(LINUX_ROOT, linuxIssue="state-pending")):
        with pytest.raises(redfish_root_disk.Refused):
            redfish_root_disk.prove(sparse, selector)


# Proves: MACHINES-65.
def test_a_plain_root_still_needs_redfish_proof():
    redfish_root_disk.prove(Bmc(), {"serialNumber": "alpha", "sizeBytes": 8192})
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(two_drives(SPARSE, SPARSE), {"serialNumber": "alpha", "sizeBytes": 8192})
    with pytest.raises(redfish_root_disk.Refused):
        redfish_root_disk.prove(Bmc(), {"serialNumber": "alpha", "sizeBytes": 16384})
