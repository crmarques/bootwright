# A Kickstart leaves secrets behind, takes a wrong disk or breaks a line

- **Rules:** RHEL-4, RHEL-9, RHEL-61, RHEL-65, RHEL-77, OS-10
- **Source:** "seen" means on physical servers with RHEL 9. The rest is read in the
  sources of Anaconda and pykickstart, or found by a review of the code on main.
- **Code on main:** `internal/anaconda/kickstart.go`

## Secrets that stay

- Seen: `/root/anaconda-ks.cfg` and `/root/original-ks.cfg` of the installed system hold
  the passphrase and the activation key in clear text, because Anaconda writes the
  commands that it ran with all includes. Whether Anaconda writes such a file again
  after the last `%post`, and whether `/var/log/anaconda` holds a secret, is not
  verified. Search both once after the first login.
- Include files in the `/tmp` of the installer hold them too. Anaconda has read them
  when `%pre-install` runs, so remove them there.
- A hardware controller can keep the medium in its cache.

## Lines

- A value with a space, a quote, a backslash, `#` or a line break breaks its line.
  U+0085, U+2028 and U+2029 count as line breaks for some programs.
- Seen: a template engine dropped the line break after a tag and glued two commands
  together (`...:8080lang en_US`). The install stopped at the registration. Build a list
  of lines in code.
- `ksvalidator` stops at an `%include` that exists only at run time. pykickstart with
  `missingIncludeIsFatal=False` does not.

## Disks

- A Kickstart can only name a disk. It has no rule such as "the smallest one".
- `ignoredisk --only-use=<disk>` keeps Anaconda away from every other disk. Without a
  named disk, `clearpart --all` clears the whole machine.
- Paths such as `disk/by-id/wwn-0x...` work there. Many NVMe disks have no such link
  ([disk identity](disk-identity.md)).
- `autopart --type=lvm` makes a separate `/home` on a large disk, and so `/` stays small
  (vendor documents: about 70 GiB). Ceph keeps its images and monitor data below `/`,
  and warnings about space were seen. `--nohome` avoids it.
- Not known: whether a disk with an unreadable partition table stops the installer when
  `zerombr` is missing. Installs with and without `zerombr` ended well.

## Packages and locale

- `setlocale: LC_TIME: cannot change locale` (seen): the formats of a language need the
  package `glibc-langpack-<code>`.
- `%packages --exclude-weakdeps` leaves out what others expect. `tpm2-tss` is missing
  then, and Ceph needs it for OSDs that a TPM opens.
- `timezone --ntpservers` is deprecated. Use one `timesource --ntp-server=<server>` for
  each server.

## SSH

- In `sshd_config.d`, the first value wins. A file `60-...` loses against one with a
  lower number.
- `ssh-keygen -A` makes the missing host keys. Name the wanted one with `HostKey`.
