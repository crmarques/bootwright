#!/usr/bin/python
"""Stage as the verified administrator and edit SSH files only as their owner."""

from __future__ import annotations

DOCUMENTATION = r"""
module: machine_authorized_key
short_description: Enroll the lifecycle key as the verified account owner
version_added: "0.1.0"
description:
  - Install the public key without sharing administrator staging files.
options:
  user:
    description: Canonical lifecycle account.
    type: str
    required: true
  uid:
    description: Previously resolved account ID.
    type: int
    required: true
  public_key:
    description: Single authorized public key without options or comments.
    type: str
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Enroll a lifecycle public key
  bootwright.core.machine_authorized_key:
    user: "{{ login }}"
    uid: "{{ account_uid }}"
    public_key: "{{ login_key }}"
  no_log: true
"""

RETURN = r"""
admin_uid:
  description: Effective UID of the parent performing administrator staging.
  type: int
  returned: always
status:
  description: Key installation outcome or the refused stage.
  type: str
  returned: always
"""

import os

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils.machine_key import enroll


def main():
    module = AnsibleModule(argument_spec={
        "user": {"type": "str", "required": True},
        "uid": {"type": "int", "required": True},
        "public_key": {"type": "str", "required": True, "no_log": True},
    })
    status = enroll(module.params["user"], module.params["uid"], module.params["public_key"])
    module.exit_json(changed=status == "installed", status=status, admin_uid=os.geteuid())


if __name__ == "__main__":
    main()
