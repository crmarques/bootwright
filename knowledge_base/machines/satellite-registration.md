# The Satellite refuses a machine again, or `dnf` does not reach its content

- **Rules:** OS-31, RHEL-29, RHEL-58, RHEL-68, RHEL-79, RHEL-81
- **Source:** seen on physical servers with RHEL 9 and a Satellite, except where marked
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/managedos_rhsm_worker.py`

## `HTTP 422 The DMI UUID of this host matches other registered hosts`

The Satellite still has the entry of an earlier system on this machine. `--force` does
not help. Run `subscription-manager unregister` on the old system before it is gone.
Afterwards only an administrator of the Satellite can delete the entry of the host.

This also met a second try after an install that had already registered. It was seen
with `subscription-manager`. Whether the installer itself gets the same refusal was not
tried.

The source of Katello 4.16 (`registration_manager.rb`, read on 2026-12-30) looks for a host
with the same name and for one with the same UUID. It refuses only a UUID that belongs to
**another name**. The same name takes the entry over, also with a new UUID, as long as the
setting `host_profile_assume` is on, as it is by default. So look whether the two tries had
different names.

## `release --set 9.8` is refused

The content view offers only `9`. `subscription-manager release --list` then fails or
names no minor. Run `release --unset`: the content view is the pin.

## `dnf` ignores the proxy

`redhat.repo` has `proxy = _none_`. `subscription-manager` ignores the environment and
reads the proxy only from `rhsm.conf`. Write `proxy_hostname` and the other `proxy_`
keys below `[server]`, or empty them, then run `subscription-manager refresh`. A
`proxy=` in `dnf.conf` would also count for every other repository.

In a Kickstart, `rhsm --proxy` has no list of exceptions. A `/` in the password of a
proxy must be written as `%2F`.

## `unable to get local issuer certificate`, although the system trusts the authority

Every entry of `redhat.repo` has its own `sslcacert`. It replaces the trust of the
system. Set `rhsm.repo_ca_cert` in `rhsm.conf` and refresh.

## Secrets

Organization and activation key as arguments of `subscription-manager` are visible to
every account of the machine in `/proc`. The D-Bus call `RegisterWithActivationKeys` of
`com.redhat.RHSM1` takes them without that (from the code on main-v3).
