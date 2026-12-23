# A client reports `Malformed input [buffer:3]` for a CephX key

- **Rules:** CEPH-81, CEPH-82, CEPH-124, PACKAGES-52, DATA-FOUNDATION-6
- **Source:** from the notes of the code on main

Ceph mints one of two key types, and not every client parses both. A Data
Foundation consumer whose libraries lack the `aes256k` handler fails on a
type 2 key before it authenticates. Its `StorageCluster`
(`ocs.openshift.io`) shows `ExternalClusterConnecting=False`, reason
`ExternalClusterStateError`, with `Malformed input [buffer:3]`,
`monclient: keyring not found` and `[errno 5] RADOS I/O error`, and stays
`Progressing`.

| Type | Name | Secret | Encoded | Base64 prefix |
| --- | --- | --- | --- | --- |
| 1 | `aes` | 16 bytes | 28 bytes, 40 characters | `AQ` |
| 2 | `aes256k` | 32 bytes | 44 bytes, 60 characters | `Ag` |

Fastest test: `ceph auth get-key <entity> | head -c 2`. The
`rook-ceph-dashboard-link` entry of an export holds a URL in `userKey`, so
skip it.

What decides the type:

- A vendor build can mint type 2 by default. `ceph mon dump` shows
  `auth_allowed_ciphers`, `auth_preferred_cipher` and `auth_service_cipher`.
  They are monmap fields, written only by `ceph mon set <field> <value>`, not
  by `ceph config set`.
- With only `aes256k` allowed, asking for `aes` fails with `creating key with
  insecure key type ("aes") not allowed`. Allowing `aes` is a downgrade for
  the whole cluster.
- `get-or-create` adopts an existing entity and returns its stored key, so a
  re-run neither re-mints a bad key nor repairs it. `ceph auth rotate`, and a
  bare `get-or-create` after `auth rm`, mint the build default again.
- Kernel RBD and CephFS clients need Linux 7.0 or later (7.2 with FIPS) for
  type 2. `librbd`, `ceph-fuse` and NFS-Ganesha do not.
- Never relabel the type word. The AES loader accepts any secret of 16 bytes
  or more, so a 32-byte secret relabelled type 1 silently uses its first 16.

Exporter users shared by several consumers make a repair racy: after one
consumer deletes and re-mints and another runs `auth rm`, a Secret keeps keys
that Ceph no longer holds, with no `Malformed input` to explain it.
