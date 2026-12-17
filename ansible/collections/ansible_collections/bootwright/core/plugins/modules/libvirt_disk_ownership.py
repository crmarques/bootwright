#!/usr/bin/python
"""Prove or converge the image files of a libvirt Machine or provider."""

from __future__ import annotations

DOCUMENTATION = r"""
module: libvirt_disk_ownership
short_description: Prove, publish or retire storage of a virtual Machine or provider
description:
  - Verify the frozen identity and original apply before using a storage path.
  - Serialize storage publication and retirement on the provider host.
options:
  request:
    description: The frozen libvirt Machine or provider host request.
    type: dict
    required: true
  creator:
    description: The engine's original apply operation.
    type: str
    required: true
  state:
    description: The disk operation to perform.
    type: str
    required: true
    choices:
      - proved
      - present
      - absent
      - empty
      - media
      - media_absent
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Prove the Machine disk paths before using them
  bootwright.core.libvirt_disk_ownership:
    request: '{{ bootwright_substrate_machine_request }}'
    creator: '{{ bootwright_substrate_machine_values.creator }}'
    state: proved
"""

RETURN = r"""
held:
  description: Whether the apply holds its storage directory or its pending publication.
  type: bool
  returned: when O(state=proved) or O(state=empty)
published:
  description: Whether the marked pool directory has been published.
  type: bool
  returned: when proving a provider pool
media:
  description: The pool files named for the domain, proved unused by any other domain, or removed with O(state=media_absent).
  type: list
  elements: str
  returned: when O(state=media) or O(state=media_absent)
disks:
  description: The proved image file names under the held directory.
  type: list
  elements: str
  returned: when O(state=proved)
"""

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, libvirt_disks, libvirt_pool_directory, substrate_libvirt


def main():
    module = AnsibleModule(argument_spec={
        "request": {"type": "dict", "required": True},
        "creator": {"type": "str", "required": True},
        "state": {"type": "str", "required": True, "choices": ["proved", "present", "absent", "empty", "media", "media_absent"]},
    }, supports_check_mode=True)
    request, creator, state = (module.params[key] for key in ("request", "creator", "state"))
    if module.check_mode and state not in ("proved", "empty", "media"):
        module.fail_json(msg="check mode permits only proving libvirt disk ownership")
    try:
        if request["version"] == "substrate-host-libvirt-v1":
            result = libvirt_pool_directory.run(request, creator, state)
        elif request["version"] == "machine-libvirt-v1" and state in ("media", "media_absent"):
            # MACHINES-75: the domain's media files in the pool leave with it.
            media = substrate_libvirt.domain_media(substrate_libvirt.inventory_runner(), request, remove=state == "media_absent")
            result = {"changed": state == "media_absent" and bool(media), "media": media}
        elif request["version"] == "machine-libvirt-v1" and state == "proved":
            result = libvirt_disks.run(request, creator, state)
        elif request["version"] == "machine-libvirt-v1" and state in ("present", "absent"):
            def proved_unused():
                return substrate_libvirt.unused_images(substrate_libvirt.inventory_runner(), request, retiring=state == "absent")

            result = libvirt_disks.run(request, creator, state, verify_retirement=proved_unused, verify_staging=proved_unused)
        else:
            raise libvirt_disks.Refused("unknown libvirt storage request or state")
    except (libvirt_disks.Refused, host_lock.Busy) as error:
        module.fail_json(msg=str(error))
        return
    except (host_lock.Unsafe, KeyError, OSError, TypeError, ValueError):
        module.fail_json(msg="the libvirt storage directory or disk owner could not be proved")
        return
    module.exit_json(**result)


if __name__ == "__main__":
    main()
