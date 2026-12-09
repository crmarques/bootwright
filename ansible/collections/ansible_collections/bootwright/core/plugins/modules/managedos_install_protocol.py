#!/usr/bin/python
"""Documentation entrypoint; the paired installation action owns execution."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_install_protocol
short_description: Publish one installation capability phase
version_added: "0.1.0"
description:
  - Runs only through the paired action on the controller, which owns the
    inherited result channel the invoking Bootwright process reads.
  - The frozen Go request and that channel own authorization and evidence.
extends_documentation_fragment:
  - bootwright.core.protocol.completion
  - bootwright.core.protocol.observed
  - bootwright.core.protocol.removed
options:
  phase:
    description:
      - The capability phase being published.
      - C(prepared) publishes, once the apply proves the installed marker and
        before it withdraws or powers off anything, that the machine holds
        this installation's marker; it names only that marker and waits until
        the runner has recorded it.
    type: str
    required: true
  reason:
    description:
      - The refusal a refused phase names to the runner before the run fails,
        which the runner reports as the installation's own diagnostic for its
        Machine. One of the target's pre-boot refusals C(hardware-mismatch),
        C(identity-mismatch) or C(machine-running), or C(media-changed-boot)
        for a boot image that no longer has the size and SHA-256 the
        operation froze.
      - C(foreign-installation) names a machine whose answered marker belongs
        to another installation. C(tpm-absent) names a missing positive TPM 2.0 proof.
      - C(firmware-setting-mismatch) names declared firmware settings a proof
        found different, and C(firmware-setting-not-applied) declared settings
        the firmware step did not apply.
      - C(ssh-policy-unavailable), C(ssh-policy-host-excluded),
        C(ssh-policy-fleet-excluded) and C(ssh-policy-generated-excluded)
        identify pre-effect SSH policy refusals.
      - C(fips-not-enabled) names an installed system that does not report
        the FIPS mode its installation enabled.
      - C(selinux-unproved) names an installed system whose SELinux is managed
        and that does not report enforcing the targeted policy after the
        apply converged what it could.
      - C(root-encryption-unproved) names an installed system that does not
        report its root filesystem on a TPM2-bound LUKS device although its
        installation encrypted the root disk.
      - C(registration-input) names an organization or activation key the
        registration worker refused as not one line of printable ASCII.
      - C(registration-foreign) names an installed system registered with a
        subscription consumer this installation did not create.
      - C(registration-refused) names a registration the subscription service
        refused with the organization and activation key.
      - C(registration-identity-collision) names another registered host the
        subscription service reports with the same hardware identity.
      - C(registration-unavailable) names a subscription service or
        registration tooling that did not answer, or did not complete the
        removal of the consumer this installation created.
      - C(registration-repositories) names subscription repository IDs the
        subscription service did not accept.
      - C(registration-trust) names a Satellite whose certificate the CA
        bundle its Entitlement declares does not verify.
      - C(installer-unfinished) names an installer that did not power the
        machine off within its budget; its detail is the last power state,
        C(on), C(other) or C(unread).
      - C(registration-trust-path) names an unsafe CA directory or CA file on
        the installed system; its detail is the worker's closed cause.
      - C(registration-unreachable) names an installed system a removal could
        not read through its identity channel or its pinned connection, so
        the registration its installation created was not removed. It is
        reached only for a Machine whose apply proved its install marker,
        which precedes registration.
      - C(update-release-unavailable), C(update-release-mismatch),
        C(update-release-drift), C(update-release-unoffered),
        C(update-no-repository), C(update-foreign), C(update-unavailable) and
        C(update-failed) name an update within or to the release the update
        or registration worker refused.
    type: str
    required: false
  detail:
    description:
      - Fixed text completing a refusal, never a value outside the closed
        character set the runner accepts. An update refusal names the
        version found, C(<found>@<repository>) or its closed cause.
    type: str
    required: false
  observation:
    description:
      - The bounded observation of published content.
      - Its C(treeIdentity) is the digest of the image the published tree was
        extracted from, empty or 64 lowercase hexadecimal characters, which the
        evidence carries unchanged.
    type: dict
    required: false
  marker:
    description:
      - The install marker read from the guest through the identity operation.
      - A completion's evidence carries it, and a prepared phase publishes it
        as the before-state its runner records.
    type: str
    required: false
  hostKey:
    description: The guest's SSH host public key, captured out of band.
    type: str
    required: false
  address:
    description: The address the installed guest answered on.
    type: str
    required: false
  retiredMedia:
    description: Bounded bare metal retirement answer when removal reads the BMC.
    type: str
  mediaOrigin:
    description: Origin of foreign media, never its path or credentials.
    type: str
  media:
    description: The image the management controller still presents, if any.
    type: str
    required: false
  power:
    description: The power state the management controller reported.
    type: str
    required: false
  reachable:
    description:
      - Whether the fleet account answered on the host key the machine
        reported. An observation proves this the same way an apply does.
    type: bool
    required: false
  fips:
    description:
      - Whether the installed system proved FIPS mode after its network
        converged.
    type: bool
    required: false
  selinux:
    description:
      - Whether the installed system of a Machine whose SELinux is managed
        proved enforcing the targeted policy with no disabling kernel argument.
    type: bool
    required: false
  tpm2:
    description: Whether the pinned guest reported a TPM 2.0 resource manager.
    type: bool
  cloudInit:
    description: Whether the pinned clone completed cloud-init under its realized instance identity.
    type: bool
  rootEncryption:
    description:
      - Whether the installed system proved its root filesystem on a crypt
        device whose LUKS backing device carries a clevis tpm2 slot, after its
        network converged.
    type: bool
    required: false
  rootWWN:
    description:
      - What the installed system's /etc/bootwright/root-wwn holds, the WWN
        a root disk declared by serial number reported to the installer's
        proof, or nothing when it reported none.
    type: str
    required: false
  rootWWNRead:
    description:
      - Whether that record was read over the pinned fleet connection.
    type: bool
    required: false
  registration:
    description:
      - The consumer UUID and the ownership state the registration worker
        read or a removal left, C(owned), C(pending), C(absent), C(foreign),
        C(unregistered) or C(retained); a consumer is named only for an owned,
        a pending or an unregistered registration.
    type: dict
    required: false
  os:
    description:
      - What an observation read of the installed system's release, C(id)
        and C(versionId) from C(ID) and C(VERSION_ID) of C(/etc/os-release)
        and C(kernel), the release of its running kernel; empty when the
        observation did not reach it.
    type: dict
    required: false
  update:
    description:
      - What the update within the release did or what an observation read,
        C(state) C(none), C(absent), C(pending), C(upgraded), C(complete) or
        C(foreign), with C(release), C(transaction), C(packages),
        C(rebooted) and C(kernel) set only for a record's states.
    type: dict
    required: false
  requires:
    description:
      - The proofs a completion requires, the frozen request's C(requires)
        block passed through unchanged, C(fips), C(registration),
        C(rootEncryption), C(rootWWN), C(selinux) and C(update), each a
        boolean Go derived. A completion without exactly these six booleans is
        refused.
    type: dict
    required: false
  observesRemoval:
    description:
      - Whether this observation is a removal's resolution, which proves a
        registration only when it unregisters.
    type: bool
    required: false
  unregisters:
    description:
      - Whether a removal reads and unregisters the installed system, so it
        proves the registration C(unregistered), C(absent) or C(retained); a
        removal that does not unregister proves none.
    type: bool
    required: false
  privateDelivery:
    description:
      - Whether the installation published its installer image beneath its
        private subtree. Such an image names the private URL in its
        Kickstart, so a completion proves it withdrawn rather than in place.
    type: bool
    required: false
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
# Invoked by bootwright.core.managedos_install_anaconda using its frozen request.
- name: Complete the qualified execution handoff
  bootwright.core.managedos_install_protocol:
    phase: loaded
"""

RETURN = r"""
extends_documentation_fragment: bootwright.core.protocol
"""
