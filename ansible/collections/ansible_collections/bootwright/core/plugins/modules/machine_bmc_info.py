#!/usr/bin/python
"""Documentation for the paired controller action."""

from __future__ import annotations

DOCUMENTATION = r"""
module: machine_bmc_info
short_description: Read bounded Redfish endpoint diagnostics
version_added: "0.1.0"
description:
  - Reads the system and available media, manager and drive status over verified TLS.
extends_documentation_fragment:
  - bootwright.core.protocol.completion
  - bootwright.core.protocol.phase
options:
  endpoint:
    description: ComputerSystem HTTPS URL.
    type: str
  user:
    description: Controller login.
    type: str
  password:
    description: Controller password.
    type: str
  verification:
    description: Full verification or leaf certificate pinning.
    type: str
  ca_data:
    description: Trust bundle or leaf certificate.
    type: str
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Begin the diagnostic read
  bootwright.core.machine_bmc_info:
    phase: loaded
"""

RETURN = r"""
extends_documentation_fragment: bootwright.core.protocol
"""
