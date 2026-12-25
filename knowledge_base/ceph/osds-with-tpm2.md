# Encrypted OSDs stay closed after a restart or a new kernel

- **Rules:** CEPH-206
- **Source:** a virtual lab, 2026-12-25. "Seen" means that it ran there, "read" that
  only a source or a log says so. Nothing here ran on a real machine, on a TPM of a
  vendor or with IBM Storage Ceph.

This is for clusters that have OSDs with `tpm2: true` already. Bootwright refuses it for
new ones: the keys of `encrypted: true` alone are with the monitors ([OSDs](osds.md)).

| Part | Version |
| --- | --- |
| Hosts | RHEL 9.8, kernel 5.14.0-687.5.3.el9_8, cryptsetup 2.8.1-3.el9, systemd 252-67.el9_8.2 |
| Ceph | Community 20.2.1 by cephadm; the container has ceph-volume 20.2.1, cryptsetup 2.8.1, systemd 252-67.el9 |
| Machine | QEMU with swtpm (TPM 2.0), OVMF that measures, Secure Boot off |

## The problem

`ceph-volume` lets the TPM give the key only when its registers 9 and 12 hold the same
values as on the day the OSD was made. Register 9 holds what GRUB read at the start:
both `grub.cfg`, `grubenv`, **every** file in `/boot/loader/entries`, the kernel and the
initrd. When one of them changes, the OSD stays closed after the next start. No other
key exists: the monitors keep one only for OSDs without `tpm2` (seen: `ceph config-key
ls` has no entry).

`ceph health` then names the OSDs that are down, not the reason. The journal of the OSD
says `bdev open stat got: (1) Operation not permitted`.

## 1. Which OSDs are concerned

On each host, as root. It changes nothing and shows no key (seen):

```bash
for v in /dev/ceph-*/osd-*; do echo "$(lvs --noheadings -o lv_tags "$v" | grep -o 'ceph.osd_id=[0-9]*') $(cryptsetup luksDump "$v" 2>/dev/null | grep -o 'tpm2-hash-pcrs:.*')"; done
```

`9+12` is concerned. `7` survives updates (step 4). No registers behind the id: no key
in the TPM, not concerned.

## 2. Add a passphrase while the OSDs are open

Do this on every host **before** the next restart, update or `dracut`. The OSDs go on
working. It asks once and takes all volumes of the host (seen, for two at a time):

```bash
{ read -rsp 'New passphrase: ' P; echo; read -rsp 'The same again: ' Q; echo
[ "$P" = "$Q" ] || { echo 'They differ. Nothing is changed.'; P=; }
for v in /dev/ceph-*/osd-*; do
  [ -n "$P" ] || break
  cryptsetup luksDump "$v" 2>/dev/null | grep -q tpm2-hash-pcrs || continue
  printf %s "$P" | cryptsetup luksAddKey --token-only --token-type systemd-tpm2 "$v" - &&
  printf %s "$P" | cryptsetup open --test-passphrase --disable-external-tokens --key-file - "$v" && echo "$v: the passphrase opens it"
done; unset P Q; }
```

- It is silent while it works, up to a minute for each volume. Leave the terminal open
  and go on only when each volume printed its line. When it was cut, run it again: that
  only takes one more of the 32 key slots (seen).
- Keep the passphrase outside the cluster.
- **Never test without `--disable-external-tokens`.** The TPM then opens the volume, and
  a wrong passphrase looks right: exit code 0 (seen). With the option, a wrong one ends
  with code 2.
- Before it, a copy of the header helps against a slip: `cryptsetup luksHeaderBackup
  <volume> --header-backup-file <file>` (seen to write; not tried to restore). Whoever
  has this file and the passphrase can open the disk.
- A host whose `cryptsetup` does not know `--token-only` for `luksAddKey` can do the
  same in `cephadm shell` (seen). There, use the real name of the volume: `readlink -f
  /dev/ceph-<...>/osd-block-<...>` on the host, for example `/dev/dm-2`.

## 3. When OSDs are already closed

With the passphrase of step 2, for each volume (seen with a new initrd and with a new
kernel):

```bash
v=/dev/ceph-<...>/osd-block-<...>
cryptsetup open --disable-external-tokens "$v" "$(lvs --noheadings -o lv_uuid "$v" | tr -d ' ')"
systemctl reset-failed ceph-<fsid>@osd.<id>; systemctl start ceph-<fsid>@osd.<id>
```

Instead of the last line, `ceph orch daemon start osd.<id>` works too (seen). Nothing
starts by itself: systemd gives up after 5 tries. At the next start the OSD is closed
again, until step 4.

**Without a passphrase**, only the exact former state opens them. After an update of the
kernel (seen):

1. Start the former kernel: `grubby --set-default /boot/vmlinuz-<former>`, then restart.
   The OSDs stay closed for now.
2. Remove the new kernel: `dnf remove kernel-core-<new>`. Its boot entry goes with it.
3. Wait until `grub2-editenv list` shows `boot_success=1`. That takes a login of two
   minutes; the one of cephadm counts.
4. Restart. The OSDs open by themselves. Do step 2 at once.

After `dracut -f`, the same works only with a copy of the former initrd, put back byte
for byte (seen).

## 4. A binding that survives updates

With the passphrase of step 2, while the OSD runs. It asks for the passphrase (seen):

```bash
systemd-cryptenroll --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 /dev/ceph-<...>/osd-block-<...>
```

After it, the OSDs opened by themselves with another initrd and after a quick second
restart (seen). `ceph-volume` 20.2.1 needs no change for it. Newer versions of it use
register 7 by default (read).

- Register 7 holds the state of Secure Boot. With Secure Boot off, another system
  started on the same machine can get the key too. A disk that is taken out stays
  closed.
- A change of the Secure Boot keys, such as an update of `dbx`, changes register 7
  (read). Keep the passphrase.

## What was seen, start by start

OSDs 4 and 5 of one host; the other two hosts and their OSDs stayed up.

| Before this start | OSDs |
| --- | --- |
| Nothing changed, the host had a login of two minutes | open |
| Nothing changed, second restart 98 seconds after the first | **closed**: GRUB had written `boot_success=0` |
| Nothing changed, restart after `boot_success` was 1 again | open |
| `dracut -f`, same kernel | **closed** |
| The former initrd put back | open |
| New kernel package (5.14.0-775.el9 of CentOS Stream 9; the DVD of RHEL 9.8 has only one version) | **closed** |
| Package stays, former kernel taken from the menu of GRUB | **closed** |
| Package stays, former kernel the default again, `grubenv` the same byte for byte: only the added entry differs | **closed** |
| Package removed | open |
| Bound to register 7: another initrd, and a quick second restart | open, twice |

So starting the former kernel is not enough: the entry of the new one must go too.

## OSDs with `encrypted: true` and without `tpm2`

OSDs 2 and 3 of another host. The monitors keep their keys. Nobody was at a console,
each start was tried once.

| Before this start | OSDs |
| --- | --- |
| All three hosts off, then on together | open, once the monitors had their quorum |
| `dracut -f`, same kernel | open |
| New kernel package (the same as above) | open |

The key lies as readable text in `/var/lib/ceph/<fsid>/mon.*/store.db` of each monitor
host, which only root can read (seen: searched and counted). So encrypt the system disk
of the monitor hosts, or a stolen pair of disks opens the data.

## Not seen

IBM Storage Ceph and the registers that its versions choose; a TPM and firmware of a
vendor; Secure Boot on; an update of `dbx`; volumes for `block.db`, which the loops also
take; more than two OSDs on a host.
