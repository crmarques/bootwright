# A Ceph read fails on output that a test double never produced

- **Rules:** CEPH-40, CEPH-185, CEPH-193
- **Source:** seen on real hosts with the code on main-v3; vendor tool behaviour
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_native.py`, `ceph_native_osd.py`)

| Read | What the tool does | What to do |
| --- | --- | --- |
| `ceph --format json config-key get`, `config show <who> <key>`, `fs subvolume getpath` | Prints a blank line before the value. | Read one value as text, without `--format json`. |
| `ceph config get <who> <key>` | Prints bare text and ignores `--format json`. JSON parsing works by accident for `true` and numbers. | Read as text. |
| `ceph osd metadata` right after `osd new` | An OSD before its first boot lists as `{"id": N}` with no `device_ids`. | Not yet booted, not foreign. |
| `lsblk --json --paths --output PATH,...` | Without `NAME` the output is flat: the tree is drawn in `NAME`. Fixtures that nest `children` hide this. | Request `NAME` first. |
| `lsblk` `FSTYPE` of a new encrypted OSD volume | It comes from the host's udev record, which the container's LVM may not update yet. | Prove encryption with `cryptsetup luksDump`. |
| `lvs` against `lsblk` during OSD creation | cephadm creates OSDs after the service call returns. A tagged volume may not yet be in the `lsblk` tree. | While `ceph-volume` runs, or a tagged volume has no daemon, the host is unsettled. |
| `podman container inspect` of a daemon | Containers run with `--rm`: a stopped or redeploying daemon has none (exit 125). The daemon folder exists before `unit.meta`, and the unit reports `LoadState=not-found` before its template is installed. | Look again. A stopped unit with a running container is a real contradiction. |
| Owner of `/var/lib/ceph/<fsid>` | Every deploy chowns it to that daemon's user (mode stays 0700). | Check device, inode and mode, never the owner. |
| Daemon status after an outage | cephadm's cache keeps a returned host's daemons at -1 `host is offline` until the next refresh, while `orch host ls` shows it online. | Wait for the refresh. |
| keepalived and NFS after a reboot | Their units are disabled on purpose. Only the active manager's serve loop starts them (keepalived after the haproxy of that host). A host whose SSH failed stays offline until its next host check (600 s by default). | Never enable or start them. `ceph cephadm check-host <host>` clears the mark. |
| `ceph orch ...` while the manager restarts | The manager redeploys itself after `extra_container_args` change and for the dashboard, and respawns when a module is enabled. A respawned manager is mapped available with a new gid before cephadm loads, and answers `ENOENT` ("No orchestrator configured") or `ENOTSUP`. | Take a failure as real only when the same gid is still there later, `orch status` says available with backend cephadm, and the module answers a read of its own. |

## Two streams, and commands that hang

- `cephadm shell` prints notes such as `Inferring fsid ...` on **stderr**. Never join
  the two streams before you parse.
- A client can print the whole JSON and then hang until the time limit (seen with
  `ceph mgr module ls`). A complete answer of a **read** can be used. After a change,
  read the state again.
- `ceph config get global` is no valid command. Use `ceph config dump --format json`.

## Values that differ from what was written

- `ceph orch ls --export` leaves out false values such as `ssl: false`. The exact
  document is in `ceph config-key get mgr/cephadm/spec.<service>`. **Both hold private
  keys and passwords.**
- `ceph config dump` holds values that nobody declared, for example `osd_memory_target`
  of each host, which the autotuner writes.
- Pools such as `.mgr`, `.rgw.root` and `<zone>.rgw.*`, the users of Data Foundation and
  `rgw-admin-ops-user` are made by programs and not by a person.

## Services that nobody applied

`ceph orch ls` describes discovered daemons that have no stored spec: cephadm makes an
unmanaged `ServiceSpec` for the bootstrap monitor and manager, and
`ceph orch ls --export` lists them with the stored ones. A test double that only repeats
what was applied cannot show these entries.
