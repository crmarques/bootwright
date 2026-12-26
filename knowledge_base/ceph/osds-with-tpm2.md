# Encrypted OSDs stay closed after a restart or a new kernel

- **Rules:** CEPH-206
- **Source:** seen in a virtual lab, 2026-12-25: RHEL 9.8 with cryptsetup 2.8.1, Ceph
  20.2.1, an emulated TPM, Secure Boot off. Not tried: a TPM of a vendor, an update of
  `dbx`, volumes for `block.db`, IBM Storage Ceph.

With `tpm2: true`, `ceph-volume` lets the TPM give the key only while its registers 9 and
12 hold the values of the day when the OSD was made. Register 9 holds what GRUB read at
the start: `grub.cfg`, `grubenv`, every boot entry, the kernel and the initrd. So a new
kernel, `dracut -f` or a second restart within two minutes keeps the OSD closed. The
monitors have no key of it. That is why Bootwright refuses `tpm2: true`: with
`encrypted: true` alone they have one ([OSDs](osds.md#encryption)).

`ceph health` only says that the OSD is down. Its journal says
`bdev open stat got: (1) Operation not permitted`.

## A cluster that has such OSDs already

Before the next restart, update or `dracut`, give each volume a passphrase. Run this as
root on each host. The OSDs go on working:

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

- Go on only when each volume printed its line. That can take a minute for each one. A
  second run does no harm.
- Never test without `--disable-external-tokens`: the TPM then opens the volume, and a
  wrong passphrase looks right.
- Where `luksAddKey` does not know `--token-only`, do it in `cephadm shell`, with the
  name that `readlink -f` gives for the volume.

With the passphrase, this binds the key to register 7 instead, which stays the same with
a new kernel. A change of the Secure Boot keys changes it, so keep the passphrase:

```bash
systemd-cryptenroll --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 /dev/ceph-<...>/osd-block-<...>
```

An OSD that is closed already opens with the passphrase, until the next start:

```bash
v=/dev/ceph-<...>/osd-block-<...>
cryptsetup open --disable-external-tokens "$v" "$(lvs --noheadings -o lv_uuid "$v" | tr -d ' ')"
systemctl reset-failed ceph-<fsid>@osd.<id>; systemctl start ceph-<fsid>@osd.<id>
```

Without a passphrase, only the exact former state opens it: make the former kernel the
default and restart, remove the new kernel with its boot entry, wait until
`grub2-editenv list` shows `boot_success=1`, and restart again. After `dracut -f`, it
needs a copy of the former initrd.
