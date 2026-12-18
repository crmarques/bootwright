#!/usr/bin/python
# GNU General Public License v3.0+ (see COPYING or https://www.gnu.org/licenses/gpl-3.0.txt)
"""Make or remove the collection key of an installer attempt, or read its evidence endpoint once."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_installer_evidence
short_description: Read a stopped Anaconda installer before it is powered off
version_added: "0.1.0"
description:
  - C(prepare) generates the attempt's collection key pair in the install's
    work area and returns its public half for the Kickstart, or an empty key
    and a closed cause when the placement host's SSH policy refuses the key
    type or the key cannot be made, so no endpoint starts.
  - C(start) fixes the installer wait's monotonic deadline on this host.
  - C(probe) runs the endpoint's one report command once over SSH, with batch
    mode, output bounded and time bounded by the wait's deadline, from the one
    source address the endpoint admits, and trusts the host key the endpoint
    presents at its first answer for this attempt only. Past the deadline it
    runs nothing.
  - C(withdraw) removes the attempt's collection key and endpoint trust and
    keeps the rest of the work area.
  - It never changes the machine. A report is redacted before it is returned.
options:
  phase:
    description: C(prepare), C(start), C(probe) or C(withdraw).
    type: str
    required: true
    choices: [prepare, start, probe, withdraw]
  work:
    description: The install's work area on this publication host.
    type: str
    required: true
  machine:
    description: The Machine name, which names the keys in a policy refusal.
    type: str
    required: true
  address:
    description: The install address the endpoint listens on; required for C(probe).
    type: str
    required: false
  source:
    description: The publication host's IPv4 address the endpoint admits; C(probe) runs nothing without one.
    type: str
    required: false
  seconds:
    description: The installer wait's whole budget in seconds; required for C(start).
    type: int
    required: false
  deadline:
    description: The deadline C(start) returned; required for C(probe).
    type: float
    required: false
  pause:
    description: The least seconds a C(probe) that finds no stopped installer takes, within the deadline.
    type: int
    required: false
    default: 0
author:
  - Bootwright contributors (@crmarques)
"""
EXAMPLES = r"""
- name: Read the installer's evidence endpoint once
  bootwright.core.managedos_installer_evidence:
    phase: probe
    work: '{{ managedos_install_anaconda_work }}'
    machine: '{{ bootwright_os_install_request.identity.object }}'
    address: '{{ bootwright_os_install_request.address }}'
    source: '{{ bootwright_os_install_request.private.url | ansible.builtin.urlsplit("hostname") }}'
    deadline: '{{ managedos_install_anaconda_wait.deadline }}'
    pause: 5
"""
RETURN = r"""
public_key:
  description: The collection key's public half, or empty.
  returned: prepare
  type: str
cause:
  description: A closed cause, empty when the key was made or the endpoint answered.
  returned: prepare and probe
  type: str
deadline:
  description: The wait's monotonic deadline on this host.
  returned: start
  type: float
remaining:
  description: The whole seconds of the wait still left.
  returned: start and probe
  type: int
state:
  description: C(running), C(stopped) or C(unanswered).
  returned: probe
  type: str
kind:
  description: C(refused) or C(traceback) for a stopped installer.
  returned: probe of a stopped installer
  type: str
report:
  description: The redacted report lines of a stopped installer.
  returned: probe of a stopped installer
  type: list
  elements: str
"""

import re

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import installer_evidence

WORK = re.compile(r"/var/lib/bootwright-hosted/[a-z0-9](?:[a-z0-9-]*[a-z0-9])?/machines/[a-z0-9](?:[a-z0-9-]*[a-z0-9])?/install")


def main():
    module = AnsibleModule(argument_spec={
        "phase": {"type": "str", "required": True, "choices": ["prepare", "start", "probe", "withdraw"]},
        "work": {"type": "str", "required": True},
        "machine": {"type": "str", "required": True},
        "address": {"type": "str", "required": False, "default": ""},
        "source": {"type": "str", "required": False, "default": ""},
        "seconds": {"type": "int", "required": False},
        "deadline": {"type": "float", "required": False},
        "pause": {"type": "int", "required": False, "default": 0},
    }, required_if=[("phase", "start", ["seconds"]), ("phase", "probe", ["deadline"])], supports_check_mode=False)
    params = module.params
    if not WORK.fullmatch(params["work"]):
        module.fail_json(msg="the work area is not an installation's own")
    if params["phase"] == "prepare":
        key, cause = installer_evidence.prepare(params["work"], params["machine"])
        module.exit_json(changed=bool(key), public_key=key, cause=cause)
    if params["phase"] == "start":
        try:
            module.exit_json(changed=False, **installer_evidence.start(params["seconds"]))
        except ValueError as error:
            module.fail_json(msg=str(error))
    if params["phase"] == "withdraw":
        try:
            gone = installer_evidence.withdraw(params["work"])
        except OSError:
            gone = False
        if not gone:
            module.fail_json(msg="the attempt's collection key could not be removed")
        module.exit_json(changed=True)
    result = installer_evidence.probe(params["work"], params["address"], params["machine"], params["deadline"], params["source"], params["pause"])
    result.setdefault("cause", "")
    module.exit_json(changed=False, **result)


if __name__ == "__main__":
    main()
