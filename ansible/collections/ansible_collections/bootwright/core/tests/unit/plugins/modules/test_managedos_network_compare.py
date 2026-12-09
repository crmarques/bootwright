"""The compare module never fails on what nmstate reported; it names a difference or says it cannot compare."""

from __future__ import annotations

import json

import pytest

from ansible_collections.bootwright.core.plugins.modules.managedos_network_compare import result

DOCUMENT = {"interfaces": [{"name": "nic0", "type": "ethernet", "state": "up"}]}


@pytest.mark.parametrize("running", [
    "", "[1, 2]", "{not json", "{}", '{"interfaces":[0]}', '{"interfaces":[{}]}', "[" * 100000 + "]" * 100000, " " * ((1 << 20) + 1),
], ids=["empty", "array", "malformed", "missing-interfaces", "malformed-interfaces", "unnamed-interface", "deep", "oversized"])
def test_an_unreadable_running_network_is_not_comparable_and_names_no_difference(running):
    assert result(DOCUMENT, running) == {"changed": False, "comparable": False, "matched": False, "count": 0, "differences": []}


def test_a_running_network_holding_the_subset_matches():
    running = json.dumps({"interfaces": [{"name": "nic0", "type": "ethernet", "state": "up", "mtu": 1500}]})
    assert result(DOCUMENT, running) == {"changed": False, "comparable": True, "matched": True, "count": 0, "differences": []}


def test_the_count_is_every_difference_and_the_list_is_bounded():
    document = {"interfaces": [{"name": "nic%d" % index + "x" * 250, "state": "up"} for index in range(20)]}
    outcome = result(document, json.dumps({"interfaces": []}))
    assert outcome["count"] == 20 and outcome["comparable"] is True and outcome["matched"] is False
    assert len(outcome["differences"]) == 16
    assert {entry["attribute"] for entry in outcome["differences"]} == {"present"}
    assert all(entry["observed"] == "absent" and entry["declared"] == "present" for entry in outcome["differences"])
