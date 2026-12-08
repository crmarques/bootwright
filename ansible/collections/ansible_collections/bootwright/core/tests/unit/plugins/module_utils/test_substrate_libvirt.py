"""The observation is assembled here, so it is tested without a hypervisor."""

from __future__ import annotations

import ipaddress
import os
import sys

import pytest

from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import connection_uuid
from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import (
    MAX_OUTPUT,
    collisions,
    definition_fields,
    host_conflicts,
    domain_metadata,
    domain_state,
    invoke,
    inventory_runner,
    listening,
    network_guests,
    network_state,
    networks_guests,
    no_hypervisor_process,
    observe_host,
    observe_machine as read_machine,
    observe_machine_power as read_machine_power,
    packages_present,
    pool_state,
    unit_enabled,
    unit_state,
    unused_images,
    uuid_holder,
)

CONTEXT_ID = "ctx-" + "c" * 32
CREATOR = "op-" + "d" * 32
HOST_IDENTITY = {"context": "lab", "object": "host", "ownershipId": CONTEXT_ID}
NETWORK_UUID = "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
POOL_UUID = "4c0a4300-aa43-458c-86d7-ac2256d1fc09"

OWNED_NETWORK = f"""<network>
  <name>bootwright-lab-guests</name>
  <uuid>4c0a4300-aa43-458c-86d7-ac2256d1fc00</uuid>
  <bridge name="virbr-lab"/>
  <metadata>
    <bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
      <bw:context>lab</bw:context><bw:ownershipId>{CONTEXT_ID}</bw:ownershipId><bw:creator>{CREATOR}</bw:creator>
      <bw:provider>host</bw:provider><bw:attachment>bootwright-lab-guests</bw:attachment>
    </bw:owner>
  </metadata>
</network>"""

FOREIGN_NETWORK = """<network>
  <name>bootwright-lab-guests</name>
  <bridge name="virbr-lab"/>
</network>"""

DOMAIN_UUID = "1ab52b3c-0000-8000-8000-000000000000"
OWNED_DOMAIN = f"""<domain type="kvm">
  <name>bootwright-lab-rhel-01</name>
  <uuid>1ab52b3c-0000-8000-8000-000000000000</uuid>
  <metadata>
    <bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
      <bw:context>lab</bw:context><bw:machine>rhel-01</bw:machine>
      <bw:ownershipId>{CONTEXT_ID}</bw:ownershipId><bw:creator>{CREATOR}</bw:creator>
    </bw:owner>
  </metadata>
</domain>"""


def runner_for(answers):
    """A runner that replies to exact argument vectors and refuses anything else."""

    def run(argv, check_rc=False, environ_update=None):
        del check_rc, environ_update
        key = " ".join(argv)
        for prefix, answer in answers.items():
            if key.endswith(prefix):
                return answer
        return 1, "", ""

    return run


def test_an_absolute_executable_is_required():
    with pytest.raises(ValueError):
        invoke(runner_for({}), ["virsh", "version"])


def test_a_closure_is_present_only_when_every_package_is():
    complete = runner_for({"--query qemu-kvm": (0, "", ""), "--query swtpm": (0, "", "")})
    assert packages_present(complete, ["qemu-kvm", "swtpm"])
    assert not packages_present(complete, ["qemu-kvm", "absent"])
    # An empty closure proves nothing, so it is never present.
    assert not packages_present(complete, [])


def test_a_provider_host_lacking_only_the_container_runtime_is_not_provisioned(tmp_path):
    """The emulated BMC runs under podman, so a host with every other package still installs the closure."""
    closure = ["podman", "libvirt-client", "qemu-kvm-core"]
    request = {"networks": [], "packages": closure, "poolName": "p", "poolPath": str(tmp_path / "pool"), "services": [],
               "uri": "qemu:///system"}
    hypervisor_only = runner_for({"--query libvirt-client": (0, "", ""), "--query qemu-kvm-core": (0, "", "")})
    assert observe_host(hypervisor_only, request, creator=CREATOR)["hypervisor"] is False
    everything = runner_for({"--query podman": (0, "", ""), "--query libvirt-client": (0, "", ""), "--query qemu-kvm-core": (0, "", "")})
    assert observe_host(everything, request, creator=CREATOR)["hypervisor"] is True


def loaded(state):
    return (0, "LoadState=loaded\nActiveState=%s\n" % state, "")


def test_only_a_known_unit_state_is_reported():
    assert unit_state(runner_for({"libvirtd.service": loaded("active")}), "libvirtd.service") == "active"
    assert unit_state(runner_for({"libvirtd.service": loaded("bananas")}), "libvirtd.service") == ""


# A socket-activated driver answers `indirect`: it runs when something asks for
# it and takes the networks and pools it owns down with it, which is exactly
# the host that loses its guest network across a restart.
def test_only_an_enabled_unit_starts_with_the_host():
    for reported in ("enabled\n", "enabled-runtime\n", "indirect\n", "disabled\n", "static\n"):
        runner = runner_for({"is-enabled virtnetworkd.service": (0, reported, "")})
        assert unit_enabled(runner, "virtnetworkd.service") == (reported.strip() == "enabled")
    assert not unit_enabled(runner_for({}), "virtnetworkd.service")


# systemd reports `inactive` for a unit it has never heard of, so a removal that
# read the active state alone could never prove the unit gone.
def test_a_unit_systemd_does_not_know_is_absent_rather_than_inactive():
    removed = runner_for({
        "bootwright-lab-bmc-rhel-01.service": (0, "LoadState=not-found\nActiveState=inactive\n", ""),
    })
    assert unit_state(removed, "bootwright-lab-bmc-rhel-01.service") == ""


def test_a_stopped_unit_that_still_exists_is_still_reported():
    stopped = runner_for({"bootwright-lab-bmc-rhel-01.service": loaded("inactive")})
    assert unit_state(stopped, "bootwright-lab-bmc-rhel-01.service") == "inactive"


def test_a_network_without_this_contexts_metadata_is_foreign():
    owned = runner_for({
        "net-dumpxml bootwright-lab-guests": (0, OWNED_NETWORK, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\nAutostart:      yes\n", ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, OWNED_NETWORK, ""),
    })
    assert network_state(owned, "qemu:///system", "bootwright-lab-guests", frozen=FROZEN_NETWORK, identity=HOST_IDENTITY, creator=CREATOR) == {
        "answered": True, "autostart": True, "definition": False, "drifted": True, "state": "active", "owned": True,
        "bridge": "virbr-lab", "uuid": "4c0a4300-aa43-458c-86d7-ac2256d1fc00",
    }
    other = dict(HOST_IDENTITY, context="other")
    assert network_state(owned, "qemu:///system", "bootwright-lab-guests", frozen=FROZEN_NETWORK, identity=other, creator=CREATOR)["owned"] is False
    foreign = runner_for({
        "net-dumpxml bootwright-lab-guests": (0, FOREIGN_NETWORK, ""),
        "net-info bootwright-lab-guests": (0, "Active:         yes\n", ""),
    })
    assert network_state(foreign, "qemu:///system", "bootwright-lab-guests", frozen=FROZEN_NETWORK, identity=HOST_IDENTITY, creator=CREATOR)["owned"] is False


def test_an_absent_or_malformed_network_reports_no_state():
    assert network_state(runner_for({}), "qemu:///system", "gone")["state"] == ""
    malformed = runner_for({"net-dumpxml gone": (0, "not xml", "")})
    assert network_state(malformed, "qemu:///system", "gone") == {
        "answered": False, "autostart": False, "definition": False, "drifted": False, "state": "", "owned": False, "bridge": "",
        "uuid": "",
    }


# The network and storage drivers are daemons of their own, reached through the
# hypervisor's connection only when a network or pool call is made, and virsh
# reports a lookup it failed the same way whatever the cause
# (tools/virsh-network.c, tools/virsh-pool.c). A network or pool is therefore
# absent only when its driver completes a listing that does not name it.
NETWORK_DRIVER_SILENT = (1, "", "error: failed to get network 'bootwright-lab-guests'\n"
                         "error: Failed to connect socket to '/var/run/libvirt/virtnetworkd-sock': No such file or directory\n")
NETWORK_UNDEFINED = (1, "", "error: failed to get network 'bootwright-lab-guests'\n"
                     "error: Network not found: no network with matching name 'bootwright-lab-guests'\n")
POOL_UNDEFINED = (1, "", "error: failed to get pool 'p'\nerror: Storage pool not found: no storage pool with matching name 'p'\n")


def pool_xml(name):
    return f"<pool type='dir'><name>{name}</name><uuid>{POOL_UUID}</uuid><target><path>/pool</path></target></pool>"


def test_a_renamed_pool_is_never_proved_absent_or_owned():
    renamed = runner_for({"pool-info p": POOL_UNDEFINED, "pool-list --all --name": (0, "renamed\n", ""),
                          "pool-list --all --uuid": (0, POOL_UUID + "\n", "")})
    observation = pool_state(renamed, "qemu:///system", "p", "/pool", POOL_UUID)
    assert not observation["answered"] and not observation["owned"]


def test_a_network_or_pool_is_absent_only_when_its_driver_answered_for_it():
    undefined = runner_for({"net-dumpxml bootwright-lab-guests": NETWORK_UNDEFINED, "net-list --all --name": (0, "default\n\n", ""),
                            "net-list --all --uuid": (0, "", "")})
    assert network_state(undefined, "qemu:///system", "bootwright-lab-guests", FROZEN_NETWORK) == {
        "answered": True, "autostart": False, "definition": False, "drifted": False, "state": "", "owned": False, "bridge": "",
        "uuid": "",
    }
    for name, answers in {
        "driver silent": {"net-dumpxml bootwright-lab-guests": NETWORK_DRIVER_SILENT,
                          "net-list --all --name": (1, "", "error: Failed to list networks\n")},
        "listed after all": {"net-dumpxml bootwright-lab-guests": NETWORK_UNDEFINED,
                             "net-list --all --name": (0, "bootwright-lab-guests\n\n", "")},
        "listing truncated": {"net-dumpxml bootwright-lab-guests": NETWORK_UNDEFINED, "net-list --all --name": (0, "x" * MAX_OUTPUT, "")},
    }.items():
        state = network_state(runner_for(answers), "qemu:///system", "bootwright-lab-guests")
        assert state == {
            "answered": False, "autostart": False, "definition": False, "drifted": False, "state": "", "owned": False,
            "bridge": "", "uuid": "",
        }, name
    undefined = runner_for({"pool-info p": POOL_UNDEFINED, "pool-list --all --name": (0, "default\n\n", ""),
                            "pool-list --all --uuid": (0, "", "")})
    assert pool_state(undefined, "qemu:///system", "p", "/pool", POOL_UUID) == {"answered": True, "state": "", "autostart": False, "owned": False}
    for name, answers in {
        "driver silent": {"pool-info p": POOL_UNDEFINED, "pool-list --all --name": (1, "", "error: Failed to list pools\n")},
        "listed after all": {"pool-info p": POOL_UNDEFINED, "pool-list --all --name": (0, "p\n\n", "")},
    }.items():
        assert pool_state(runner_for(answers), "qemu:///system", "p", "/pool", POOL_UUID) == {
            "answered": False, "state": "", "autostart": False, "owned": False,
        }, name
    running = runner_for({
        "pool-info p": (0, "Name:           p\nState:          running\nAutostart:      yes\n", ""),
        "pool-dumpxml p": (0, pool_xml("p"), ""),
        "pool-dumpxml " + POOL_UUID: (0, pool_xml("p"), ""),
    })
    assert pool_state(running, "qemu:///system", "p", "/pool", POOL_UUID) == {"answered": True, "state": "active", "autostart": True, "owned": True}


# The uri answering proves only that the hypervisor did: with the network driver
# silent, the observation reports the network unanswered rather than absent.
def test_a_host_whose_network_driver_is_silent_reports_the_network_unanswered(tmp_path):
    runner = runner_for({
        "version": (0, "", ""),
        "net-dumpxml bootwright-lab-guests": NETWORK_DRIVER_SILENT,
        "net-list --all --name": (1, "", "error: Failed to list networks\n"),
        "pool-info bootwright-lab-p-vmedia": POOL_UNDEFINED,
        "pool-list --all --name": (0, "\n", ""),
        "pool-list --all --uuid": (0, "\n", ""),
    })
    request = {
        "networks": [
            {"name": "bootwright-lab-guests", "bridge": "virbr-lab", "managed": True, "uuid": NETWORK_UUID},
            {"name": "external", "bridge": "br0", "managed": False},
        ],
        "packages": [],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": [],
        "uri": "qemu:///system",
    }
    observation = observe_host(runner, request, creator=CREATOR)
    assert observation["uri"] is True
    assert [entry["answered"] for entry in observation["networks"]] == [False, False]
    assert (observation["pool"], observation["poolAnswered"]) == ("", True)


def test_an_observed_network_carries_the_frozen_uuid(tmp_path):
    runner = runner_for({
        "version": (0, "", ""),
        "net-dumpxml bootwright-lab-guests": (0, OWNED_NETWORK, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, OWNED_NETWORK, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\n", ""),
        "--query qemu-kvm": (0, "", ""),
        "ActiveState virtnetworkd.service": loaded("active"),
    })
    request = {
        "identity": HOST_IDENTITY,
        "networks": [{"name": "bootwright-lab-guests", "bridge": "virbr-lab", "managed": True, "uuid": NETWORK_UUID}],
        "packages": ["qemu-kvm"],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": ["virtnetworkd.service"],
        "uri": "qemu:///system",
    }
    observation = observe_host(runner, request, creator=CREATOR)
    assert observation["networks"][0]["uuid"] == "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
    # A network without one reports no identity rather than inventing it.
    without = runner_for({
        "net-dumpxml bootwright-lab-guests": (0, FOREIGN_NETWORK, ""),
        "net-info bootwright-lab-guests": (0, "Active:         yes\n", ""),
    })
    assert network_state(without, "qemu:///system", "bootwright-lab-guests")["uuid"] == ""


# A managed network as libvirt reports it once the network template defined it:
# every value the template wrote, formatted as defined, with the UUID and the
# bridge MAC address libvirt adds of its own (virNetworkDefParseXML and
# virNetworkDefFormatBuf in src/conf/network_conf.c, virNetworkSetBridgeMacAddr
# from networkValidate in src/network/bridge_driver.c,
# https://gitlab.com/libvirt/libvirt).
FROZEN_NETWORK = {"name": "bootwright-lab-guests", "bridge": "virbr-lab", "address": "198.51.100.1/24", "forward": "nat", "managed": True, "uuid": NETWORK_UUID}
CARRIED_NETWORK = f"""<network>
  <name>bootwright-lab-guests</name>
  <uuid>4c0a4300-aa43-458c-86d7-ac2256d1fc00</uuid>
  <metadata>
    <bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
      <bw:context>lab</bw:context><bw:ownershipId>{CONTEXT_ID}</bw:ownershipId><bw:creator>{CREATOR}</bw:creator><bw:provider>host</bw:provider>
      <bw:attachment>bootwright-lab-guests</bw:attachment>
    </bw:owner>
  </metadata>
  <forward mode='nat'/>
  <bridge name='virbr-lab' zone='trusted' stp='on' delay='0'/>
  <mac address='52:54:00:1c:2d:3e'/>
  <dns enable='no'/>
  <ip address='198.51.100.1' prefix='24'/>
</network>"""
# The same network running another host address, as it does after the request
# moved the address while the network stayed active.
READDRESSED_NETWORK = CARRIED_NETWORK.replace("198.51.100.1", "198.51.100.254")


def definition_of(live, kept=None):
    """The definition a network reports while it runs `live` and keeps `kept` for its next start."""
    answers = {
        "net-dumpxml bootwright-lab-guests": (0, live, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\n", ""),
    }
    if kept is not None:
        answers["net-dumpxml --inactive " + NETWORK_UUID] = kept
    return network_state(runner_for(answers), "qemu:///system", "bootwright-lab-guests", FROZEN_NETWORK, HOST_IDENTITY, creator=CREATOR)["definition"]


# Defining an active network changes only the definition it next starts from,
# so a network carries its frozen entry only while it runs it and keeps it.
def test_a_network_carries_its_frozen_definition_only_while_it_runs_and_keeps_it():
    assert definition_of(CARRIED_NETWORK, (0, CARRIED_NETWORK, "")) is True
    for name, (live, kept) in {
        "running another address": (READDRESSED_NETWORK, (0, CARRIED_NETWORK, "")),
        "keeping another address": (CARRIED_NETWORK, (0, READDRESSED_NETWORK, "")),
        "keeping nothing it answered": (CARRIED_NETWORK, (1, "", "error: failed to get network 'bootwright-lab-guests'\n")),
        "keeping a definition that is not XML": (CARRIED_NETWORK, (0, "not xml", "")),
        "not asked what it keeps": (CARRIED_NETWORK, None),
    }.items():
        assert definition_of(live, kept) is False, name


def test_a_network_that_drifted_in_any_frozen_value_does_not_carry_its_definition():
    kept = (0, CARRIED_NETWORK, "")
    for name, (old, new) in {
        "bridge": ("name='virbr-lab'", "name='virbr-other'"),
        "firewall zone": ("zone='trusted'", "zone='libvirt'"),
        "spanning tree": ("stp='on'", "stp='off'"),
        "forward mode": ("<forward mode='nat'/>", "<forward mode='route'/>"),
        "forwarding dropped": ("<forward mode='nat'/>", ""),
        "resolver": ("<dns enable='no'/>", "<dns/>"),
        "prefix": ("prefix='24'", "prefix='16'"),
        "second address": ("<ip address='198.51.100.1' prefix='24'/>",
                           "<ip address='198.51.100.1' prefix='24'/><ip address='203.0.113.1' prefix='24'/>"),
        "DHCP enabled": ("<ip address='198.51.100.1' prefix='24'/>",
                         "<ip address='198.51.100.1' prefix='24'><dhcp>"
                         "<range start='198.51.100.2' end='198.51.100.254'/></dhcp></ip>"),
        "owning context": ("<bw:context>lab</bw:context>", "<bw:context>other</bw:context>"),
        "owning attachment": ("<bw:attachment>bootwright-lab-guests</bw:attachment>", ""),
    }.items():
        drifted = CARRIED_NETWORK.replace(old, new)
        assert drifted != CARRIED_NETWORK, name
        assert definition_of(drifted, kept) is False, name
    isolated = CARRIED_NETWORK.replace("<forward mode='nat'/>", "")
    answers = {
        "net-dumpxml bootwright-lab-guests": (0, isolated, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, isolated, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         no\n", ""),
    }
    frozen = dict(FROZEN_NETWORK, forward="none")
    assert network_state(runner_for(answers), "qemu:///system", "bootwright-lab-guests", frozen, HOST_IDENTITY, creator=CREATOR)["definition"] is True


def test_an_observed_managed_network_reports_whether_it_carries_its_frozen_entry(tmp_path):
    request = {
        "identity": HOST_IDENTITY,
        "networks": [FROZEN_NETWORK, {"name": "external", "bridge": "br0", "managed": False}],
        "packages": [],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": [],
        "uri": "qemu:///system",
    }
    answers = {
        "version": (0, "", ""),
        "net-dumpxml bootwright-lab-guests": (0, CARRIED_NETWORK, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, CARRIED_NETWORK, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\n", ""),
    }
    observation = observe_host(runner_for(answers), request, creator=CREATOR)
    assert [entry["definition"] for entry in observation["networks"]] == [True, False]
    other = observe_host(runner_for(answers), dict(request, identity={"context": "other"}))
    assert other["networks"][0]["definition"] is False


def drifted_of(live, kept, active="yes"):
    """Whether a network running `live`, keeping `kept`, reads as one only a restart converges."""
    answers = {
        "net-dumpxml bootwright-lab-guests": (0, live, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, kept, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         %s\n" % active, ""),
    }
    return network_state(runner_for(answers), "qemu:///system", "bootwright-lab-guests", FROZEN_NETWORK, HOST_IDENTITY, creator=CREATOR)["drifted"]


# Defining a network again replaces what it keeps for its next start, so only
# one that runs another definition while active needs a restart. One that is
# stopped, or keeps another definition while it runs the frozen one, does not.
def test_only_an_owned_active_network_running_another_definition_has_drifted():
    assert drifted_of(READDRESSED_NETWORK, CARRIED_NETWORK) is True
    assert drifted_of(READDRESSED_NETWORK, READDRESSED_NETWORK) is True
    assert drifted_of(CARRIED_NETWORK, READDRESSED_NETWORK) is False
    assert drifted_of(CARRIED_NETWORK, CARRIED_NETWORK) is False
    assert drifted_of(READDRESSED_NETWORK, CARRIED_NETWORK, active="no") is False
    unowned = READDRESSED_NETWORK.replace(CARRIED_NETWORK[CARRIED_NETWORK.index("  <metadata>"):CARRIED_NETWORK.index("  <forward")], "")
    assert "bw:owner" not in unowned
    assert drifted_of(unowned, CARRIED_NETWORK) is False


# A running domain as `virsh dumpxml` prints it: an interface on a libvirt
# network names it and, while the domain runs, the port and the bridge the
# network gave it (https://libvirt.org/formatdomain.html#virtual-network); one
# bridged to the LAN names the bridge alone (#bridge-to-lan there). The
# ownership metadata is what the machine role's domain template writes.
RUNNING_UUID = "aaaaaaaa-0000-0000-0000-000000000001"
BRIDGED_UUID = "aaaaaaaa-0000-0000-0000-000000000002"
ELSEWHERE_UUID = "aaaaaaaa-0000-0000-0000-000000000003"


RUNNING_MACHINE = f"""<domain type='kvm' id='3'>
  <name>bootwright-lab-rhel-01</name>
  <uuid>{RUNNING_UUID}</uuid>
  <uuid>1ab52b3c-0000-8000-8000-000000000000</uuid>
  <metadata>
    <bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
      <bw:context>lab</bw:context>
      <bw:machine>rhel-01</bw:machine>
    </bw:owner>
  </metadata>
  <devices>
    <interface type='network'>
      <mac address='52:54:00:6b:3c:58'/>
      <source network='bootwright-lab-guests' portid='0b2a3c4d-5e6f-4a1b-8c2d-3e4f5a6b7c8d' bridge='virbr-lab'/>
      <target dev='vnet0'/>
      <model type='virtio'/>
      <alias name='net0'/>
    </interface>
  </devices>
</domain>"""
BRIDGED_DOMAIN = f"""<domain type='kvm' id='4'>
  <name>workstation</name>
  <uuid>{BRIDGED_UUID}</uuid>
  <devices>
    <interface type='bridge'>
      <mac address='52:54:00:11:22:33'/>
      <source bridge='virbr-lab'/>
      <target dev='vnet1'/>
    </interface>
  </devices>
</domain>"""
ELSEWHERE_DOMAIN = f"""<domain type='kvm' id='5'>
  <name>bootwright-lab-rhel-02</name>
  <uuid>{ELSEWHERE_UUID}</uuid>
  <metadata>
    <bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
      <bw:context>lab</bw:context>
      <bw:machine>rhel-02</bw:machine>
    </bw:owner>
  </metadata>
  <devices>
    <interface type='network'>
      <source network='bootwright-lab-uplink' portid='1c2d3e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f' bridge='virbr-up'/>
    </interface>
  </devices>
</domain>"""
ACTIVE_DOMAINS = (0, f"{RUNNING_UUID}\n{BRIDGED_UUID}\n{ELSEWHERE_UUID}\n\n", "")


def guests_answers(**replaced):
    answers = {
        "list --uuid": ACTIVE_DOMAINS,
        "dumpxml " + RUNNING_UUID: (0, RUNNING_MACHINE, ""),
        "dumpxml " + BRIDGED_UUID: (0, BRIDGED_DOMAIN, ""),
        "dumpxml " + ELSEWHERE_UUID: (0, ELSEWHERE_DOMAIN, ""),
    }
    answers.update(replaced)
    return answers


def guests_of(answers, bridge="virbr-lab", context="lab"):
    return network_guests(runner_for(answers), "qemu:///system", "bootwright-lab-guests", bridge, context)


def test_every_running_domain_plugged_into_the_network_is_named():
    assert guests_of(guests_answers()) == ["Machine rhel-01", "domain workstation"]
    # Another context's Machine is not this context's to stop, so it is named by its domain.
    assert guests_of(guests_answers(), context="other") == ["domain bootwright-lab-rhel-01", "domain workstation"]
    assert guests_of(guests_answers(**{"list --uuid": (0, "\n", "")})) == []
    # The bridge a restart removes is the one the network runs, whatever the
    # frozen entry names, so a domain bridged to another one is not cut off.
    assert guests_of(guests_answers(), bridge="virbr-new") == ["Machine rhel-01"]


def test_a_numeric_guest_name_cannot_select_another_running_domain():
    # Domain 4 is named '5' and plugs into virbr-lab. Domain ID 5 is elsewhere.
    numeric = BRIDGED_DOMAIN.replace("<name>workstation</name>", "<name>5</name>")
    answers = guests_answers(**{
        "list --name": (0, "bootwright-lab-rhel-01\n5\nbootwright-lab-rhel-02\n", ""),
        "dumpxml 5": (0, ELSEWHERE_DOMAIN, ""),
        "dumpxml " + BRIDGED_UUID: (0, numeric, ""),
    })
    assert guests_of(answers) == ["Machine rhel-01", "domain 5"]
    assert networks_guests(runner_for(answers), "qemu:///system", [("bootwright-lab-guests", "virbr-lab")], "lab") == [
        {"name": "bootwright-lab-guests", "guests": ["Machine rhel-01", "domain 5"], "guestsAnswered": True},
    ]


def test_copied_machine_metadata_does_not_name_a_different_domain_as_owned():
    copied = RUNNING_MACHINE.replace("bootwright-lab-rhel-01", "workstation").replace(RUNNING_UUID, BRIDGED_UUID)
    answers = guests_answers(**{"dumpxml " + BRIDGED_UUID: (0, copied, "")})
    assert guests_of(answers) == ["Machine rhel-01", "domain workstation"]


def test_a_listing_or_definition_the_hypervisor_did_not_answer_proves_nothing_idle():
    for name, replaced in {
        "listing refused": {"list --uuid": (1, "", "error: failed to connect to the hypervisor\n")},
        "unusable UUID": {"list --uuid": (0, "5\n", "")},
        "definition refused": {"dumpxml " + BRIDGED_UUID: (1, "", "error: failed to get domain\n")},
        "definition not XML": {"dumpxml " + BRIDGED_UUID: (0, "not xml", "")},
        "other UUID": {"dumpxml " + BRIDGED_UUID: (0, ELSEWHERE_DOMAIN, "")},
        # Cut in its trailing blanks, a definition still parses: only its length tells.
        "definition truncated": {"dumpxml " + BRIDGED_UUID: (0, BRIDGED_DOMAIN.ljust(MAX_OUTPUT), "")},
    }.items():
        assert guests_of(guests_answers(**replaced)) is None, name


# The bound cuts a longer listing wherever it falls, here on a line boundary,
# so every UUID it kept is complete and resolves to a domain elsewhere: only
# the listing's length tells that the active domains past the cut were never
# read. One UUID fewer fits under the bound and is answered.
def test_a_listing_the_bound_cut_proves_nothing_idle():
    line = ELSEWHERE_UUID + "\n"
    fitting = MAX_OUTPUT // len(line)
    padded = (line * fitting).ljust(MAX_OUTPUT)
    elsewhere = {"dumpxml " + ELSEWHERE_UUID: (0, ELSEWHERE_DOMAIN, "")}
    assert guests_of({"list --uuid": (0, padded[:-1], ""), **elsewhere}) == []
    assert guests_of({"list --uuid": (0, padded, ""), **elsewhere}) is None


def drift_request(tmp_path):
    return {
        "identity": HOST_IDENTITY,
        "networks": [FROZEN_NETWORK],
        "packages": [],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": [],
        "uri": "qemu:///system",
    }


def test_a_host_without_the_libvirt_client_reads_as_a_silent_hypervisor(tmp_path):
    # A freshly installed host has no virsh until the apply installs its
    # closure, which the observation gates; the observation must not crash.
    def run(argv, check_rc=False, environ_update=None):
        del check_rc, environ_update
        if argv[0].endswith("/virsh"):
            raise FileNotFoundError(2, "No such file or directory", argv[0])
        return 1, "", ""

    observation = observe_host(run, drift_request(tmp_path), creator=CREATOR)
    assert observation["uri"] is False
    assert observation["networks"][0]["answered"] is False and observation["networkGuests"] == []


def test_the_observation_names_what_runs_on_each_owned_active_network(tmp_path):
    answers = guests_answers(**{
        "version": (0, "", ""),
        "net-dumpxml bootwright-lab-guests": (0, CARRIED_NETWORK, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, CARRIED_NETWORK, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\n", ""),
    })
    observation = observe_host(runner_for(answers), drift_request(tmp_path), creator=CREATOR)
    assert observation["drifted"] == []
    assert observation["networkGuests"] == [
        {"name": "bootwright-lab-guests", "guests": ["Machine rhel-01", "domain workstation"], "guestsAnswered": True},
    ]
    silent = dict(answers, **{"list --uuid": (1, "", "error: failed to connect to the hypervisor\n")})
    assert observe_host(runner_for(silent), drift_request(tmp_path), creator=CREATOR)["networkGuests"] == [
        {"name": "bootwright-lab-guests", "guests": [], "guestsAnswered": False},
    ]
    stopped = dict(answers, **{"net-info " + NETWORK_UUID: (0, "Active:         no\n", "")})
    assert observe_host(runner_for(stopped), drift_request(tmp_path), creator=CREATOR)["networkGuests"] == []
    # A state the driver did not return may be a running network: it is
    # unanswered, which refuses the removal, never inactive.
    unread = observe_host(runner_for(dict(answers, **{"net-info " + NETWORK_UUID: (1, "", "error\n")})), drift_request(tmp_path), creator=CREATOR)
    assert unread["networks"][0]["answered"] is False and unread["networkGuests"] == []


def test_the_observation_names_what_runs_on_each_drifted_network_alone(tmp_path):
    answers = guests_answers(**{
        "version": (0, "", ""),
        "net-dumpxml bootwright-lab-guests": (0, READDRESSED_NETWORK, ""),
        "net-dumpxml --inactive " + NETWORK_UUID: (0, CARRIED_NETWORK, ""),
        "net-info " + NETWORK_UUID: (0, "Active:         yes\n", ""),
    })
    observation = observe_host(runner_for(answers), drift_request(tmp_path), creator=CREATOR)
    assert observation["drifted"] == [
        {"name": "bootwright-lab-guests", "guests": ["Machine rhel-01", "domain workstation"], "guestsAnswered": True},
    ]
    assert observation["networks"][0]["definition"] is False
    # A network still running the bridge an earlier entry named is read by that bridge.
    renamed = dict(answers, **{
        "net-dumpxml bootwright-lab-guests": (0, READDRESSED_NETWORK.replace("name='virbr-lab'", "name='virbr-old'"), ""),
        "dumpxml " + BRIDGED_UUID: (0, BRIDGED_DOMAIN.replace("virbr-lab", "virbr-old"), ""),
    })
    assert observe_host(runner_for(renamed), drift_request(tmp_path), creator=CREATOR)["drifted"][0]["guests"] == [
        "Machine rhel-01", "domain workstation",
    ]
    silent = dict(answers, **{"list --uuid": (1, "", "error: failed to connect to the hypervisor\n")})
    assert observe_host(runner_for(silent), drift_request(tmp_path), creator=CREATOR)["drifted"] == [
        {"name": "bootwright-lab-guests", "guests": [], "guestsAnswered": False},
    ]
    # A network that runs the frozen definition is never restarted, so what
    # runs on it is not read at all.
    carried = dict(answers, **{"net-dumpxml bootwright-lab-guests": (0, CARRIED_NETWORK, ""), "list --uuid": (1, "", "")})
    assert observe_host(runner_for(carried), drift_request(tmp_path), creator=CREATOR)["drifted"] == []


def test_a_domain_reports_its_identity_and_ownership():
    owned = runner_for({"dumpxml bootwright-lab-rhel-01": (0, OWNED_DOMAIN, "")})
    assert domain_metadata(owned, "qemu:///system", "bootwright-lab-rhel-01", "lab", "rhel-01", DOMAIN_UUID, ownership_id=CONTEXT_ID, creator=CREATOR) == {
        "answered": True, "present": True, "owned": True, "uuid": "1ab52b3c-0000-8000-8000-000000000000",
    }
    assert domain_metadata(runner_for({}), "qemu:///system", "gone", "lab", "gone", DOMAIN_UUID) == {
        "answered": False, "present": False, "owned": False, "uuid": "",
    }


def test_a_host_whose_connection_is_silent_reports_nothing_it_cannot_read(tmp_path):
    request = {
        "networks": [{"name": "bootwright-lab-guests", "bridge": "virbr-lab", "managed": True, "uuid": NETWORK_UUID}],
        "packages": ["qemu-kvm"],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": ["virtnetworkd.service"],
        "uri": "qemu:///system",
    }
    observation = observe_host(runner_for({"ActiveState virtnetworkd.service": loaded("active")}), request, creator=CREATOR)
    assert observation["uri"] is False
    assert (observation["pool"], observation["poolAnswered"]) == ("", False)
    assert observation["networks"][0]["answered"] is False
    assert observation["networks"][0]["state"] == ""
    assert observation["networks"][0]["owned"] is False
    assert observation["networks"][0]["uuid"] == ""


# Every driver the provider depends on is observed the same way, because a
# daemon that is running but not enabled is the state this block converges.
def test_each_declared_driver_daemon_reports_its_state_and_enablement(tmp_path):
    runner = runner_for({
        "is-enabled virtnetworkd.service": (0, "disabled\n", ""),
        "virtnetworkd.service": loaded("active"),
        "version": (0, "", ""),
        "--query qemu-kvm": (0, "", ""),
    })
    request = {
        "networks": [],
        "packages": ["qemu-kvm"],
        "poolName": "bootwright-lab-p-vmedia",
        "poolUUID": POOL_UUID,
        "poolPath": str(tmp_path / "pool"),
        "services": ["virtnetworkd.service"],
        "uri": "qemu:///system",
    }
    assert observe_host(runner, request, creator=CREATOR)["services"] == [
        {"name": "virtnetworkd.service", "state": "active", "enabled": False},
    ]


# Only `shut off` means removing a domain interrupts nothing. Every other state
# holds the memory and disks the removal would delete, and a domain whose state
# cannot be read proves nothing at all.
def test_only_a_shut_off_domain_reports_itself_idle():
    for reported in ("running", "paused", "pmsuspended", "crashed", "shut off"):
        answers = runner_for({"domstate bootwright-lab-rhel-01": (0, reported + "\n", "")})
        assert domain_state(answers, "qemu:///system", "bootwright-lab-rhel-01") == reported
    unreadable = runner_for({"domstate bootwright-lab-rhel-01": (1, "", "error: failed to get domain")})
    assert domain_state(unreadable, "qemu:///system", "bootwright-lab-rhel-01") == ""
    invented = runner_for({"domstate bootwright-lab-rhel-01": (0, "bananas\n", "")})
    assert domain_state(invented, "qemu:///system", "bootwright-lab-rhel-01") == ""


# virsh resolves every domain argument through virshLookupDomainInternal, which
# discards libvirt's reason and exits 1 with `error: failed to get domain
# '<name>'`; a connection that never opened reports `failed to connect to the
# hypervisor` instead (libvirt tools/virsh-util.c and tools/virsh.c). `virsh
# list --name` prints one name per line and exits 0 only once every domain is
# listed (tools/virsh-domain-monitor.c).
LOOKUP_REFUSED = (1, "", "error: failed to get domain 'bootwright-lab-rhel-01'\n")
CONNECTION_REFUSED = (1, "", "error: failed to connect to the hypervisor\n"
                      "error: Failed to connect socket to '/var/run/libvirt/virtqemud-sock': No such file or directory\n")
OTHER_DOMAINS = (0, "bootwright-lab-rhel-02\n\n", "")


def test_a_domain_the_hypervisor_does_not_define_is_told_apart_from_no_answer():
    undefined = runner_for({"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": OTHER_DOMAINS})
    assert domain_metadata(undefined, "qemu:///system", "bootwright-lab-rhel-01", "lab", "rhel-01", DOMAIN_UUID) == {
        "answered": True, "present": False, "owned": False, "uuid": "",
    }
    for name, answers in {
        "connection refused": {"dumpxml bootwright-lab-rhel-01": CONNECTION_REFUSED, "list --all --name": OTHER_DOMAINS},
        "listing refused": {"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": (1, "", "error: Failed to list domains\n")},
        "listed after all": {"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": (0, "bootwright-lab-rhel-01\n\n", "")},
        "listing truncated": {"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": (0, "x" * (1 << 20), "")},
        "another failure": {"dumpxml bootwright-lab-rhel-01": (1, "", "error: internal error\n"), "list --all --name": OTHER_DOMAINS},
    }.items():
        metadata = domain_metadata(runner_for(answers), "qemu:///system", "bootwright-lab-rhel-01", "lab", "rhel-01", DOMAIN_UUID)
        assert metadata == {"answered": False, "present": False, "owned": False, "uuid": ""}, name


def observe_machine(runner, request, read=None):
    return read_machine(runner, request, read, creator=CREATOR)


def observe_machine_power(runner, request, **options):
    return read_machine_power(runner, request, creator=CREATOR, **options)


def machine_request(disks=None):
    return {
        "controller": {"address": "192.0.2.1", "port": 8000, "unit": "bootwright-lab-bmc-rhel-01"},
        "disks": disks or [],
        "domain": "bootwright-lab-rhel-01",
        "identity": {"block": "substrate-machine-rhel-01", "context": "lab", "object": "rhel-01", "ownershipId": CONTEXT_ID},
        "uri": "qemu:///system",
        "uuid": DOMAIN_UUID,
    }


# Both a domain that is not defined and a hypervisor that did not answer report
# no domain; only `answered` says which, and only the first proves absence.
def test_a_machine_observation_reports_whether_the_hypervisor_answered():
    undefined = runner_for({"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": OTHER_DOMAINS, **NO_CONTROLLER})
    observation = observe_machine(undefined, machine_request(), reader())
    assert (observation["answered"], observation["domain"], observation["state"]) == (True, "", "")
    silent = runner_for({"dumpxml bootwright-lab-rhel-01": CONNECTION_REFUSED, **NO_CONTROLLER})
    observation = observe_machine(silent, machine_request(), reader())
    assert (observation["answered"], observation["domain"], observation["state"]) == (False, "", "")
    defined = runner_for({
        "dumpxml bootwright-lab-rhel-01": (0, OWNED_DOMAIN, ""),
        "domstate bootwright-lab-rhel-01": (0, "running\n", ""),
        **NO_CONTROLLER,
    })
    observation = observe_machine(defined, machine_request(), reader())
    assert (observation["answered"], observation["domain"], observation["state"]) == (True, "bootwright-lab-rhel-01", "running")


# systemctl show exits non-zero, or names no load state, only when systemd did
# not answer, and podman container exists answers 0 or 1 and exits 125 on its
# own errors (podman-container-exists(1)), so each of those is no answer for
# the controller: the observation is then unanswered and proves no absence.
UNIT_READ = "show --property=LoadState --property=ActiveState bootwright-lab-bmc-rhel-01.service"
NO_CONTROLLER = {
    UNIT_READ: (0, "LoadState=not-found\nActiveState=inactive\n", ""),
    "container exists bootwright-lab-bmc-rhel-01": (1, "", ""),
}
RUNNING_CONTROLLER = {
    UNIT_READ: loaded("active"),
    "container exists bootwright-lab-bmc-rhel-01": (0, "", ""),
    "--format {{.ImageName}} bootwright-lab-bmc-rhel-01": (0, "registry.example/bmc@sha256:" + "0" * 64 + "\n", ""),
}


@pytest.mark.parametrize("controller, read, fault", [
    (NO_CONTROLLER, UNIT_READ, (1, "", "Failed to connect to bus\n")),
    (NO_CONTROLLER, UNIT_READ, (0, "", "")),
    (NO_CONTROLLER, "container exists bootwright-lab-bmc-rhel-01", (125, "", "Error: database is locked\n")),
    (RUNNING_CONTROLLER, "--format {{.ImageName}} bootwright-lab-bmc-rhel-01", (125, "", "Error: storage\n")),
], ids=["a failed unit read", "an empty unit read", "a failed container listing", "a failed image read"])
def test_each_unanswered_controller_read_leaves_the_machine_unanswered(controller, read, fault):
    answers = {"dumpxml bootwright-lab-rhel-01": LOOKUP_REFUSED, "list --all --name": OTHER_DOMAINS, **controller}
    observation = observe_machine(runner_for(answers), machine_request(), reader())
    assert observation["answered"] is True
    fired = []
    base = runner_for(dict(answers, **{read: fault}))

    def run(argv, check_rc=False, environ_update=None):
        answer = base(argv, check_rc, environ_update)
        fired.append(answer is fault)
        return answer

    observation = observe_machine(run, machine_request(), reader())
    assert any(fired)
    assert (observation["answered"], observation["unit"], observation["controller"]) == (False, "", "")


def test_a_silent_systemd_never_reads_as_an_idle_hypervisor(monkeypatch):
    from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt

    for processes in (False, True):
        monkeypatch.setattr(substrate_libvirt, "no_hypervisor_process", lambda: processes)
        answer = observe_machine_power(runner_for({}), machine_request(), bootstrap=True)
        assert answer["answered"] is processes and answer["hostIdle"] is processes and not answer["absent"]


def test_admission_reads_only_the_named_domain_and_the_proved_uuid():
    calls = []
    answers = {"virtqemud.service": (0, "LoadState=loaded\nActiveState=active\n", ""),
               "dumpxml bootwright-lab-rhel-01": (0, OWNED_DOMAIN, ""), "domstate " + DOMAIN_UUID: (0, "shut off", "")}

    def run(argv, **options):
        calls.append(argv)
        return runner_for(answers)(argv, **options)

    answer = observe_machine_power(run, machine_request())
    assert answer["answered"] and answer["owned"] and answer["state"] == "shut off"
    assert len(calls) == 3 and calls[2][-2:] == ["domstate", DOMAIN_UUID]


def test_admission_on_an_inactive_host_never_wakes_the_hypervisor(monkeypatch):
    from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt

    calls = []
    clean = {"storage": True, "processes": True, "rpm": True}
    monkeypatch.setattr(substrate_libvirt, "unused_domain_storage", lambda: clean["storage"])
    monkeypatch.setattr(substrate_libvirt, "no_hypervisor_process", lambda: clean["processes"])

    def run(argv, **unused_options):
        calls.append(argv)
        if argv[0] == substrate_libvirt.SYSTEMCTL:
            return 0, "LoadState=not-found\nActiveState=inactive\n", ""
        assert argv[0] == substrate_libvirt.RPM
        return 2, "rpm\npackage libvirt-daemon-driver-qemu is not installed\npackage qemu-kvm-core is not installed\n" if clean["rpm"] else "", ""

    idle = observe_machine_power(run, machine_request())
    assert idle["answered"] and idle["hostIdle"] and not idle["absent"]
    assert observe_machine_power(run, machine_request(), bootstrap=True)["absent"]
    for key in clean:
        clean[key] = False
        answer = observe_machine_power(run, machine_request(), bootstrap=True)
        assert not answer["absent"] and answer["answered"] is answer["hostIdle"] is clean["processes"]
        clean[key] = True
    clean["processes"] = False
    assert not observe_machine_power(run, machine_request())["answered"]
    assert all(argv[0] in (substrate_libvirt.SYSTEMCTL, substrate_libvirt.RPM) for argv in calls)


def test_cold_host_proof_refuses_a_hidden_or_unlinked_running_hypervisor(tmp_path, monkeypatch):
    from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt

    monkeypatch.setattr(substrate_libvirt.os, "geteuid", lambda: 0)
    for name in ("1", "self"):
        root = tmp_path / name
        (root / "ns").mkdir(parents=True)
        (root / "ns" / "pid").symlink_to("pid:[42]")
    (tmp_path / "1" / "exe").symlink_to("/usr/lib/systemd/systemd")
    assert no_hypervisor_process(str(tmp_path))
    process = tmp_path / "2"
    process.mkdir()
    (process / "exe").symlink_to("/usr/libexec/qemu-kvm (deleted)")
    assert not no_hypervisor_process(str(tmp_path))
    (process / "exe").unlink()
    (process / "stat").write_text("2 (unknown) R 0 0 0 0 0 0")
    assert not no_hypervisor_process(str(tmp_path))
    (process / "stat").write_text("2 (kthreadd) S 0 0 0 0 0 2097152")
    assert no_hypervisor_process(str(tmp_path))


# The observation decides ownership from the request's own context, Machine and
# UUID: this context's domain is owned, and the same domain read under another
# context or another frozen UUID is not.
def test_a_machine_observation_owns_exactly_the_requests_domain():
    answers = {
        "dumpxml bootwright-lab-rhel-01": (0, OWNED_DOMAIN, ""),
        "domstate bootwright-lab-rhel-01": (0, "running\n", ""),
    }
    observation = observe_machine(runner_for(answers), machine_request(), reader())
    assert (observation["owned"], observation["uuid"]) == (True, DOMAIN_UUID)
    other_context = machine_request()
    other_context["identity"] = dict(other_context["identity"], context="other")
    assert observe_machine(runner_for(answers), other_context, reader())["owned"] is False
    other_machine = machine_request()
    other_machine["identity"] = dict(other_machine["identity"], object="rhel-02")
    assert observe_machine(runner_for(answers), other_machine, reader())["owned"] is False
    other_uuid = dict(machine_request(), uuid="2bc63c4d-0000-8000-8000-000000000000")
    observation = observe_machine(runner_for(answers), other_uuid, reader())
    assert (observation["owned"], observation["uuid"]) == (False, DOMAIN_UUID)


# The kernel's layout of /proc/net/tcp and tcp6: a header, then one line per
# socket with every listening socket first, each local address printed as its
# 32-bit words in host byte order and its port in hexadecimal
# (Documentation/networking/proc_net_tcp.rst in the Linux tree).
TCP_HEADER = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
TCP6_HEADER = (
    "  sl  local_address                         remote_address                        "
    "st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
)
LISTEN, ESTABLISHED = "0A", "01"
ENTRY = "%4d: %s %s:0000 %s 00000000:00000000 00:00000000 00000000     0        0 %d 1 0000000000000000 100 0 0 10 0\n"


def table_word(address):
    packed = ipaddress.ip_address(address).packed
    return "".join("%08X" % int.from_bytes(packed[at:at + 4], sys.byteorder) for at in range(0, len(packed), 4))


def table_entry(index, address, port, state=LISTEN):
    remote = "0.0.0.0" if ipaddress.ip_address(address).version == 4 else "::"
    local = "%s:%04X" % (table_word(address), port)
    return ENTRY % (index, local, table_word(remote), state, 20000 + index)


def reader(tcp=(), tcp6=(), asked=None):
    """PID 1's socket tables holding these (address, port[, state]) entries.

    A table given as None is missing, and every path asked for is recorded.
    """
    tables = {"/proc/1/net/tcp": (TCP_HEADER, tcp), "/proc/1/net/tcp6": (TCP6_HEADER, tcp6)}

    def read(path):
        if asked is not None:
            asked.append(path)
        header, entries = tables.get(path, (None, None))
        if entries is None:
            raise FileNotFoundError(path)
        return [header] + [table_entry(index, *entry) for index, entry in enumerate(entries)]

    return read


# The controller binds its address with host networking, so its port is taken by
# a listener on that address or its family's wildcard and, for an IPv4 address,
# on its IPv4-mapped form or the IPv6 wildcard, which accepts IPv4 too.
def test_a_listener_holds_the_port_by_its_address_or_its_family_wildcard():
    for tcp, tcp6 in (
        ([("192.0.2.1", 8000)], []),
        ([("0.0.0.0", 8000)], []),
        ([], [("::ffff:192.0.2.1", 8000)]),
        ([], [("::", 8000)]),
    ):
        assert listening("192.0.2.1", 8000, reader(tcp, tcp6)), (tcp, tcp6)
    for tcp6 in ([("2001:db8::1", 8000)], [("::", 8000)]):
        assert listening("2001:db8::1", 8000, reader([], tcp6)), tcp6
    others = reader([("192.0.2.2", 8000)], [("::ffff:192.0.2.2", 8000), ("2001:db8::1", 8000)])
    assert not listening("192.0.2.1", 8000, others)
    assert not listening("2001:db8::1", 8000, reader([("0.0.0.0", 8000)], [("2001:db8::2", 8000)]))


# /proc/1/net/tcp on a little-endian Fedora 43 host printed systemd-resolved's
# stub listener, 127.0.0.53:53, with the local address 3500007F:0035.
@pytest.mark.skipif(sys.byteorder != "little", reason="the address was recorded on a little-endian host")
def test_a_recorded_local_address_is_read_as_the_kernel_printed_it():
    recorded = ENTRY % (0, "3500007F:0035", "00000000", LISTEN, 20000)
    tables = {"/proc/1/net/tcp": [TCP_HEADER, recorded], "/proc/1/net/tcp6": [TCP6_HEADER]}
    assert listening("127.0.0.53", 53, tables.get)
    assert not listening("127.0.0.53", 5353, tables.get)


def test_an_established_connection_or_another_port_is_not_a_listener():
    read = reader(
        [("192.0.2.1", 8001), ("192.0.2.1", 8000, ESTABLISHED)],
        [("::", 9000), ("::ffff:192.0.2.1", 8000, ESTABLISHED)],
    )
    assert not listening("192.0.2.1", 8000, read)


def long_table(header, entries, state):
    """A table whose entries, all in one state, run past the observation bound."""
    yield header
    for index in range(entries):
        yield table_entry(index, "192.0.2.9", 30000 + index % 1000, state)


def test_a_socket_table_that_cannot_be_read_fails_the_observation():
    past = MAX_OUTPUT // len(table_entry(0, "192.0.2.9", 30000)) + 2

    def refused(path):
        raise PermissionError(path)

    for read, failure in (
        (reader(tcp=None), OSError),
        (refused, OSError),
        (lambda path: [TCP_HEADER, "garbage\n"], ValueError),
        (lambda path: [], ValueError),
        (lambda path: long_table(TCP_HEADER, past, LISTEN), ValueError),
    ):
        with pytest.raises(failure):
            listening("192.0.2.1", 8000, read)
    # A host without an IPv6 stack has no tcp6 table at all.
    assert not listening("192.0.2.1", 8000, reader(tcp=[("192.0.2.1", 8001)], tcp6=None))
    # Only the listeners are read, so a busy table stays within the bound.
    busy = {"/proc/1/net/tcp": long_table(TCP_HEADER, past, ESTABLISHED), "/proc/1/net/tcp6": [TCP6_HEADER]}
    assert not listening("192.0.2.1", 8000, busy.get)


# The controller's quadlet unit runs with host networking, so its socket is in
# PID 1's network namespace, whichever namespace the observation runs in.
def test_the_listener_is_read_where_the_controller_unit_listens():
    asked = []
    assert not listening("192.0.2.1", 8000, reader(asked=asked))
    assert asked == ["/proc/1/net/tcp", "/proc/1/net/tcp6"]
    asked = []
    observation = observe_machine(runner_for({}), machine_request(), reader([("192.0.2.1", 8000)], asked=asked))
    assert observation["listener"] is True
    assert asked == ["/proc/1/net/tcp"]


def test_domain_absence_needs_a_completed_hypervisor_listing():
    name = "bootwright-lab-rhel-01"
    missing = "error: failed to get domain '%s'" % name
    unread = observe_machine(runner_for({}), machine_request(), reader())
    absent = observe_machine(runner_for({"dumpxml " + name: (1, "", missing), "list --all --name": (0, "", "")}),
                             machine_request(), reader())
    assert unread["domain"] == absent["domain"] == ""
    assert unread["domainAnswered"] is False and absent["domainAnswered"] is True


# A leftover disk the apply would skip recreating must never read absent, so
# presence is whatever exists at the path; its image decides only the size.
def test_a_disk_that_exists_is_present_whatever_its_image_reports(tmp_path):
    (tmp_path / "file").write_bytes(b"not an image")
    (tmp_path / "directory").mkdir()
    (tmp_path / "dangling").symlink_to(tmp_path / "nowhere")
    for name, present in (("file", True), ("directory", True), ("dangling", True), ("missing", False)):
        request = machine_request([{"name": "root", "path": str(tmp_path / name), "sizeGiB": 60}])
        observation = observe_machine(runner_for({}), request, reader())
        assert observation["disks"] == [{"name": "root", "present": present, "sizeGiB": 0}], name


# A running or paused QEMU holds a lock on its images, and `qemu-img info`
# exits 1 with 'Failed to get shared "write" lock' on one unless it shares the
# image (-U, --force-share), as observed against an image `qemu-system-x86_64 -S`
# held open.
def test_a_disk_a_running_domain_holds_reads_its_size(tmp_path):
    disk = tmp_path / "root.qcow2"
    disk.write_bytes(b"")
    runner = runner_for({"info --force-share --output json " + str(disk): (0, '{"virtual-size": 64424509440}', "")})
    observation = observe_machine(runner, machine_request([{"name": "root", "path": str(disk), "sizeGiB": 60}]), reader())
    assert observation["disks"] == [{"name": "root", "present": True, "sizeGiB": 60}]


def test_a_fractionally_enlarged_disk_stays_present_without_its_frozen_size(tmp_path):
    disk = tmp_path / "root.qcow2"
    disk.write_bytes(b"")
    native = '{"virtual-size": %d}' % ((60 << 30) + (1 << 20))
    runner = runner_for({"info --force-share --output json " + str(disk): (0, native, "")})
    request = machine_request([{"name": "root", "path": str(disk), "sizeGiB": 60}])
    observation = observe_machine(runner, request, reader())
    assert observation["disks"] == [{"name": "root", "present": True, "sizeGiB": 0}]


# A disk attached to the domain by hand is outside the frozen request, so it is
# listed apart from the frozen disks, by target and read-only.
def test_a_disk_attached_by_hand_is_observed_beside_the_frozen_ones(tmp_path):
    image = tmp_path / "hand.img"
    image.write_bytes(b"")
    domain = OWNED_DOMAIN.replace("</domain>", """<devices>
<disk type="file" device="disk"><driver name="qemu" type="qcow2"/><backingStore/><source file="/frozen/root.qcow2"/><target dev="vda" bus="virtio"/></disk>
<disk type="file" device="disk"><driver name="qemu" type="qcow2"/><backingStore/><source file="%s"/><target dev="vdc" bus="virtio"/></disk>
<disk type="block" device="disk"><source dev="/dev/sdz"/><target dev="sdb" bus="scsi" rotation_rate="7200"/></disk>
<disk type="file" device="cdrom"><source file="/iso/boot.iso"/><target dev="sda" bus="sata"/></disk>
</devices></domain>""" % image)
    answers = {
        "dumpxml bootwright-lab-rhel-01": (0, domain, ""),
        "domstate bootwright-lab-rhel-01": (0, "running\n", ""),
        "domblkinfo " + DOMAIN_UUID + " vdc": (0, "Capacity: 32212254720\n", ""),
    }
    request = machine_request([{"name": "root", "path": "/frozen/root.qcow2", "target": "vda", "sizeGiB": 60}])
    observation = observe_machine(runner_for(answers), request, reader())
    assert observation["attached"] == [
        {"name": "sdb", "present": True, "sizeGiB": 0, "bus": "scsi", "target": "sdb", "rotationRate": 7200},
        {"name": "vdc", "present": True, "sizeGiB": 30, "bus": "virtio", "target": "vdc", "rotationRate": 0},
    ]
    assert [disk["name"] for disk in observation["disks"]] == ["root"]


def test_a_domain_holding_only_its_frozen_disks_reports_none_attached():
    domain = OWNED_DOMAIN.replace("</domain>", """<devices>
<disk type="file" device="disk"><driver name="qemu" type="qcow2"/><backingStore/><source file="/frozen/root.qcow2"/><target dev="vda" bus="virtio"/></disk>
</devices></domain>""")
    answers = {"dumpxml bootwright-lab-rhel-01": (0, domain, ""), "domstate bootwright-lab-rhel-01": (0, "running\n", "")}
    request = machine_request([{"name": "root", "path": "/frozen/root.qcow2", "target": "vda", "sizeGiB": 60}])
    assert "attached" not in observe_machine(runner_for(answers), request, reader())


# A target is named in diff notes and data-disk names, so only a bounded
# kernel-style target is listed; libvirt accepts any string there.
def test_an_attached_disk_whose_target_is_no_bounded_device_name_is_not_listed():
    targets = ("vdc", "VDB", "sd b", "x" * 17, "nvme0n1", "vd-c", "1vd")
    disks = "".join('<disk type="file" device="disk"><target dev="%s" bus="virtio"/></disk>' % target for target in targets)
    domain = OWNED_DOMAIN.replace("</domain>", "<devices>" + disks + "</devices></domain>")
    answers = {"dumpxml bootwright-lab-rhel-01": (0, domain, ""), "domstate bootwright-lab-rhel-01": (0, "running\n", "")}
    request = machine_request([{"name": "root", "path": "/frozen/root.qcow2", "target": "vda", "sizeGiB": 60}])
    attached = observe_machine(runner_for(answers), request, reader())["attached"]
    assert [disk["target"] for disk in attached] == ["nvme0n1", "vdc"]


def test_the_attached_disks_are_bounded():
    disks = "".join('<disk type="file" device="disk"><target dev="x%03d" bus="virtio"/></disk>' % number for number in range(40))
    domain = OWNED_DOMAIN.replace("</domain>", "<devices>" + disks + "</devices></domain>")
    answers = {"dumpxml bootwright-lab-rhel-01": (0, domain, ""), "domstate bootwright-lab-rhel-01": (0, "running\n", "")}
    request = machine_request([{"name": "root", "path": "/frozen/root.qcow2", "target": "vda", "sizeGiB": 60}])
    assert len(observe_machine(runner_for(answers), request, reader())["attached"]) == 32


def pool_request(path):
    return {"networks": [], "packages": [], "poolName": "p", "poolPath": str(path), "services": [], "uri": "qemu:///system"}


# A removal deletes the pool directory after it undefines the pool, so the
# directory is read by its path whether or not the connection answered.
def test_the_pool_directory_is_observed_by_its_path(tmp_path):
    answers = runner_for({"version": (0, "", "")})
    (tmp_path / "directory").mkdir()
    (tmp_path / "file").write_bytes(b"")
    (tmp_path / "dangling").symlink_to(tmp_path / "nowhere")
    for name, present in (("directory", True), ("file", True), ("dangling", True), ("missing", False)):
        assert observe_host(answers, pool_request(tmp_path / name))["directory"] is present, name
    observation = observe_host(runner_for({}), pool_request(tmp_path / "directory"))
    assert (observation["uri"], observation["directory"]) == (False, True)


LINKS = '[{"ifname": "lo"}, {"ifname": "eth0"}, {"ifname": "virbr0"}]'
ROUTES4 = (
    '[{"dst": "default", "gateway": "192.0.2.1", "dev": "eth0"},'
    ' {"dst": "192.0.2.0/24", "dev": "eth0"},'
    ' {"type": "local", "dst": "192.0.2.10", "dev": "eth0", "table": "local"},'
    ' {"dst": "192.168.122.0/24", "dev": "virbr0"}]'
)
ROUTES6 = '[{"dst": "fe80::/64", "dev": "eth0"}, {"dst": "default", "gateway": "fe80::1", "dev": "eth0"}]'


def host_answers(**replaced):
    answers = {
        "/usr/sbin/ip -json link show": (0, LINKS, ""),
        "/usr/sbin/ip -json -4 route show table all": (0, ROUTES4, ""),
        "/usr/sbin/ip -json -6 route show table all": (0, ROUTES6, ""),
    }
    answers.update(replaced)
    return runner_for(answers)


def managed(address, bridge="virbr-lab"):
    return [{"name": "bootwright-lab-guests", "bridge": bridge, "address": address, "managed": True, "uuid": NETWORK_UUID}]


def test_a_managed_network_clear_of_every_host_link_and_route_collides_with_nothing():
    assert collisions(host_answers(), managed("198.51.100.1/24"), set()) == ([], True)
    # An ordinary main-table gateway default is not a collision.
    assert collisions(host_answers(), managed("2001:db8::1/64"), set()) == ([], True)


def test_an_overlapping_route_identical_or_nested_refuses_naming_the_address():
    for address, route in (
        ("192.168.122.1/24", "192.168.122.0/24 dev virbr0"),
        ("192.168.0.1/16", "192.168.122.0/24 dev virbr0"),
        ("192.0.2.129/25", "192.0.2.0/24 dev eth0"),
    ):
        found, answered = collisions(host_answers(), managed(address), set())
        assert answered
        assert any(entry.startswith("route " + route) and entry.endswith("change the address of attachment bootwright-lab-guests")
                   for entry in found), (address, found)
    # The host's own address is a local route of the same table.
    found = collisions(host_answers(), managed("192.0.2.10/32"), set())[0]
    assert any(entry.startswith("route 192.0.2.10/32 dev eth0") for entry in found), found


def routes_with(*extra, v6=None):
    answers = {"/usr/sbin/ip -json -4 route show table all": (0, "[" + ",".join(extra) + "]", "")}
    if v6 is not None:
        answers["/usr/sbin/ip -json -6 route show table all"] = (0, "[" + v6 + "]", "")
    return host_answers(**answers)


def conflicts(runner, address, ours=()):
    found, shadows, answered = host_conflicts(runner, managed(address), set(ours))
    assert answered
    return found, shadows


# A summary route through a gateway, a VPN /8, covers the managed prefix without
# holding any of it on the host: the managed network's connected route wins by
# longest prefix, so only that route's hosts inside the prefix stop being
# reached through it. It is admitted with a warning naming both.
def test_a_broader_route_through_a_gateway_is_admitted_with_a_warning_naming_it():
    vpn = '{"dst": "10.0.0.0/8", "gateway": "192.0.2.254", "dev": "tun0"}'
    found, shadows = conflicts(routes_with(vpn), "10.1.0.1/24")
    assert found == []
    assert len(shadows) == 1
    for named in ("route 10.0.0.0/8", "via 192.0.2.254", "dev tun0", "covers 10.1.0.0/24", "the hosts of 10.1.0.0/24", "bootwright-lab-guests"):
        assert named in shadows[0], (named, shadows)
    assert collisions(routes_with(vpn), managed("10.1.0.1/24"), set()) == ([], True)
    summary = '{"dst": "2001:db8::/32", "gateway": "fe80::1", "dev": "tun0"}'
    found, shadows = conflicts(routes_with(v6=summary), "2001:db8:1::1/64")
    assert (found, len(shadows)) == ([], 1)
    assert "route 2001:db8::/32 via fe80::1" in shadows[0]
    multipath = '{"dst": "10.0.0.0/8", "dev": "", "nexthops": [{"gateway": "192.0.2.253", "dev": "eth0"}, {"gateway": "192.0.2.254", "dev": "tun0"}]}'
    found, shadows = conflicts(routes_with(multipath), "10.1.0.1/24")
    assert (found, len(shadows)) == ([], 1)
    assert "via 192.0.2.253" in shadows[0]


def test_an_identical_nested_or_on_link_broader_route_still_refuses():
    for route, address in (
        ('{"dst": "10.1.0.0/24", "gateway": "192.0.2.254", "dev": "tun0"}', "10.1.0.1/24"),
        ('{"dst": "10.1.0.0/25", "gateway": "192.0.2.254", "dev": "tun0"}', "10.1.0.1/24"),
        ('{"dst": "10.0.0.0/8", "dev": "tun0"}', "10.1.0.1/24"),
        ('{"dst": "10.0.0.0/8", "dev": "tun0", "type": "blackhole"}', "10.1.0.1/24"),
    ):
        found, shadows = conflicts(routes_with(route), address)
        assert shadows == [], route
        assert len(found) == 1 and found[0].startswith("route 10."), (route, found)
    found, shadows = conflicts(routes_with(v6='{"dst": "2001:db8::/32", "dev": "tun0"}'), "2001:db8:1::1/64")
    assert (len(found), shadows) == (1, [])
    # A gateway never excuses a route inside the prefix: it is not a summary of it.
    found, shadows = conflicts(routes_with('{"dst": "10.1.0.0/16", "gateway": "192.0.2.254", "dev": "tun0"}'), "10.1.0.1/8")
    assert (len(found), shadows) == (1, [])


# Only a main-table route with a gateway on every hop is a summary the managed
# connected route outranks: a policy rule, a strongSwan table 220 for one, can
# select another table before main, and an on-link hop holds the prefix on the
# host, so both still refuse.
def test_a_broader_gateway_route_of_another_table_or_with_an_on_link_hop_refuses():
    for route in (
        '{"dst": "10.0.0.0/8", "gateway": "192.0.2.1", "dev": "eth0", "table": "220"}',
        '{"dst": "10.0.0.0/8", "gateway": "192.0.2.1", "dev": "eth0", "table": "local"}',
        '{"dst": "10.0.0.0/8", "nexthops": [{"dev": "eth1"}, {"gateway": "192.0.2.1", "dev": "eth0"}]}',
        '{"dst": "10.0.0.0/8", "nexthops": [{"gateway": "192.0.2.1", "dev": "eth0"}, {"dev": "eth1"}]}',
    ):
        found, shadows = conflicts(routes_with(route), "10.1.0.1/24")
        assert shadows == [], route
        assert len(found) == 1 and found[0].startswith("route 10.0.0.0/8 dev eth"), (route, found)
    named_main = '{"dst": "10.0.0.0/8", "gateway": "192.0.2.1", "dev": "eth0", "table": "main"}'
    assert [len(part) for part in conflicts(routes_with(named_main), "10.1.0.1/24")] == [0, 1]


def test_a_multipath_route_is_ours_only_when_every_hop_is():
    split = '{"dst": "10.0.0.0/8", "nexthops": [{"gateway": "192.0.2.1", "dev": "virbr0"}, {"gateway": "192.0.2.2", "dev": "tun0"}]}'
    found, shadows = conflicts(routes_with(split), "10.1.0.1/24", ours={"virbr0"})
    assert found == [] and len(shadows) == 1 and "dev virbr0,tun0" in shadows[0], shadows
    found, shadows = conflicts(routes_with(split.replace("tun0", "virbr1")), "10.1.0.1/24",
                               ours={"virbr0", "virbr1"})
    assert (found, shadows) == ([], [])
    on_link = '{"dst": "10.1.0.0/24", "nexthops": [{"dev": "virbr0"}, {"dev": "eth1"}]}'
    found = conflicts(routes_with(on_link), "10.1.0.1/24", ours={"virbr0"})[0]
    assert len(found) == 1 and found[0].startswith("route 10.1.0.0/24 dev virbr0,eth1"), found


def test_a_route_a_network_this_context_runs_holds_is_neither_a_collision_nor_a_shadow():
    vpn = '{"dst": "10.0.0.0/8", "gateway": "192.0.2.254", "dev": "virbr0"}'
    assert conflicts(routes_with(vpn), "10.1.0.1/24", ours={"virbr0"}) == ([], [])


def test_the_host_observation_carries_the_shadows_and_the_evidence_never_does(tmp_path):
    vpn = '{"dst": "10.0.0.0/8", "gateway": "192.0.2.254", "dev": "tun0"}'
    request = {"networks": managed("10.1.0.1/24"), "packages": [], "poolName": "p", "poolPath": str(tmp_path / "pool"),
               "services": [], "uri": "qemu:///system"}
    observation = observe_host(routes_with(vpn), request, creator=CREATOR)
    assert (observation["collisions"], observation["collisionsAnswered"]) == ([], True)
    assert len(observation["shadows"]) == 1 and "route 10.0.0.0/8" in observation["shadows"][0]
    assert observe_host(host_answers(), request, creator=CREATOR)["shadows"] == []


def test_an_existing_link_of_the_bridges_name_refuses_naming_the_bridge():
    found, answered = collisions(host_answers(), managed("198.51.100.1/24", bridge="virbr0"), set())
    assert answered
    assert found == ["link virbr0, which no network of this context runs: change the bridge of attachment bootwright-lab-guests"]


def test_what_a_network_this_context_runs_holds_is_no_collision():
    assert collisions(host_answers(), managed("192.168.122.1/24", bridge="virbr0"), {"virbr0"}) == ([], True)


def test_a_host_that_does_not_answer_for_its_links_or_routes_proves_nothing():
    for silent in ("/usr/sbin/ip -json link show", "/usr/sbin/ip -json -6 route show table all"):
        assert collisions(host_answers(**{silent: (1, "", "")}), managed("198.51.100.1/24"), set()) == ([], False)
    assert collisions(host_answers(**{"/usr/sbin/ip -json -4 route show table all": (0, "{", "")}), managed("198.51.100.1/24"), set()) == ([], False)
    # An external attachment alone needs no read.
    external = [{"name": "external", "bridge": "br0", "managed": False}]
    assert collisions(runner_for({}), external, set()) == ([], True)


def test_policy_and_on_link_defaults_collide_but_main_gateway_defaults_do_not():
    for destination in ("default", "0.0.0.0/0"):
        for extra, count in ((", \"gateway\": \"192.0.2.1\"", 0), (", \"gateway\": \"192.0.2.1\", \"table\": \"220\"", 1), ("", 1)):
            route = '{"dst": "%s", "dev": "tun0"%s}' % (destination, extra)
            found, shadows = conflicts(routes_with(route), "10.1.0.1/24")
            assert len(found) == count and shadows == []


TRUNK_DOMAIN = """<domain type="kvm"><name>bootwright-lab-ceph-01</name>
  <metadata><bw:owner xmlns:bw="https://bootwright.io/substrate/v1"><bw:context>lab</bw:context><bw:machine>ceph-01</bw:machine></bw:owner></metadata>
  <devices><interface type="bridge"><source bridge="br-lab"/></interface></devices>
</domain>"""

LIBVIRT_DOMAIN = """<domain type="kvm"><name>other</name>
  <devices><interface type="network"><source network="default" bridge="virbr0"/></interface></devices>
</domain>"""


def test_a_trunk_has_no_libvirt_network_so_only_its_bridge_is_matched():
    runner = runner_for({
        "list --uuid": (0, f"{RUNNING_UUID}\n{ELSEWHERE_UUID}\n", ""),
        "dumpxml " + RUNNING_UUID: (0, TRUNK_DOMAIN.replace("</name>", f"</name><uuid>{RUNNING_UUID}</uuid>"), ""),
        "dumpxml " + ELSEWHERE_UUID: (0, LIBVIRT_DOMAIN.replace("</name>", f"</name><uuid>{ELSEWHERE_UUID}</uuid>"), ""),
    })
    assert network_guests(runner, "qemu:///system", "", "br-lab", "lab") == ["Machine ceph-01"]
    assert network_guests(runner, "qemu:///system", "", "br-other", "lab") == []


TAGGED = {
    "identity": HOST_IDENTITY,
    "networks": [], "packages": [], "poolName": "p", "services": [], "uri": "qemu:///system",
    "trunks": [{"bridge": "br-lab", "mac": "52:54:00:aa:bb:01", "name": "bootwright-lab-host-trunk-br-lab",
                "uuid": connection_uuid("lab", CONTEXT_ID, "bootwright-lab-host-trunk-br-lab")}],
    "legs": [{"address": "198.51.100.1/26", "cidr": "198.51.100.0/26", "device": "br-lab.110", "forward": "nat", "name": "bootwright-lab-ceph-public",
              "network": "ceph-public", "trunk": "br-lab", "uuid": connection_uuid("lab", CONTEXT_ID, "bootwright-lab-ceph-public"), "vlan": 110}],
    "routing": {"forwarding": True, "keptPrefixes": ["198.51.100.0/26"], "managedDevices": ["br-lab", "br-lab.110"],
                "natPrefixes": ["198.51.100.0/26"]},
    "routingUnit": "bootwright-lab-host-routing.service",
}


def tagged_answers(**replaced):
    answers = {
        "version": (0, "", ""),
        "connection show": (0, "", ""),
        "NetworkManager.service": (0, "LoadState=loaded\nActiveState=active\n", ""),
        "bootwright-lab-host-routing.service": (0, "LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n", ""),
        "/usr/sbin/nft -j list tables": (0, '{"nftables": [{"metainfo": {}}]}', ""),
        "/usr/sbin/ip -json link show": (0, LINKS, ""),
        "/usr/sbin/ip -json -4 route show table all": (0, ROUTES4, ""),
        "/usr/sbin/ip -json -6 route show table all": (0, ROUTES6, ""),
    }
    answers.update(replaced)
    return runner_for(answers)


@pytest.fixture
def installed(monkeypatch, tmp_path):
    from ansible_collections.bootwright.core.plugins.module_utils import libvirt_nm_connections, substrate_libvirt

    carrier = tmp_path / "carrier"
    connections = tmp_path / "connections"
    carrier.mkdir()
    connections.mkdir()
    monkeypatch.setattr(libvirt_nm_connections, "executable", lambda path: True)
    monkeypatch.setattr(libvirt_nm_connections, "CARRIER_CONFIG", str(carrier))
    monkeypatch.setattr(substrate_libvirt, "observe_connections", lambda runner, request: libvirt_nm_connections.observe(
        runner, request, root=str(connections), owner=os.getuid(),
    ))


def test_the_host_observation_carries_the_trunks_and_legs(tmp_path, installed):
    observation = observe_host(tagged_answers(), dict(TAGGED, poolPath=str(tmp_path / "pool")))
    assert observation["networkManager"] is True
    assert [(entry["name"], entry["role"], entry["device"], entry["answered"], entry["present"]) for entry in observation["connections"]] == [
        ("bootwright-lab-host-trunk-br-lab", "trunk", "br-lab", True, False),
        ("bootwright-lab-ceph-public", "leg", "br-lab.110", True, False)]
    assert (observation["connectionRefusals"], observation["collisions"]) == ([], [])
    assert observation["trunks"] == [{"name": "bootwright-lab-host-trunk-br-lab", "bridge": "br-lab", "present": False, "drifted": False,
                                      "guests": [], "guestsAnswered": True}]


def test_a_route_or_link_a_leg_would_take_reaches_the_host_collisions(tmp_path, installed):
    request = dict(TAGGED, poolPath=str(tmp_path / "pool"))
    route = tagged_answers(**{"/usr/sbin/ip -json -4 route show table all": (0, '[{"dst": "198.51.100.0/24", "dev": "eth1"}]', "")})
    assert observe_host(route, request, creator=CREATOR)["collisions"] == [
        "route 198.51.100.0/24 dev eth1, which overlaps 198.51.100.0/26: change the address of attachment ceph-public"]
    link = tagged_answers(**{"/usr/sbin/ip -json link show": (0, '[{"ifname": "br-lab"}]', "")})
    assert observe_host(link, request, creator=CREATOR)["collisions"] == [
        "link br-lab, which no network of this context runs: change the bridge of attachment bootwright-lab-host-trunk-br-lab"]


def test_networkmanager_that_is_not_ready_refuses_before_any_effect(tmp_path, installed):
    stopped = tagged_answers(**{"NetworkManager.service": (0, "LoadState=loaded\nActiveState=inactive\n", "")})
    observation = observe_host(stopped, dict(TAGGED, poolPath=str(tmp_path / "pool")))
    assert observation["networkManager"] is False
    assert observation["connectionRefusals"][0].startswith("a tagged managed Network needs NetworkManager.service active")


@pytest.fixture
def nft_installed(monkeypatch, installed, tmp_path):
    from ansible_collections.bootwright.core.plugins.module_utils import libvirt_routing, substrate_libvirt

    units = tmp_path / "units"
    rules = tmp_path / "rules"
    units.mkdir()
    rules.mkdir()
    monkeypatch.setattr(libvirt_routing, "executable", lambda path: True)
    monkeypatch.setattr(substrate_libvirt, "observe_routing", lambda runner, request, prove_presence: libvirt_routing.observe(
        runner, request, root=str(units), owner=os.getuid(), rules=str(rules), prove_presence=prove_presence,
    ))


def test_the_host_observation_carries_the_routing_table(tmp_path, nft_installed):
    observation = observe_host(tagged_answers(), dict(TAGGED, poolPath=str(tmp_path / "pool")))
    assert observation["routing"] == {"name": "bootwright-lab-host-routing.service", "table": "", "answered": True,
                                      "present": False, "owned": False, "enabled": False, "state": "", "loaded": False,
                                      "forwarding": observation["routing"]["forwarding"]}
    assert observation["routingRefusals"] == []


def test_a_foreign_table_of_the_routing_units_name_refuses_before_any_effect(tmp_path, nft_installed):
    foreign = tagged_answers(**{"/usr/sbin/nft -j list tables": (
        0, '{"nftables": [{"table": {"family": "inet", "name": "bootwright-lab-host-routing"}}]}', ""),
        "list table inet bootwright-lab-host-routing": (0, '{"nftables": []}', "")})
    observation = observe_host(foreign, dict(TAGGED, poolPath=str(tmp_path / "pool")))
    assert observation["routing"]["present"] and not observation["routing"]["owned"]
    assert "nft delete table inet bootwright-lab-host-routing" in observation["routingRefusals"][0]


def test_a_domain_holding_the_frozen_uuid_under_another_name_is_named():
    renamed = runner_for({"domname " + DOMAIN_UUID: (0, "renamed-by-hand\n", "")})
    assert uuid_holder(renamed, "qemu:///system", DOMAIN_UUID, "bootwright-lab-rhel-01") == "renamed-by-hand"
    same = runner_for({"domname " + DOMAIN_UUID: (0, "bootwright-lab-rhel-01\n", "")})
    assert uuid_holder(same, "qemu:///system", DOMAIN_UUID, "bootwright-lab-rhel-01") == ""
    refused = {"domname " + DOMAIN_UUID: (1, "", "error: failed to get domain '%s'" % DOMAIN_UUID)}
    none = runner_for({**refused, "list --all --uuid": (0, "6f1c0a43-0000-4000-8000-000000000001\n\n", "")})
    assert uuid_holder(none, "qemu:///system", DOMAIN_UUID, "bootwright-lab-rhel-01") == ""
    silent = runner_for({"domname " + DOMAIN_UUID: (1, "", "error: failed to connect to the hypervisor")})
    assert uuid_holder(silent, "qemu:///system", DOMAIN_UUID, "bootwright-lab-rhel-01") is None


@pytest.mark.parametrize("listing", [(0, DOMAIN_UUID + "\n", ""), (1, "", "error: failed to connect to the hypervisor"), None])
def test_a_refused_uuid_lookup_proves_no_holder_only_beside_a_listing_without_the_uuid(listing):
    """A denied or broken lookup after connecting also says "failed to get domain", so it alone proves nothing."""
    answers = {"domname " + DOMAIN_UUID: (1, "", "error: failed to get domain '%s'" % DOMAIN_UUID)}
    if listing is not None:
        answers["list --all --uuid"] = listing
    assert uuid_holder(runner_for(answers), "qemu:///system", DOMAIN_UUID, "bootwright-lab-rhel-01") is None


def test_definition_fields_reads_the_closed_set():
    xml = """<domain>
      <memory unit='KiB'>1048576</memory><vcpu placement='static'>2</vcpu>
      <os><boot dev='hd'/><boot dev='cdrom'/></os>
      <devices>
        <disk><source file='/opaque/root.img'/><target dev='vda'/><boot order='7'/></disk>
        <tpm model='tpm-crb'><backend type='emulator'/></tpm>
        <interface type='network'><mac address='52:54:00:12:34:56'/><source network='guests'/></interface>
        <interface type='bridge'><mac address='52:54:00:12:34:57'/><source bridge='uplink'/><boot order='3'/></interface>
      </devices>
    </domain>"""
    runner = runner_for({"dumpxml --inactive guest": (0, xml, "")})
    assert definition_fields(runner, "qemu:///system", "guest")[0] == {
        "vcpu": 2, "currentVCPU": 2, "memoryBytes": 1073741824, "currentMemoryBytes": 1073741824,
        "interfaces": [
            {"mac": "52:54:00:12:34:56", "type": "network", "network": "guests", "bridge": ""},
            {"mac": "52:54:00:12:34:57", "type": "bridge", "network": "", "bridge": "uplink"},
        ],
        "tpm": "tpm-crb",
        "bootOrder": ["hd", "cdrom"],
        "deviceBootOrder": [{"order": 3, "type": "interface", "target": "52:54:00:12:34:57"}, {"order": 7, "type": "disk", "target": "vda"}],
    }


def test_the_definition_is_proved_against_its_own_domain_uuid_and_owner():
    uuid = "27bceb1d-a7fc-41e4-97e0-c9876a3be8de"
    xml = f"""<domain><uuid>{uuid}</uuid><memory unit='MiB'>2</memory><currentMemory unit='KiB'>1024</currentMemory>
      <vcpu current='1'>2</vcpu>
      <metadata><bw:owner xmlns:bw="https://bootwright.io/substrate/v1">
        <bw:context>lab</bw:context><bw:machine>guest</bw:machine>
        <bw:ownershipId>{CONTEXT_ID}</bw:ownershipId><bw:creator>{CREATOR}</bw:creator>
      </bw:owner></metadata></domain>"""
    runner = runner_for({"dumpxml --inactive guest": (0, xml, "")})
    identity = {"context": "lab", "object": "guest", "ownershipId": CONTEXT_ID}
    definition, owned = definition_fields(runner, "qemu:///system", "guest", identity, uuid, creator=CREATOR)
    assert owned and definition["memoryBytes"] == 2097152 and definition["currentMemoryBytes"] == 1048576
    assert definition["vcpu"] == 2 and definition["currentVCPU"] == 1
    assert definition_fields(runner, "qemu:///system", "guest", identity, "different", creator=CREATOR) == (None, False)
    assert definition_fields(runner, "qemu:///system", "guest", dict(identity, context="foreign"), uuid, creator=CREATOR) == (None, False)


@pytest.mark.parametrize("reply", [
    (1, "", "domain unavailable"), (0, "not XML", ""),
    (0, "<domain/>" + " " * MAX_OUTPUT, ""), (0, "<!DOCTYPE domain><domain/>", ""),
    (0, "<domain><vcpu>1</vcpu></domain>", ""),
])
def test_an_unread_persistent_definition_returns_none(reply):
    runner = runner_for({"dumpxml --inactive guest": reply})
    assert definition_fields(runner, "qemu:///system", "guest") == (None, None)


def test_only_an_apply_observation_reads_the_bridge_hooks(monkeypatch, tmp_path, nft_installed):
    from ansible_collections.bootwright.core.plugins.module_utils import libvirt_routing

    checks = []
    monkeypatch.setattr(libvirt_routing, "bridge_netfilter", lambda table: checks.append(table) or ["trunk br-lab enables a bridge hook"])
    request = dict(TAGGED, poolPath=str(tmp_path / "pool"))
    runner = tagged_answers()
    assert observe_host(runner, request, creator=CREATOR)["routingApplyRefusals"] == []
    assert checks == []
    checked = observe_host(runner, request, check_routing_apply=True)
    assert checked["routingApplyRefusals"] == ["trunk br-lab enables a bridge hook"]
    assert len(checks) == 1 and checked["routingRefusals"] == []


@pytest.mark.parametrize("binding", ("file", "volume", "backing", "unrelated", "implicit-chain", "foreign-qcow2", "staged-file", "staged-alias", "opaque"))
def test_disks_still_used_by_another_domain_are_not_removable(tmp_path, binding):
    root = tmp_path / "root.qcow2"
    same_inode = tmp_path / "alias.qcow2"
    other = tmp_path / "unrelated.qcow2"
    root.touch()
    os.link(root, same_inode)
    other.touch()
    stage = tmp_path / ".creating-root.qcow2"
    stage.touch()
    stage_alias = tmp_path / "stage-alias.qcow2"
    os.link(stage, stage_alias)
    request = {"uuid": DOMAIN_UUID, "uri": "qemu:///system", "disks": [{"path": str(root)}]}
    consumer = "2ab52b3c-0000-8000-8000-000000000000"

    def runner(argv, **kwargs):
        if argv[-3:] == ["list", "--all", "--uuid"]:
            return 0, consumer + "\n", ""
        if argv[-5:] == ["vol-path", "--pool", "external", "--vol", "disk"]:
            return 0, str(same_inode) + "\n", ""
        if "dumpxml" in argv and argv[-1] == consumer:
            source = f'<source file="{other}"/>'
            chain = "" if binding == "implicit-chain" else "<backingStore/>"
            image_format = "qcow2" if binding in ("implicit-chain", "foreign-qcow2", "backing") else "raw"
            if "--inactive" in argv and binding == "file":
                source = f'<source file="{same_inode}"/>'
            elif "--inactive" in argv and binding in ("staged-file", "staged-alias"):
                source = f'<source file="{stage if binding == "staged-file" else stage_alias}"/>'
            elif "--inactive" in argv and binding == "opaque":
                source = '<source type="unix" path="/run/synthetic.sock"/>'
            elif "--inactive" in argv and binding == "volume":
                source = '<source pool="external" volume="disk"/>'
            elif "--inactive" in argv and binding == "backing":
                chain = f'<backingStore><format type="raw"/><source file="{same_inode}"/><backingStore/></backingStore>'
            xml = (f'<domain><uuid>{consumer}</uuid><devices><disk><driver name="qemu" type="{image_format}"/>'
                   f'{source}{chain}</disk></devices></domain>')
            return 0, xml, ""
        pytest.fail(f"unexpected command {argv}")

    assert unused_images(runner, request, retiring=True) is (binding == "unrelated")


@pytest.mark.parametrize("uuid_listed", (False, True))
def test_managed_network_absence_checks_the_name_and_uuid(uuid_listed):
    absent_from_names = {
        "net-dumpxml bootwright-lab-guests": NETWORK_UNDEFINED,
        "net-list --all --name": (0, "renamed-network\n", ""),
        "net-list --all --uuid": (0, NETWORK_UUID + "\n" if uuid_listed else "\n", ""),
    }
    assert network_state(runner_for(absent_from_names), "qemu:///system", "bootwright-lab-guests",
                         FROZEN_NETWORK, HOST_IDENTITY, creator=CREATOR)["answered"] is not uuid_listed


def test_image_inventory_clamps_each_probe_to_a_single_deadline():
    elapsed = iter((100, 100, 128, 130))
    timeouts = []

    def runner(timeout, _limit):
        timeouts.append(timeout)
        return lambda argv, **kwargs: (0, "", "")

    probe = inventory_runner(clock=lambda: next(elapsed), run=runner)
    assert probe(["/usr/bin/virsh"]) == (0, "", "")
    assert probe(["/usr/bin/virsh"]) == (0, "", "")
    with pytest.raises(TimeoutError, match="disk inventory"):
        probe(["/usr/bin/virsh"])
    assert timeouts == [5, 2]
