#!/usr/bin/python
"""Documentation for the controller-local Ceph protocol action."""

from __future__ import annotations

DOCUMENTATION = r"""
module: ceph_cluster_protocol
short_description: Publish bounded core Ceph capability evidence
version_added: "0.1.0"
description:
  - Publishes the shared adapter handshake, progress and terminal evidence.
  - Runs on the controller and never exposes private provider output.
extends_documentation_fragment:
  - bootwright.core.protocol.ceph_completion
  - bootwright.core.protocol.detail
options:
  projection:
    description: Bounded ephemeral projection from the read-only cluster observation.
    type: dict
  phase:
    description: Shared protocol phase.
    type: str
    required: true
    choices:
      - loaded
      - group
      - refused
      - completed
  reason:
    description: Fixed refusal the block's caller names, published only in place of completion.
    type: str
    choices:
      - unsupported-release
      - image-pull
      - image-platform
      - image-profile
      - cephadm-payload-size
      - route-probe
      - device-identity
      - runtime-profile
      - not-ready
      - readiness-timeout
      - package-acquisition
      - package-resolution
      - package-signature
      - package-transaction
      - request
      - artifact
      - ownership
      - evidence
      - material
      - packages
      - package-source-moved
      - package-artifact
      - package-drift
      - package-journal
      - package-license
      - package-limit
      - package-timeout
      - package-platform
      - package-host
      - ceph-host-packages-busy
      - osd-window-open
      - preflight-failed
      - preflight-firewall
      - preflight-host
      - preflight-keys
      - preflight-repository
      - preflight-state
      - preflight-unsupported
      - foreign-cluster
      - native-command
      - native-timeout
      - native-output
      - unknown
      - transport
      - remote-refusal
      - remote-run-active
      - lease-unsafe
      - adapter-exception
      - cache-unproved
      - enrollment-budget
      - dashboard-identity
      - dashboard-tls-identity
      - monitoring-template-identity
      - dashboard-drift
      - dashboard-policy
      - dashboard-verify
      - pool-identity
      - pool-drift
      - client-quiescence-unqualified
      - native-option-undeclared
      - call-home-unqualified
      - call-home-drift
      - config-drift
      - creation-busy
      - partial-cluster
      - not-removed
      - cluster-unavailable
      - device
      - dashboard-manager
      - hostname-mismatch
      - time-unsynchronized
      - selinux-not-enforcing
      - foreign-client
      - foreign-pool
      - foreign-profile
      - foreign-rule
      - crush-capacity
      - pg-budget
      - foreign-rbd-image
      - rbd-image-identity
      - foreign-filesystem
      - filesystem-identity
      - filesystem-multiple-disabled
      - foreign-subvolume-group
      - mds-coverage
      - foreign-subvolume
      - subvolume-identity
      - foreign-image
      - nfs-module-disabled
      - nfs-pool-foreign
      - object-realm-foreign
      - object-zone-pools
      - object-endpoint-certificate
      - object-auth-credential
      - object-auth-config
      - object-user-foreign
      - object-user-identity
      - object-bucket-foreign
      - object-bucket-identity
      - object-bucket-s3
      - nfs-export-foreign
      - nfs-export-apply
      - nfs-export-path-escape
      - nfs-export-realm-default
      - ingress-firewall
      - listener-firewall
      - service-credential-foreign
      - monitoring-login-unsupported
      - ssh-policy-host-excluded
      - ssh-policy-unavailable
      - tunnel-host-key-excluded
      - tunnel-identity-excluded
      - tunnel-algorithms-excluded
      - fips-policy
      - fips-not-enabled
      - cephx-policy
      - nvmeof-native
      - nvmeof-identity
      - nvmeof-foreign
      - nvmeof-budget
      - sso-unverified
      - sign-on-access-unproved
      - sign-on-access-deployment-unproved
      - sign-on-provider-unreachable
      - sign-on-unprotected
      - sign-on-unenforced
      - sign-on-foreign
      - sign-on-suspend-unproved
      - sign-on-suspension-drift
      - stretch-intent
      - stretch-interrupted
      - stretch-location
      - stretch-weight
      - stretch-rule
      - stretch-foreign
      - stretch-pools
      - stretch-drift
      - tiebreaker-foreign
      - tiebreaker-unreachable
      - managers-running
      - device-not-empty
      - foreign-osd
      - osd-partial
      - osd-clear-failed
      - osd-clear-unproved
      - osd-orphan-booted
      - osd-orphan-unproved
      - osd-class-drift
      - kept-foreign-client
      - kept-user-data
      - kept-unread
      - kept-no-store
      - registry-busy
      - device-serial-absent
      - device-serial-ambiguous
      - device-serial-mismatch
      - device-alias
      - device-root
  group:
    description: Frozen progress group identifier.
    type: str
  status:
    description: Progress group status.
    type: str
    choices:
      - running
      - ok
      - failed
      - skipped
  evidence:
    description: Closed non-sensitive evidence record.
    type: dict
  pending:
    description: The checks that kept a read-only observation from ready, reported as warnings only.
    type: list
    elements: str
    default: []
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Complete the qualified execution handoff
  bootwright.core.ceph_cluster_protocol:
    phase: loaded
"""

RETURN = r"""
changed:
  description: Always false; publication itself changes no native state.
  type: bool
  returned: always
"""
