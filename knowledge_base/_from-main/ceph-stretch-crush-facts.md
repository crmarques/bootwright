# A stretch cluster enables with every OSD outside both sites

Native facts that the [stretch topology rules](../../specs/base/ceph.md#stretch-mode)
(CEPH-20 to CEPH-24, CEPH-87 to CEPH-90) rest on. Most were read in the vendor
documentation and sources and confirmed on one live stretch run; the code is
[`ceph_native_stretch.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_stretch.py).

- **The OSD joins its short-name bucket.** An OSD announces its CRUSH location
  as `host=<short hostname> root=default`, and cephadm's `add-bucket` uses the
  name of the host spec. With fully qualified host names the spec's bucket under
  the site stays empty and every OSD sits outside both sites. A stretch rule over
  them maps nothing, yet `enable_stretch_mode` still passes its equal-weight
  check at 0 = 0. Move the short-name bucket of every data host under its site,
  and require equal, positive site weights before the attempt (CEPH-90).
- **Host `location` applies once.** cephadm creates the bucket from a host spec
  location only at the initial add and ignores later changes. The bootstrap host
  joins before any host spec, so prove its location by reading `osd crush tree`.
- **The tiebreaker's datacenter must not pre-exist.** A host `location` on the
  tiebreaker would create that bucket, so the tiebreaker declares none.
- **MON locations.** cephadm passes `--set-crush-location` only when it deploys
  a monitor, so a monitor deployed earlier (the bootstrap one) needs `mon
  set_location`. `public_network` takes a comma-separated list, and cephadm
  deploys a monitor only on a host with an address in it.
- **Pool sizes.** Ceph refuses to enter stretch mode while a pool has a non-
  default `size` or `min_size`. Pools then run 4/2. A pool named with a leading
  `.` (`.rgw.root`) answers success but creates nothing without
  `--yes-i-really-mean-it`, so create it on the stretch rule before the gateway
  needs it. NFS and SMB refuse on a stretch cluster for the same reason (CEPH-87).
- **Disabling.** Upstream documents `disable_stretch_mode`, the vendor says stretch
  mode cannot be exited. Bootwright never runs it (CEPH-24).

Output shapes that fixtures get wrong:

- `ceph mon dump` writes each `crush_location` as a list of `{"key", "val"}`
  objects, not `{key=value}` text.
- `ceph --format json osd getcrushmap` writes a newline before the binary map,
  and `crushtool -d` then refuses it. Fetch the map without `--format`.
- `crushtool` ships in the Ceph image, not on the host. Compile inside the
  frozen image and pass `osd setcrushmap` the CRUSH version read before
  `getcrushmap`, so a map changed in between refuses instead of being overwritten.

A provided tiebreaker host also needs `fips-mode-setup --check` evidence from
`/proc/sys/crypto/fips_enabled` and `/etc/crypto-policies/state/current`;
`FIPS:OSPP` is a subpolicy and proves nothing. Its removal runs the package's
`rm-cluster --fsid <fsid> --force`, never `--zap-osds`; see
[removal with a live manager](ceph-removal-with-a-live-manager.md).
