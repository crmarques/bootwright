#!/usr/bin/python
"""Set or observe the hostname of one provided RHEL host."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_provided_hostname
short_description: Set the static and kernel hostname of a provided RHEL host
version_added: "0.1.0"
description:
  - Applies or reads the declared fully qualified hostname of one provided host.
  - Proves both the static hostname and the running kernel's nodename.
  - Records the names found in the block's provided-host record before setting the name, and keeps the record after success.
  - Refuses a record of another context or operation that no destroy released, unless the rollback token adopts it.
  - Release marks the block's record released for a destroy and reports the prior names without renaming the host.
options:
  operation:
    description: The operation.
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
  hostname:
    description: The fully qualified DNS name the host must report.
    type: str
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
- name: Observe a provided RHEL host's hostname
  bootwright.core.managedos_provided_hostname:
    operation: observe
    request: 123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0
    hostname: ceph-01.example.test
    stamp:
      context: lab
      ownership: ctx-0123456789abcdef0123456789abcdef
      operation: op-0123456789abcdef0123456789abcdef
    block: os-hostname-ceph-01
"""

RETURN = r"""
ok:
  description: The operation returned bounded evidence.
  returned: always
  type: bool
state:
  description: Whether the host reports the declared hostname.
  returned: on success
  type: str
hostname:
  description: The declared hostname.
  returned: on success
  type: str
settings:
  description: The released record's names with their prior and current values.
  returned: on release
  type: list
recorded:
  description: The host holds this apply's provided-host record, so a destroy that finds none refuses.
  returned: on apply and observe
  type: bool
reason:
  description: A closed refusal reason.
  returned: on refusal
  type: str
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import managedos_provided_hostname as worker


def execute(params):
    try:
        return dict(worker.execute(params["operation"], params["request"], params["hostname"], params["stamp"], params["block"],
                                   params["rollback"], params["destroy"]), ok=True)
    except worker.Refused as refused:
        reason = refused.reason if refused.reason in worker.REFUSALS else "hostname-write"
        return {"changed": False, "ok": False, "reason": reason, "detail": refused.detail or ""}
    except Exception:  # pylint: disable=broad-exception-caught
        return {"changed": False, "ok": False, "reason": "hostname-write"}


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "observe", "release", "inspect"]},
            "request": {"type": "str", "required": True},
            "hostname": {"type": "str", "required": True},
            "stamp": {"type": "dict", "required": True},
            "block": {"type": "str", "required": True},
            "rollback": {"type": "bool", "default": False},
            "destroy": {"type": "str", "default": ""},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only hostname observation")
    module.exit_json(**execute(module.params))


if __name__ == "__main__":
    main()
