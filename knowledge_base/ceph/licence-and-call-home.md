# Licence acceptance returns success but the cluster is not accepted

- **Rules:** CEPH-43, CEPH-44, CEPH-200, CEPH-201, CEPH-202, CEPH-203
- **Source:** seen with IBM Storage Ceph 20.2.1-405, except where marked
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py`
  (`license_accepted`, `LICENSE_STORE_FLOOR`)

## The licence

| Symptom | Cause | What to do |
| --- | --- | --- |
| Success, but nothing is stored | The entry has about 123 KB. The monitors refuse more than `mon_config_key_max_entry_size` (65536) with `-27`. The manager only logs it and returns success. This also happens **inside** the bootstrap. | `ceph config set mon mon_config_key_max_entry_size 1048576`, read the value back from each running monitor, accept again, then look for `mgr/cephadm/<version>_license_<hash>` in `ceph config-key ls`. |
| `Error EINVAL: no hosts defined` | The call needs a host in the inventory. A bootstrap with `--skip-ssh` has none. | Do not use `--skip-ssh`. |
| `ValueError` on a host in FIPS mode | The key of the entry is an MD5 of the text, without `usedforsecurity=False` (image `v9.9.1-25074`). | A build with the correction, such as 20.2.2-349. Do not turn off the crypto policy. |
| The tool asks for the registry | To read, show or accept the licence, it always pulls the image, also a cached one. | The registry login must work first. |

- The cleared warning `IBM_LICENSE_NOT_ACCEPTED` proves nothing.
- `--automatically-accept-license` of the bootstrap is unknown to 20.1.0-221.
- Later: `ceph orch accept-license --image <image>`.

## Call Home

- The acceptance of the licence turns the module `call_home_agent` on. Without a way to
  IBM the health becomes `HEALTH_ERR` with `CHA_ERROR_SENDING_REPORT`.
- The module has its own proxy, `mgr/call_home_agent/proxy`. It ignores the proxy of the
  host.
- To keep it off, bootstrap with `--disable-ibm-call-home`. Only builds from 20.2 know
  it. The help does not show it (read in 20.2.1-405 and 20.2.2-349).
- To turn it off later, first `ceph mgr module disable call_home_agent`, then
  `ceph orch deny call-home-enabled`. In the other order the client prints success and
  then hangs until its time limit.
