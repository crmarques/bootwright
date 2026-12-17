# The inventory image build exhausts scratch space or a qualified tool refuses

How the RHEL x86 inventory image of
[root-disk discovery](../../specs/base/machines.md#root-disk-discovery) is built so
that concurrent builds fit, and which tool behaviors broke earlier builds. The code is
[`disk_discovery_media.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/disk_discovery_media.py),
[`discovery_capacity.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/discovery_capacity.py)
and
[`disk_discovery_ssh_sources.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/disk_discovery_ssh_sources.py).
Sizes were measured on a RHEL 9.8 boot ISO with Lorax 44.7 and xorriso 1.5.8; they are
tool-contract observations, not a support claim.

- An earlier two-pass build kept a patched ISO, two extracted initrds, the discovery
  ISO and a copy per node. Lorax's `mkksiso --add` accepts directories and xorriso merges
  colliding directories recursively, so passing only the patched initrd paths keeps the
  other boot files and needs no intermediate ISO. `TMPDIR` keeps Lorax's temporary
  content in attributed scratch.
- The inventory boot never reads the installer second stage (about 1.25 GB of a 1.5 GB
  boot ISO). The builder first copies only the boot tree with `xorriso -boot_image any
  replay -rm_r`, which keeps the BIOS (`isolinux.bin`) and UEFI (`efiboot.img`) El Torito
  entries, then runs one `mkksiso --add`. The finished image fell from about 1.7 GB to
  about 480 MB, and three concurrent builds' peak fell by roughly two thirds.
  Production keeps embedded EFI rebuilding; a fixture run without it does not qualify it.
- Publishing needs no clone or hard link: `rename` moves the private file to a stage,
  then atomically replaces the destination, and `EXDEV` selects an exact-size copy.
  Hard links would expose permission or content changes to another consumer, so a source
  with multiple links is refused.
- Admission of overlapping builders uses kernel-locked per-filesystem byte budgets. A
  process id or elapsed time never proves a record stale.
- A final alias warning in the VM log proves neither a driver failure nor a stopped
  worker. Use the fixed bootstrap phases and the receipt state.
- The SSH inventory worker reads `images/install.img` directly from its verified ISO
  extent with `unsquashfs -offset`, extracts only the bounded `LiveOS/rootfs.img` and reads
  the fixed SSH runtime with read-only `debugfs`. It never boots or mounts that
  filesystem. The source `sshd` may need `/usr/share/empty.sshd` rather than
  `/var/empty/sshd`, so both inert empty directories are supplied in RAM. Matching ELF
  library names alone did not catch the absent directory, so run the daemon's `-t` check
  inside the VM.
- RHEL's `unsquashfs` 4.4 refuses an already-created extraction root with `File exists`
  unless forced, and 4.6 permits it, so pre-creating the destination on a newer
  development tool hid the refusal. The reader proves its private parent, requires an
  absent fixed child and lets `unsquashfs` create it without an overwrite flag.

Physical BMC acceptance (virtual media transfer time, firmware boot of the image)
remains a live gate. The size and peak figures predate the capacity lease.
