#!/usr/bin/python
"""Observe one realized virtual machine, changing nothing."""

from __future__ import annotations

DOCUMENTATION = r"""
module: libvirt_domain_inspect
short_description: Observe one Bootwright virtual machine
version_added: "0.1.0"
description:
  - Reports whether the domain is defined, whether it carries this context's
    ownership and every owned disk.
  - The domain is owned only when its ownership metadata names exactly this
    context and Machine and its UUID is the request's; a same-named domain of
    another context, another Machine or another UUID is foreign.
  - A disk is present while anything exists at its path, whatever its image
    reports, and its size is read with the image shared, so a disk a live
    domain holds reports its real size and an unreadable one reports zero.
  - Reports whether anything listens on the controller's socket, read from the
    kernel's socket tables in /proc/1/net, the network namespace the
    controller's unit listens in. A missing IPv6 table means the host has no
    IPv6 stack; any other table that cannot be read fails the observation
    rather than reporting the socket free.
  - Reports whether the hypervisor answered for the domain. A domain is not
    defined only when virsh fails to look it up and a complete listing of
    every domain omits it; any other failure is no answer, and then an empty
    domain proves nothing.
  - Performs no change and is safe to repeat.
options:
  creator:
    description: The original apply operation that defined the owned domain.
    type: str
    required: true
  bootstrap:
    description: Admit a positively identified pristine provider host on the first apply.
    type: bool
    default: false
  require_custody:
    description:
      - Include the owned disk binding proof in a power-only removal check.
    type: bool
    default: false
  uuid_holder:
    description:
      - Also name a domain that holds the request's UUID under another name, as
        I(uuidHolder); a hypervisor that does not answer that lookup reports the
        observation unanswered.
    type: bool
    default: false
  definition:
    description:
      - Also read the persistent domain definition fields used to compare an
        apply before and after redefining the domain.
    type: bool
    default: false
  definition_only:
    description: Read just the persistent definition, without the full Machine observation.
    type: bool
    default: false
  power_only:
    description: Read only the native domain identity and power for lifecycle admission.
    type: bool
    default: false
  request:
    description: The frozen machine request.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe the realized machine
  bootwright.core.libvirt_domain_inspect:
    request: '{{ bootwright_substrate_machine_request }}'
    creator: '{{ bootwright_substrate_machine_values.creator }}'
"""

RETURN = r"""
observation:
  description:
    - The owned domain, disks and controller with their observed state.
    - The answered key is false when the hypervisor did not answer, and the
      domain and state keys are then empty without proving the domain absent.
    - Each disk's present key is whether anything exists at its path.
    - The listener key is whether anything listens on the controller's
      address and port, in the kernel's socket tables in /proc/1/net.
  returned: unless O(definition_only=true)
  type: dict
definition:
  description:
    - The persistent vCPU, memory, network interfaces, TPM and boot order.
    - Null when the inactive definition could not be read.
  returned: when O(definition=true) or O(definition_only=true)
  type: dict
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import (
    command_runner, definition_fields, matches_domain, observe_machine, observe_machine_power, uuid_holder,
)


def main():
    module = AnsibleModule(
        argument_spec={
            "request": {"type": "dict", "required": True},
            "creator": {"type": "str", "required": True},
            "power_only": {"type": "bool", "default": False},
            "bootstrap": {"type": "bool", "default": False},
            "uuid_holder": {"type": "bool", "default": False},
            "require_custody": {"type": "bool", "default": False},
            "definition": {"type": "bool", "default": False},
            "definition_only": {"type": "bool", "default": False},
        },
        mutually_exclusive=[
            ("definition_only", "definition"), ("definition_only", "uuid_holder"), ("definition_only", "power_only"),
        ],
        supports_check_mode=True,
    )
    runner, request, creator = command_runner(), module.params["request"], module.params["creator"]
    try:
        if module.params["definition_only"]:
            result = {}
        else:
            if module.params["power_only"]:
                observation = observe_machine_power(
                    runner, request, bootstrap=module.params["bootstrap"], creator=creator,
                    require_custody=module.params["require_custody"])
            else:
                observation = observe_machine(runner, request, creator=creator)
            if module.params["uuid_holder"]:
                holder = uuid_holder(runner, request["uri"], request["uuid"], request["domain"])
                observation["uuidHolder"] = holder or ""
                observation["answered"] = observation["answered"] and holder is not None
            result = {"observation": observation}
        if module.params["definition"] or module.params["definition_only"]:
            definition, owned = definition_fields(runner, request["uri"], request["domain"], request["identity"], request["uuid"], creator=creator)
            result["definition"] = definition
            result["definitionOwned"] = owned
            if not module.params["definition_only"]:
                result["observation"] = dict(result["observation"], definition=definition)
                if owned is not None and (not owned or not result["observation"].get("domain")):
                    result["observation"].update(domain=request["domain"], owned=False)
        if "observation" in result and module.params["definition"]:
            result["matches"] = matches_domain(request, result["observation"])
    except (OSError, ValueError, KeyError) as failure:
        module.fail_json(msg="the machine could not be observed: %s" % type(failure).__name__)
        return
    module.exit_json(changed=False, **result)


if __name__ == "__main__":
    main()
