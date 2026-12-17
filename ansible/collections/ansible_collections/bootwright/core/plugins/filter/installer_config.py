"""Compose the install configuration from the frozen document and the bound material."""

from __future__ import annotations

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_proxy_credentials import installer_proxy_credentials
from ansible_collections.bootwright.core.plugins.filter.registry_pull_secret import merge_registry_credentials
from ansible_collections.bootwright.core.plugins.filter.to_installer_yaml import to_installer_yaml

DOCUMENTATION = r"""
name: installer_config
short_description: Write the install configuration with its bound material
version_added: "0.1.0"
description:
  - Takes the install configuration the media request froze and substitutes the
    pull secret, merged with the selected mirror credential, the cluster key,
    the selected additional trust bundles and the proxy credentials, read from
    the controller files the runner bound for this build.
  - For a vSphere cluster it binds the cluster's vCenter login into each
    entry of platform.vsphere.vcenters.
  - Each trust bundle is bound as trustBundle<index>, in the order the cluster
    selects them, and each is trimmed, because the installer refuses a bundle
    that holds anything after its last certificate, a blank line included.
  - It returns the document as the installer's YAML, every string quoted.
  - Errors never include a path or secret material.
options:
  _input:
    description: The frozen media request.
    type: dict
    required: true
  material:
    description: The bound material, each file by its controller path.
    type: dict
    required: true
  values:
    description: Public installer values, including the SSH public key.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Write the install configuration with its bound material
  bootwright.core.private_file:
    content: '{{ bootwright_cluster_media_request | bootwright.core.installer_config(bootwright_cluster_media_material, bootwright_cluster_media_values) }}'
    path: '{{ work }}/install-config.yaml'
  no_log: true
  diff: false
"""

RETURN = r"""
_value:
  description: The install configuration as installer YAML.
  type: str
"""


def bound(material, key):
    """One bound file's text as it is, or the empty text when the runner bound no such file."""
    if key not in material:
        return ""
    try:
        with open(material[key], "rb") as handle:
            return handle.read().decode("utf-8", "surrogateescape")
    except (OSError, TypeError, ValueError):
        raise AnsibleFilterError("installer_config: a bound material file could not be read") from None


def registry_bindings(request, material):
    """The mirror credential, then each declared registry credential, with the material bound to each."""
    bindings = []
    mirror = request.get("registryMirror") or {}
    if mirror.get("credentialsRef"):
        mirror_credential = bound(material, "mirrorUsername") if "mirrorUsername" in material else bound(material, "mirrorAuth")
        bindings.append((mirror, mirror_credential, bound(material, "mirrorPassword")))
    for index, credential in enumerate(request.get("registryCredentials") or []):
        prefix = "registryCredential%d" % index
        first = prefix + ("Username" if credential.get("credentialsType") == "usernamePassword" else "Auth")
        if first not in material:
            raise AnsibleFilterError("installer_config: a selected registry credential is not bound")
        bindings.append((credential, bound(material, first), bound(material, prefix + "Password")))
    return bindings


def vsphere_login(config, request, material):
    """The vSphere platform with the cluster's vCenter login bound into each vCenter entry."""
    if not (request.get("vsphereLogin") or {}).get("credentialsRef"):
        return config
    user, password = bound(material, "vCenterUsername"), bound(material, "vCenterPassword")
    platform = dict(config.get("platform") or {})
    vsphere = dict(platform.get("vsphere") or {})
    if not user or not password or not vsphere.get("vcenters"):
        raise AnsibleFilterError("installer_config: the vCenter login or the vSphere platform is not bound")
    vsphere["vcenters"] = [dict(center, user=user, password=password) for center in vsphere["vcenters"]]
    platform["vsphere"] = vsphere
    config["platform"] = platform
    return config


def installer_config(request, material, values):
    """The frozen install configuration with every bound value substituted."""
    if (not isinstance(request, dict) or not isinstance(material, dict) or "pullSecret" not in material
            or not isinstance(values, dict) or not isinstance(values.get("sshKey"), str)):
        raise AnsibleFilterError("installer_config: the media request or its material is malformed")
    config = dict(request["installConfig"])
    config["pullSecret"] = merge_registry_credentials(bound(material, "pullSecret").strip(), registry_bindings(request, material))
    config["sshKey"] = values["sshKey"]
    bundles = ["trustBundle%d" % index for index in range(len(request.get("trustBundleRefs") or []))]
    if not set(bundles) <= set(material):
        raise AnsibleFilterError("installer_config: a selected trust bundle is not bound")
    if bundles:
        config["additionalTrustBundle"] = "\n".join(bound(material, key).strip() for key in bundles)
    config = installer_proxy_credentials(config, request.get("installProxy") or {},
                                         bound(material, "proxyUsername"), bound(material, "proxyPassword"))
    config = vsphere_login(config, request, material)
    return to_installer_yaml(config)


class FilterModule:
    """The install configuration writer used only by the media build."""

    def filters(self):
        return {"installer_config": installer_config}
