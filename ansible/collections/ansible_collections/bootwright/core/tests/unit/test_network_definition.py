"""A managed network definition uses only its frozen native identity."""

from __future__ import annotations

import pathlib
from xml.etree import ElementTree

import jinja2
import pytest

from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import carries_definition, has_network_owner

TEMPLATE = (
    pathlib.Path(__file__).resolve().parents[2]
    / "roles/substrate_libvirt_host/templates/network.xml.j2"
)

UUID = "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
CREATOR = "op-" + "c" * 32
NETWORK = {"uuid": UUID, "name": "bootwright-lab-guests", "bridge": "virbr-lab", "address": "198.51.100.1/24", "managed": True}
IDENTITY = {"context": "lab-rhel", "object": "provider", "ownershipId": "ctx-" + "d" * 32}
REQUEST = {"identity": IDENTITY}


def render(network=None):
    if network is None:
        network = NETWORK
    environment = jinja2.Environment(
        loader=jinja2.FileSystemLoader(str(TEMPLATE.parent)),
        undefined=jinja2.StrictUndefined,
        trim_blocks=False,
        keep_trailing_newline=True,
    )
    return environment.get_template(TEMPLATE.name).render(
        item=network,
        bootwright_substrate_host_request=REQUEST,
        bootwright_substrate_host_values={"creator": CREATOR},
    )


def test_the_frozen_identity_is_written_into_the_definition():
    root = ElementTree.fromstring(render())
    assert root.findtext("./uuid") == "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
    assert root.findtext("./name") == NETWORK["name"]


def test_a_missing_uuid_is_not_left_for_libvirt_to_assign():
    without = {key: value for key, value in NETWORK.items() if key != "uuid"}
    with pytest.raises(jinja2.UndefinedError, match="uuid"):
        render(without)


def test_the_definition_still_carries_everything_the_host_block_depends_on():
    root = ElementTree.fromstring(render())
    bridge = root.find("./bridge")
    assert bridge.get("name") == "virbr-lab"
    # The guests exist to reach the controller's services, and the zone libvirt
    # would otherwise choose rejects them.
    assert bridge.get("zone") == "trusted"
    assert root.find("./dns").get("enable") == "no"
    address = root.find("./ip")
    assert (address.get("address"), address.get("prefix")) == ("198.51.100.1", "24")
    owner = root.find("./metadata/{https://bootwright.io/substrate/v1}owner")
    assert owner is not None
    assert has_network_owner(root, NETWORK["name"], UUID, IDENTITY, CREATOR)


# The observation decides whether a network needs defining by comparing what
# the host carries with what this template writes, so the two must agree: a
# definition the comparison refused would be defined again on every replay.
def test_the_observation_reads_every_rendered_definition_as_carried():
    for forward in ("", "none", "nat"):
        network = dict(NETWORK, forward=forward)
        root = ElementTree.fromstring(render(network))
        assert carries_definition(root, network, IDENTITY), forward
        assert not carries_definition(root, dict(network, bridge="virbr-other"), IDENTITY)
    nat = ElementTree.fromstring(render(dict(NETWORK, forward="nat")))
    assert not carries_definition(nat, dict(NETWORK, forward="none"), IDENTITY)
    assert not carries_definition(nat, dict(NETWORK, forward="nat"), dict(IDENTITY, context="another-context"))


def test_ipv6_and_mtu_survive_definition_and_observation():
    network = dict(NETWORK, address="2001:db8:42::1/64", mtu=9000, forward="none")
    root = ElementTree.fromstring(render(network))
    assert root.find("./ip").get("family") == "ipv6"
    assert root.find("./mtu").get("size") == "9000"
    assert carries_definition(root, network, IDENTITY)
    root.find("./ip").attrib.pop("family")
    assert not carries_definition(root, network, IDENTITY)
    root.find("./ip").set("family", "ipv6")
    root.find("./mtu").set("size", "1500")
    assert not carries_definition(root, network, IDENTITY)


# A network an abandoned provider host left keeps its name, UUID and creating
# apply; a recreated context under the same name moves only the ownership ID,
# and that alone makes the leftover foreign.
def test_a_leftover_network_of_another_ownership_id_is_foreign():
    leftover = ElementTree.fromstring(render())
    recreated = dict(IDENTITY, ownershipId="ctx-" + "e" * 32)
    assert has_network_owner(leftover, NETWORK["name"], UUID, IDENTITY, CREATOR)
    assert not has_network_owner(leftover, NETWORK["name"], UUID, recreated, CREATOR)
    assert not carries_definition(leftover, NETWORK, recreated)
