# A directory proof fails only on btrfs

Two filesystem behaviors break directory checks that pass on tmpfs and XFS.
Unit suites pass in CI with the default temporary directory and fail with the
temporary directory on btrfs.

## A held descriptor lists stale

Whether `readdir` shows an entry created after the last `opendir` or
`rewinddir` is unspecified by POSIX. btrfs omits it: a descriptor opened on an
empty directory, then two directories created, lists `[]` through
`os.listdir(fd)`. CPython duplicates the descriptor, reads from its offset and
rewinds only afterward, so every first listing after an addition is stale. Go's
`(*os.File).ReadDir` reads from the current offset the same way.

List through a held descriptor only after rewinding it
(`os.lseek(fd, 0, os.SEEK_SET)`, or `Seek(0, io.SeekStart)` in Go), on the same
descriptor so an identity proof still binds the listing. The collection's helper
is `listed()` in
[`controller_files.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_files.py).
Run a suite once with the temporary directory on btrfs to find a new site, and
model the stale listing in a test (a held descriptor lists what it held at open
or last rewind).

## A device number does not survive a reboot

btrfs gives each mounted subvolume an anonymous `st_dev` from the kernel pool at
mount time, depending on mount order. A recorded `st_dev` compared with a later
`stat` identifies nothing across a reboot, even with every inode unchanged.
Within one mount it is constant, and a nested subvolume or mount shows another.

Identify a stored object across process lifetimes by its recorded inode and by
sitting on the same filesystem as the directory that holds it. A device
comparison within one process lifetime (two statuses of a held descriptor, a
listed entry against its opened parent) stays valid. Do not compare a recorded
device with a live one.

Current limit: the Go identity checks in
[`internal/nativefs`](../../internal/nativefs/identity_linux.go) compare a device
only within one process. Do not persist one. The Ceph host
records in
[`ceph_tunnel_custody.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_tunnel_custody.py)
and the cache directory proof in
[`ceph_host_runtime.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_host_runtime.py)
still keep `st_dev` beside the inode. They meet the same failure on a managed
host whose filesystem renumbers its device at boot.
