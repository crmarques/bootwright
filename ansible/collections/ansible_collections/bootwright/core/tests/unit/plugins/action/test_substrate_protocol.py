"""Evidence is shaped here, so the postcondition rules are tested directly."""

from __future__ import annotations

import os
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.action import (
    managedos_install_protocol,
    substrate_host_protocol,
    substrate_libvirt_machine_protocol,
)
from ansible_collections.bootwright.core.plugins.module_utils import libvirt_nm_connections, libvirt_vlan_refusal, substrate_libvirt
from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import observe_host

DIGEST = "a" * 64

# One managed network the host carries as frozen: answered for, owned, active,
# set to autostart and running, as it keeps for its next start, the definition
# its entry sets.
CARRIED = {"answered": True, "autostart": True, "bridge": True, "definition": True, "managed": True, "name": "n", "owned": True, "state": "active", "uuid": "u"}


# A provider with no tagged managed Network and no VLAN subnet to refuse holds
# no routing table, and its VLAN refusal unit is answered for and absent.
ROUTING_ABSENT = {"name": "", "table": "", "answered": True, "present": False, "owned": False, "enabled": False,
                  "state": "", "loaded": False, "forwarding": False}
VLAN_REFUSAL_ABSENT = {"name": "bootwright-lab-host-vlan-refusal.service", "answered": True, "present": False, "owned": False,
                       "enabled": False, "state": "", "routes": []}


def host_observation(**overrides):
    observation = {
        "directory": True,
        "hypervisor": True,
        "networks": [dict(CARRIED)],
        "pool": "active",
        "poolAnswered": True,
        "poolAutostart": True,
        "poolOwned": True,
        "services": [{"enabled": True, "name": "virtnetworkd.service", "state": "active"}],
        "uri": True,
    }
    observation.update(overrides)
    observation.setdefault("networkManager", False)
    observation.setdefault("connections", [])
    observation.setdefault("connectionsAnswered", True)
    observation.setdefault("unfrozenConnections", [])
    observation.setdefault("carrierPolicy", {"answered": True, "definition": True, "name": "90-bootwright-lab-host-vlan-carrier.conf",
                                             "owned": False, "present": False})
    observation.setdefault("routing", dict(ROUTING_ABSENT))
    observation.setdefault("vlanRefusal", dict(VLAN_REFUSAL_ABSENT))
    if "firewallReady" not in observation:
        removed = not observation["directory"] and not observation["pool"]
        observation["firewallReady"] = {
            "name": "bootwright-lab-host-firewalld-ready.service", "answered": True,
            "present": not removed, "owned": not removed, "enabled": not removed, "ready": not removed,
            "state": "" if removed else "active",
        }
    return observation


def test_a_provider_host_postcondition_needs_every_proof():
    assert substrate_host_protocol.presence(host_observation(), DIGEST)["postcondition"]
    for overrides in (
        {"hypervisor": False},
        {"services": [{"enabled": True, "name": "virtnetworkd.service", "state": "failed"}]},
        {"services": [{"enabled": False, "name": "virtnetworkd.service", "state": "active"}]},
        {"uri": False},
        {"pool": ""},
        {"poolAnswered": False},
        {"poolAutostart": False},
        {"poolOwned": False},
        {"networks": [dict(CARRIED, autostart=False)]},
        {"networks": [dict(CARRIED, owned=False)]},
        {"networks": [dict(CARRIED, state="inactive")]},
        {"networks": [dict(CARRIED, answered=False)]},
        {"networks": [dict(CARRIED, definition=False)]},
        {"networks": [{"answered": False, "autostart": False, "bridge": False, "definition": False, "managed": False, "name": "n", "owned": False,
                       "state": "", "uuid": ""}]},
    ):
        assert not substrate_host_protocol.presence(host_observation(**overrides), DIGEST)["postcondition"]


def forgotten_network():
    return {
        "answered": True, "autostart": False, "bridge": False, "definition": False, "managed": True, "name": "n", "owned": False,
        "state": "", "uuid": "",
    }


# `managed` echoes the request and stays true after removal, so an absence proof
# that read it alone could never be satisfied for any context owning a network.
def test_a_provider_host_removal_proves_the_hypervisor_forgot_the_network():
    removed = host_observation(pool="", networks=[forgotten_network()], directory=False)
    assert substrate_host_protocol.absence(removed, DIGEST)["postcondition"]
    assert substrate_host_protocol.remaining(removed) == []


def test_a_provider_host_removal_names_what_is_still_defined():
    defined = host_observation(pool="", directory=False)
    assert not substrate_host_protocol.absence(defined, DIGEST)["postcondition"]
    assert substrate_host_protocol.remaining(defined) == ["networks"]
    assert substrate_host_protocol.remaining(host_observation()) == ["pool", "networks", "directory", "firewall readiness"]


def test_an_unmanaged_network_never_blocks_a_removal():
    foreign = {"answered": False, "autostart": False, "bridge": True, "definition": False, "managed": False, "name": "n", "owned": False,
               "state": "active", "uuid": ""}
    removed = host_observation(pool="", networks=[foreign], directory=False)
    assert substrate_host_protocol.absence(removed, DIGEST)["postcondition"]


def test_an_unmet_provider_host_realization_names_what_is_unproved():
    complete = substrate_host_protocol.presence(host_observation(), DIGEST)
    assert substrate_host_protocol.unproved(complete) == []
    for overrides, unmet in (
        ({"poolAutostart": False}, ["pool"]),
        ({"poolOwned": False}, ["pool"]),
        ({"networks": [dict(CARRIED, autostart=False)]}, ["networks"]),
    ):
        assert substrate_host_protocol.unproved(substrate_host_protocol.presence(host_observation(**overrides), DIGEST)) == unmet
    bare = substrate_host_protocol.presence(
        host_observation(
            hypervisor=False, uri=False, pool="", networks=[forgotten_network()],
            services=[{"enabled": False, "name": "virtnetworkd.service", "state": "failed"}],
        ),
        DIGEST,
    )
    assert substrate_host_protocol.unproved(bare) == ["hypervisor", "uri", "services", "pool", "networks"]


def test_a_provider_host_removal_proves_only_what_it_owns():
    gone = substrate_host_protocol.absence(host_observation(pool="", networks=[], directory=False), DIGEST)
    assert gone["postcondition"] and gone["absent"]
    remaining = substrate_host_protocol.absence(host_observation(pool="", directory=False), DIGEST)
    assert not remaining["postcondition"]
    # An external bridge is never this block's to remove, so it does not keep
    # a removal from completing.
    external = substrate_host_protocol.absence(
        host_observation(
            pool="", directory=False,
            networks=[{"answered": False, "autostart": False, "bridge": True, "definition": False, "managed": False, "name": "n",
                       "owned": False, "state": "", "uuid": ""}],
        ),
        DIGEST,
    )
    assert external["postcondition"]


def test_a_networks_identity_is_observed_but_never_reported_as_evidence():
    """Go rejects an evidence field it does not know, so the UUID stays here."""
    evidence = substrate_host_protocol.presence(host_observation(), DIGEST)
    assert set(evidence["networks"][0]) == {"answered", "autostart", "bridge", "definition", "managed", "name", "owned", "state"}
    # An observation that does not carry the identity is refused rather than
    # silently shaped into evidence, because a definition without it collides.
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(
            host_observation(networks=[{key: value for key, value in CARRIED.items() if key != "uuid"}]),
            DIGEST,
        )


def test_a_networks_observed_mtu_is_published_as_evidence(monkeypatch, tmp_path):
    """Go proves a declared MTU from the evidence, so an observed one is published."""
    monkeypatch.setattr(substrate_libvirt, "bridge_mtu", lambda name: 9000)
    request = {
        "networks": [
            {"name": "ext", "bridge": "br-ext", "managed": False, "mtu": 9000},
            {"name": "plain", "bridge": "br-plain", "managed": False},
        ],
        "packages": [],
        "poolName": "p",
        "poolPath": str(tmp_path / "pool"),
        "services": [],
        "uri": "qemu:///system",
    }
    observation = host_observation(networks=observe_host(lambda argv, check_rc=False, environ_update=None: (0, "", ""), request)["networks"])
    assert [entry.get("mtu") for entry in observation["networks"]] == [9000, None]
    evidence = substrate_host_protocol.presence(observation, DIGEST)
    assert [entry.get("mtu") for entry in evidence["networks"]] == [9000, None]
    assert all(set(entry) - {"mtu"} == {"answered", "autostart", "bridge", "definition", "managed", "name", "owned", "state"}
               for entry in evidence["networks"])
    # An unreadable bridge MTU is observed as zero, which proves nothing to Go.
    monkeypatch.setattr(substrate_libvirt, "bridge_mtu", lambda name: 0)
    unread = substrate_host_protocol.presence(host_observation(networks=[dict(CARRIED, mtu=0)]), DIGEST)
    assert unread["networks"][0]["mtu"] == 0
    # The observation still has to carry the rest of the exact shape.
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(host_observation(networks=[dict(CARRIED, mtu=9000, extra=1)]), DIGEST)


def machine_observation(**overrides):
    observation = {
        "answered": True,
        "controller": "quay.io/x@sha256:" + "0" * 64,
        "disks": [{"name": "root", "present": True, "sizeGiB": 60}],
        "domain": "bootwright-lab-rhel-01",
        "listener": True,
        "owned": True,
        "state": "shut off",
        "unit": "active",
    }
    observation.update(overrides)
    return observation


def test_a_machine_postcondition_needs_every_proof():
    assert substrate_libvirt_machine_protocol.presence(machine_observation(), "Off", "uuid", DIGEST)["postcondition"]
    for observation, power, system in (
        (machine_observation(answered=False), "Off", "uuid"),
        (machine_observation(domain=""), "Off", "uuid"),
        (machine_observation(owned=False), "Off", "uuid"),
        (machine_observation(unit="failed"), "Off", "uuid"),
        (machine_observation(controller=""), "Off", "uuid"),
        (machine_observation(disks=[{"name": "root", "present": False, "sizeGiB": 0}]), "Off", "uuid"),
        (machine_observation(disks=[]), "Off", "uuid"),
        (machine_observation(), "", "uuid"),
        (machine_observation(), "Off", ""),
    ):
        assert not substrate_libvirt_machine_protocol.presence(observation, power, system, DIGEST)["postcondition"]


def test_a_disk_attached_beside_the_frozen_ones_is_published_without_changing_the_proof():
    attached = {"name": "vdc", "present": True, "sizeGiB": 30, "bus": "virtio", "target": "vdc", "rotationRate": 0}
    evidence = substrate_libvirt_machine_protocol.presence(machine_observation(attached=[attached]), "Off", "uuid", DIGEST)
    assert evidence["attached"] == [attached]
    assert evidence["postcondition"]
    assert "attached" not in substrate_libvirt_machine_protocol.presence(machine_observation(), "Off", "uuid", DIGEST)
    with pytest.raises(ValueError, match="disk count"):
        substrate_libvirt_machine_protocol.presence(machine_observation(attached=[attached] * 33), "Off", "uuid", DIGEST)
    with pytest.raises(ValueError, match="disk evidence"):
        substrate_libvirt_machine_protocol.presence(machine_observation(attached=[{"name": "vdc"}]), "Off", "uuid", DIGEST)


def test_an_attached_disk_whose_target_is_no_bounded_device_name_is_not_published():
    attached = {"name": "vdc", "present": True, "sizeGiB": 30, "bus": "virtio", "target": "vdc", "rotationRate": 0}
    unnamed = [dict(attached, name=target, target=target) for target in ("VDB", "x" * 17, "vd c", "", "vd\u00e9")]
    evidence = substrate_libvirt_machine_protocol.presence(machine_observation(attached=[attached] + unnamed), "Off", "uuid", DIGEST)
    assert evidence["attached"] == [attached]
    assert "attached" not in substrate_libvirt_machine_protocol.presence(machine_observation(attached=unnamed), "Off", "uuid", DIGEST)


def test_a_power_state_the_controller_never_reported_is_refused():
    with pytest.raises(ValueError):
        substrate_libvirt_machine_protocol.presence(machine_observation(), "Spinning", "uuid", DIGEST)


def test_machine_disk_publishes_complete_observed_ssd_presentation():
    row = {"name": "data", "present": True, "sizeGiB": 20, "bus": "scsi", "target": "sda", "rotationRate": 1}
    assert substrate_libvirt_machine_protocol.disk_evidence(row) == row
    for missing in ("bus", "target", "rotationRate"):
        with pytest.raises(ValueError, match="disk evidence"):
            substrate_libvirt_machine_protocol.disk_evidence({key: value for key, value in row.items() if key != missing})
    for field, value in (("bus", True), ("target", 1), ("rotationRate", True)):
        with pytest.raises(ValueError, match="disk media"):
            substrate_libvirt_machine_protocol.disk_evidence(dict(row, **{field: value}))


# A refused postcondition publishes no evidence, and its message names fields,
# never values. The completion runs under `no_log`, and the adapter's output
# callback prints nothing a hidden task raised (plugins/callback/censored.py),
# so the message reaches no output, and its names keep it safe should it be
# printed.
def test_an_unmet_machine_removal_names_what_is_still_there():
    assert substrate_libvirt_machine_protocol.remaining({"domain": "", "unit": "", "controller": "", "disks": []}) == []
    assert substrate_libvirt_machine_protocol.remaining(machine_observation()) == ["domain", "unit", "controller", "listener", "disks"]
    only_unit = {"domain": "", "unit": "inactive", "controller": "", "disks": [{"present": False}]}
    assert substrate_libvirt_machine_protocol.remaining(only_unit) == ["unit"]


def test_an_unmet_machine_realization_names_what_is_unproved():
    complete = substrate_libvirt_machine_protocol.presence(machine_observation(), "Off", "uuid", DIGEST)
    assert substrate_libvirt_machine_protocol.unproved(complete) == []
    bare = substrate_libvirt_machine_protocol.presence(
        machine_observation(answered=False, domain="", owned=False, unit="failed", controller="", disks=[]), "Off", "uuid", DIGEST,
    )
    assert substrate_libvirt_machine_protocol.unproved(bare) == [
        "answered", "domain", "ownership", "unit", "controller", "disks",
    ]


def test_evidence_must_name_a_well_formed_digest():
    for value in ("", "abc", "z" * 64, None):
        with pytest.raises(ValueError):
            substrate_host_protocol.digest(value)


INSTALL_REQUIRES = {"fips": False, "registration": False, "rootEncryption": False, "rootWWN": False, "selinux": False, "update": False}


def install_arguments(**overrides):
    arguments = {
        "requires": dict(INSTALL_REQUIRES),
        "observation": {"image": True, "tree": True},
        "marker": '{"context":"lab"}',
        "hostKey": "ssh-ed25519 AAAA",
        "address": "198.51.100.11",
        "media": "",
        "power": "On",
        "reachable": True,
        "network": True,
        "networkReboot": True,
    }
    arguments.update(overrides)
    return arguments


def test_an_installation_postcondition_needs_every_proof():
    assert managedos_install_protocol.presence(install_arguments(), DIGEST)["postcondition"]
    for overrides in (
        {"marker": ""},
        {"hostKey": ""},
        {"address": ""},
        {"media": "http://s/install.iso"},
        {"power": "Off"},
        {"observation": {"image": False, "tree": True}},
        # An installed machine nobody can log in to is not a finished
        # installation, and the observation that resolves an interrupted apply
        # proves it the same way the apply does.
        {"reachable": False},
        # A Machine whose network was not converged and proved after a restart
        # is not finished either, and a drifted one reads partial.
        {"network": False},
        {"networkReboot": False},
    ):
        assert not managedos_install_protocol.presence(install_arguments(**overrides), DIGEST)["postcondition"]


def test_an_installation_removal_proves_the_published_content_is_gone():
    gone = managedos_install_protocol.absence({"observation": {"image": False, "tree": False}, "requires": INSTALL_REQUIRES}, DIGEST)
    assert gone["postcondition"] and gone["absent"]
    remaining = managedos_install_protocol.absence({"observation": {"image": True, "tree": False}, "requires": INSTALL_REQUIRES}, DIGEST)
    assert not remaining["postcondition"]


@pytest.mark.parametrize("shared", ["tree", "treeContent", "treeStaging"])
def test_shared_tree_presence_never_prevents_machine_withdrawal(shared):
    left = {"observation": {"image": False, shared: True}, "requires": INSTALL_REQUIRES}
    assert managedos_install_protocol.presence(dict(install_arguments(), **left), DIGEST)[shared] is True
    evidence = managedos_install_protocol.absence(left, DIGEST)
    assert evidence["postcondition"]
    assert evidence[shared] is False
    assert managedos_install_protocol.remaining(left) == []


# An apply killed part way leaves the staging tree beneath the served root and
# its work area. Each is carried as evidence, keeps a removal's absence
# unproved and is named, so a removal that did not take one back fails.
@pytest.mark.parametrize("remnant", ["work"])
def test_what_a_killed_apply_leaves_is_content_a_removal_still_takes_back(remnant):
    left = {"observation": {"image": False, "tree": False, remnant: True}, "requires": INSTALL_REQUIRES}
    assert managedos_install_protocol.presence(dict(install_arguments(), **left), DIGEST)[remnant] is True
    assert managedos_install_protocol.presence(install_arguments(), DIGEST)[remnant] is False
    evidence = managedos_install_protocol.absence(left, DIGEST)
    assert not evidence["postcondition"]
    assert evidence[remnant] is False
    assert managedos_install_protocol.remaining(left) == [remnant]
    assert managedos_install_protocol.absence({"observation": {remnant: False}, "requires": INSTALL_REQUIRES}, DIGEST)["postcondition"]


def test_an_unmet_installation_names_what_is_unproved():
    assert managedos_install_protocol.unproved(
        managedos_install_protocol.presence(install_arguments(), DIGEST)
    ) == []
    # The media staying inserted is the failure an operator most needs named,
    # because every other proof can hold while the eject silently did not.
    inserted = managedos_install_protocol.presence(
        install_arguments(media="http://s/install.iso"), DIGEST,
    )
    assert managedos_install_protocol.unproved(inserted) == ["media"]
    assert managedos_install_protocol.remaining({"observation": {"image": True, "tree": False}}) == ["image"]
    assert managedos_install_protocol.remaining({"observation": {"image": False, "tree": False}}) == []


def test_bounded_values_refuse_anything_oversized():
    with pytest.raises(ValueError):
        managedos_install_protocol.bounded("x" * (managedos_install_protocol.MAX_MARKER + 1), managedos_install_protocol.MAX_MARKER)


# A mutation that cannot prove its postcondition fails, because an unproved
# effect is never reported as success. An observation is the exception: the
# engine resolves an unknown effect from exactly the evidence an observation
# reports, and a target part way realized is what it most needs to see.
def test_only_an_observation_publishes_an_unmet_postcondition():
    for protocol in (substrate_host_protocol, substrate_libvirt_machine_protocol, managedos_install_protocol):
        assert protocol.publishes({"postcondition": True}, False)
        assert protocol.publishes({"postcondition": True}, True)
        assert protocol.publishes({"postcondition": False}, True)
        assert not protocol.publishes({"postcondition": False}, False)
        assert not protocol.publishes({"postcondition": False}, None)


def test_machine_observation_carries_the_typed_persistent_definition():
    definition = {"vcpu": 4, "currentVCPU": 4, "memoryBytes": 8 * 1024 ** 3, "currentMemoryBytes": 8 * 1024 ** 3,
                  "bootOrder": ["hd", "cdrom"], "deviceBootOrder": [], "tpm": "tpm-crb",
                  "interfaces": [{"mac": "52:54:00:83:2c:63", "type": "network", "bridge": "", "network": "bootwright-guests"}]}
    observed = machine_observation(definition=definition)
    evidence = substrate_libvirt_machine_protocol.presence(observed, "Off", "uuid", DIGEST)
    assert evidence["definition"] == definition
    assert "definition" not in substrate_libvirt_machine_protocol.absence(GONE, None, None, DIGEST)


def test_machine_observation_keeps_a_domain_seen_without_ownership():
    observed = machine_observation(domain="guest", owned=False, controller="", unit="", listener=False, disks=[])
    evidence = substrate_libvirt_machine_protocol.completion(
        {"observed": True, "observation": observed, "digest": DIGEST, "power": "", "system": ""},
    )[0]
    assert evidence["domain"] == "guest" and not evidence["absent"] and not evidence["owned"]


# The domain's own state is what a removal reads to prove the machine is not in
# use, so it is carried as evidence and never invented. A removal proving
# absence reports no state at all, because a domain that is gone has none, and
# one that still reports a state is not gone.
def test_a_machine_carries_the_state_its_hypervisor_reports():
    evidence = substrate_libvirt_machine_protocol.presence(machine_observation(), "Off", "uuid", DIGEST)
    assert evidence["state"] == "shut off"
    running = substrate_libvirt_machine_protocol.presence(machine_observation(state="running"), "On", "uuid", DIGEST)
    assert running["state"] == "running"
    # A machine that is running is still completely realized, so the state is
    # evidence for the removal gate rather than another postcondition.
    assert running["postcondition"]
    assert substrate_libvirt_machine_protocol.absence(GONE, None, None, DIGEST)["state"] == ""
    stated = substrate_libvirt_machine_protocol.absence(dict(GONE, state="shut off"), None, None, DIGEST)
    assert (stated["state"], stated["postcondition"]) == ("shut off", False)
    with pytest.raises(ValueError):
        substrate_libvirt_machine_protocol.presence(machine_observation(state="bananas"), "Off", "uuid", DIGEST)


GONE = {"answered": True, "controller": "", "disks": [], "domain": "", "listener": False, "owned": False, "state": "", "unit": ""}


# A silent hypervisor reports no domain either, so whether it answered travels
# with the evidence, and only an answer proves the domain gone.
def test_a_machine_removal_is_proved_only_when_the_hypervisor_answered():
    removed = substrate_libvirt_machine_protocol.absence(GONE, None, None, DIGEST)
    assert removed["answered"] is True
    assert removed["postcondition"] is True
    silent = substrate_libvirt_machine_protocol.absence(dict(GONE, answered=False), None, None, DIGEST)
    assert silent["answered"] is False
    assert silent["postcondition"] is False
    unreported = {key: value for key, value in GONE.items() if key != "answered"}
    assert substrate_libvirt_machine_protocol.absence(unreported, None, None, DIGEST)["postcondition"] is False


# Removal evidence reports what the removal observed, so a leftover disk or a
# socket something still listens on reaches the engine, and the refusal names it.
def test_a_machine_absence_publishes_what_it_observed():
    leftover = dict(GONE, disks=[{"name": "root", "present": True, "sizeGiB": 60}], listener=True)
    evidence = substrate_libvirt_machine_protocol.absence(leftover, None, None, DIGEST)
    assert evidence["disks"] == [{"name": "root", "present": True, "sizeGiB": 60}]
    assert evidence["listener"] is True
    assert evidence["postcondition"] is False
    assert substrate_libvirt_machine_protocol.remaining(leftover) == ["listener", "disks"]
    whole = substrate_libvirt_machine_protocol.absence(machine_observation(), "Off", "uuid", DIGEST)
    assert {name: whole[name] for name in ("controller", "domain", "owned", "power", "state", "system", "unit")} == {
        "controller": "quay.io/x@sha256:" + "0" * 64, "domain": "bootwright-lab-rhel-01", "owned": True,
        "power": "Off", "state": "shut off", "system": "uuid", "unit": "active",
    }
    assert whole["postcondition"] is False
    # A controller that still answers for a system or a power state is not gone.
    assert substrate_libvirt_machine_protocol.absence(GONE, "On", None, DIGEST)["postcondition"] is False
    assert substrate_libvirt_machine_protocol.absence(GONE, None, "uuid", DIGEST)["postcondition"] is False


def test_a_machine_observation_carries_whether_the_hypervisor_answered():
    answered = substrate_libvirt_machine_protocol.presence(machine_observation(), "Off", "uuid", DIGEST)
    assert answered["answered"] is True
    silent = substrate_libvirt_machine_protocol.presence(
        machine_observation(answered=False, domain="", owned=False, state=""), "On", "", DIGEST,
    )
    assert silent["answered"] is False
    assert silent["domain"] == ""
    # The controller's power state is what the engine reads instead.
    assert silent["power"] == "On"


def machine_action(args):
    module = substrate_libvirt_machine_protocol.ActionModule.__new__(substrate_libvirt_machine_protocol.ActionModule)
    module._task = SimpleNamespace(args=args)
    return module


def test_a_removal_the_hypervisor_did_not_answer_for_publishes_nothing(monkeypatch):
    published = []
    monkeypatch.setattr(substrate_libvirt_machine_protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True}
    result = machine_action(dict(arguments, observation=dict(GONE, answered=False))).run(task_vars={})
    assert result["failed"] is True
    assert result["msg"].endswith("the hypervisor, or systemd and podman for its controller, did not answer for: domain")
    assert published == []
    assert machine_action(dict(arguments, observation=GONE)).run(task_vars={}) == {"changed": False}
    assert published[0]["evidence"]["answered"] is True
    assert published[0]["evidence"]["postcondition"] is True


def observed(action, protocol, monkeypatch, observation, **extra):
    """The evidence one read-only observation publishes."""
    published = []
    monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = dict({"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "observed": True}, **extra)
    assert action(dict(arguments, observation=observation)).run(task_vars={}) == {"changed": False}
    assert len(published) == 1
    return published[0]["evidence"]


# The observation, not its caller, chooses the form: absence only when the
# hypervisor answered and nothing is left, so disks, a held socket or a silent
# hypervisor reach the engine as what they are.
def test_a_machine_observation_is_absence_only_when_everything_is_gone(monkeypatch):
    def publish(observation, power=""):
        return observed(machine_action, substrate_libvirt_machine_protocol, monkeypatch, observation, power=power, system="")

    clean = publish(GONE)
    assert (clean["absent"], clean["postcondition"]) == (True, True)
    disks = publish(dict(GONE, disks=[{"name": "root", "present": True, "sizeGiB": 60}]))
    assert (disks["absent"], disks["disks"][0]["present"]) == (False, True)
    held = publish(dict(GONE, listener=True))
    assert (held["absent"], held["listener"]) == (False, True)
    silent = publish(dict(GONE, answered=False), power="Off")
    assert (silent["absent"], silent["answered"], silent["power"]) == (False, False, "Off")


def host_action(args):
    module = substrate_host_protocol.ActionModule.__new__(substrate_host_protocol.ActionModule)
    module._task = SimpleNamespace(args=args)
    return module


HOST_GONE = host_observation(pool="", networks=[forgotten_network()], directory=False)


def test_a_provider_host_absence_needs_an_answer_and_no_directory(monkeypatch):
    published = []
    monkeypatch.setattr(substrate_host_protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True}
    silent = host_action(dict(arguments, observation=dict(HOST_GONE, uri=False))).run(task_vars={})
    assert silent["failed"] is True
    assert silent["msg"].endswith("the hypervisor did not answer for: networks, pool")
    kept = host_action(dict(arguments, observation=dict(HOST_GONE, directory=True))).run(task_vars={})
    assert kept["failed"] is True
    assert kept["msg"].endswith("still present: directory")
    defined = dict(HOST_GONE, networks=[dict(forgotten_network(), state="inactive")])
    still = host_action(dict(arguments, observation=defined)).run(task_vars={})
    assert still["failed"] is True
    assert still["msg"].endswith("still present: networks")
    # A pool the hypervisor still defines is published as observed, so it keeps
    # the removal from completing rather than reading as gone.
    pooled = substrate_host_protocol.absence(dict(HOST_GONE, pool="inactive"), DIGEST)
    assert (pooled["pool"], pooled["postcondition"]) == ("inactive", False)
    refusing = host_action(dict(arguments, observation=dict(HOST_GONE, vlanRefusal=dict(VLAN_REFUSAL_HELD)))).run(task_vars={})
    assert refusing["failed"] is True
    assert refusing["msg"].endswith("still present: VLAN refusal")
    kept_pool = host_action(dict(arguments, observation=dict(HOST_GONE, pool="inactive"))).run(task_vars={})
    assert kept_pool["failed"] is True
    assert kept_pool["msg"].endswith("still present: pool")
    assert published == []
    # A managed network the hypervisor answered it forgot proves absence, and it
    # is published as observed rather than dropped.
    assert host_action(dict(arguments, observation=HOST_GONE)).run(task_vars={}) == {"changed": False}
    evidence = published[0]["evidence"]
    assert (evidence["absent"], evidence["postcondition"], evidence["uri"], evidence["directory"]) == (True, True, True, False)
    assert evidence["networks"] == [{
        "answered": True, "autostart": False, "bridge": False, "definition": False, "managed": True, "name": "n", "owned": False,
        "state": "",
    }]
    assert (evidence["hypervisor"], evidence["services"]) == (True, [{"enabled": True, "name": "virtnetworkd.service", "state": "active"}])


def test_a_provider_host_observation_is_absence_only_when_the_uri_answered(monkeypatch):
    def publish(observation):
        return observed(host_action, substrate_host_protocol, monkeypatch, observation)

    gone = publish(HOST_GONE)
    assert (gone["absent"], gone["postcondition"]) == (True, True)
    silent = publish(dict(HOST_GONE, uri=False))
    assert (silent["absent"], silent["uri"], silent["postcondition"]) == (False, False, False)
    directory = publish(dict(HOST_GONE, directory=True))
    assert (directory["absent"], directory["directory"]) == (False, True)
    pool = publish(dict(HOST_GONE, pool="inactive"))
    assert (pool["absent"], pool["pool"]) == (False, "inactive")
    defined = publish(dict(HOST_GONE, networks=[dict(forgotten_network(), owned=True)]))
    assert defined["absent"] is False
    refusing = publish(dict(HOST_GONE, vlanRefusal=dict(VLAN_REFUSAL_HELD)))
    assert (refusing["absent"], refusing["postcondition"], refusing["vlanRefusal"]) == (False, False, VLAN_REFUSAL_HELD)


# The uri answering proves only that the hypervisor driver did. The network
# driver is a daemon of its own that may be silent meanwhile, and virsh reports
# the lookup it failed exactly as one that found nothing, so a removal over it
# is never proved and its observation never reads as absence.
def test_a_provider_host_a_driver_did_not_answer_for_proves_no_removal(monkeypatch, tmp_path):
    carrier = tmp_path / "carrier"
    units = tmp_path / "units"
    carrier.mkdir()
    units.mkdir()
    monkeypatch.setattr(libvirt_nm_connections, "CARRIER_CONFIG", str(carrier))
    monkeypatch.setattr(substrate_libvirt, "observe_connections", lambda runner, request: libvirt_nm_connections.observe(
        runner, request, root=str(tmp_path / "connections"), owner=os.getuid(),
    ))
    monkeypatch.setattr(substrate_libvirt, "observe_vlan_refusal", lambda runner, request: libvirt_vlan_refusal.observe(
        runner, request, root=str(units), owner=os.getuid(),
    ))
    silent = (1, "", "error: failed to get network 'bootwright-lab-guests'\n"
              "error: Failed to connect socket to '/var/run/libvirt/virtnetworkd-sock': No such file or directory\n")
    undefined = (1, "", "error: failed to get pool 'bootwright-lab-p-vmedia'\nerror: Storage pool not found\n")

    refusal = "bootwright-lab-p-vlan-refusal.service"

    def runner(answers):
        def run(argv, check_rc=False, environ_update=None):
            del check_rc, environ_update
            for unit in (refusal, "bootwright-lab-p-routing.service"):
                answers.setdefault(unit, (0, "LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n", ""))
            answers.setdefault("tables", (0, '{"nftables": [{"metainfo": {}}]}', ""))
            return answers.get(" ".join(argv[3:]) if argv[0].endswith("virsh") else argv[-1], (0, "", ""))
        return run

    network_uuid = "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
    request = {
        "identity": {"context": "lab", "object": "p", "ownershipId": "ctx-" + "a" * 32},
        "vlanRefusalUnit": refusal,
        "routingUnit": "bootwright-lab-p-routing.service",
        "networks": [{"name": "bootwright-lab-guests", "bridge": "virbr-lab", "managed": True,
                      "uuid": network_uuid}],
        "packages": ["qemu-kvm"],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": "4c0a4300-aa43-458c-86d7-ac2256d1fc09",
        "poolPath": str(tmp_path / "pool"),
        "services": [],
        "uri": "qemu:///system",
    }
    network_silent = observe_host(runner({
        "net-dumpxml bootwright-lab-guests": silent,
        "net-list --all --name": (1, "", "error: Failed to list networks\n"),
        "pool-info bootwright-lab-p-vmedia": undefined,
        "pool-list --all --name": (0, "\n", ""),
        "pool-list --all --uuid": (0, "\n", ""),
    }), request)
    pool_silent = observe_host(runner({
        "net-dumpxml bootwright-lab-guests": silent,
        "net-list --all --name": (0, "\n", ""),
        "net-list --all --uuid": (0, "\n", ""),
        "pool-info bootwright-lab-p-vmedia": undefined,
        "pool-list --all --name": (1, "", "error: Failed to list pools\n"),
    }), request)

    def removal(observation):
        published = []
        monkeypatch.setattr(substrate_host_protocol, "emit", lambda message, **kwargs: published.append(message))
        arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True}
        return host_action(dict(arguments, observation=observation)).run(task_vars={}), published

    for observation, unanswered in ((network_silent, "networks"), (pool_silent, "pool")):
        assert (observation["uri"], observation["directory"], observation["pool"]) == (True, False, "")
        result, published = removal(observation)
        assert result["failed"] is True, unanswered
        assert result["msg"].endswith("the libvirt driver that owns it did not answer for: " + unanswered)
        assert published == []
        evidence = observed(host_action, substrate_host_protocol, monkeypatch, observation)
        assert (evidence["absent"], evidence["postcondition"]) == (False, False), unanswered
    # Both drivers answering that nothing is defined is the removal's proof.
    both = dict(network_silent,
                firewallReady={"name": "bootwright-lab-host-firewalld-ready.service", "answered": True, "present": False,
                               "owned": False, "enabled": False, "ready": False, "state": ""},
                poolAnswered=True, networks=[dict(network_silent["networks"][0], answered=True)])
    result, published = removal(both)
    assert result == {"changed": False}
    assert published[0]["evidence"]["postcondition"] is True


# Evidence without the listener or the directory proves neither held nor free,
# so an observation that does not report one publishes nothing.
def test_an_observation_missing_the_listener_or_the_directory_is_not_published(monkeypatch):
    published = []
    for protocol in (substrate_host_protocol, substrate_libvirt_machine_protocol):
        monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = {"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "observed": True, "power": "", "system": ""}
    for action, observation in (
        (machine_action, {key: value for key, value in GONE.items() if key != "listener"}),
        (machine_action, dict(GONE, listener="false")),
        (machine_action, {key: value for key, value in machine_observation().items() if key != "listener"}),
        (host_action, {key: value for key, value in HOST_GONE.items() if key != "directory"}),
        (host_action, dict(HOST_GONE, directory=0)),
        (host_action, {key: value for key, value in host_observation().items() if key != "directory"}),
    ):
        result = action(dict(arguments, observation=observation)).run(task_vars={})
        assert result["failed"] is True
        assert result["msg"].endswith("result could not be published")
    assert published == []
    for arguments in ((machine_observation(listener=None), "Off", "uuid", DIGEST), (dict(GONE, listener=None), None, None, DIGEST)):
        with pytest.raises(ValueError):
            substrate_libvirt_machine_protocol.presence(*arguments)
        with pytest.raises(ValueError):
            substrate_libvirt_machine_protocol.absence(*arguments)
    for protocol_call in (substrate_host_protocol.presence, substrate_host_protocol.absence):
        with pytest.raises(ValueError):
            protocol_call(host_observation(directory=None), DIGEST)


# An observation chooses its own form, so a caller asking it for a removal's is
# a malformed call rather than a way to publish unproved absence.
def test_an_observation_takes_no_removed_argument(monkeypatch):
    published = []
    for protocol in (substrate_host_protocol, substrate_libvirt_machine_protocol):
        monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = {"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "observed": True, "removed": True}
    for action, observation in ((machine_action, GONE), (host_action, HOST_GONE)):
        result = action(dict(arguments, observation=observation)).run(task_vars={})
        assert result["failed"] is True
        assert result["msg"].endswith("result could not be published")
    assert published == []


def test_a_provider_host_apply_reports_each_shadowed_route_as_a_warning():
    records = []

    def record(value, acknowledge=False):
        records.append(value)

    shadow = "route 10.0.0.0/8 via 192.0.2.1 dev eth0 covers 10.20.0.0/24: the connected route of attachment lab wins by longest prefix"
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "observation": host_observation(), "shadows": [shadow]}
    assert substrate_host_protocol.adapter_protocol.publish(arguments, substrate_host_protocol.CAPABILITY, record) == {"changed": False}
    assert records[-1]["warnings"] == [{"code": "libvirt.network-shadowed", "message": shadow}]
    records.clear()
    substrate_host_protocol.adapter_protocol.publish(dict(arguments, shadows=[shadow, 7, None]), substrate_host_protocol.CAPABILITY, record)
    assert records[-1]["warnings"] == [{"code": "libvirt.network-shadowed", "message": shadow}]
    for unwarned in ({"shadows": []}, {"shadows": None}, {"shadows": "not a list"}, {"shadows": {"a": shadow}},
                     {"observed": True, "shadows": [shadow]}):
        records.clear()
        substrate_host_protocol.adapter_protocol.publish(dict(arguments, **unwarned), substrate_host_protocol.CAPABILITY, record)
        assert records and "warnings" not in records[-1]


VLAN_REFUSAL_HELD = dict(VLAN_REFUSAL_ABSENT, present=True, owned=True, enabled=True, state="active", routes=["203.0.113.0/26"])


def removed_host(**overrides):
    return host_observation(**dict({"directory": False, "pool": "", "networks": []}, **overrides))


def test_the_vlan_refusal_unit_is_published_as_evidence_and_held_while_present():
    evidence = substrate_host_protocol.presence(host_observation(vlanRefusal=dict(VLAN_REFUSAL_HELD)), DIGEST)
    assert evidence["postcondition"] and evidence["vlanRefusal"] == VLAN_REFUSAL_HELD
    for broken in ({"state": "inactive"}, {"answered": False}, {"owned": False}, {"enabled": False}):
        evidence = substrate_host_protocol.presence(host_observation(vlanRefusal=dict(VLAN_REFUSAL_HELD, **broken)), DIGEST)
        assert not evidence["postcondition"] and "VLAN refusal" in substrate_host_protocol.unproved(evidence), broken


def test_a_removal_proves_the_vlan_refusal_unit_and_every_route_gone():
    assert substrate_host_protocol.absence(removed_host(), DIGEST)["postcondition"]
    for left in ({"routes": ["203.0.113.0/26"]}, {"present": True}, {"enabled": True}, {"state": "failed"}):
        observation = removed_host(vlanRefusal=dict(VLAN_REFUSAL_ABSENT, **left))
        assert not substrate_host_protocol.absence(observation, DIGEST)["postcondition"], left
        assert "VLAN refusal" in substrate_host_protocol.remaining(observation), left
    evidence = substrate_host_protocol.absence(removed_host(vlanRefusal=dict(VLAN_REFUSAL_ABSENT, answered=False)), DIGEST)
    assert not evidence["postcondition"] and "VLAN refusal" in substrate_host_protocol.unanswered(evidence)


@pytest.mark.parametrize("vlan", [None, dict(VLAN_REFUSAL_HELD, routes="203.0.113.0/26"), dict(VLAN_REFUSAL_HELD, extra=True),
                                  dict(VLAN_REFUSAL_HELD, owned="yes")])
def test_malformed_vlan_refusal_evidence_is_never_published(vlan):
    observation = host_observation()
    observation["vlanRefusal"] = vlan
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(observation, DIGEST)


# Go proves the refusal unit from the published evidence alone, so a field the
# observation carried and the evidence dropped reads there as an unanswered unit
# on apply and as a vacuously removed one on destroy (B1291).
def test_the_provider_host_evidence_carries_every_field_the_observation_proves(tmp_path):
    def run(argv, check_rc=False, environ_update=None):
        del check_rc, environ_update
        return 0, "", ""

    request = {"networks": [], "packages": [], "poolName": "p", "poolPath": str(tmp_path / "pool"), "services": [],
               "uri": "qemu:///system", "identity": {"context": "lab", "object": "host"}}
    observation = observe_host(run, request)
    observation_only = {"collisions", "collisionsAnswered", "connectionRefusals", "drifted", "networkGuests", "routingForwarding",
                        "routingRefusals", "routingApplyRefusals", "shadows", "trunks"}
    framing = {"absent", "postcondition", "request"}
    for form in (substrate_host_protocol.presence, substrate_host_protocol.absence):
        assert set(form(observation, DIGEST)) == set(observation) - observation_only | framing


def test_a_provider_host_proof_needs_its_refusal_unit_wholly_held_or_wholly_gone():
    for refusal in (VLAN_REFUSAL_HELD, VLAN_REFUSAL_ABSENT, dict(VLAN_REFUSAL_ABSENT, name="")):
        assert substrate_host_protocol.presence(host_observation(vlanRefusal=dict(refusal)), DIGEST)["postcondition"], refusal
    for refusal in (dict(VLAN_REFUSAL_HELD, name=""), dict(VLAN_REFUSAL_HELD, routes=[]),
                    dict(VLAN_REFUSAL_ABSENT, routes=["203.0.113.0/26"]), dict(VLAN_REFUSAL_ABSENT, state="failed"),
                    dict(VLAN_REFUSAL_ABSENT, enabled=True), dict(VLAN_REFUSAL_ABSENT, answered=False)):
        evidence = substrate_host_protocol.presence(host_observation(vlanRefusal=refusal), DIGEST)
        assert not evidence["postcondition"], refusal
        assert substrate_host_protocol.unproved(evidence) == ["VLAN refusal"], refusal
    for refusal in (VLAN_REFUSAL_HELD, dict(VLAN_REFUSAL_ABSENT, routes=["203.0.113.0/26"]), dict(VLAN_REFUSAL_ABSENT, enabled=True)):
        kept = removed_host(vlanRefusal=dict(refusal))
        assert not substrate_host_protocol.absence(kept, DIGEST)["postcondition"], refusal
        assert substrate_host_protocol.remaining(kept) == ["VLAN refusal"], refusal


def test_a_vlan_refusal_route_list_is_bounded_and_every_entry_a_string():
    for routes in (["203.0.113.0/26"] * 65, [7]):
        for form in (substrate_host_protocol.presence, substrate_host_protocol.absence):
            with pytest.raises(ValueError):
                form(host_observation(vlanRefusal=dict(VLAN_REFUSAL_HELD, routes=routes)), DIGEST)
    full = host_observation(vlanRefusal=dict(VLAN_REFUSAL_HELD, routes=["203.0.113.0/26"] * 64))
    assert substrate_host_protocol.presence(full, DIGEST)["vlanRefusal"]["routes"] == ["203.0.113.0/26"] * 64


TRUNK_HELD = {"name": "bootwright-lab-host-trunk-br-lab", "role": "trunk", "device": "br-lab", "answered": True, "present": True,
              "owned": True, "active": True, "definition": True, "zone": "trusted", "drift": [], "observedDevice": "br-lab",
              "observedParent": "", "observedVlan": 0}
LEG_HELD = dict(TRUNK_HELD, name="bootwright-lab-ceph-public", role="leg", device="br-lab.110", observedDevice="br-lab.110",
                observedParent="br-lab", observedVlan=110)
TRUNK_GONE = dict(TRUNK_HELD, present=False, owned=False, active=False, definition=False, zone="")
LEG_GONE = dict(LEG_HELD, present=False, owned=False, active=False, definition=False, zone="")


def with_legs(**overrides):
    return host_observation(**dict({"networkManager": True, "connections": [dict(TRUNK_HELD), dict(LEG_HELD)]}, **overrides))


def test_the_trunks_and_legs_are_published_as_evidence():
    evidence = substrate_host_protocol.presence(with_legs(), DIGEST)
    assert evidence["postcondition"]
    assert (evidence["networkManager"], evidence["connections"]) == (True, [TRUNK_HELD, LEG_HELD])


@pytest.mark.parametrize("overrides", [
    {"networkManager": False},
    {"connections": [dict(TRUNK_HELD), dict(LEG_HELD, active=False)]},
    {"connections": [dict(TRUNK_HELD, definition=False), dict(LEG_HELD)]},
    {"connections": [dict(TRUNK_HELD), dict(LEG_HELD, zone="public")]},
    {"connections": [dict(TRUNK_HELD, owned=False), dict(LEG_HELD)]},
    {"connections": [dict(TRUNK_HELD, answered=False), dict(LEG_HELD)]},
    {"connections": [dict(TRUNK_HELD), dict(LEG_HELD, drift=["vlan"], observedVlan=111)]},
])
def test_a_trunk_or_leg_that_is_not_held_as_frozen_leaves_the_postcondition_unmet(overrides):
    evidence = substrate_host_protocol.presence(with_legs(**overrides), DIGEST)
    assert not evidence["postcondition"] and "connections" in substrate_host_protocol.unproved(evidence)


def test_a_removal_proves_every_trunk_and_leg_gone():
    gone = removed_host(networkManager=True, connections=[dict(TRUNK_GONE), dict(LEG_GONE)])
    assert substrate_host_protocol.absence(gone, DIGEST)["postcondition"]
    left = removed_host(networkManager=True, connections=[dict(TRUNK_GONE), dict(LEG_HELD)])
    assert not substrate_host_protocol.absence(left, DIGEST)["postcondition"]
    assert "connections" in substrate_host_protocol.remaining(left)
    silent = removed_host(networkManager=True, connections=[dict(TRUNK_GONE), dict(LEG_GONE, answered=False)])
    evidence = substrate_host_protocol.absence(silent, DIGEST)
    assert not evidence["postcondition"] and "connections" in substrate_host_protocol.unanswered(evidence)


@pytest.mark.parametrize("overrides", [
    {"connections": [dict(TRUNK_HELD, uuid="u")]},
    {"connections": [dict(TRUNK_HELD, active="yes")]},
    {"connections": [dict(TRUNK_HELD, drift=["mtu"])]},
    {"connections": [dict(TRUNK_HELD, drift=["vlan", "device"])]},
    {"connections": [dict(TRUNK_HELD, drift="device")]},
    {"connections": [dict(TRUNK_HELD, observedVlan=True)]},
    {"connections": [dict(TRUNK_HELD, observedDevice=None)]},
    {"connections": "none"},
    {"networkManager": "yes"},
])
def test_malformed_trunk_or_leg_evidence_is_never_published(overrides):
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(with_legs(**overrides), DIGEST)


ROUTING_HELD = {"name": "bootwright-lab-host-routing.service", "table": "bootwright-lab-host-routing", "answered": True, "present": True,
                "owned": True, "enabled": True, "state": "active", "loaded": True, "forwarding": True}
ROUTING_GONE = dict(ROUTING_HELD, table="", present=False, owned=False, enabled=False, state="", loaded=False)


def test_the_routing_table_is_published_as_evidence_and_held_by_its_owned_unit():
    evidence = substrate_host_protocol.presence(host_observation(routing=dict(ROUTING_HELD)), DIGEST)
    assert evidence["postcondition"] and evidence["routing"] == ROUTING_HELD
    for broken in ({"loaded": False}, {"state": "failed"}, {"enabled": False}, {"owned": False}, {"answered": False}):
        evidence = substrate_host_protocol.presence(host_observation(routing=dict(ROUTING_HELD, **broken)), DIGEST)
        assert not evidence["postcondition"] and "routing table" in substrate_host_protocol.unproved(evidence), broken
    for stray in ({"present": True}, {"table": "bootwright-lab-host-routing"}, {"state": "failed"}):
        assert not substrate_host_protocol.presence(host_observation(routing=dict(ROUTING_ABSENT, **stray)), DIGEST)["postcondition"], stray


def test_a_table_that_needs_forwarding_is_unproved_while_the_host_does_not_forward():
    held = host_observation(routing=dict(ROUTING_HELD, forwarding=False), routingForwarding=True)
    evidence = substrate_host_protocol.presence(held, DIGEST)
    assert not evidence["postcondition"] and "routing table" in substrate_host_protocol.unproved(evidence, held)
    assert "routingForwarding" not in evidence
    _published, unmet, _verb = substrate_host_protocol.completion({"digest": DIGEST, "observation": held})
    assert "routing table" in unmet
    quiet = host_observation(routing=dict(ROUTING_HELD, forwarding=False), routingForwarding=False)
    assert substrate_host_protocol.presence(quiet, DIGEST)["postcondition"]
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(host_observation(routing=dict(ROUTING_HELD), routingForwarding="yes"), DIGEST)


def test_a_removal_proves_the_routing_table_and_its_unit_gone():
    assert substrate_host_protocol.absence(removed_host(routing=dict(ROUTING_GONE)), DIGEST)["postcondition"]
    for left in ({"present": True}, {"loaded": True}, {"enabled": True}, {"state": "failed"}, {"table": "bootwright-lab-host-routing"}):
        observation = removed_host(routing=dict(ROUTING_GONE, **left))
        assert not substrate_host_protocol.absence(observation, DIGEST)["postcondition"], left
        assert "routing table" in substrate_host_protocol.remaining(observation), left
    evidence = substrate_host_protocol.absence(removed_host(routing=dict(ROUTING_GONE, answered=False)), DIGEST)
    assert not evidence["postcondition"] and "routing table" in substrate_host_protocol.unanswered(evidence)


@pytest.mark.parametrize("routing", [None, {key: value for key, value in ROUTING_HELD.items() if key != "loaded"},
                                     dict(ROUTING_HELD, forwarding="1"), dict(ROUTING_HELD, table=None)])
def test_malformed_routing_evidence_is_never_published(routing):
    observation = host_observation()
    observation["routing"] = routing
    with pytest.raises(ValueError):
        substrate_host_protocol.presence(observation, DIGEST)


def test_a_provider_with_only_vlan_legs_needs_its_firewall_barrier():
    legged = dict(TRUNK_HELD)
    proved = host_observation(networks=[], networkManager=True, connections=[legged])
    assert substrate_host_protocol.presence(proved, DIGEST)["postcondition"]
    missing = host_observation(networks=[], networkManager=True, connections=[legged],
                               firewallReady={"name": "", "answered": True, "present": False, "owned": False, "enabled": False,
                                              "ready": False, "state": ""})
    assert not substrate_host_protocol.presence(missing, DIGEST)["postcondition"]


def test_carrier_policy_evidence_is_required_and_pending_is_never_complete():
    observed = host_observation()
    for broken in ({"answered": False}, {"definition": False}, {"present": True, "owned": False}):
        policy = dict(observed["carrierPolicy"], **broken)
        assert not substrate_host_protocol.presence(host_observation(carrierPolicy=policy), DIGEST)["postcondition"]
    for policy in (None, {}, dict(observed["carrierPolicy"], answered="yes")):
        with pytest.raises(ValueError, match="carrier policy"):
            substrate_host_protocol.presence(host_observation(carrierPolicy=policy), DIGEST)
    left = dict(observed["carrierPolicy"], present=True, owned=True, definition=False)
    assert not substrate_host_protocol.absence(removed_host(carrierPolicy=left), DIGEST)["postcondition"]
    assert "VLAN carrier policy" in substrate_host_protocol.remaining(removed_host(carrierPolicy=left))


def test_a_power_reading_publishes_only_the_domain_and_whether_the_host_is_idle():
    idle = {"absent": False, "answered": True, "domain": "", "hostIdle": True, "owned": False, "state": "", "uuid": ""}
    evidence, unmet = substrate_libvirt_machine_protocol.concluded({"power_only": True, "observed": True, "observation": idle, "digest": DIGEST})
    assert unmet is None and evidence["hostIdle"] is True and evidence["answered"] is True and not evidence["absent"]
    busy = dict(idle, hostIdle="yes")
    assert substrate_libvirt_machine_protocol.concluded({"power_only": True, "observed": True, "observation": busy, "digest": DIGEST})[0]["hostIdle"] is False
    with pytest.raises(ValueError):
        substrate_libvirt_machine_protocol.concluded({"power_only": True, "observed": True, "removed": True, "observation": idle, "digest": DIGEST})


# A removal probes the provider host before it registers: the probe form names,
# for each owned active network and each present trunk, whether the hypervisor
# answered for its guests and only the domains this context does not own, and
# it is the only form that carries them (B1291).
def test_the_quiescence_form_carries_only_foreign_guests_and_answers():
    observation = host_observation(
        networkGuests=[{"name": "lab", "guests": ["Machine node-1", "Machine leaked", "domain other-vm"], "guestsAnswered": True},
                       {"name": "storage", "guests": [], "guestsAnswered": False}],
        trunks=[{"name": "trunk", "bridge": "br-trunk", "present": True, "drifted": False, "guests": ["domain lab-vm"],
                 "guestsAnswered": True},
                {"name": "gone", "bridge": "br-gone", "present": False, "drifted": False, "guests": [], "guestsAnswered": True}])
    arguments = {"observed": True, "quiescence": True, "machines": "node-1,node-2", "digest": DIGEST, "observation": observation}
    form, unmet = substrate_host_protocol.completion(arguments)[:2]
    assert unmet == []
    assert form == {
        "networkGuests": [{"foreign": ["Machine leaked", "other-vm"], "guestsAnswered": True, "more": False, "name": "lab"},
                          {"foreign": [], "guestsAnswered": False, "more": False, "name": "storage"}],
        "postcondition": False,
        "request": DIGEST,
        "trunks": [{"foreign": ["lab-vm"], "guestsAnswered": True, "more": False, "name": "trunk"}],
    }
    evidence = substrate_host_protocol.completion(dict(arguments, quiescence=False))[0]
    assert "networkGuests" not in evidence and "trunks" not in evidence
    with pytest.raises(ValueError):
        substrate_host_protocol.completion(dict(arguments, observed=False))


def test_the_quiescence_form_says_when_more_foreign_guests_than_it_lists():
    crowded = ["domain vm-%03d" % index for index in range(substrate_host_protocol.MAX_CONNECTIONS + 1)]
    observation = host_observation(networkGuests=[{"name": "lab", "guests": crowded, "guestsAnswered": True}], trunks=[])
    form = substrate_host_protocol.completion({"observed": True, "quiescence": True, "digest": DIGEST, "observation": observation})[0]
    listed = form["networkGuests"][0]
    assert listed["more"] is True
    assert len(listed["foreign"]) == substrate_host_protocol.MAX_CONNECTIONS


@pytest.mark.parametrize("prior", ["0", "1", ""])
def test_a_provider_host_removal_reports_the_forwarding_value_its_record_held(monkeypatch, prior):
    published = []
    monkeypatch.setattr(substrate_host_protocol, "emit", lambda message, **kwargs: published.append(message))
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True, "observation": HOST_GONE, "prior_forwarding": prior}
    assert host_action(arguments).run(task_vars={}) == {"changed": False}
    assert published[0]["evidence"].get("priorForwarding", "") == prior


def test_a_provider_host_removal_refuses_a_forwarding_value_that_is_not_one(monkeypatch):
    monkeypatch.setattr(substrate_host_protocol, "emit", lambda message, **kwargs: None)
    arguments = {"phase": "completed", "outcome": "changed", "digest": DIGEST, "removed": True, "observation": HOST_GONE, "prior_forwarding": "2"}
    assert host_action(arguments).run(task_vars={})["failed"] is True
