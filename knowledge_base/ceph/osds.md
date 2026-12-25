# No OSD appears on a disk, and there is no error

- **Rules:** CEPH-12, CEPH-39, CEPH-188, CEPH-189, DISKS-5
- **Source:** seen on physical hosts and in a virtual lab, except where marked
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_osd.py`

- **A disk that is not empty is skipped without an error.** The wait then runs out. Look
  first: `lsblk --json --output NAME,PATH,TYPE,SIZE,SERIAL,WWN,FSTYPE,MOUNTPOINTS` and
  `wipefs --no-act <disk>`. The reasons
  `Has a FileSystem, Insufficient space, LVM detected` together in `ceph orch device ls`
  mean an old Ceph disk.
- A new install of RHEL keeps the logical volumes on the data disks. The next build
  skips these disks. BlueStore also keeps [copies of its
  label](../machines/old-data-on-disks.md) inside the disk.
- Names such as `/dev/nvme0n1` change between two starts. Use a path below
  `/dev/disk/by-id/`. **Many NVMe disks have no link `wwn-*` there**, only
  `nvme-eui.<hex>` or `nvme-<model>_<serial>` ([disk
  identity](../machines/disk-identity.md)).
- One service for each host with explicit paths is the form that ran.
- An OSD that shows only `{"id": N}` in `ceph osd metadata` is still being made. It is
  not left over.
- A host without the right time: the OSDs hang until 895 seconds are over, and none is
  made ([bootstrap](bootstrap.md)).

## Encryption

`encrypted: true` with `tpm2: true` makes OSDs in a virtual lab with RHEL 9.8. It needs
`cryptsetup` and `tpm2-tss` on the host. Prove it with `cryptsetup luksDump`. The
`FSTYPE` of `lsblk` comes from udev, which can be late.

With `encrypted: true` alone, the monitors keep the key of each OSD
(`dm-crypt/osd/<osd fsid>/luks` in `ceph config-key ls`), and the host fetches it at each
start. This is the way that
[IBM documents](https://www.ibm.com/docs/en/SSEG27_9.9.1/data-security/con_sec_encryption-at-rest.html).
Seen in the lab: three hosts were off at the same time and started together. After four
minutes every OSD was `up`, with nobody at a console. The store of a monitor
(`/var/lib/ceph/<fsid>/mon.*/store.db`) belongs to root and holds the keys as readable
text (seen). So encrypt the system disk of every host with a monitor, also of the arbiter.

**OSDs with `tpm2` stay closed after a new kernel, a new initrd or two quick restarts, and
nobody else has their key** (seen). `ceph health` only says that they are down. Bootwright
refuses `tpm2: true` (CEPH-206, DEC-270). For a cluster that has it already:
[what closes them, and the way out](osds-with-tpm2.md).

The community image v20.2.1 makes no OSD with `tpm2` (seen): its `ceph-volume` needs
`I_AM_IN_A_CONTAINER=1`, which the images of IBM set. Write
`env = ["I_AM_IN_A_CONTAINER=1"]` below `[containers]` of a file in
`/etc/containers/containers.conf.d/`. Below `[engine]` no container gets it.

## Which disk belongs to which OSD

`ceph osd metadata` gives `hostname`, `devices` and `device_ids`.
`cephadm ceph-volume -- lvm list --format json` on the host gives path, `encrypted` and
`with_tpm`. The autotuner writes `osd_memory_target` for each host into
`ceph config dump`: nobody declared this value.
