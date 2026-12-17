# A Ceph read refuses on output the fixture never produced

Unit fakes for the native Ceph code replay the shapes the author expected, so
each fact below first reached an operator as a refusal. The code that reads
them is in
[`ceph_native.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py)
and
[`ceph_native_osd.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_osd.py).
They are observations of vendor tools, not Bootwright rules; the readiness rule
they serve is [CEPH-40 and CEPH-78](../../specs/base/ceph.md#build).

| Read | What the tool does | What to do |
| --- | --- | --- |
| `ceph --format json config-key get`, `config show <who> <key>`, `fs subvolume getpath` | The native Python CLI prints a blank line before the value, so JSON parsing fails or works by accident. | Read a single value as text, without `--format json`. |
| `ceph osd metadata` right after `osd new` | An OSD the map holds before its first boot lists as `{"id": N}` with no `device_ids`. | Treat it as not yet booted, not as foreign. |
| `lsblk --json --paths --output PATH,...` | Without `NAME` the output is flat: util-linux draws the tree in the `NAME` column. Fixtures that nest `children` hide this. | Request `NAME` first (`DEVICE_TREE`). |
| `lsblk` `FSTYPE` of a just-created encrypted OSD volume | The type comes from the host's udev record, which the container's LVM may not update. The host showed `crypto_LUKS` minutes later. | Prove encryption from `cryptsetup luksDump`. |
| `lvs` versus `lsblk` during OSD creation | cephadm creates OSDs after the service call returns. A volume already tagged with the FSID and OSD id may not yet be a child in the `lsblk` tree. | A proof refusal while `ceph-volume` runs, or while a tagged volume has no daemon, reads the host as unsettled. |
| `podman container inspect` of a cephadm daemon | Daemon containers run with `--rm`, so a stopped, activating or redeploying daemon has no container (exit 125). The daemon directory exists before `unit.meta`, and the unit reports `LoadState=not-found` before the template is installed. | Observe a deploy step again, never admit it as a contradiction. A stopped unit with a running container still refuses at once. |
| Ownership of `/var/lib/ceph/<fsid>` | Every deploy chowns it to that daemon's user, so it belongs to whichever singleton deployed last (mode still 0700). | Re-prove the directory's device, inode and mode, never its owner, under a hold. |
| Daemon status after an outage | cephadm's cache keeps a returned host's daemons at status -1 `host is offline` until the next refresh, while `orch host ls` shows it online and health is `HEALTH_OK`. | A resource reads partial until the cache refreshes. Do not repair what the vendor will refresh. |
| keepalived and NFS after a reboot | cephadm deploys their units disabled on purpose, and only the active manager's serve loop starts them (keepalived only after the same host's haproxy runs). A host whose SSH failed stays offline in cephadm until its next host check (600 s by default). | Never enable or start these units. `ceph cephadm check-host <host>` clears the offline mark at once. |
| `ceph orch ...` while the manager restarts | The manager redeploys itself after `extra_container_args` change and for the dashboard, and respawns for module enables. A respawned manager is mapped available with a new gid before cephadm loads, and answers `ENOENT` ("No orchestrator configured") or `ENOTSUP`. | Treat a failure as the module's answer only when the gid it was sent to still holds one interval later, `orch status` answers available with backend cephadm, and the module answers its own read-only command. |

A ZIP-loaded module differs from a filesystem one: Ansible imports module
utilities from a ZIP, and `inspect.getsource` then reconstructs lines through
`linecache`, which splits literal Unicode line and paragraph separators. A
quoted string holding those characters becomes invalid Python in the bundle.
Write such characters as ASCII escapes, and test through the genuine loader.
Likewise an isolated worker loads its source bundle only in its forked child, so
a parent-side import of the diagnostics module fails in a clean interpreter
even when an in-process test passes. Test the production launchers under
`python -I` with no ambient collection.
