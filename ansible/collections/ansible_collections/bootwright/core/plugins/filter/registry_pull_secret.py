"""Merge explicitly selected registry credentials without replacing existing auth."""

from __future__ import annotations

import base64
import json

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

DOCUMENTATION = r"""
name: registry_pull_secret
short_description: Merge the selected mirror credential into the install pull secret
version_added: "0.1.0"
description:
  - Adds exactly one host credential, refusing an existing different entry.
  - Errors never include the secret material.
options:
  _input:
    description: The original Docker configuration JSON.
    type: str
    required: true
  mirror:
    description: The frozen mirror host and credential type.
    type: dict
    required: true
  credential:
    description: The bound Docker configuration JSON or username.
    type: str
    default: ''
  password:
    description: The bound password for usernamePassword credentials.
    type: str
    default: ''
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
# The merged secret reaches the target only inside the pipelined module
# arguments, as standard input of a fixed executable, never as a transferred
# file, and each lent file is read only where it is consumed.
- name: Write the merged pull secret privately on the target
  ansible.builtin.command:
    argv:
      - /usr/bin/install
      - --mode=0600
      - /dev/stdin
      - "{{ work }}/pull-secret.json"
    stdin: >-
      {{ lookup('ansible.builtin.file', material.pullSecret, rstrip=false)
         | bootwright.core.registry_pull_secret(
             mirror,
             lookup('ansible.builtin.file', material.mirrorUsername, rstrip=false),
             lookup('ansible.builtin.file', material.mirrorPassword, rstrip=false)) }}
    stdin_add_newline: false
  changed_when: true
  no_log: true
  diff: false
"""

RETURN = r"""
_value:
  description: The merged Docker configuration JSON.
  type: str
"""


def credential_entry(binding, credential, password):
    """The one auths entry a frozen binding and its bound material describe."""
    host = binding["host"]
    if binding["credentialsType"] == "usernamePassword":
        return host, {"auth": base64.b64encode((credential + ":" + password).encode("utf-8")).decode("ascii")}
    if binding["credentialsType"] == "dockerConfigJson":
        entry = json.loads(credential)["auths"][host]
        if not isinstance(entry, dict) or not entry:
            raise ValueError()
        return host, entry
    raise ValueError()


def merge_registry_credentials(original, bindings):
    """Keep every existing field and admit only an identical existing credential, in binding order."""
    if not bindings:
        return original
    try:
        config = json.loads(original)
        if not isinstance(config, dict) or not isinstance(config.get("auths"), dict):
            raise ValueError()
        for binding, credential, password in bindings:
            host, entry = credential_entry(binding, credential, password)
            if host in config["auths"] and config["auths"][host] != entry:
                raise AnsibleFilterError("registry pull secret conflicts with a selected registry credential")
            config["auths"][host] = entry
        return canonical(config).decode("ascii")
    except (KeyError, TypeError, ValueError):
        raise AnsibleFilterError("registry pull secret or a selected registry credential is invalid") from None


def registry_pull_secret(original, mirror, credential="", password=""):
    """Merge the selected mirror credential, or return the secret as it is when the mirror has none."""
    if not mirror or not mirror.get("credentialsRef"):
        return original
    return merge_registry_credentials(original, [(mirror, credential, password)])


class FilterModule:
    """The mirror credential merge used only by the media writer."""

    def filters(self):
        return {"registry_pull_secret": registry_pull_secret}
