"""The state-pending disk proof keeps the bytes a recorded inspection holds."""

from __future__ import annotations

from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk

PENDING = ("/redfish/v1/Systems/1/Storage/1/Drives/2", "Starting")
DRIVES = [{"serialNumber": "S1", "wwn": "", "model": "m", "sizeBytes": 4096}]
# sha256 of json.dumps([[PENDING], DRIVES], sort_keys=True) with json's default separators.
RECORDED = "f028f597709d475dd0d7acb6c7604c158dc5c93864e030e9b7514fe8b40b7e59"


class PoweredOff:
    def power_state(self):
        return "Off"


def test_the_pending_disk_proof_matches_the_recorded_digest(monkeypatch):
    def inventory(client, pending=None):
        pending.append(PENDING)
        return list(DRIVES)

    monkeypatch.setattr(redfish_root_disk, "inventory", inventory)
    observed = redfish_root_disk.observe_inventory(PoweredOff())
    assert observed == {"drives": DRIVES, "diskIssue": "state-pending", "driveStatus": "Starting", "diskProof": RECORDED}
