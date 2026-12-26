# A gateway makes its own zone, crashes in a loop or refuses every sign-in

- **Rules:** CEPH-RESOURCES-22, CEPH-RESOURCES-40, CEPH-RESOURCES-80, CEPH-RESOURCES-81,
  CEPH-RESOURCES-89, CEPH-RESOURCES-94
- **Source:** the part "Order" was seen on clusters. LDAP and STS come from the notes of
  main and from `rgw_ldap.cc` of upstream (read on 2026-12-23): no sign-in against a
  real directory was ever proved.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_object.py`

## Order

- Make realm, zone group, zone and their pools first, then one `period update --commit`,
  then the `rgw` service. A gateway that starts earlier makes a zone `default` with
  pools of its own.
- cephadm does not check that the realm, zone group and zone of a document exist.
- The ingress needs `ssl: true` with **separate** `ssl_cert` and `ssl_key`. One joined
  file gives `unable to stat SSL certificate from file haproxy.pem` and a crash in a
  loop (9.9.1).
- `radosgw-admin` cannot make a bucket. It needs a signed S3 `PUT` as the owner. In S3,
  `404 NoSuchBucketPolicy` means "no policy".
- `radosgw-admin user create --access-key ... --secret-key ...` shows the secret in the
  process list.

## The options of the service

- cephadm sets each entry of `config` at `client.rgw.<service_id>`. It ignores an
  unknown option and only warns `CEPHADM_INVALID_CONFIG_OPTION`. Read each option back
  from the daemon with `ceph config show`.
- cephadm mounts `custom_configs` without `:z`. Whether SELinux lets the gateway read
  them shows only on the host. Two entries with the same file name collide.
- **A change reaches the gateway only through `ceph orch redeploy rgw.<id>`.** A
  document whose only change is `custom_configs` or `config` restarts nothing.
  `reconfig` writes the files and restarts nothing either. This is for a person who
  changes a password later.

## LDAP

- Without `@USERNAME@` in the filter, the gateway puts its own parentheses around it. A
  filter with parentheses, such as `(memberOf=...)`, is then wrong, and every sign-in
  fails.
- `rgw_ldap_secret` is a path. A missing file is an empty password, without an error.
  The gateway trims the content and reads at most 1023 bytes.
- The gateway has no option for TLS or time limits of LDAP. `ldap.conf` of the container
  decides.

## STS

`rgw_sts_key` is exactly 16 characters. A daemon that did not read the document reports
`sts`, never nothing. An `echo` in a shell adds a line end that does not belong to the
key.

## Who can read the secrets

The bind password and the STS key stand in `ceph orch ls --export`, and the API of the
dashboard shows them to every user who may read `hosts`. Use a bind account with few
rights.
