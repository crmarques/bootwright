"""Name why an Anaconda installer stopped, from its redacted evidence report.

The evidence module redacts the refusal line or the traceback's exception
line before it returns it (OS-77). This filter keeps that cause printable,
bounded and redacted again, so the stopped record carries it as the step's
cause and nothing else the module returned.
"""

from __future__ import annotations

DOCUMENTATION = r"""
name: installer_failure
short_description: Name why an Anaconda installer stopped
version_added: "0.1.0"
description:
  - Reads the result that bootwright.core.managedos_installer_evidence registered for a stopped installer.
  - Returns the lead text and the redacted cause the module named.
options:
  _input:
    description: The result the evidence probe registered.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Stop at an installer that stopped
  ansible.builtin.fail:
    msg: '{{ managedos_install_anaconda_evidence | bootwright.core.installer_failure }}'
"""

RETURN = r"""
_value:
  description: The operator message.
  type: str
"""

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.module_utils.installer_evidence import MAX_CAUSE, redact

LEAD = "the installer stopped"


def installer_failure(result):
    """The operator message for a stopped installer."""
    if not isinstance(result, dict):
        raise AnsibleFilterError("installer_failure: the input is not a registered result")
    cause = result.get("cause") if result.get("state") == "stopped" else ""
    cause = redact(" ".join(cause.split()))[:MAX_CAUSE] if isinstance(cause, str) else ""
    return LEAD + ": " + cause if cause else LEAD


class FilterModule:
    """The filters this collection offers its roles."""

    def filters(self):
        return {"installer_failure": installer_failure}
