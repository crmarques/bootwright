# Building a RAM-only image runs out of space, or a tool refuses

- **Rules:** RHEL-18, RHEL-19, RHEL-25, RHEL-26
- **Source:** measured with a RHEL 9.8 x86_64 boot ISO, Lorax 44.7 and xorriso
  1.5.8. These are facts about the tools, not a claim of support.
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/disk_discovery_media.py`
  and `disk_discovery_ssh_sources.py` beside it

## Keep the image and the build small

- The inventory boot never reads the second stage of the installer, about
  1.25 GB of a 1.5 GB boot ISO. First copy only the boot tree with
  `xorriso -boot_image any replay -rm_r`: it keeps the El Torito entries for
  BIOS (`isolinux.bin`) and UEFI (`efiboot.img`). Then run one `mkksiso --add`.
  The image fell from about 1.7 GB to about 480 MB, and the peak of three
  builds at once fell by about two thirds.
- `mkksiso --add` accepts directories, and xorriso merges directories that
  collide, recursively. So passing only the patched initrd paths keeps the
  other boot files, and no intermediate ISO is needed.
- `TMPDIR` puts the temporary files of Lorax into a chosen scratch folder.
- Keep the rebuild of the embedded EFI image. A test run that skips it proves
  nothing about a UEFI boot.
- To publish, `rename` moves the private file to a staging name, then replaces
  the destination atomically. `EXDEV` means: copy the exact size. A hard link
  would carry a change of permissions or content to another reader.

## The SSH runtime from the installer image

- Read `images/install.img` directly from its extent in the verified ISO with
  `unsquashfs -offset`, extract only `LiveOS/rootfs.img`, and read the SSH
  files from it with read-only `debugfs`. Nothing boots or mounts that file
  system.
- The `sshd` from there may want `/usr/share/empty.sshd` and not
  `/var/empty/sshd`. Supply both as empty folders in RAM. Matching the names of
  the ELF libraries did not show the missing folder, so run `sshd -t` inside a
  virtual machine.
- `unsquashfs` 4.4 (RHEL) refuses an extraction folder that exists, with
  `File exists`, unless forced. 4.6 permits it. So a test that creates the
  folder first passes on a newer tool and fails on RHEL. Let `unsquashfs`
  create the folder, in a private parent.

## Not tried yet

On a physical BMC: the transfer time of the image over virtual media, and the
firmware boot of the image.
