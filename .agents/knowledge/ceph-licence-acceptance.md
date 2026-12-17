# Ceph licence acceptance returns success but the cluster is not accepted

The vendor distribution requires licence acceptance during the bootstrap tail
([CEPH-43](../../specs/base/ceph.md#registry-licence-and-call-home)). Native
success and the cleared `IBM_LICENSE_NOT_ACCEPTED` warning do not prove that
the licence is stored. Four independent causes produce the same symptom.

| Symptom | Cause | Handling |
| --- | --- | --- |
| Acceptance prints success, then the persisted-licence postcondition fails | The serialized acceptance record is about 123 KB. The monitors reject a config-key entry above `mon_config_key_max_entry_size` (default 65536 bytes) with `-27`, but the manager's store call only logs the failure and returns success. | Raise the bound to `LICENSE_STORE_FLOOR` (1 MiB) before acceptance, prove the persisted and the running value, then read the acceptance entry back. Retrying the read or clearing the warning cannot help. |
| `Error EINVAL: no hosts defined` during a tunnelled bootstrap | The licence call selects a host from the manager's inventory before any registry or SSH work. A verified-tunnel bootstrap deliberately starts with an empty inventory (`--skip-ssh`). | The worker recognizes exactly that refusal in the private native output, proves the owned seed and continues in the same apply ([`ceph_tunnel_staging.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_tunnel_staging.py)). Any other failure stays a failed native command. |
| On a FIPS host, key derivation raises `ValueError` (unsupported envelope) | The licence lookup key is an MD5 of the licence text. A build that calls `hashlib.md5` without `usedforsecurity=False` fails under FIPS, while one that passes the flag works. | Bootwright's own reader passes the flag, so observation is unaffected. The vendor helper is outside Bootwright. Choose a vendor build that corrects it; the declaration does not switch the host's crypto policy off. |
| The native tool asks for registry access it was not given | Reading the licence runs `cephadm pull`, and the licence display always pulls before it extracts text. A cached image does not prove those calls succeed. | Keep acceptance behind the original registry and verified SSH boundaries. Never hand a manager a raw registry credential, and never call acceptance a read-only observation. |

Readiness therefore reads the monitors' persisted acceptance entry, bound to the
profile's image configuration id (not the platform manifest digest), without
invoking native licence extraction. Missing acceptance is unfinished; malformed
evidence refuses. The code is in
[`ceph_native.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py)
(`license_accepted`, `LICENSE_STORE_FLOOR`) and
[`ceph_native_bootstrap.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_bootstrap.py).

Other bootstrap-tail facts:

- Initialization of Call Home state is idempotent, so it can repeat while the
  active manager restarts. A missing flag with no acceptance or tunnel record
  reissues `enable-call-home` once. A cleared flag or any acceptance record
  still refuses.
- A truncated `Failed command` wrapper does not say which inner command
  failed. Read the retained native diagnostics that precede it, not the outer
  argv.
- Reaching the seed proves none of the later tail effects (shared
  configuration, dashboard status, log rotation). The worker proves its declared
  component outcomes only.
- IBM's bootstrap enables `call_home_agent`, which raises `CHA_ERROR_SENDING_REPORT`
  when its endpoint is unreachable. On a proxy-only host the module reaches the
  endpoint only through its own `proxy` option, which `callHomeProxy` sets
  ([CEPH-44 and CEPH-45](../../specs/base/ceph.md#registry-licence-and-call-home)).
  The bootstrap restarts the manager several times, so its phase has its own
  long budget.
