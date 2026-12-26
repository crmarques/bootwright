# A cleared disk still counts as used, or cannot be cleared

- **Rules:** DISKS-3, DISKS-5, CEPH-39
- **Source:** the clearing of data disks (NVMe) and root disks ran once on three
  physical servers. The places of the Ceph labels are read in the code on main-v3.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/physical_erase_worker.py`

## Labels inside the disk

Ceph BlueStore keeps copies of its label at 1, 10, 100 and 1,000 GiB. So a disk whose
start was cleared can still be seen as an OSD. The old code wrote zeros to the first and
last 128 MiB and to 128 MiB at each of these four places, and read them back.

Assumed, not tried: `wipefs` knows the label only at the start of a disk, so
`wipefs --no-act` calls such a disk blank. Read the four places too, or let
`ceph-volume raw list` or `ceph-bluestore-tool show-label` look.

## Something still holds the disk

- Old logical volumes of LVM or Ceph become active when the system starts and hold the
  disk. Remove the device-mapper nodes that nobody mounted or opened and that lie only
  on this disk, the deepest first, for example with
  `dmsetup remove -j <major> -m <minor>`. Refuse md, bcache and what you do not know.
- A mount can exist in another mount namespace. Look into all of them, and at the active
  swap.
- Open the disk with `O_EXCL` and keep it open. Then nothing else can take it.

## Several disks

Prove all disks before the first one is written. Otherwise a wrong last disk stops the
work when the first ones are already empty.

## A full overwrite

It writes and reads the whole disk back. At 160 MB/s, 896 GiB take about 4 hours.
Bootwright does not do this (DISKS-3): a person who has to destroy data uses the tools
of the vendor or of the disk.
