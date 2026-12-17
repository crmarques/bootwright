# A client reports `Malformed input [buffer:3]` for a CephX key

Ceph mints one of two CephX key types, and not every client parses both. A
Data Foundation consumer whose Ceph libraries lack the `aes256k` handler fails
on a type 2 key before it authenticates. The StorageCluster then shows
`ExternalClusterConnecting=False`, reason `ExternalClusterStateError`, with
`Malformed input [buffer:3]`, `monclient: keyring not found` and
`[errno 5] RADOS I/O error`, and stays `Progressing`.

| Type | Name | Secret | Encoded size | Base64 prefix |
| --- | --- | --- | --- | --- |
| 1 | `aes` | 16 bytes | 28 bytes, 40 characters | `AQ` |
| 2 | `aes256k` | 32 bytes | 44 bytes, 60 characters | `Ag` |

The fastest test is `ceph auth get-key <entity> | head -c 2`. The
`rook-ceph-dashboard-link` entry holds a URL in `userKey`, so a prefix test
skips it.

What decides the type:

- A vendor build can mint type 2 by default. `ceph mon dump` shows
  `auth_allowed_ciphers`, `auth_preferred_cipher` and `auth_service_cipher`.
  These are monmap fields written only by `ceph mon set <field> <value>`, not by
  `ceph config set`.
- With only `aes256k` allowed, asking for `aes` fails with `creating key with
  insecure key type ("aes") not allowed`. Allowing `aes` is a cluster-wide
  downgrade, so Bootwright never changes the cipher policy
  ([CEPH-82](../../specs/base/ceph.md#build)).
- `get-or-create` adopts an existing entity and returns its stored key. A
  re-run neither re-mints a bad key nor repairs one. `ceph auth rotate` and a
  bare `get-or-create` after `auth rm` mint the build default again.
- Kernel RBD and CephFS clients need Linux 7.0 or later (or 7.2 with FIPS) for
  type 2. `librbd`, `ceph-fuse` and NFS-Ganesha do not.
- Never relabel the type word. The AES loader accepts any secret of at least 16
  bytes, so a 32-byte secret relabelled type 1 silently uses its first 16.

Bootwright's side: `spec.security.cephx.keyType: aes256k` sends the type in the
cluster request (the Go side is in
[`ceph_layout.go`](../../internal/providers/ceph_layout.go)) and the native
worker proves every auth entry is type 2 with a 32-byte secret before the step is
`done`, failing with `cephx-policy` and disclosing no key
([CEPH-S15](../../specs/base/ceph.md#ceph-s15-a-declared-cephx-key-type)). A
generated client key is proved the same way before it is imported. FIPS mode
implies no key type. The proof is Bootwright's, not a Data Foundation contract.

The [FDF add-on](../../addons/fdf-external-ceph/README.md#limits) passes
`cephxKeyType` through and leaves the type to the cluster otherwise. Shared
exporter identities make a repair racy across consumers: one consumer's delete
and re-mint followed by another's `auth rm` leaves a Secret with keys Ceph no
longer holds and no `Malformed input` to explain it.
