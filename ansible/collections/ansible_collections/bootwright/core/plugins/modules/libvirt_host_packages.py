#!/usr/bin/python
# GNU General Public License v3.0+ (see https://www.gnu.org/licenses/gpl-3.0.txt)
"""Install a libvirt provider's hypervisor closure under the host-packages lock and record the set it added."""

from __future__ import annotations

DOCUMENTATION = r"""
module: libvirt_host_packages
short_description: Install the hypervisor closure and record the packages it added
version_added: "0.1.0"
description:
  - Runs one dnf install of the frozen package names under the host-wide host-packages lock, reading the installed set
    before and after, and records exactly the packages that transaction added; a cut-off attempt is completed and
    recorded by the next apply.
  - With state absent, releases the record and answers the set it held, and releases the record of the
    net.ipv4.ip_forward value the host held before the routing table first set it; no package or setting is changed.
options:
  request:
    description: The frozen provider host request.
    type: dict
    required: true
  state:
    description: Whether to install and record, or release the record.
    type: str
    choices:
      - present
      - absent
    default: present
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Install the hypervisor closure this provider runs
  bootwright.core.libvirt_host_packages:
    request: '{{ bootwright_substrate_host_request }}'
"""

RETURN = r"""
added:
  description: The packages this provider's transactions added, as name.arch epoch:version-release.
  returned: always
  type: list
  elements: str
priorForwarding:
  description: With state absent, the net.ipv4.ip_forward value recorded before this provider first set it, or empty.
  returned: when state is absent
  type: str
refusal:
  description: host-packages-busy when another transaction held the lock past its wait.
  returned: when refused
  type: str
holder:
  description: The busy lock's holder label when it is one this collection writes.
  returned: when refused
  type: str
"""

import re

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import host_packages
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_host_packages import manage

HOLDER = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.ctx-[0-9a-f]{32}")


def main():
    module = AnsibleModule(argument_spec={
        "request": {"type": "dict", "required": True},
        "state": {"type": "str", "choices": ["present", "absent"], "default": "present"},
    }, supports_check_mode=False)
    try:
        result = manage(module.params["request"], module.params["state"])
    except host_packages.Busy as busy:
        module.fail_json(msg="another package transaction holds the host-packages lock", refusal="host-packages-busy",
                         holder=busy.holder if HOLDER.fullmatch(busy.holder) else "")
        return
    except host_packages.Unknown as unknown:
        if unknown.path:
            module.fail_json(msg="the record %s cannot be read by this version; remove it and repeat" % unknown.path)
        else:
            module.fail_json(msg="the hypervisor package transaction failed or could not be recorded (%s)" % unknown.cause)
        return
    except (OSError, ValueError, KeyError, TypeError):
        module.fail_json(msg="the hypervisor package transaction could not be prepared safely")
        return
    module.exit_json(**result)


if __name__ == "__main__":
    main()
