# Lab

Virtual machines that look like physical hosts, so that Bootwright can work on real
systems without hardware. It needs no root and changes nothing on your host.

```
 private network of the lab, 192.0.2.0/24
 ├── controller .10     RHEL 9.8 with SELinux; Bootwright runs here
 ├── ceph-01..03 .11-13 hosts, off at first; Bootwright installs them
 ├── bmc-ceph-0N .101-3 Redfish of each host: power, `Once Cd`, a virtual CD over HTTPS
 ├── satellite .6       registration, and the packages out of the DVD
 └── names .2, time .5
```

Everything runs in one user and network namespace of its own. A way out exists only for
HTTPS to the public servers in `OUTSIDE` of `place.py`.

## What you need

`qemu`, OVMF, `swtpm`, `nbdkit` with its curl plugin, `dnsmasq`, `chrony`, `passt`,
`nft`, `xorriso`, `openssl`, `/dev/kvm`, 12 GB of free memory, 100 GB of free disk. In
`~/Downloads`: the DVD and the boot image of RHEL 9.8. They are only read.

## Use

| Step | Command |
| --- | --- |
| Start | `lab.py up` |
| The controller, once (6 minutes) | `lab.py controller install` |
| Turn it on | `lab.py controller start` |
| Bootwright from the last commit | `lab.py build` |
| The same with files of the worktree | `lab.py build HEAD <file>...` |
| Input, secrets and image, up to `plan` | `lab.py prepare 1` (3 hosts have Ceph) |
| A shell; then `bootwright apply` | `lab.py ssh controller` |
| The keyboard of a host | `lab.py key ceph-01 ret`, `lab.py type ceph-01 <text>` |
| A Satellite that fails | `lab.py fault no-package`; `lab.py fault` ends it |
| A host without its network; `up` ends it | `lab.py run ip link set ceph-01-p1 down` |
| What runs | `lab.py status` |
| End everything | `lab.py down` |

## Look in

All files are below `/var/tmp/bootwright-v1/lab-machines`:

| File | Shows |
| --- | --- |
| `machines/<name>/serial.log` | The serial console |
| `machines/<name>/screens/` | Each new picture of the screen of a host |
| `machines/<name>/qemu.log` | Each start and end, with the command line |
| `machines/<name>/cd-0.log` | Each read of the virtual CD |
| `logs/bmc.log`, `logs/satellite.log` | What Bootwright and the installer asked for |

To make a machine wrong, change its `machine.json` while it is off: MAC addresses,
serial numbers, disks. `reported` holds what its hardware controller says instead of
the truth. Delete a file `<serial>.raw` to get an empty disk.

## What it does not prove

- Firmware and hardware controllers of a vendor: their times, faults and answers.
- A real Satellite: content views, limits of an activation key, its own refusals. The
  stand-in speaks only what `subscription-manager` asked for so far.
- Bonds, VLANs of a real switch, hardware RAID, Secure Boot, a power cut that empties
  the cache of a disk.
