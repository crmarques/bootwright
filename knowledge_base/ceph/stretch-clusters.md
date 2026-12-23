# Stretch mode enables with every OSD outside both sites

- **Rules:** CEPH-20, CEPH-23, CEPH-24, CEPH-87, CEPH-90, CEPH-174, CEPH-175
- **Source:** vendor documentation and sources, confirmed on one live stretch
  cluster; `CrushLocation.cc` and `add_host` read upstream on 2026-12-23
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_stretch.py`

## The short-name bucket

An OSD announces its CRUSH location as `host=<short hostname> root=default`,
while cephadm's `add-bucket` uses the name of the host spec. With fully
qualified host names, the bucket under the site stays empty and every OSD sits
outside both sites. A stretch rule over them maps nothing, yet
`enable_stretch_mode` passes its equal-weight check, at 0 = 0.

Move the short-name bucket of every data host under its site, and require
equal and positive site weights before enabling.

Two hosts that differ only after the first dot share one bucket, on any Ceph
cluster. Ceph then counts them as one failure domain. cephadm also cuts the name
of a daemon there, and refuses a second `mon.<name>`.

## Locations

- cephadm applies the `location` of a host spec only at the first add and
  ignores later changes. The bootstrap host joins before any host spec: prove
  its location with `osd crush tree`.
- Give the tiebreaker no host `location`: it would create its datacenter
  bucket, which must not exist before.
- cephadm passes `--set-crush-location` only when it deploys a monitor. A
  monitor deployed earlier, such as the bootstrap one, needs
  `mon set_location`.
- `public_network` takes a comma-separated list. cephadm deploys a monitor
  only on a host with an address in it.

## Pools

- Ceph refuses to enter stretch mode while a pool has a non-default `size` or
  `min_size`. Pools then run 4/2.
- Creating a pool whose name starts with `.` (`.rgw.root`) answers success but
  creates nothing without `--yes-i-really-mean-it`. Create it on the stretch
  rule before a gateway needs it.
- Because of these two facts about pools, Bootwright refuses NFS and SMB on a
  stretch cluster (CEPH-87, CEPH-RESOURCES-10).

Upstream documents `disable_stretch_mode`; the vendor says that stretch mode
cannot be left.

## Output shapes that fixtures get wrong

- `ceph mon dump` writes each `crush_location` as a list of `{"key", "val"}`
  objects, not `{key=value}` text.
- `ceph --format json osd getcrushmap` writes a newline before the binary map,
  and `crushtool -d` then refuses it. Fetch without `--format`.
- `crushtool` ships in the Ceph image, not on the host. Compile inside the
  image, and give `osd setcrushmap` the CRUSH version read before
  `getcrushmap`, so that a map changed in between refuses.

## FIPS on a provided tiebreaker

The evidence of `fips-mode-setup --check` is in `/proc/sys/crypto/fips_enabled`
and `/etc/crypto-policies/state/current`. `FIPS:OSPP` is a subpolicy and proves
nothing.
