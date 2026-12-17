#!/usr/bin/python
"""Run one machine port entry point against an owned libvirt domain."""

from __future__ import annotations

DOCUMENTATION = r"""
module: libvirt_machine_port
short_description: Run one machine port entry point of a libvirt domain
version_added: "0.1.0"
description:
  - Proves the owner mark, UUID, disks and CD-ROM of the domain that the
    pinned serial names before any effect, then reads or changes its power or
    its media with virsh.
  - Media is a file of the provider's media pool, named for the domain and
    the media identity; an insert copies the image there and a removal
    deletes it.
options:
  operation:
    description: The machine port entry point.
    type: str
    required: true
    choices: [pre_boot, state_read, media_insert, media_eject, boot_media, boot_disk, power]
  endpoint:
    description: The port target, libvirt:<domain>.
    type: str
    required: true
  connection:
    description: The path of the lent file that holds the hypervisor's connection URI.
    type: path
    required: true
  pinned_uuid_base64:
    description: The domain UUID the allocation recorded.
    type: str
    required: true
  pinned_serial_base64:
    description: The frozen domain request and the operation that created the domain.
    type: str
    required: true
  media_identity:
    description: The identity the inserted media is named by.
    type: str
    default: ""
  media:
    description: Whether a state read also reports the media.
    type: bool
    default: true
  image_path:
    description: The image an insert copies into the media pool.
    type: path
  power:
    description: The power state a power operation brings the domain to.
    type: str
    choices: ["on", "off"]
  force:
    description: Stop the domain without a guest shutdown.
    type: bool
    default: false
  power_on:
    description: Whether a disk boot starts the domain.
    type: bool
    default: false
  require_tpm:
    description: Refuse a domain without a TPM.
    type: bool
    default: false
  expected:
    description: The MAC addresses the domain must present.
    type: list
    elements: str
    default: []
  firmware:
    description: Refused when not empty; a libvirt domain has no firmware settings to apply.
    type: dict
    default: {}
  root_disk:
    description: Refused when not empty; a libvirt domain has no physical root drive.
    type: dict
    default: {}
  root_volume:
    description: Refused when not empty; a libvirt domain has no physical root volume.
    type: dict
    default: {}
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Read the domain's power and media
  bootwright.core.libvirt_machine_port:
    operation: state_read
    endpoint: libvirt:bootwright-lab-guest
    connection: '{{ port.user }}'
    pinned_uuid_base64: '{{ port.pinned_uuid_base64 }}'
    pinned_serial_base64: '{{ port.pinned_serial_base64 }}'
"""

RETURN = r"""
power:
  description: On or Off.
  returned: state_read, pre_boot, boot_media, boot_disk and power
  type: str
media:
  description: The pool file the CD-ROM holds, or empty.
  returned: state_read, media_insert and media_eject
  type: str
media_state:
  description: none, own or foreign.
  returned: state_read, media_insert and media_eject
  type: str
refusal:
  description: A named port refusal, such as machine-running.
  returned: when a port proof refuses by name
  type: str
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import libvirt_machine_port as port
from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import command_runner


def run(params, runner):
    request, creator = port.target(params["endpoint"], params["pinned_uuid_base64"], params["pinned_serial_base64"], params["connection"])
    operation = params["operation"]
    if operation == "pre_boot":
        return port.pre_boot(runner, request, creator, params["require_tpm"], params["expected"], params["firmware"],
                             params["root_disk"], params["root_volume"])
    if operation == "state_read":
        return port.state_read(runner, request, creator, params["media_identity"], params["media"])
    if operation == "media_insert":
        return port.media_insert(runner, request, creator, params["image_path"] or "", params["media_identity"])
    if operation == "media_eject":
        return port.media_eject(runner, request, creator, params["media_identity"])
    if operation == "boot_media":
        return port.boot_media(runner, request, creator)
    if operation == "boot_disk":
        return port.boot_disk(runner, request, creator, params["power_on"])
    return port.power(runner, request, creator, params["power"], params["force"])


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True,
                          "choices": ["pre_boot", "state_read", "media_insert", "media_eject", "boot_media", "boot_disk", "power"]},
            "endpoint": {"type": "str", "required": True},
            "connection": {"type": "path", "required": True},
            "pinned_uuid_base64": {"type": "str", "required": True},
            "pinned_serial_base64": {"type": "str", "required": True},
            "media_identity": {"type": "str", "default": ""},
            "media": {"type": "bool", "default": True},
            "image_path": {"type": "path"},
            "power": {"type": "str", "choices": ["on", "off"]},
            "force": {"type": "bool", "default": False},
            "power_on": {"type": "bool", "default": False},
            "require_tpm": {"type": "bool", "default": False},
            "expected": {"type": "list", "elements": "str", "default": []},
            "firmware": {"type": "dict", "default": {}},
            "root_disk": {"type": "dict", "default": {}},
            "root_volume": {"type": "dict", "default": {}},
        },
        required_if=[("operation", "power", ("power",)), ("operation", "media_insert", ("image_path",))],
        supports_check_mode=False,
    )
    try:
        result = run(module.params, command_runner())
    except port.PortRefused as refusal:
        module.fail_json(msg=str(refusal), refusal=refusal.code)
        return
    except (port.Refused, OSError, ValueError, KeyError) as failure:
        module.fail_json(msg=str(failure) if isinstance(failure, port.Refused) else
                         "the libvirt machine port failed: %s" % type(failure).__name__)
        return
    module.exit_json(changed=params_change(module.params["operation"]), **result)


def params_change(operation):
    return operation in ("media_insert", "media_eject", "boot_media", "boot_disk", "power")


if __name__ == "__main__":
    main()
