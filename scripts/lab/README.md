# Lab

Virtual machines that look like physical hosts, so that Bootwright can work on real
systems without hardware. It needs no root and changes nothing on your host. The
installer, `systemd`, SELinux, `podman` and `cephadm` are the real ones. The TPM of a
host measures each start, as on hardware.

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

- 12 GB of free memory, 100 GB of free disk and `/dev/kvm`
- on Fedora: `qemu-system-x86-core`, `edk2-ovmf`, `swtpm`, `nbdkit-curl-plugin`,
  `nbdkit-basic-filters`, `dnsmasq`, `chrony`, `passt`, `nftables`, `xorriso`, `make`
- the DVD and the boot image of RHEL 9.8 in `~/Downloads`, or in the folder that
  `BOOTWRIGHT_LAB_IMAGES` names. They are only read.

## Use

| Step | Command |
| --- | --- |
| Start | `lab.py up` |
| The controller, once (6 minutes) | `lab.py controller install` |
| Turn it on | `lab.py controller start` |
| Bootwright from the last commit | `lab.py build` |
| Input, secrets and image, up to `plan`; once | `lab.py prepare 1` (3 hosts have Ceph) |
| A shell; then `bootwright apply` | `lab.py ssh controller` |
| Power and keyboard of a host | `lab.py power ceph-01 ForceOff`, `lab.py key ceph-01 ret` |
| A Satellite that fails | `lab.py fault no-package`; `lab.py fault` ends it |
| What runs | `lab.py status` |
| End everything | `lab.py down` |

`lab.py` alone shows all commands. Start it with `python3 -B`, not with `-I`: it loads the
files beside it. Over `lab.py ssh`, `ausearch` needs `--input-logs`, or it waits for input.

## Look in

All files are in `/var/tmp/bootwright-lab`. `BOOTWRIGHT_LAB` names another folder.

| File | Shows |
| --- | --- |
| `machines/<name>/serial.log` | The serial console |
| `machines/<name>/screens/` | Each new picture of the screen |
| `machines/<name>/qemu.log` | Each start and end |
| `machines/<name>/cd-0.log` | Each read of the virtual CD |
| `logs/bmc.log`, `logs/satellite.log` | What Bootwright and the installer asked for |

To change a machine, or to make it wrong, edit its `machine.json` while it is off: MAC
addresses, cables, serial numbers, disks (`scsi` or `nvme`). An `nvme` disk of QEMU has
no WWN in Linux, so Ceph cannot get it. `reported` holds what its hardware controller
says instead of the truth. Delete a file `<serial>.raw` to get an empty disk.

## The balancers of `global-load-balancer`

`balancer.py` needs none of the machines above. It runs the chart of the add-on with the
real HAProxy and keepalived in network namespaces, breaks each part and says what a
client notices. It takes about four minutes, and needs `bwrap`, `curl`, `openssl`,
`helm`, `haproxy` and `keepalived`. `--helm` and `--root` name another place for them.

## What it does not prove

- Firmware and hardware controllers of a vendor: their times, faults and answers.
- A real Satellite: content views, limits of an activation key, its own refusals.
- Bonds, VLANs of a real switch, hardware RAID, Secure Boot, a power cut that empties
  the cache of a disk.
