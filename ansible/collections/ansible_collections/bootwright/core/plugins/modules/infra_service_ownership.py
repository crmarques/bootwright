#!/usr/bin/python
"""Bind or prove one hosted service's original ownership."""

from __future__ import annotations

DOCUMENTATION = r"""
module: infra_service_ownership
short_description: Bind or prove a hosted service ownership claim
version_added: "0.1.0"
description:
  - Proves and reserves the frozen unit, container, directory and listener footprint.
options:
  request:
    description: The frozen managed-service or artifact-server request.
    type: dict
    required: true
  creator:
    description: The original admitted apply operation.
    type: str
    required: true
  state:
    description:
      - Use C(claimed) to reserve the footprint, C(proved) to read it, C(directory)
        to publish the owned content directory, C(stopped) to stop the unit,
        C(removed-unit) to retire the unit and container, C(opened-firewall)
        to open the frozen ports through the owned firewall service,
        C(removed-firewall) to take that service back, C(removed-directory)
        to remove the directory, or C(released) to take back the proved-absent
        footprint.
    type: str
    required: true
    choices:
      - claimed
      - proved
      - directory
      - stopped
      - removed-unit
      - opened-firewall
      - removed-firewall
      - removed-directory
      - released
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Prove the ownership of a hosted service
  bootwright.core.infra_service_ownership:
    request: '{{ bootwright_managed_service_request }}'
    creator: '{{ bootwright_managed_service_values.creator }}'
    state: proved
"""

RETURN = r"""
owned:
  description: Whether present native resources proved their ownership.
  type: bool
  returned: when state is proved
held:
  description: Whether the original apply holds the durable footprint claim.
  type: bool
  returned: when state is proved
firewall:
  description:
    - Whether the host firewall runs, whether the ports were opened and read back, and
      the zones and ports opened.
  type: dict
  returned: when state is opened-firewall
mark:
  description: The ownership label the reserved Quadlet and its container must carry.
  type: str
  returned: when state is claimed
"""

import os

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.bootwright.core.plugins.module_utils import (
    host_lock, hosted_area, infra_service, lent_custody, owned_service_directory, service_claims, service_firewall,
)


def apply_claim(runner, directory, claim, transports, state, *, collect_lends=False, request=None):
    swept = False

    def absent():
        nonlocal swept
        if not infra_service.footprint_absent(runner, claim, transports):
            return False
        if collect_lends:
            swept = lent_custody.collect()
        return True

    if state == "claimed":
        changed = service_claims.acquire_locked(directory, claim, absent)
        if not changed:
            infra_service.prove_ownership(runner, directory, claim, transports)
            if infra_service.pending_removal(claim):
                raise service_claims.Refused("the hosted-service directory has an unfinished removal")
        return {"changed": changed, "mark": service_claims.ownership_label(claim)}
    if state == "released":
        released = service_claims.release_locked(directory, claim, absent)
        if collect_lends and not released and not absent():
            raise service_claims.Refused("a hosted-service target remains present")
        return {"changed": released or swept}
    held, _owned = infra_service.prove_ownership(runner, directory, claim, transports)
    if not held:
        if state in ("directory", "opened-firewall"):
            raise service_claims.Refused("the service must hold its footprint before creating its directory or opening its ports")
        return {"changed": False}
    if state == "opened-firewall":
        opened = service_firewall.open_service(runner, request, service_claims.ownership_label(claim))
        return {"changed": opened.pop("changed"), "firewall": opened}
    if state == "removed-firewall":
        return {"changed": service_firewall.close_service(runner, request, service_claims.ownership_label(claim))}
    if state == "stopped":
        return {"changed": infra_service.stop_owned_unit(runner, claim)}
    if state == "removed-unit":
        return {"changed": infra_service.remove_owned_unit(runner, claim)}
    area = claim.area
    create = state == "directory"
    held, paths, _created = hosted_area.walk(claim.context, area[:-1], hosted_area.ROOT, 0, create)
    try:
        if create:
            return {"changed": owned_service_directory.publish(held[-1], area[-1], claim)}
        if infra_service.named_unit(runner, claim.unit) or infra_service.container_owner(runner, claim) is not None:
            raise service_claims.Refused("the managed service is still loaded or has a container")
        return {"changed": paths[-1] == os.path.dirname(claim.root) and owned_service_directory.retire(held[-1], area[-1], claim)}
    finally:
        for descriptor in held:
            os.close(descriptor)


def main():
    module = AnsibleModule(argument_spec={
        "request": {"type": "dict", "required": True},
        "creator": {"type": "str", "required": True},
        "state": {"type": "str", "required": True,
                  "choices": ["claimed", "proved", "directory", "stopped", "removed-unit", "opened-firewall",
                              "removed-firewall", "removed-directory", "released"]},
    }, supports_check_mode=True)
    request, creator, state = (module.params[name] for name in ("request", "creator", "state"))
    if module.check_mode and state != "proved":
        module.fail_json(msg="check mode permits only proving hosted-service ownership")
    try:
        claim = service_claims.for_request(request, creator)
        if request["version"] in ("artifact-server-nginx-v1", "machine-libvirt-v1"):
            transports = ("tcp",)
        else:
            transports = infra_service.TRANSPORTS[request["kind"]]
        runner = infra_service.command_runner()
        if state == "proved":
            with service_claims.hosted_root() as directory:
                held, owned = infra_service.prove_ownership(runner, directory, claim, transports)
                result = {"changed": False, "held": held, "owned": owned}
        else:
            with host_lock.exclusive(service_claims.LOCK, claim.creator, wait=host_lock.GRACE):
                with service_claims.hosted_root(sync_parent=True) as directory:
                    result = apply_claim(runner, directory, claim, transports, state,
                                         collect_lends=state == "released" and request.get("kind") == "Registry",
                                         request=request)
    except (host_lock.Busy, hosted_area.Refusal, service_claims.Refused) as refused:
        module.fail_json(msg=str(refused))
    except service_firewall.Unanswered as unanswered:
        module.fail_json(msg="the host firewall did not answer: %s" % unanswered)
    except (host_lock.Unsafe, KeyError, OSError, TypeError, ValueError):
        module.fail_json(msg="the hosted-service footprint or its ownership record could not be proved")
    module.exit_json(**result)


if __name__ == "__main__":
    main()
