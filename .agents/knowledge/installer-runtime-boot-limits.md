# An erase or installer image boots but its worker never answers

What a RAM-only installer runtime lacks, and the boot arguments an image must carry
because of it. The erase worker is owned by
[MACHINES-48 to MACHINES-50](../../specs/base/machines.md#erase) and
[MACHINES-S7](../../specs/base/machines.md#machines-s7-an-erase-is-interrupted); the
image is built in
[`physical_erase_controller.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/physical_erase_controller.py)
and
[`physical_erase_boot.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/physical_erase_boot.py).
Observed on a RHEL 9 boot ISO. A unit test passes on a full Linux host whatever the
installer runtime lacks, so only a real boot qualifies an image.

## A `%pre` that never returns finds no coreutils

- Lorax's `runtime-cleanup.tmpl` removes `base64`, `usermod`, `test`, `printf`,
  `timeout` and `ss` from the installer runtime. `python3`, `chpasswd`, `findmnt`,
  `systemctl`, `dmsetup` and `sshd` stay. The first `base64 --decode` of a `%pre`
  payload failed under `set -e`, so the payload file stayed at 0 bytes and the
  controller refused `worker-unreachable` after its bound. The `%pre` decodes with
  `python3 -I` (`DECODE`), and code run in the runtime names only binaries the runtime
  keeps.
- Anaconda runs `%pre` before it configures the network, and dracut's Kickstart reader
  translates only the first `network` line and ignores `--vlanid`. An install never
  notices because its `%pre` returns. An image whose `%pre` never returns carries its
  bond, VLAN and address as dracut boot arguments (`ip=`, `bond=`, `vlan=`).

## Swap and the console

- `inst.zram=0` stops only Anaconda's own zram swap. The systemd zram generator in the
  runtime activates `dev-zram0.swap` on every boot unless the command line carries
  `systemd.zram=0`. A worker that proves it is swapless refuses any active swap, so
  every boot refused before its first status. The image carries both
  `inst.zram=0` and `systemd.zram=0`, and the runtime requires them.
- With no status file the `serve` command exits 1. The controller counts any exit other
  than 255 as an answer with no report, so a worker stopped before its first status
  must report failed, not silence. `quiet` and `rhgb` are dropped so the console is
  not empty.
- A virtual machine with the same boot image showed that the initramfs `/run` tmpfs is
  20 percent of RAM: below about 7 GiB the squashed install image is truncated and dracut
  halts with `Failed to find a root filesystem`. A `qemu64` CPU panics `/init` (RHEL 9
  needs x86-64-v2), so use `-cpu host`.
