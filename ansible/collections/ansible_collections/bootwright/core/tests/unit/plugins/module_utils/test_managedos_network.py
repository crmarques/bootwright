"""Network convergence reads one guest state, takes one step and compares a subset.

The checkpoint shapes follow nmstate 2.x, whose nmstatectl --no-commit names
the checkpoint only in its INFO log on standard error ("Created checkpoint
<path>", rust/src/lib/query_apply/net_state.rs on the base branch of
https://github.com/nmstate/nmstate), and busctl(1) get-property, which
prints an object-path array as its signature, its count and each quoted path
(https://www.freedesktop.org/software/systemd/man/latest/busctl.html).
"""

from __future__ import annotations

import copy
import json

import pytest

from ansible_collections.bootwright.core.plugins.module_utils.managedos_network import (
    KEYS,
    bounded_differences,
    checkpoint_from_log,
    compare,
    guest_state,
    listed_checkpoints,
    next_step,
)

D = "a" * 64


def rec(subject, attribute, observed, declared):
    return {"object": subject, "attribute": attribute, "observed": observed, "declared": declared}


OTHER = "b" * 64
B1 = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
B0 = "11111111-2222-3333-4444-555555555555"
C = "/org/freedesktop/NetworkManager/Checkpoint/3"


def read(**values):
    fields = {"nmstatectl": "yes", "bootId": B1, "unit": "inactive", "rc": "", "checkpoint": "",
              "listed": "ao 0", "marker": "", "error": ""}
    fields.update(values)
    return "".join("%s=%s\n" % (key, fields[key]) for key in KEYS)


def marker(boot, request):
    return json.dumps({"bootId": boot, "request": request})


MATRIX = {
    "nothing applied yet": (read(), "apply"),
    "the unit is active": (read(unit="active"), "wait"),
    "the unit is activating": (read(unit="activating"), "wait"),
    "a checkpoint still listed": (read(checkpoint=C, listed='ao 1 "%s"' % C), "rollback"),
    "a checkpoint no longer listed": (read(checkpoint=C, listed="ao 0"), "apply"),
    "committed in this boot": (read(marker=marker(B1, D)), "reboot"),
    "committed before this boot": (read(marker=marker(B0, D)), "inspect"),
    "power lost before anything was written": (read(rc="", unit="failed"), "apply"),
    "a marker of another request": (read(marker=marker(B1, OTHER)), "apply"),
    "a checkpoint whose listing is unreadable": (read(checkpoint=C, listed="garbage"), "unreadable"),
    "an invalid read": ("bootId=%s\n" % B1, "unreadable"),
}


@pytest.mark.parametrize("stdout,step", list(MATRIX.values()), ids=list(MATRIX))
def test_next_step_interruption_matrix(stdout, step):
    assert next_step(guest_state(stdout), D) == step


def test_a_committed_marker_wins_over_a_running_unit():
    assert next_step(guest_state(read(unit="active", marker=marker(B0, D))), D) == "inspect"


def test_checkpoint_from_log_accepts_only_the_nm_path():
    assert checkpoint_from_log("[INFO] applying\n[INFO] verified\n%s\n" % C) == C
    assert checkpoint_from_log("log\n%s   \n\n" % C) == C
    for refused in (
        "/org/freedesktop/NetworkManager/Checkpoint/1x",
        "/org/freedesktop/NetworkManager/Checkpoint/",
        "%s\n[INFO] after" % C,
        "",
        "/org/freedesktop/NetworkManager/Checkpoint/1;rm",
    ):
        assert checkpoint_from_log(refused) == ""


def test_listed_checkpoints_reads_only_the_busctl_array():
    second = "/org/freedesktop/NetworkManager/Checkpoint/12"
    assert listed_checkpoints("ao 0") == []
    assert listed_checkpoints('ao 2 "%s" "%s"\n' % (second, C)) == sorted([second, C])
    for refused in ('ao 2 "%s"' % C, 'ao 1 "/org/example/Other/1"', 'as 1 "x"', "", None):
        assert listed_checkpoints(refused) is None


@pytest.mark.parametrize("stdout,named", [
    (read().replace("bootId=%s\n" % B1, ""), "bootId"),
    (read() + "unit=active\n", "unit"),
    (read() + "extra=1\n", "extra"),
    (read(bootId="not-a-boot-id"), "bootId"),
], ids=["missing", "duplicate", "unknown", "not a uuid"])
def test_guest_state_refuses_a_malformed_read(stdout, named):
    state = guest_state(stdout)
    assert state["valid"] is False
    assert named in state["reason"]
    assert set(state) >= {"valid", "reason"} | set(KEYS) | {"running"}


def test_guest_state_reads_every_field():
    state = guest_state(read(rc="0", unit="active", checkpoint="x", error="bad\x1b[0m"))
    assert state["valid"] and state["nmstatectl"] and state["running"] and state["rc"] == 0
    assert state["listed"] == [] and state["marker"] == {} and state["error"] == "bad[0m"


def desired_document():
    return {
        "interfaces": [
            {"name": "nic0", "type": "ethernet", "state": "up"},
            {"name": "nic1", "type": "ethernet", "state": "up"},
            {"name": "bond0", "type": "bond", "state": "up", "mtu": 1400,
             "link-aggregation": {"mode": "active-backup", "port": ["nic0", "nic1"], "options": {"miimon": 100}}},
            {"name": "bond0.130", "type": "vlan", "state": "up", "vlan": {"base-iface": "bond0", "id": 130},
             "ipv4": {"enabled": True, "dhcp": False, "address": [{"ip": "198.51.100.11", "prefix-length": 24}]}},
            {"name": "nic2", "type": "ethernet", "state": "up",
             "ipv4": {"enabled": True, "dhcp": False, "address": [{"ip": "203.0.113.5", "prefix-length": 24}]},
             "ipv6": {"enabled": False}},
        ],
        "routes": {"config": [
            {"next-hop-interface": "bond0.130", "state": "absent"},
            {"next-hop-interface": "nic2", "state": "absent"},
            {"destination": "0.0.0.0/0", "next-hop-address": "198.51.100.1", "next-hop-interface": "bond0.130"},
            {"destination": "192.0.2.0/24", "next-hop-address": "203.0.113.1", "next-hop-interface": "nic2",
             "metric": 100},
        ]},
        "dns-resolver": {"config": {"server": ["198.51.100.53"], "search": ["example.test"]}},
    }


def running_document():
    return {
        "hostname": {"running": "node.example.test"},
        "interfaces": [
            {"name": "lo", "type": "loopback", "state": "up"},
            {"name": "nic0", "type": "ethernet", "state": "up", "mtu": 1400, "controller": "bond0"},
            {"name": "nic1", "type": "ethernet", "state": "up", "mtu": 1400, "controller": "bond0"},
            {"name": "bond0", "type": "bond", "state": "up", "mtu": 1400, "mac-address": "02:00:00:00:00:01",
             "link-aggregation": {"mode": "active-backup", "port": ["nic1", "nic0"],
                                  "options": {"miimon": "100", "updelay": 0}}},
            {"name": "bond0.130", "type": "vlan", "state": "up", "mtu": 1400,
             "vlan": {"base-iface": "bond0", "id": 130, "protocol": "802.1q"},
             "ipv4": {"enabled": True, "dhcp": False, "address": [{"ip": "198.51.100.11", "prefix-length": 24}]},
             "ipv6": {"enabled": True, "autoconf": False, "dhcp": False,
                      "address": [{"ip": "fe80::1", "prefix-length": 64}]}},
            {"name": "nic2", "type": "ethernet", "state": "up", "mtu": 1500,
             "ipv4": {"enabled": True, "dhcp": False, "address": [{"ip": "203.0.113.5", "prefix-length": 24}]},
             "ipv6": {"enabled": False}},
            {"name": "virbr0", "type": "linux-bridge", "state": "up"},
        ],
        "routes": {
            "running": [{"destination": "198.51.100.0/24", "next-hop-interface": "bond0.130", "table-id": 254}],
            "config": [
                {"destination": "0.0.0.0/0", "next-hop-address": "198.51.100.1", "next-hop-interface": "bond0.130",
                 "metric": 300, "table-id": 254},
                {"destination": "192.0.2.0/24", "next-hop-address": "203.0.113.1", "next-hop-interface": "nic2",
                 "metric": 100, "table-id": 254},
                {"destination": "192.168.122.0/24", "next-hop-interface": "virbr0"},
            ],
        },
        "dns-resolver": {"running": {"server": ["198.51.100.53"]},
                         "config": {"server": ["198.51.100.53"], "search": ["example.test"]}},
    }


def test_compare_matches_declared_subset():
    assert compare(desired_document(), running_document()) == []


def test_compare_names_each_difference_bounded():
    running = running_document()
    interfaces = {item["name"]: item for item in running["interfaces"]}
    interfaces["bond0"]["mtu"] = 1500
    interfaces["bond0"]["link-aggregation"]["port"] = ["nic0", "nic2"]
    running["routes"]["config"].pop(1)
    running["routes"]["config"].append({"destination": "10.0.0.0/8", "next-hop-interface": "nic2"})
    running["dns-resolver"]["config"]["server"] = ["198.51.100.54", "198.51.100.53"]
    desired = desired_document()
    desired["dns-resolver"]["config"]["server"] = ["198.51.100.53", "198.51.100.54"]
    found = compare(desired, running)
    assert found == [
        rec("interface/bond0", "mtu", "1500", "1400"),
        rec("interface/bond0", "link-aggregation.ports", "[nic0, nic2]", "[nic0, nic1]"),
        rec("routes", "route", "", "192.0.2.0/24 via 203.0.113.1 on nic2"),
        rec("routes", "route", "10.0.0.0/8 via - on nic2", ""),
        rec("dns", "dns.server", "[198.51.100.54, 198.51.100.53]", "[198.51.100.53, 198.51.100.54]"),
    ]
    desired = {"interfaces": [{"name": "gone%02d" % index + "\x1b" * 200, "state": "absent"} for index in range(20)]}
    present = {"interfaces": [{"name": item["name"]} for item in desired["interfaces"]]}
    found = compare(desired, present)
    assert len(found) == 20 and {item["attribute"] for item in found} == {"present"}
    bounded = bounded_differences(found)
    assert len(bounded) == 16 and bounded[0]["object"].startswith("interface/gone00")


def test_compare_compares_ports_as_a_set():
    running = running_document()
    assert running["interfaces"][3]["link-aggregation"]["port"] == ["nic1", "nic0"]
    assert compare(desired_document(), running) == []


def test_differences_are_bounded_in_count_and_withheld_beyond_their_value_bound():
    hostile = "\x1b" + "n" * 300 + "é"
    differences = [rec("interface/nic%d" % index, "mtu", hostile, "1500") for index in range(20)]
    bounded = bounded_differences(differences)
    assert len(bounded) == 16
    for entry in bounded:
        assert entry["observed"] == "<withheld: %d bytes>" % len(hostile.encode("utf-8"))
        assert entry["declared"] == "1500" and entry["attribute"] == "mtu"
    kept = bounded_differences([rec("dns", "dns.server", "n" * 200, "x" * 201)])[0]
    assert kept["observed"] == "n" * 200 and kept["declared"] == "<withheld: 201 bytes>"
    assert bounded_differences([rec("dns", "dns.server", "[<withheld: 9 bytes>]", "")])[0]["observed"] == "[<withheld: 9 bytes>]"


def test_compare_ignores_link_local_ipv6():
    desired = desired_document()
    desired["interfaces"][3]["ipv6"] = {"enabled": True, "autoconf": False, "dhcp": False,
                                        "address": [{"ip": "2001:db8::11", "prefix-length": 64}]}
    running = running_document()
    running["interfaces"][4]["ipv6"]["address"].append({"ip": "2001:0db8:0::11", "prefix-length": 64})
    assert compare(desired, running) == []
    running["interfaces"][4]["ipv6"]["address"] = [{"ip": "fe80::1", "prefix-length": 64}]
    assert compare(desired, running) == [
        rec("interface/bond0.130", "ipv6.addresses", "[]", "[2001:db8::11/64]"),
    ]


def test_compare_matches_a_static_interface_that_only_adds_addresses():
    desired, running = desired_document(), running_document()
    addresses = running_named(running, "bond0.130")["ipv4"]["address"]
    addresses.append({"ip": "198.51.100.62", "prefix-length": 32})
    addresses.append({"ip": "198.51.100.60", "prefix-length": 24})
    assert len(addresses) == 3
    assert compare(desired, running) == []


def test_compare_names_a_declared_address_missing_among_extras():
    desired, running = desired_document(), running_document()
    running_named(running, "bond0.130")["ipv4"]["address"] = [{"ip": "198.51.100.62", "prefix-length": 32}]
    assert compare(desired, running) == [
        rec("interface/bond0.130", "ipv4.addresses", "[198.51.100.62/32]", "[198.51.100.11/24]"),
    ]


def test_compare_names_a_declared_address_running_with_another_prefix():
    desired, running = desired_document(), running_document()
    running_named(running, "bond0.130")["ipv4"]["address"] = [
        {"ip": "198.51.100.11", "prefix-length": 25}, {"ip": "198.51.100.62", "prefix-length": 32}]
    assert compare(desired, running) == [
        rec("interface/bond0.130", "ipv4.addresses", "[198.51.100.11/25, 198.51.100.62/32]", "[198.51.100.11/24]"),
    ]


def test_compare_refuses_an_absent_interface_that_is_present():
    desired = desired_document()
    desired["interfaces"].append({"name": "virbr0", "type": "linux-bridge", "state": "absent"})
    desired["interfaces"].append({"name": "gone0", "state": "absent"})
    assert compare(desired, running_document()) == [rec("interface/virbr0", "present", "present", "absent")]


def test_compare_accepts_an_absent_hardware_nic_that_stays_listed_down():
    desired = desired_document()
    desired["interfaces"].append({"name": "eno2", "type": "ethernet", "state": "absent"})
    running = running_document()
    for state in ("down", "ignore"):
        running["interfaces"].append({"name": "eno2", "type": "ethernet", "state": state})
        assert compare(desired, running) == [], state
        running["interfaces"].pop()
    running["interfaces"].append({"name": "eno2", "type": "ethernet", "state": "up"})
    assert compare(desired, running) == [rec("interface/eno2", "present", "present", "absent")]
    running["interfaces"][-1] = {"name": "eno2", "type": "dummy", "state": "down"}
    assert compare(desired, running) == [rec("interface/eno2", "present", "present", "absent")]


def test_compare_names_vlan_bond_and_family_fields():
    running = copy.deepcopy(running_document())
    interfaces = {item["name"]: item for item in running["interfaces"]}
    interfaces["bond0"]["link-aggregation"]["mode"] = "802.3ad"
    interfaces["bond0"]["link-aggregation"]["options"]["miimon"] = 200
    interfaces["bond0.130"]["vlan"] = {"base-iface": "nic0", "id": "131"}
    interfaces["nic2"]["ipv6"] = {"enabled": True}
    interfaces["nic1"]["state"] = "down"
    running["dns-resolver"]["config"]["search"] = []
    assert compare(desired_document(), running) == [
        rec("interface/nic1", "state", "down", "up"),
        rec("interface/bond0", "link-aggregation.mode", "802.3ad", "active-backup"),
        rec("interface/bond0/option/miimon", "link-aggregation.option", "200", "100"),
        rec("interface/bond0.130", "vlan.base-iface", "nic0", "bond0"),
        rec("interface/bond0.130", "vlan.id", "131", "130"),
        rec("interface/nic2", "ipv6.enabled", "true", "false"),
        rec("dns", "dns.search", "[]", "[example.test]"),
    ]


def bonded(aggregation):
    return {"interfaces": [{"name": "bond1", "type": "bond", "state": "up", "link-aggregation": aggregation}]}


def test_compare_reads_bond_aliases_as_nmstate_shows_them():
    shown = {"mode": "802.3ad", "port": ["a", "b"],
             "options": {"lacp_rate": "fast", "xmit_hash_policy": "layer2+3", "fail_over_mac": "active",
                         "arp_validate": "filter_backup", "use_carrier": True, "balance_slb": False, "miimon": 100}}
    for mode, lacp, policy, mac, validate, carrier in (("lacp", 1, 2, 1, 6, "yes"), ("4", "1", "2", "1", "6", 1),
                                                       (4, "fast", "layer2+3", "active", "filter_backup", True)):
        declared = {"mode": mode, "port": ["b", "a"],
                    "options": {"lacp_rate": lacp, "xmit_hash_policy": policy, "fail_over_mac": mac,
                                "arp_validate": validate, "use_carrier": carrier, "balance-slb": "off",
                                "miimon": "100"}}
        assert compare(bonded(declared), bonded(shown)) == [], declared
    declared = {"mode": "lacp", "port": ["a", "b"], "options": {"lacp_rate": 0, "xmit_hash_policy": 7}}
    assert compare(bonded(declared), bonded(shown)) == [
        rec("interface/bond1/option/lacp_rate", "link-aggregation.option", "fast", "0"),
        rec("interface/bond1/option/xmit_hash_policy", "link-aggregation.option", "layer2+3", "7"),
    ]
    assert compare(bonded({"mode": 1}), bonded(shown)) == [
        rec("interface/bond1", "link-aggregation.mode", "802.3ad", "1"),
    ]


def test_a_running_network_without_interfaces_is_not_comparable():
    assert compare(desired_document(), {"routes": {}}) is None
    assert compare(desired_document(), []) is None


def running_route(document, destination):
    return next(item for item in document["routes"]["config"] if item["destination"] == destination)


def wrong_gateway(desired, running):
    running_route(running, "0.0.0.0/0")["next-hop-address"] = "198.51.100.2"


def wrong_metric(desired, running):
    running_route(running, "192.0.2.0/24")["metric"] = 101


def wrong_table(desired, running):
    running_route(running, "0.0.0.0/0")["table-id"] = 100


def dhcp_address(desired, running):
    desired["interfaces"][4]["ipv4"].update(dhcp=True, address=[{"ip": "203.0.113.9", "prefix-length": 24}])


def autoconf_address(desired, running):
    desired["interfaces"][3]["ipv6"] = {"enabled": True, "autoconf": True,
                                        "address": [{"ip": "2001:db8::11", "prefix-length": 64}]}


def down_interface(desired, running):
    desired["interfaces"].append({"name": "nic9", "type": "ethernet", "state": "down"})


def running_named(running, name):
    return next(item for item in running["interfaces"] if item["name"] == name)


def vlan_as_ethernet(desired, running):
    running_named(running, "bond0.130")["type"] = "ethernet"


def other_vlan_protocol(desired, running):
    desired["interfaces"][3]["vlan"]["protocol"] = "802.1ad"


def route_on_another_interface(desired, running):
    running_route(running, "192.0.2.0/24")["next-hop-interface"] = "bond0.130"


def same_name_of_another_type_first(desired, running):
    running["interfaces"].insert(0, {"name": "bond0", "type": "ovs-interface", "state": "down"})


def reversed_search(desired, running):
    desired["dns-resolver"]["config"]["search"] = ["example.test", "lab.example.test"]
    running["dns-resolver"]["config"]["search"] = ["lab.example.test", "example.test"]


def uncanonical_server(desired, running):
    desired["dns-resolver"]["config"]["server"] = ["2001:db8::0:53"]
    running["dns-resolver"]["config"]["server"] = ["2001:db8::53"]


ONE_FIELD = {
    "a running route via another gateway": (wrong_gateway, [
        rec("routes", "route", "", "0.0.0.0/0 via 198.51.100.1 on bond0.130"),
        rec("routes", "route", "0.0.0.0/0 via 198.51.100.2 on bond0.130", ""),
    ]),
    "a running route of another metric": (wrong_metric, [
        rec("routes", "route", "", "192.0.2.0/24 via 203.0.113.1 on nic2"),
        rec("routes", "route", "192.0.2.0/24 via 203.0.113.1 on nic2", ""),
    ]),
    "a running route in another table": (wrong_table, [
        rec("routes", "route", "", "0.0.0.0/0 via 198.51.100.1 on bond0.130"),
        rec("routes", "route", "0.0.0.0/0 via 198.51.100.1 on bond0.130", ""),
    ]),
    "a dhcp family with an address the running side lacks": (dhcp_address, [
        rec("interface/nic2", "ipv4.dhcp", "false", "true"),
    ]),
    "an autoconf family with an address the running side lacks": (autoconf_address, [
        rec("interface/bond0.130", "ipv6.autoconf", "false", "true"),
    ]),
    "an interface declared down and missing": (down_interface, []),
    "a vlan running as another type": (vlan_as_ethernet, [
        rec("interface/bond0.130", "type", "ethernet", "vlan"),
    ]),
    "a vlan running another protocol": (other_vlan_protocol, [
        rec("interface/bond0.130", "vlan.protocol", "802.1q", "802.1ad"),
    ]),
    "a running route on another interface": (route_on_another_interface, [
        rec("routes", "route", "", "192.0.2.0/24 via 203.0.113.1 on nic2"),
        rec("routes", "route", "192.0.2.0/24 via 203.0.113.1 on bond0.130", ""),
    ]),
    "a running name shared by another type first": (same_name_of_another_type_first, []),
    "a running search list in another order": (reversed_search, [
        rec("dns", "dns.search", "[lab.example.test, example.test]", "[example.test, lab.example.test]"),
    ]),
    "a declared server in another spelling": (uncanonical_server, []),
}


@pytest.mark.parametrize("change,expected", list(ONE_FIELD.values()), ids=list(ONE_FIELD))
def test_compare_names_one_changed_field(change, expected):
    desired, running = desired_document(), running_document()
    change(desired, running)
    assert compare(desired, running) == expected
