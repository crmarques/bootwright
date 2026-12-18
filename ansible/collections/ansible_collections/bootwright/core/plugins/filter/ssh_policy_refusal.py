"""Name why the placement host SSH policy did not admit an installation's keys.

The bound key check fails with Bootwright's own words: an excluded key names
its reference and its type, and an unreadable policy names what could not be
read. The message carries that text only when it is exactly one the check
raises (OS-72), so nothing the module did not write reaches the operator.
"""

from __future__ import annotations

DOCUMENTATION = r"""
name: ssh_policy_refusal
short_description: Name why the placement host SSH policy did not admit the bound keys
version_added: "0.1.0"
description:
  - Reads the result that bootwright.core.ssh_key_policy registered for a failed check.
  - Adds the module's message only when it is one of the check's own refusal texts.
options:
  _input:
    description: The result the bound key check registered.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Refuse installation before publication or boot
  ansible.builtin.fail:
    msg: '{{ managedos_install_anaconda_ssh_policy | bootwright.core.ssh_policy_refusal }}'
"""

RETURN = r"""
_value:
  description: The operator message.
  type: str
"""

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.module_utils.ssh_key_policy import operator_text

LEAD = "the placement host SSH policy did not admit this installation's bound keys, so nothing was published or booted"


def ssh_policy_refusal(result):
    """The operator message for a failed bound key check."""
    if not isinstance(result, dict):
        raise AnsibleFilterError("ssh_policy_refusal: the input is not a registered result")
    text = operator_text(result.get("msg"))
    return LEAD + ": " + text if text else LEAD


class FilterModule:
    """The filters this collection offers its roles."""

    def filters(self):
        return {"ssh_policy_refusal": ssh_policy_refusal}
