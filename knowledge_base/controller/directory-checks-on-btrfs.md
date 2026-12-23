# A directory check fails only on btrfs

- **Rules:** CONTROLLER-29, CONTROLLER-43
- **Source:** seen in the unit suites of main with the temporary directory on
  btrfs
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_files.py`
  (`listed()`), `internal/nativefs/identity_linux.go`

Tests pass on tmpfs and XFS and fail on btrfs, for example with an empty listing
or "directory was replaced". Two behaviors cause it.

## A held descriptor lists stale

POSIX does not say whether `readdir` shows an entry that was created after the
last `opendir` or `rewinddir`. btrfs does not show it: a descriptor that was
opened on an empty directory lists `[]` through `os.listdir(fd)` after two
directories were created. CPython duplicates the descriptor, reads from its
offset and rewinds only afterward, so every first listing after an addition is
stale. Go's `(*os.File).ReadDir` also reads from the current offset.

Rewind before listing through a held descriptor
(`os.lseek(fd, 0, os.SEEK_SET)`, or `Seek(0, io.SeekStart)` in Go), on the same
descriptor, so that an identity proof still binds the listing. To find a new
site, run a suite once with the temporary directory on btrfs. A test can model
it: a held descriptor lists what was there at the open or the last rewind.

## A device number does not survive a reboot

btrfs gives each mounted subvolume an anonymous `st_dev` at mount time, which
depends on the mount order. So a recorded `st_dev` identifies nothing after a
reboot, although every inode is unchanged. Within one mount it is constant, and
a nested subvolume or mount shows another one.

- Identify a stored object across processes by its recorded inode and by sitting
  on the same file system as the directory that holds it.
- Comparing devices within one process stays valid: two statuses of a held
  descriptor, or a listed entry against its opened parent. So a check "on its
  parent's device" also refuses a folder that someone made a subvolume.
- Never compare a recorded device with a live one. On main,
  `ceph_tunnel_custody.py` and `ceph_host_runtime.py` (same folder as
  `controller_files.py`) still keep `st_dev` beside the inode, so a managed host
  that renumbers its device at boot fails there.
