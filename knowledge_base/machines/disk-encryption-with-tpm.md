# An encrypted system waits for a passphrase at the console

- **Rules:** RHEL-75, OS-43
- **Source:** the order below ran on physical servers with RHEL 9. Points marked "read"
  come from the sources of clevis and Anaconda (up to RHEL 10.2).
- **Code on main-v3:** `internal/anaconda/encryption.go`

- Anaconda has no command for a TPM (read). It makes LUKS2 with a passphrase
  (`autopart --encrypted --luks-version=luks2 --passphrase=...`). A `%post` then binds
  the TPM: `clevis luks bind -y -d <device> -k - tpm2 '{}'`.
- Packages: `clevis-luks`, `clevis-dracut`, `clevis-systemd`. Then
  `dracut -f --regenerate-all`, last, and inside the installed system. In a
  `%post --nochroot` it has no effect (read).
- Without `--erroronfail` a failed binding looks like a finished install, and the
  machine waits for a passphrase at its next start. So bind before the script that
  reports the end.
- Prove the new slot:
  `clevis luks pass -d <device> -s <slot> | cryptsetup open --test-passphrase --key-slot <slot> --key-file - <device>`.
  Do not compare its key with the passphrase: clevis makes a key of its own. That
  comparison once failed every install.
- `{}` opens the disk at every start of this machine. `{"pcr_ids":"7"}` also ties it to
  a state of the firmware. PCR 4, 8 and 9 change with each update of kernel or boot
  loader. An empty key `pcr_bank` makes clevis fail in `validate_pcrs` (read).
- Under FIPS add `--pbkdf=pbkdf2`, because Argon2 is not allowed, and never
  `--pbkdf-memory` (read).
- Find the LUKS device with `lsblk -o NAME,FSTYPE`. `blkid` can answer from an old
  cache.
- The TPM of the physical servers that were seen was off in the firmware. The device
  `/dev/tpmrm0` exists only when it is on.
- Old keys in a TPM can stop the next encrypted install. A person clears them in the
  firmware.
- Proof on the running system:
  `lsblk -rpnso NAME,TYPE,FSTYPE "$(findmnt -nvo SOURCE /)"` shows a `crypt` device, and
  `clevis luks list -d <device>` shows a `tpm2` slot.
