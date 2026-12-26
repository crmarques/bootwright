# A pool is not made, or making a file system stops the leading monitor

- **Rules:** CEPH-RESOURCES-8, CEPH-RESOURCES-40, CEPH-RESOURCES-83, CEPH-RESOURCES-87,
  CEPH-190
- **Source:** seen on clusters with IBM Storage Ceph 9 (20.2.1)
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_resources.py`

## Pools

- **Exit code 34** of `ceph osd pool create`: an OSD would get too many placement
  groups. A pool with `bulk` starts with its full number, so a few of them on few OSDs
  already meet the limit. Count before the build: pools x placement groups x size,
  divided by the OSDs. The pools of a gateway count too.
- **A name that starts with `.`** such as `.rgw.root`: the command says success and
  makes nothing, unless it has `--yes-i-really-mean-it`.
- In stretch mode, a pool that is made later takes neither the rule nor the size by
  itself. Set `stretch_rule`, size 4 and minimum 2 on `.mgr`, `.rgw.root` and the pools
  of the zone too.
- A block pool needs `rbd pool init <name>`.

## File systems

- **`allow_standby_replay` in the `set` list of `ceph fs new` ends the leading monitor
  on 20.2.1.** Use `ceph fs set <name> allow_standby_replay true` afterwards. `max_mds`
  and `standby_count_wanted` work in the list.
- `ceph fs new` sets the application of both pools itself.
- Data Foundation needs the subvolume group `csi`:
  `ceph fs subvolumegroup create <name> csi --pool_layout <data pool>`.
- Ready means: each rank is `up:active` in `ceph fs dump`, and the wanted standby is
  there.
