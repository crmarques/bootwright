#!/usr/bin/python
"""Documentation entrypoint; the paired release fill action owns execution."""

from __future__ import annotations

DOCUMENTATION = r"""
module: infrastructureservices_mirror_release_protocol
short_description: Publish one release fill phase
version_added: "0.1.0"
description:
  - Runs only through the paired action on the controller, which owns the
    inherited result channel the invoking Bootwright process reads.
  - The frozen Go request and that channel own authorization and evidence.
extends_documentation_fragment:
  - bootwright.core.protocol.completion
  - bootwright.core.protocol.phase
  - bootwright.core.protocol.observed
options:
  reason:
    description:
      - The refusal a refused phase names to the runner before the run fails,
        which the runner reports as the fill's own diagnostic for its cluster.
        C(client-unreachable) for a client the mirror host could not read,
        C(client-digest-mismatch) for one whose SHA-256 is not the publisher's,
        C(release-unreachable) for a copy that failed, C(release-incomplete)
        for a mirror lacking the release or a component after the copy,
        C(release-digest-mismatch) for a release held at another digest than
        the pinned one, C(mirror-unreadable) for a mirror it could not read,
        C(skopeo-missing) for a host without a working skopeo, or, before any
        copy, C(signature-unreachable) for a release or signature source it
        could not read, C(signature-missing) for no signature of the release,
        C(signature-invalid) for signatures no declared signer verifies, and
        C(signature-identity) for signatures of a declared signer made for
        another release.
    type: str
    required: false
  release:
    description: The frozen request's release.
    type: dict
    required: false
  held:
    description: What the mirror holds, with the release digest, each component and how many it lacks.
    type: dict
    required: false
  signature:
    description: >-
      The signature the apply verified before the copy, with the verified
      manifest digest and the declared signer's name; an apply proves its
      postcondition only when it names the digest the mirror holds.
    type: dict
    required: false
  removed:
    description: Whether the completion releases the fill rather than proving presence.
    type: bool
    required: false
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
# Invoked by bootwright.core.infrastructureservices_mirror_release using its frozen request.
- name: Complete the qualified execution handoff
  bootwright.core.infrastructureservices_mirror_release_protocol:
    phase: loaded
"""

RETURN = r"""
extends_documentation_fragment: bootwright.core.protocol
"""
