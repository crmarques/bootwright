#!/usr/bin/python
"""Manage one UUID-pinned network on an already verified provider."""

from __future__ import annotations

DOCUMENTATION = r"""
module: libvirt_network
short_description: Verify or change one persistent libvirt network
version_added: "0.1.0"
description:
  - Checks the active and persistent definitions and rechecks users before removal.
options:
  request:
    type: dict
    required: true
    description: Provider and network definitions.
  creator:
    type: str
    required: true
    description: First operation ID.
  definition:
    type: str
    required: true
    description: Rendered network definition.
  operation:
    type: str
    required: true
    choices:
      - observe
      - apply
      - destroy
    description: Requested lifecycle action.
author:
  - Bootwright
"""
EXAMPLES = r"""
- name: Verify a network
  bootwright.core.libvirt_network:
    request: '{{ request }}'
    creator: '{{ creator }}'
    operation: observe
    definition: '{{ definition }}'
"""
RETURN = r"""
evidence:
  type: dict
  returned: always
  description: Ownership, UUID and readiness.
"""

import tempfile
from xml.etree import ElementTree

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import (
    libvirt_firewall_ready, libvirt_nm_connections, libvirt_routing, substrate_libvirt as native,
)


def require(condition):
    if not condition:
        raise ValueError("libvirt network check failed")


def isolated(run, provider):
    table, refusals, pending = libvirt_routing.observe(run, provider)
    require(not refusals and not pending and table["answered"] and table["owned"]
            and table["loaded"] and table["enabled"] and table["state"] == "active")
    require(not provider["routing"]["forwarding"] or table["forwarding"])
    barrier = libvirt_firewall_ready.observe(run, provider)
    require(barrier["answered"] and barrier["owned"] and barrier["ready"] and barrier["enabled"])
    if provider.get("legs"):
        nm = libvirt_nm_connections.observe(run, provider)
        require(nm["connectionsAnswered"] and nm["networkManager"] and not nm["unfrozenConnections"])
        require(len(nm["connections"]) == len(provider["trunks"]) + len(provider["legs"]))
        require(all(item["owned"] and item["active"] and item["definition"] and item["zone"] == "trusted"
                    for item in nm["connections"]))


def unused(run, uri, net):
    # Check stopped domains too. A live domain can also have a different
    # interface in the definition it will use at its next start.
    code, output = native.virsh(run, uri, "list", "--all", "--uuid")
    require(code == 0 and len(output) < native.MAX_OUTPUT)
    for uuid in output.split():
        require(native.NATIVE_UUID.fullmatch(uuid))
        for extra in ((), ("--inactive",)):
            code, xml = native.virsh(run, uri, "dumpxml", uuid, *extra)
            require(code == 0 and len(xml) < native.MAX_OUTPUT and "<!DOCTYPE" not in xml)
            root = ElementTree.fromstring(xml)
            require(root.tag == "domain" and root.findtext("./uuid") == uuid)
            require(not native.attaches(root, net["name"], net["bridge"]))


def reconcile(run, request, creator, definition, operation):
    host, net = request["provider"], request["network"]
    uri, identity = host["uri"], host["identity"]
    key = net["uuid"]
    require(uri == "qemu:///system" and creator and native.NATIVE_UUID.fullmatch(key))
    require(net["bridge"] in host["routing"]["managedDevices"])
    trunk = net["forward"] == "bridge"

    def read():
        state = native.network_state(run, uri, net["name"], net, identity, creator=creator)
        require(state["answered"])
        if state["state"]:
            require(state["owned"] and state["definition"] and state["uuid"] == key)
        return state

    def change(*args):
        require(native.virsh(run, uri, *args)[0] == 0)
        return read()

    state = read()
    changed = False
    if operation != "destroy":
        isolated(run, host)
    if operation == "apply":
        if not state["state"]:
            if trunk:
                require(native.bridge_present(net["bridge"]))
            else:
                conflicts, shadows, answered = native.host_conflicts(run, [net], set())
                require(answered and not conflicts and not shadows)
            xml = ElementTree.fromstring(definition)
            require(native.has_network_owner(xml, net["name"], key, identity, creator))
            require(native.carries_definition(xml, net, identity))
            with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8") as stream:
                stream.write(definition)
                stream.flush()
                require(not read()["state"])
                state = change("net-define", stream.name)
            changed = True
        if state["state"] == "inactive":
            isolated(run, host)
            state = change("net-start", key)
            changed = True
        require(state["state"] == "active")
        if not state["autostart"]:
            state = change("net-autostart", key)
            changed = True
    if operation == "destroy" and state["state"]:
        if state["state"] == "active":
            unused(run, uri, net)
            require(read()["state"] == "active")
            state = change("net-destroy", key)
        unused(run, uri, net)
        require(read()["state"] == "inactive")
        state = change("net-undefine", key)
        changed = True
    absent = not state["state"]
    if absent and not trunk:
        require(not native.bridge_present(net["bridge"]))
    ready = (state["state"] == "active" and state["autostart"] and native.bridge_present(net["bridge"])
             and native.bridge_mtu(net["bridge"]) == net.get("mtu", 1500))
    if operation != "observe":
        require(absent if operation == "destroy" else ready)
    return changed, {"absent": absent, "answered": True, "owned": state["owned"],
                     "system": state["uuid"], "postcondition": absent or ready}


def main():
    module = AnsibleModule(argument_spec=dict(
        request=dict(type="dict", required=True), creator=dict(type="str", required=True),
        definition=dict(type="str", required=True),
        operation=dict(type="str", required=True, choices=["observe", "apply", "destroy"])))
    try:
        changed, evidence = reconcile(native.command_runner(), **module.params)
    except (OSError, ValueError, TypeError, KeyError, ElementTree.ParseError):
        module.fail_json(msg="The network identity, isolation or exclusive use could not be verified.")
        return
    module.exit_json(changed=changed, evidence=evidence)


if __name__ == "__main__":
    main()
