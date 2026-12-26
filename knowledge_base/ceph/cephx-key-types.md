# A client reports `Malformed input [buffer:3]` for a CephX key

- **Rules:** PACKAGES-52, DATA-FOUNDATION-6
- **Source:** the error and the way out were seen on clusters with IBM Storage Ceph
  20.2.1-324 and Data Foundation 4.21. The kernel versions are read, not tried.

Ceph mints one of two key types, and not every client parses both. A Data Foundation
consumer whose libraries lack the `aes256k` handler fails on a type 2 key before it
authenticates. Its `StorageCluster` (`ocs.openshift.io`) shows
`ExternalClusterConnecting=False`, reason `ExternalClusterStateError`, with
`Malformed input [buffer:3]`, `monclient: keyring not found` and
`[errno 5] RADOS I/O error`, and stays `Progressing`.

| Type | Name | Secret | Encoded | Base64 prefix |
| --- | --- | --- | --- | --- |
| 1 | `aes` | 16 bytes | 28 bytes, 40 characters | `AQ` |
| 2 | `aes256k` | 32 bytes | 44 bytes, 60 characters | `Ag` |

## Which versions fit

- IBM builds from 20.2.1-297 on make only type 2.
- Data Foundation 4.21 cannot read type 2. Version 4.22.4 and later can.
- The kernel client (RBD and CephFS volumes) needs Linux 7.0, or 7.2 with FIPS, or a
  backport. `librbd`, `ceph-fuse` and NFS-Ganesha do not need it. The kernel
  5.14.0-687.5.3.el9_8 of RHEL 9.8 mounted CephFS with type 2, but not in
  [FIPS mode](fips-mode.md). **Whether RHCOS 4.22 has it was not verified.** Mount one
  volume of each kind early.

The way out that ran, before the export:
`ceph mon set auth_allowed_ciphers aes,aes256k`, then
`ceph mon set auth_preferred_cipher aes`. It lowers the security of the whole cluster,
so a person decides it. Never change `auth_service_cipher`. On a cluster that began with
type 2 (seen with 20.2.6), these two are not enough:
[the commands for one client](fips-mode.md).

## Look at a key

Fastest test: `ceph auth get-key <entity> | head -c 2`. The `rook-ceph-dashboard-link`
entry of an export holds a URL in `userKey`, so skip it.

## What decides the type

- `ceph mon dump` shows `auth_allowed_ciphers`, `auth_preferred_cipher` and
  `auth_service_cipher`. They are fields of the monitor map, written only by
  `ceph mon set <field> <value>`, not by `ceph config set`.
- With only `aes256k` allowed, asking for `aes` fails with
  `creating key with insecure key type ("aes") not allowed`.
- `get-or-create` adopts an existing entity and returns its stored key, so a re-run
  neither re-mints a bad key nor repairs it. `ceph auth rotate`, and a bare
  `get-or-create` after `auth rm`, mint the build default again.
- Never relabel the type word. The AES loader accepts any secret of 16 bytes or more, so
  a 32-byte secret relabelled type 1 silently uses its first 16.

Exporter users shared by several consumers make a repair racy: after one consumer
deletes and re-mints and another runs `auth rm`, a Secret keeps keys that Ceph no longer
holds, with no `Malformed input` to explain it.
