"""The Ceph distribution Bootwright installs, as the host package transaction names it.

The Python side of internal/providers/ceph_distribution.go: Go owns the repository URL and the
Call Home endpoint and sends them in the request; this module owns the names the host spells.
"""

from __future__ import annotations

REPOSITORY = "ibm-storage-ceph"
REPOSITORY_ROLES = frozenset({REPOSITORY})
LICENCE_PACKAGE = "ibm-storage-ceph-license"
