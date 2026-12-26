# A declared disk is not found, or two disks look the same

- **Rules:** DISKS-1, DISKS-2, DISKS-4, SAFETY-6, REDFISH-27, MACHINES-100
- **Source:** "seen" means on real servers with iBMC controllers of xFusion/Huawei. The
  rest is read in the code on main-v3, in sysfs documentation or in the sources of udev.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/disk_inventory.py`

## What the hardware controller lists

Seen on iBMC, also with the power on: drives with the protocol `Unknown`, without state,
serial number, size or media type. One RAID volume is one disk in Linux and two drives
in Redfish. So the list of the controller is no proof. Placeholders that are no values:
`Unknown`, `N/A`, `NA`, `0`, blanks, a size of 0.

## Where Linux has the values

| Value | Source | Trap |
| --- | --- | --- |
| Serial number, NVMe | `device/serial` in sysfs | Filled with blanks at the end |
| Serial number, SAS and SATA | `device/vpd_pg80`, binary: byte 1 is `0x80`, bytes 2 and 3 are the length | A RAID volume has a serial number of its own, not that of a member |
| WWN | `wwid`, else `device/wwid` | `naa.<hex>` there is `0x<hex>` in udev |
| Size | `BLKGETSIZE64` | Exact bytes. Rounded gigabytes fit several disks. |
| Whole disk | no file `partition`, `removable` 0, `ro` 0 | |
| Replaced meanwhile | `diskseq` | Needs a kernel as new as that of RHEL 9 |

- **NVMe (seen):** many NVMe disks have no link `/dev/disk/by-id/wwn-*`, only
  `nvme-eui.<hex>` or `nvme-<model>_<serial>`. Their `wwid` starts with `eui.` or
  `uuid.` and never equals an NAA number. Name such a disk by its serial number and
  size.
- NVMe with several paths shows nodes such as `nvme0c0n1` with `hidden` 1. Skip them, or
  one disk counts twice.
- `/dev/sda` changes between two starts. It never names a disk.
- A RAID volume: take the WWN and the size of the volume.

## In the installer

- A program that looks for disks must look only at `sd*`, `nvme*` and `vd*`. Otherwise
  it finds the installer's own `live-rw` device and old logical volumes of Ceph, and
  refuses (seen).
- The Python of an initramfs has no module `fcntl`. Use `ctypes` for `ioctl`. The Python
  of the installer itself has it.

## Network cards

- A bond gives all its members one address. The own address of a member is in
  `bonding_slave/perm_hwaddr`.
- The controller's own USB network card is seen in Linux too. Its drivers are
  `cdc_ether`, `cdc_eem`, `cdc_ncm` and `rndis_host`. In Redfish, the interface has
  `Links.HostInterface`.
- The set of all MAC addresses was equal on both sides on every server that was tried.
