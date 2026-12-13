#!/usr/bin/python
# GNU General Public License v3.0+ (see COPYING or https://www.gnu.org/licenses/gpl-3.0.txt)
"""Reach and prove one frozen RAM disk inventory without writing data disks."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_disk_discovery
short_description: Hold private RAM disk inventory custody and authenticated reports
version_added: "0.1.0"
description:
  - Executes the fixed procedure of one frozen discovery request.
  - Never starts an installer or opens a data disk for writing.
options:
  operation:
    description: Selected lifecycle operation.
    type: str
    required: true
    choices:
      - apply
      - observe
      - destroy
  request:
    description: Frozen typed discovery request.
    type: dict
    required: true
  digest:
    description: Frozen request digest.
    type: str
    required: true
  values:
    description: The recorded discovery binding.
    type: dict
    default: {}
  material:
    description: Private invocation paths and durable attempt binding.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""
EXAMPLES = r"""
- name: Read the retained discovery receipt
  bootwright.core.managedos_disk_discovery:
    operation: observe
    request: '{{ bootwright_disk_discovery_request }}'
    digest: '{{ bootwright_disk_discovery_digest }}'
    material: '{{ bootwright_disk_discovery_material }}'
    values: '{{ bootwright_disk_discovery_values }}'
  no_log: true
"""
RETURN = r"""
evidence:
  description: Bounded inventory and cleanup proof, containing no credential material.
  returned: success
  type: dict
discovery_failure:
  description: Static allowlisted failure code, never exception text or native output.
  returned: failure
  type: str
discovery_phase:
  description: Static execution phase at failure.
  returned: failure
  type: str
discovery_errno:
  description: The symbolic errno of an operating system failure, such as EACCES; never its text or path.
  returned: failure of an operating system call
  type: str
discovery_controller:
  description:
    - The management controller's own failure line for a request or media fetch it did not complete, such as
      the action, the resource path, the HTTP status and the message identifier.
    - Printable ASCII of at most 200 characters, never a URL, user information, a token or the credential.
  returned: failure of a management-controller request or media fetch
  type: str
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_runtime as runtime


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "observe", "destroy"]},
            "request": {"type": "dict", "required": True},
            "digest": {"type": "str", "required": True},
            "material": {"type": "dict", "required": True, "no_log": True},
            "values": {"type": "dict", "default": {}},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only disk discovery observation")
    params = module.params
    result = runtime.execute(dict(params, material=params["values"] | params["material"]))
    if result.get("failed"):
        module.fail_json(**result)
    module.exit_json(**result)


if __name__ == "__main__":
    main()
