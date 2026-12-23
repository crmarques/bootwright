# Licence acceptance returns success but the cluster is not accepted

- **Rules:** CEPH-43, CEPH-44, CEPH-45
- **Source:** IBM Storage Ceph behaviour, seen while building the code on main
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_native.py`: `license_accepted`, `LICENSE_STORE_FLOOR`;
  `ceph_native_bootstrap.py`, `ceph_tunnel_staging.py`)

Native success and a cleared `IBM_LICENSE_NOT_ACCEPTED` warning do not prove
that the acceptance is stored in the monitors.

| Symptom | Cause | What to do |
| --- | --- | --- |
| Success, but no stored acceptance | The acceptance record is about 123 KB. The monitors reject a config-key above `mon_config_key_max_entry_size` (default 65536) with `-27`; the manager only logs it and returns success. | Raise the limit (the code on main used 1 MiB) before accepting, prove the stored and running value, then read the entry back. A retry or clearing the warning cannot help. |
| `Error EINVAL: no hosts defined` | The licence call picks a host from the manager's inventory before any registry or SSH work. A bootstrap with `--skip-ssh` starts with none. | The code on main took exactly this refusal as expected, proved the seed that it owned and went on in the same apply. |
| On a FIPS host: `ValueError`, unsupported envelope | The lookup key is an MD5 of the licence text. A build that calls `hashlib.md5` without `usedforsecurity=False` fails. | A vendor build with the flag. Do not turn off the host's crypto policy. |
| The tool asks for registry access | Reading or showing the licence runs `cephadm pull`, also with a cached image. | It needs the verified registry login and SSH. It is not a read-only observation. |

To observe, read the monitors' stored acceptance entry, which is bound to the
image configuration id (not the platform manifest digest), without extracting
the licence.

## Bootstrap tail and Call Home

- IBM's bootstrap enables `call_home_agent`, which raises
  `CHA_ERROR_SENDING_REPORT` when its endpoint is unreachable. On a proxy-only
  host the module reaches it only through its own `proxy` option.
- Initialising the Call Home state is idempotent, so it can repeat while the
  active manager restarts. The code on main sent `enable-call-home` again only
  once, and only when the flag was missing and no licence acceptance or tunnel
  was recorded. It refused when the flag was cleared or an acceptance was
  recorded.
- The bootstrap restarts the manager several times. Give it a long time budget.
- A truncated `Failed command` wrapper does not name the inner command. Read the
  diagnostics before it.
- A reachable seed proves none of the later tail effects (shared configuration,
  dashboard status, log rotation).
