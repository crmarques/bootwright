"""Write the oc the agent image build finds on its search path.

The script is the source of the containercluster_oc_route module, which uses
the standard library alone, followed by the call that runs it with the client
the controller stage published for the release and the frozen install
configuration's imageDigestSources, written as Python literals.
"""

from __future__ import annotations

DOCUMENTATION = r"""
name: oc_route_wrapper
short_description: Write the oc wrapper that reads releases from the mirrors only
version_added: "0.1.0"
description:
  - Returns an executable Python script that runs the published oc by its
    path, drops every C(--insecure) spelling and C(--icsp-file), ends every
    call with C(--insecure=false), reads a mapped source's image from each
    mirror in order, from the source last only when no matching entry says
    NeverContactSource, and refuses an unknown call that names a mapped
    source.
  - Errors never include a path.
options:
  _input:
    description: The frozen media request.
    type: dict
    required: true
  client:
    description: The path of the oc the controller stage published for the release.
    type: str
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Write the client wrapper the installer finds as oc
  ansible.builtin.copy:
    content: '{{ bootwright_cluster_media_request | bootwright.core.oc_route_wrapper(bootwright_cluster_media_material.oc) }}'
    dest: '{{ containercluster_media_agent_wrapper }}/oc'
    mode: '0700'
"""

RETURN = r"""
_value:
  description: The wrapper script.
  type: str
"""

import inspect

from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.module_utils import containercluster_oc_route


def oc_route_wrapper(request, client):
    """The wrapper script for one media request and its published client."""
    if not isinstance(request, dict) or not isinstance(request.get("installConfig"), dict):
        raise AnsibleFilterError("oc_route_wrapper: the media request has no install configuration")
    if not isinstance(client, str) or not client.startswith("/"):
        raise AnsibleFilterError("oc_route_wrapper: the client is not an absolute path")
    sources = request["installConfig"].get("imageDigestSources") or []
    try:
        rows = containercluster_oc_route.routes(sources)
    except containercluster_oc_route.Refusal as refusal:
        raise AnsibleFilterError("oc_route_wrapper: " + str(refusal)) from None
    table = [{"source": source, "mirrors": list(mirrors), "sourcePolicy": containercluster_oc_route.NEVER if never else "AllowContactSource"}
             for source, mirrors, never in rows]
    return ("#!/usr/bin/python3 -I\n" + inspect.getsource(containercluster_oc_route)
            + "\n\nraise SystemExit(main(" + repr(str(client)) + ", " + repr(table) + ", sys.argv[1:]))\n")


class FilterModule:
    """The oc wrapper writer used only by the media build."""

    def filters(self):
        return {"oc_route_wrapper": oc_route_wrapper}
