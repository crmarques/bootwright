#!/usr/bin/python
"""Converge or observe chrony on one provided RHEL host."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_provided_time
short_description: Converge chrony on a provided RHEL host onto its declared time servers
version_added: "0.1.0"
description:
  - Refuses a host whose other time service is enabled or active, and installs the chrony package when it is absent.
  - Replaces the server, pool and peer lines of chrony.conf with the declared servers and keeps every other directive.
  - Records the prior file and the state of chronyd in the block's provided-host record before any change, keeps the record after
    success and restores the recorded state when the clock does not synchronize.
  - Refuses a record of another context or operation that no destroy released, unless the rollback token adopts it.
  - Release marks the block's record released for a destroy and reports its prior values without changing any setting.
  - Proves that timedatectl reports NTPSynchronized yes within a bounded time.
options:
  operation:
    description: Whether to converge the time service or only read it.
    type: str
    required: true
    choices:
      - apply
      - observe
      - release
      - inspect
  request:
    description: The SHA-256 digest of the frozen request.
    type: str
    required: true
  servers:
    description: The addresses of the time servers, in order.
    type: list
    elements: str
    required: true
  stamp:
    description: The context, its ownership identity and the original apply operation that own the block's record.
    type: dict
    required: true
  block:
    description: The block identity that keys the record.
    type: str
    required: true
  rollback:
    description: Whether the operator's rollback token adopts foreign records and moves unreadable ones aside.
    type: bool
    default: false
  destroy:
    description: The destroy operation that releases the record; empty only reads it for a removal's observation and writes nothing.
    type: str
    default: ""
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe a provided host's time synchronization
  bootwright.core.managedos_provided_time:
    operation: observe
    request: 123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0
    stamp:
      context: lab
      ownership: ctx-0123456789abcdef0123456789abcdef
      operation: op-0123456789abcdef0123456789abcdef
    block: os-time-machine-01
    servers:
      - 192.0.2.123
"""

RETURN = r"""
ok:
  description: The operation returned bounded evidence.
  returned: always
  type: bool
state:
  description: The host's state, absent, partial or complete, or released or absent for a release.
  returned: on success
  type: str
servers:
  description: The declared time servers.
  returned: on success
  type: list
postcondition:
  description: chrony.conf names the servers, chronyd is enabled and active and the clock is synchronized.
  returned: on success
  type: bool
recorded:
  description: The host holds this apply's provided-host record, so a destroy that finds none refuses.
  returned: on apply and observe
  type: bool
settings:
  description: The released record's settings with their prior and current values, files as digests.
  returned: on release
  type: list
reason:
  description: A closed refusal reason.
  returned: on refusal
  type: str
detail:
  description: A closed cause, unit name or summary of the sources chronyd reports.
  returned: on refusal
  type: str
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import managedos_provided_time as worker


def execute(params):
    try:
        return dict(worker.execute(params["operation"], params["request"], params["servers"], params["stamp"], params["block"],
                                   params["rollback"], params["destroy"]), ok=True)
    except worker.Refused as refused:
        reason = refused.reason if refused.reason in worker.REFUSALS else "time-unavailable"
        return {"changed": False, "ok": False, "reason": reason, "detail": refused.detail or ""}
    except Exception:  # pylint: disable=broad-exception-caught
        return {"changed": False, "ok": False, "reason": "time-unavailable", "detail": "transaction"}


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "observe", "release", "inspect"]},
            "request": {"type": "str", "required": True},
            "servers": {"type": "list", "elements": "str", "required": True},
            "stamp": {"type": "dict", "required": True},
            "block": {"type": "str", "required": True},
            "rollback": {"type": "bool", "default": False},
            "destroy": {"type": "str", "default": ""},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only time synchronization observation")
    module.exit_json(**execute(module.params))


if __name__ == "__main__":
    main()
