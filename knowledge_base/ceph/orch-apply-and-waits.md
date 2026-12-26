# `ceph orch apply` ends with 0, but a host, label or daemon is missing

- **Rules:** CEPH-33, CEPH-40, CEPH-185, CEPH-189
- **Source:** seen on hosts with IBM Storage Ceph 9
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py`

## The input

- YAML documents with `---` between them. A YAML list gives
  `Service Spec is not an (JSON or YAML) object`.
- `unmanaged`, `networks`, `custom_configs` and `extra_container_args` stand at the top,
  not below `spec`.
- **Exit 0 can hide a refused document.** Look for `error`, `failed`, `invalid` and
  `unexpected keyword` in the output, then read `ceph orch host ls` and
  `ceph orch ls --export` back. The reason stands on standard error, and cephadm takes no
  document after the refused one.
- An error of `ServiceSpec.__init__` can name the wrong class. Trust the name of the
  field.
- Put hosts, `mon` and `mgr` into **one** call. Otherwise the default placement makes a
  monitor on a new host, and the cluster warns `CEPHADM_STRAY_DAEMON`.
- **A host document replaces all labels of the host.** Without `_admin`, cephadm deletes
  `/etc/ceph/ceph.conf` and the admin key there. Later an export for Data Foundation
  failed with `PermissionDeniedError errno 13`.

## A host that cephadm leaves out

A monitor is placed only on a host with an address in `public_network`. cephadm leaves
another host out and gives no error. The only trace is in `ceph log last 100 cephadm`:
`Filtered out host ... does not belong to mon public_network(s)`.

## Waiting

- After a restart of the manager, commands fail for a while with `ENOENT` or `ENOTSUP`.
  Ask again until `ceph orch status --format json` says `available: true` with the
  backend `cephadm`. A `prometheus` service turns on a module, and so restarts the
  manager too.
- `ceph orch ps` and `ceph orch ls` answer from a cache. Use `--refresh` and compare
  `last_refresh`.
- `HEALTH_OK` says nothing about a missing MDS, gateway or ingress. Compare
  `status.running` with `status.size`.
- What cephadm could not start is only in `ceph health` (`CEPHADM_APPLY_SPEC_FAIL`,
  `CEPHADM_DAEMON_PLACE_FAIL`), and it goes away for some seconds in each round.
  `ceph health detail` holds all that the program printed, also keys.

| Wait for | Read | Limit that was enough |
| --- | --- | --- |
| Monitors | Every name in `ceph mon dump`, and in its `quorum` | 10 minutes |
| Disks | Every host in `ceph orch device ls --format json --refresh` | 10 minutes |
| OSDs | `num_up_osds` and `num_in_osds` | 30 OSDs on 6 hosts took 14 to 16 minutes. A limit of 15 minutes failed. |
| Services | `running` is at least `size` | 15 minutes |

One OSD takes about 21 seconds, and cephadm works on one host after the other. So make
the limit longer while the number of OSDs still grows.
