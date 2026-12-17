# A cleaned Ceph host holds FSID files again

Symptom: destroy stops on a host that runs no manager, and the absence read
after `cephadm rm-cluster` still finds part of the FSID. A second destroy
passes.

Cause: a manager elsewhere still runs. Its serve loop refreshes every host at
least once a minute, even paused. In `root` mode it runs
`/var/lib/ceph/<fsid>/cephadm.<sha256>` and rewrites a missing binary with
`mkdir -p` and staging under `/tmp/cephadm-<fsid>`. Its SSH connection is
kept per host and survives removal of the cluster key line, because public-key
authentication happens at connect time. Unpaused, it also redeploys a placed
daemon that vanished.

A host that runs a manager stops it during its own `rm-cluster`, which is why
only the manager-less hosts fail. A longer wait or a per-host retry does not
help. [CEPH-66](../../specs/base/ceph.md#removal) disables the cephadm module
and the retirement step stops and disables every manager unit of the FSID
before any host is cleaned
([`retire.py`](../../ansible/collections/ansible_collections/bootwright/core/playbooks/storage/retire.py),
[`ceph_native_stretch.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_stretch.py)).

Further limits of a successful `rm-cluster`:

- It takes an FSID file lock, but also removes shared host files (target,
  logrotate, authentication) when it sees the last cluster. Read baselines of
  shared files before the first native call, not only before bootstrap.
- Even `cephadm ls` creates the log directory and logrotate file, so an
  inventory read is not proof that nothing changed.
- Config and keyring cleanup uses a substring test on the FSID, several
  directory removals ignore errors, and a disk holding logical volumes of
  mixed FSIDs only warns.
- A zero exit and the absence of daemons therefore do not authorize the next
  step. Prove native files, processes and data removed independently, and keep
  the cluster's record when a host does not answer
  ([CEPH-68](../../specs/base/ceph.md#removal)).
