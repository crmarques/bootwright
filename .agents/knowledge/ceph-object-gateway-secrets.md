# A changed LDAP bind password or STS key does not reach a running gateway

The object gateway reads its LDAP bind password and CA bundle from files that
cephadm writes at deployment, and its STS key when the daemon starts. Several
vendor behaviors follow, and each looks like a successful apply that did not
take effect. The contract is
[CEPH-RESOURCES-54](../../specs/base/ceph-resources.md#changes-and-removal) and
the object-gateway rules; the code is
[`ceph_native_object.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_object.py)
and the request projection in [`ceph_units.go`](../../internal/providers/ceph_units.go).

- **Search filter.** Without `@USERNAME@`, RGW wraps the filter as
  `(&(<filter>)(<attr>=<uid>))`, so a parenthesized filter such as
  `(memberOf=...)` becomes invalid and every LDAP sign-in fails. The projection
  renders `(&<filter>(<nameAttribute>=@USERNAME@))` and omits the option
  without a filter. RGW does not escape the sign-in name, but an injected name
  never equals a declared object user ID.
- **Bind password file.** `rgw_ldap_secret` is a path. A missing or unreadable
  file is an empty password with no error. RGW trims the file and reads at most
  1023 bytes, and an all-whitespace file is undefined. A value RGW would trim
  or cut is refused (`MAX_BIND = 1023`; one line, no edge whitespace).
- **LDAP trust.** RGW sets no LDAP TLS option or timeout, so libldap's
  `ldap.conf` governs.
- **Custom config files.** cephadm bind-mounts `custom_configs` without `:z`
  or `:ro`, owned by the image's ceph user. Whether SELinux lets RGW read them is
  proved on the host, by comparing the file label with the daemon keyring's. Two
  entries with one basename collide.
- **A service `config` map.** cephadm sets each differing option at
  `client.rgw.<service_id>`, before deploy and on every serve pass. An unknown
  option is ignored with only `CEPHADM_INVALID_CONFIG_OPTION`, which is why
  readiness reads each option back from each daemon.
- **STS key.** `rgw_sts_key` is the raw 16-character key. Its built-in default
  is the literal `sts`, so a daemon that has not read the spec reports `sts`,
  never nothing, and readiness treats any other value than the stored one as
  pending. A generated `token` Secret (unpadded base64url, 22 or more characters)
  never fits. An opaque Secret keeps a final newline that a shell `echo` adds.
  There is no file option, so the key sits in the spec, the configuration
  database and each daemon's `config show`, readable by every Ceph
  administrator. Compare only by keyed digest and redact it from diagnostics.
- **Re-delivery.** Re-applying a spec whose only change is `custom_configs` or
  the `config` map neither redeploys nor reconfigures its daemons, since the
  dependency hash covers only the certificate. A reconfigure rewrites files
  but restarts no Ceph daemon, and a renamed file is a new inode that a
  single-file bind mount does not see. A running RGW also refuses a changed
  `rgw_sts_key` (the option has no `runtime` flag). Only `ceph orch redeploy`
  puts a new password, CA bundle or STS key in front of RGW. Prove it by the
  daemon's container start time, a changed container id and a later refresh.

The bind password and STS key show in `ceph orch ls --export` and the
dashboard's service API to every user with `hosts` read. Use a bind account
with least rights ([CEPH-RESOURCES-54](../../specs/base/ceph-resources.md#object-gateways)
keeps the note).
