# `mkksiso` fills the disk, refuses, or leaves a mount behind

- **Rules:** RHEL-1, RHEL-59, OS-2, OS-59
- **Source:** used for installs on physical servers and in virtual machines with RHEL
  9.7 and 9.8. "Read" means read in the source of Lorax 44.7.
- **Code on main-v3:** `internal/anaconda/`, role `managedos_install_anaconda`

## Which image

- The boot image has the installer and no packages: about 1.5 GB for RHEL 9.8. The DVD
  has about 13 GB. Every machine needs a medium of its own, because virtual media cannot
  pass kernel arguments. Three media from the DVD and three copies of the source filled
  a controller. Use the source in place and never copy it.
- The boot image has no `.treeinfo`. Its release is in `/.discinfo`, in three lines: a
  time, `9.8`, `x86_64`. The DVD has `.treeinfo`, and a `.discinfo` with four lines. An
  invented test file hid this difference.

## What `mkksiso` does

- `mkksiso --ks ks.cfg` puts the file into the root of the medium and adds
  `inst.ks=hd:LABEL=<volume id>:/ks.cfg` (read). It keeps the volume id of the source,
  so do not change it. Two media with one volume id in one machine cannot be told apart
  (concluded, not seen).
- `--cmdline "fips=1"` adds kernel arguments. `--rm-args rd.live.check` removes the
  check that reads the whole medium over the network at each start, for many minutes.
- It refuses when the output file exists, and when the image is for another CPU. It
  needs root, because it mounts an image (read).
- One run needs free space of about one more image below `TMPDIR`. `/tmp` is often in
  memory.
- It builds the EFI image again. Do not use `--skip-mkefiboot`. The signed files stay as
  the vendor made them, and such a medium started in a virtual machine with Secure Boot
  on. **Nobody recorded a start of it on a physical server with Secure Boot on.**

## A leftover mount

A killed `mkksiso` leaves the mount of the EFI image below `TMPDIR`. The next build or
the clean-up then fails with an error of the file system. Start it with
`unshare --mount --propagation private -- mkksiso ...`: the mount ends with the process.
A loop device can still stay: `losetup -l` lists it.

## Two builds at once

Both tried to install the missing tools, and `dnf` failed on its lock. Install the tools
once, before. In the step, only look whether `mkksiso` and `xorriso` are there.
