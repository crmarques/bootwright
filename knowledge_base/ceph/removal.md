# A cleaned Ceph host holds files of the FSID again

- **Rules:** CEPH-66, CEPH-67, CEPH-159, CEPH-160
- **Source:** seen on a cluster; cephadm behaviour
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/playbooks/storage/retire.py`,
  `.../plugins/module_utils/ceph_native_stretch.py`

Symptom: the removal stops on a host that runs no manager, and the read after
`cephadm rm-cluster` still finds part of the FSID. A second run passes.

Cause: a manager elsewhere still runs. Its serve loop refreshes every host at
least once a minute, even when paused. In `root` mode it runs
`/var/lib/ceph/<fsid>/cephadm.<sha256>` and rewrites a missing binary, with
`mkdir -p` and staging under `/tmp/cephadm-<fsid>`. Its SSH connection is kept
per host and survives the removal of the cluster key line, because public-key
authentication happens at connect time. Unpaused, it also redeploys a placed
daemon that vanished.

A host with a manager stops it during its own `rm-cluster`, so only hosts
without one fail. A longer wait or a retry per host does not help. The code on
main disabled the cephadm module **and** stopped and disabled every manager
unit of the FSID before it cleaned any host.

Limits of a successful `rm-cluster`:

- It takes an FSID file lock, but also removes shared host files (target,
  logrotate, authentication) when it sees the last cluster. Read the state of
  shared files before the first native call, not only before the bootstrap.
- Even `cephadm ls` creates the log folder and logrotate file, so an inventory
  read is not proof that nothing changed.
- Config and keyring cleanup uses a substring test on the FSID, several folder
  removals ignore errors, and a disk with logical volumes of mixed FSIDs only
  warns.
- So a zero exit and no daemons do not prove removal. Check files, processes
  and data themselves.

The code on main removed a provided tiebreaker with `rm-cluster --fsid <fsid>
--force`, without `--zap-osds`. CEPH-67 asks for `--zap-osds` on every host.
