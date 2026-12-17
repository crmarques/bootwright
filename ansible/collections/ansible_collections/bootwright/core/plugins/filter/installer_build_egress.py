"""Give the installer build the proxy credentials only in its process environment."""

from __future__ import annotations

from urllib.parse import quote, urlsplit, urlunsplit

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_config import bound

DOCUMENTATION = r"""
name: installer_build_egress
short_description: Bind installation proxy credentials into the build environment
version_added: "0.1.0"
description:
  - Copies the frozen build egress and, when the installation proxy asks for a
    credential, percent encodes the bound username and password into each
    proxy URL of the copy.
  - The result belongs to a task that never logs its environment.
  - Errors never include a path or secret material.
options:
  _input:
    description: The frozen build egress, with bare proxy endpoints.
    type: dict
    required: true
  proxy:
    description: The frozen installation proxy selection.
    type: dict
    required: false
  material:
    description: The bound material, each file by its controller path.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Run the installer with the proxy credential
  ansible.builtin.command: openshift-install agent create image
  environment: '{{ egress | bootwright.core.installer_build_egress(proxy, material) }}'
  no_log: true
"""

RETURN = r"""
_value:
  description: The build environment.
  type: dict
"""

URLS = ("HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy")


def installer_build_egress(egress, proxy, material):
    """The build egress, with the proxy credential in each proxy URL when the proxy asks for one."""
    if not isinstance(egress, dict) or not isinstance(material, dict):
        raise AnsibleFilterError("installer_build_egress: the build egress or its material is malformed")
    if not proxy or not proxy.get("credentialsRef"):
        return egress
    userinfo = quote(bound(material, "proxyUsername"), safe="") + ":" + quote(bound(material, "proxyPassword"), safe="") + "@"
    result = dict(egress)
    try:
        for name in URLS:
            if name in result:
                parsed = urlsplit(result[name])
                if not parsed.hostname or parsed.username is not None:
                    raise ValueError()
                result[name] = urlunsplit((parsed.scheme, userinfo + parsed.netloc, parsed.path, parsed.query, parsed.fragment))
    except (TypeError, ValueError):
        raise AnsibleFilterError("installer_build_egress: the installation proxy credential could not be bound") from None
    return result


class FilterModule:
    """Private installer build filters."""

    def filters(self):
        return {"installer_build_egress": installer_build_egress}
