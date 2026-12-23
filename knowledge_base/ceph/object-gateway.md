# A changed bind password or STS key does not reach a running gateway

- **Rules:** CEPH-RESOURCES-22, CEPH-RESOURCES-54, CEPH-RESOURCES-80,
  CEPH-RESOURCES-81
- **Source:** RGW and cephadm behaviour, from the notes of the code on main; the
  LDAP filter read in `rgw_ldap.cc` of upstream on 2026-12-23
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_object.py`,
  `internal/providers/ceph_units.go`

## Delivery

Each of these looks like a successful apply that did not take effect.

- RGW reads the LDAP bind password and CA bundle from files that cephadm
  writes at deployment, and the STS key when the daemon starts.
- Re-applying a spec whose only change is `custom_configs` or the `config`
  map neither redeploys nor reconfigures: the dependency hash covers only the
  certificate.
- A reconfigure rewrites files but restarts nothing, and a renamed file is a
  new inode that a single-file bind mount does not see.
- A running RGW refuses a changed `rgw_sts_key` (no `runtime` flag).

Only `ceph orch redeploy` puts a new value in front of RGW. Prove it by a new
container id and start time, and a later refresh.

## LDAP

- Without `@USERNAME@`, RGW wraps the filter as `(&(<filter>)(<attr>=<uid>))`. A
  filter with its own parentheses, such as `(memberOf=...)`, then is invalid and
  every LDAP sign-in fails. With `@USERNAME@`, RGW replaces the first one and
  adds nothing. RGW does not escape the sign-in name, but an injected name never
  equals a declared object user ID.
- `rgw_ldap_secret` is a path. A missing or unreadable file is an empty
  password with no error. RGW trims the file and reads at most 1023 bytes; an
  all-whitespace file is undefined. Edge whitespace changes the password.
- RGW sets no LDAP TLS option or timeout, so `ldap.conf` of libldap governs.

## STS key

- `rgw_sts_key` is the raw 16-character key. The built-in default is the
  literal `sts`, so a daemon that has not read the spec reports `sts`, never
  nothing.
- A generated token (unpadded base64url, 22 characters or more) never fits.
  An opaque Secret keeps the final newline that a shell `echo` adds.
- There is no file option. The key is in the spec, the configuration database
  and each daemon's `config show`.

## Who can read them

The bind password and the STS key show in `ceph orch ls --export` and in the
dashboard's service API to every user with `hosts` read, not only to
administrators of the cluster. Use a bind account with least rights.

## The service spec

- cephadm sets each differing option of the `config` map at
  `client.rgw.<service_id>`, before deploy and on every serve pass. An unknown
  option is ignored with only `CEPHADM_INVALID_CONFIG_OPTION`, so read each
  option back from each daemon.
- cephadm bind-mounts `custom_configs` without `:z` or `:ro`, owned by the
  image's ceph user. Whether SELinux lets RGW read them shows only on the host:
  compare the file label with that of the daemon keyring. Two entries with one
  base name collide.
