"""The digest of what a container unit runs from, for the label its unit carries.

A role renders the unit definition and measures each file the unit runs from
with ansible.builtin.stat and SHA-256 checksums; this filter combines them by
unit_content's one rule, which the inspection that proves the running content
also reads.
"""

from __future__ import annotations

DOCUMENTATION = r"""
name: run_content_digest
short_description: Name a container unit's content by one SHA-256
version_added: "0.1.0"
description:
  - Combines a rendered unit definition, without its content label line, with
    the SHA-256 of each file the unit runs from, by path.
  - Refuses a file that is not a regular file or carries no SHA-256 checksum,
    so no file the daemon reads falls out of the digest, naming the file and
    the exit of removing it and applying again.
options:
  _input:
    description: The rendered unit definition.
    type: str
    required: true
  files:
    description: The results of an ansible.builtin.stat loop over the files the
      unit runs from besides itself, with checksum_algorithm sha256.
    type: list
    elements: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Name the content the service runs from
  ansible.builtin.set_fact:
    content: "{{ lookup('ansible.builtin.template', 'unit.container.j2') | bootwright.core.run_content_digest(measured.results) }}"
"""

RETURN = r"""
_value:
  description: The SHA-256 in lowercase hexadecimal.
  type: str
"""

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.module_utils.unit_content import content_digest


def run_content_digest(unit_text, files):
    """The content digest of a unit and the measured files it runs from."""
    if not isinstance(unit_text, str) or not isinstance(files, list):
        raise AnsibleFilterError("run_content_digest: the input is not a unit and a list of measured files")
    digests = {}
    for result in files:
        stat = result.get("stat") if isinstance(result, dict) else None
        path = result.get("item") if isinstance(result, dict) else None
        if not isinstance(stat, dict) or not stat.get("isreg") or not isinstance(stat.get("checksum"), str):
            raise AnsibleFilterError(
                "the service runs from %s, which is not a regular file; remove whatever is at that path and run "
                "bootwright apply again, which publishes it" % (path,))
        if path in digests:
            raise AnsibleFilterError("run_content_digest: %s is measured twice" % (path,))
        digests[path] = stat["checksum"]
    try:
        return content_digest(unit_text, digests)
    except ValueError as failure:
        raise AnsibleFilterError("run_content_digest: a measured file has an invalid %s" % failure) from None


class FilterModule:
    """The filters this collection offers its roles."""

    def filters(self):
        return {"run_content_digest": run_content_digest}
