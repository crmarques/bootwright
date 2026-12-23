# A RAM-only installer image boots, but its worker never answers

- **Rules:** RHEL-14, RHEL-18, RHEL-19, MACHINES-48
- **Source:** seen with a RHEL 9 boot ISO
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/physical_erase_controller.py`
  and `physical_erase_boot.py` beside it

The installer environment is not a full Linux host. A unit test on a full host
passes whatever the runtime lacks. Only a real boot qualifies an image.

## Missing programs

Lorax's `runtime-cleanup.tmpl` removes `base64`, `usermod`, `test`, `printf`,
`timeout` and `ss` from the installer runtime. `python3`, `chpasswd`,
`findmnt`, `systemctl`, `dmsetup` and `sshd` stay.

Seen: the first `base64 --decode` of a `%pre` payload failed under `set -e`.
The payload file stayed at 0 bytes and the controller waited for a worker that
never came. Decode with `python3 -I`. In code that runs there, name only
programs that the runtime keeps.

## The network is not up in `%pre`

Anaconda runs `%pre` before it configures the network. dracut's Kickstart
reader translates only the first `network` line and ignores `--vlanid`. An
install never notices, because its `%pre` returns. An image whose `%pre` never
returns must carry its bond, VLAN and address as dracut boot arguments (`ip=`,
`bond=`, `vlan=`).

## Swap

`inst.zram=0` stops only Anaconda's own zram swap. The systemd zram generator
of the runtime still activates `dev-zram0.swap` on every boot, unless the
command line also has `systemd.zram=0`. A worker that must prove that it has no
swap refused every boot before its first status. Set both options.

## Console and status

- Drop `quiet` and `rhgb`, or the console stays empty.
- A worker that stops before its first status must report a failure, not
  silence.

## Booting such an image in a test machine

- The initramfs `/run` tmpfs is 20 percent of the RAM. Below about 7 GiB the
  squashed install image is truncated and dracut halts with
  `Failed to find a root filesystem`.
- A `qemu64` CPU panics `/init`: RHEL 9 needs x86-64-v2. Use `-cpu host`.
