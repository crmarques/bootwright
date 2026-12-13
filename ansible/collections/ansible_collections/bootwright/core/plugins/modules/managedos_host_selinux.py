#!/usr/bin/python
"""Make one provided RHEL host enforce the targeted SELinux policy, or observe it."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_host_selinux
short_description: Make a provided RHEL host enforce the targeted SELinux policy
version_added: "0.1.0"
description:
  - Refuses a host without an installed targeted policy before any change.
  - Records the prior /etc/selinux/config, runtime mode, loaded policy, boot and SELinux-disabling kernel arguments durably before
    any change, with whether a relabel is owed.
  - When SELinux was disabled or loaded another policy, schedules a relabel with fixfiles -F onboot before any setting changes,
    sets SELINUX=permissive for the relabel boot and asks for a reboot; the record owes the relabel until a later boot ran it.
  - Sets SELINUX=enforcing and SELINUXTYPE=targeted, removes disabling kernel arguments with grubby and from
    /etc/kernel/cmdline and GRUB_CMDLINE_LINUX in /etc/default/grub, and runs setenforce 1.
  - Proves enforcing mode, the targeted configuration and the absence of disabling kernel arguments before it removes its record.
options:
  operation:
    description: Converge, complete after the reboot, or only read the host.
    type: str
    required: true
    choices:
      - apply
      - complete
      - observe
  request:
    description: The SHA-256 digest of the frozen request.
    type: str
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe a provided host's SELinux state
  bootwright.core.managedos_host_selinux:
    operation: observe
    request: 123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0
"""

RETURN = r"""
ok:
  description: The operation returned bounded evidence.
  returned: always
  type: bool
state:
  description: The host's state, absent, partial, reboot or complete.
  returned: on success
  type: str
rebooted:
  description: The proof followed the reboot this apply asked for.
  returned: on success
  type: bool
postcondition:
  description: The host enforces the targeted policy, configured and booted that way, and no record is outstanding.
  returned: on success
  type: bool
prior:
  description: The host's SELinux mode, policy, runtime mode and disabling kernel arguments before the first change.
  returned: on a completed apply
  type: dict
reason:
  description: A closed refusal reason.
  returned: on refusal
  type: str
detail:
  description: A closed cause.
  returned: on refusal
  type: str
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import managedos_host_selinux as worker


def execute(params):
    try:
        return dict(worker.execute(params["operation"], params["request"]), ok=True)
    except worker.Refused as refused:
        reason = refused.reason if refused.reason in worker.REFUSALS else "selinux-unavailable"
        return {"changed": False, "ok": False, "reason": reason, "detail": refused.detail or ""}
    except Exception:  # pylint: disable=broad-exception-caught
        return {"changed": False, "ok": False, "reason": "selinux-unavailable", "detail": "transaction"}


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "complete", "observe"]},
            "request": {"type": "str", "required": True},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only SELinux observation")
    module.exit_json(**execute(module.params))


if __name__ == "__main__":
    main()
