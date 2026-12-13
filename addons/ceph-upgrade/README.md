# ceph-upgrade

This add-on moves a Ceph cluster to one release. One binding is one hop:
one upgrade from the running release to the next one. Hops of one cluster
are ordered with `dependsOn.sameTargetRefs`.

## What it does

The planner checks the [ordered route](../../specs/gitops/versions.md).
It resolves both images to immutable references and skips the verified
prefix for this cluster. A later release never restarts an earlier hop.

1. The observer checks FSID, upgrade status, daemon digests and package
   versions. An unreadable state stops the operation. A paused or conflicting
   upgrade requires operator inspection.
2. On every host the vendor preflight playbook moves only the two declared
   Ceph packages to the target. A retry can finish a partially upgraded set.
3. The admin host checks the FSID and active upgrade again. It starts a
   transition only from the expected source and waits for an existing
   matching upgrade. Recheck every host and daemon before recording success.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `from` | values | object | yes | Bootwright | Installed `daemonImage` and `hostPackageVersion`. |
| `to` | values | object | yes | Bootwright | Target `daemonImage` and `hostPackageVersion`. |

Declare image names relative to the cluster image source. Execution requires
verified full repository digests for both releases. The two packages
`cephadm` and `ceph-common` move together.

The runner supplies the FSID, package repository, `allDaemons` and
`imageDaemons`. The first list covers the full inventory. The second lists
daemons sharing the Ceph image. A new, missing or repeated daemon blocks
the transition. The runner must verify the
host set and compare the roster against its records and current service
inventory before invoking a hop.

## What it delivers

No capability and no outputs. When the step is done, every daemon sharing the
Ceph release image runs `to.daemonImage`, and every Ceph host has the packages at
`to.hostPackageVersion`.

## What a removal leaves behind

Everything. A hop has no undo: cephadm does not go back to an older
release. The cluster keeps the release of the hop, and the hosts keep
their packages and the repository file that the vendor's playbook wrote.
Retiring the binding preserves its completion evidence.

## Qualification required

The example release pairs are illustrative. Verify the actual IBM release
matrix, trusted repository and registry access, and availability of the
vendor preflight playbook and collections on all hosts before use. Test
the exact RPM selection in an isolated environment, including a failed
host and an interrupted attempt. The six-hour step budget covers package
and daemon work.

Confirm the installed cephadm version exposes the expected JSON fields for
`ceph orch upgrade status` and `ceph orch ps --refresh`. Check that each
daemon using the Ceph image is covered and reports the selected repository
digest. An unsupported inventory or image alias requires inspection.
Exercise a paused operation, manager restart, a foreign FSID, a replacement
cluster and the second application of a completed multi-hop upgrade.
