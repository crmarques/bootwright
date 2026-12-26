# A cleaned Ceph host holds files of the FSID again

- **Rules:** CEPH-66, CEPH-195, CEPH-196, CEPH-197
- **Source:** seen on clusters, one of them on physical hosts; the behaviour of cephadm
  read in its source
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/playbooks/storage/retire.py`,
  `.../plugins/module_utils/ceph_native_stretch.py`

## A manager elsewhere writes the files again

Symptom: after `cephadm rm-cluster` a part of the FSID is still there. A second run
passes.

A manager on another host still runs. At least once a minute it looks at every host,
writes its missing `cephadm` file again, and starts a daemon that disappeared. Its SSH
connection stays open after the key line was removed. A longer wait or a second try for
each host does not help. So stop the managers on **all** hosts first:

1. `ceph mgr module disable cephadm`, when the cluster still answers.
2. On every host, find the units `ceph-<fsid>@mgr.*` with
   `systemctl list-units --all --plain --no-legend`, and
   `systemctl disable --now <unit>` for each one.
3. The units have `KillMode=none`, so a container can live on.
   `podman stop --time 30 <name>`, and look again.

Without a manager, `ceph config-key dump mgr/cephadm/inventory` still names the hosts.

## A broken bootstrap leaves containers

They have random names, and one was still at work with the old admin key two removals
later. Files `ceph-tmp*` with this key stay in its temporary folder.
`podman ps --filter volume=` compares the path inside of the container;
`podman container inspect` shows the one of the host.

## `rm-cluster` ends with 0 and leaves something

- Several of its removals ignore errors. A disk with logical volumes of two clusters
  only gives a warning.
- `--zap-osds` does not always remove all of LVM. Left over: volume groups whose logical
  volume has the tag `ceph.cluster_fsid=<fsid>`. For such a group:
  `vgchange --activate n`, `vgremove --force --yes`, `pvremove --force --yes`, then
  `wipefs --all <disk>`.
- With the last cluster of a host it also removes shared files, such as
  `/etc/ceph/podman-auth.json`.
- Even `cephadm ls` makes the log folder. So reading leaves traces too.
  `cephadm shell --fsid <fsid>` does it on the host where it runs, also where nothing of
  the cluster is (seen). Ask only hosts that show the cluster.
- After a removal and a new build without a restart, cephadm writes no
  `/etc/sysctl.d/90-ceph-<fsid>-*.conf`, because the running kernel still has the values.
  After the next restart, haproxy fails on each host without the virtual address (seen).

A host is clean when it has no `ceph-<fsid>` unit, no `/var/lib/ceph/<fsid>`, no volume
with the tag, and `wipefs --no-act` finds nothing. udev is slow: ask for several equal
answers while no `ceph-volume` runs. No complete list of what cephadm leaves behind is
known.

## An encrypted OSD that is still open

Seen with `ceph-volume` 20.2.1 on RHEL 9.8:

- With `encrypted: true`, the open device has the UUID of its volume as name, also after
  restarts. The unit of the OSD closes it when it stops, and `ceph-volume lvm zap`
  clears the disk at the first try, also when the host lost its power in between.
- With `tpm2` it is `ceph-<osd fsid>-dm-<n>-block-dmcrypt` after a restart, and nothing
  closes it. `wipefs` then says `Device or resource busy`, and the disk keeps
  `LVM2_member`. `cryptsetup close <name>` frees it. Bootwright builds no such OSD
  (CEPH-206), so it only names the disk (`ceph.not-clean`).

## Which cluster

- Take the FSID from your own record, not from the first host that answers.
- A host that does not answer is not clean. One program deleted its record too early,
  and the rest could then not be found.
- Seen: an arbiter that others had installed still had the cluster of an earlier try. A
  second FSID can also belong to somebody else. Its owner removes it with
  `cephadm rm-cluster --force --fsid <fsid>`.
- A new install of RHEL alone keeps the LVM of the data disks ([OSDs](osds.md)).
