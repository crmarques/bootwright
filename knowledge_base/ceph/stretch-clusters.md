# Stretch mode enables with every OSD outside both sites

- **Rules:** CEPH-20, CEPH-23, CEPH-33, CEPH-90, CEPH-175, CEPH-182, CEPH-190,
  CEPH-RESOURCES-40
- **Source:** seen on stretch clusters with an arbiter, virtual and physical (IBM
  Storage Ceph 20.2.1-405); `CrushLocation.cc` and `add_host` read upstream on
  2026-12-23
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_stretch.py`

## The short-name bucket

An OSD announces its CRUSH location as `host=<short hostname> root=default`, while
cephadm's `add-bucket` uses the name of the host spec. With fully qualified host names,
the bucket under the site stays empty and every OSD sits outside both sites. A stretch
rule over them maps nothing, yet `enable_stretch_mode` passes its equal-weight check, at
0 = 0.

Move the short-name bucket of every data host under its site, and require equal and
positive site weights before enabling.

Two hosts that differ only after the first dot share one bucket ([host
names](host-names.md)).

## Locations

- cephadm applies the `location` of a host spec only at the first add, and makes a
  bucket with the **full** name. The clusters that ran had it and then moved the
  short-name bucket, so an empty bucket stayed. Without `location` it is cleaner, but
  this was not run yet.
- `ceph mon set_location` before the monitor joined ends with
  `Error ENOENT: mon.X does not exist`. Wait for the monitors first.
- Give the tiebreaker no host `location`: it would create its datacenter bucket, which
  must not exist before.
- cephadm passes `--set-crush-location` only when it deploys a monitor. A monitor
  deployed earlier, such as the bootstrap one, needs `mon set_location`.
- `public_network` takes a comma-separated list. cephadm deploys a monitor only on a
  host with an address in it. The arbiter often lives in another subnet ([a host that
  cephadm leaves out](orch-apply-and-waits.md)).

## Pools

- Ceph refuses to enter stretch mode while a pool has another `size` or `min_size` than
  the default 3 and 2. Afterwards the pools have 4 and 2. A pool that is made later does
  not get this by itself ([pools](pools-and-file-systems.md)).
- `ceph osd crush rule create-replicated` cannot write the rule. It needs `crushtool`:

  ```text
  rule stretch_rule {
      id <free id>
      type replicated
      step take default
      step choose firstn 0 type datacenter
      step chooseleaf firstn 2 type host
      step emit
  }
  ```

## After the loss of a site

A virtual IP came back only after 16 minutes, because cephadm looks at a lost host every
600 seconds. With `ceph config set mgr mgr/cephadm/host_check_interval 60` it took 70
seconds (seen).

Upstream documents `disable_stretch_mode`; the vendor says that stretch mode cannot be
left.

## Output shapes that fixtures get wrong

- `ceph mon dump` writes each `crush_location` as a list of `{"key", "val"}` objects,
  not `{key=value}` text.
- `ceph --format json osd getcrushmap` writes a newline before the binary map, and
  `crushtool -d` then refuses it. Fetch without `--format`.
- `crushtool` ships in the Ceph image, not on the host. Compile inside the image, and
  give `osd setcrushmap` the CRUSH version read before `getcrushmap`, so that a map
  changed in between refuses.

## FIPS on an arbiter that others installed

Look at `/proc/sys/crypto/fips_enabled` and `/etc/crypto-policies/state/current`.
`FIPS:OSPP` is a subpolicy and proves nothing by itself.
