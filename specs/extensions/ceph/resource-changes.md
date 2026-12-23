# Changes of Ceph resources

- **Extension:** `ceph` (rules `CEPH-RESOURCES-n`, codes `ceph.*`)
- **Implements:** `StorageObject`, for the kinds and types of
  [Ceph resources](resources.md)
- **Owns:** The ownership proof of each Ceph resource, how it changes in place,
  and how it or one of its members is removed
- **Related:** [resources](resources.md), [changes](changes.md),
  `lifecycle/destroy.md`,
  `lifecycle/safety.md`, `trust/rotation.md`

## Model

### Ownership proof

"Absent" always needs a list or a lookup that answers without the thing.

| Native object | Proof | What absent means |
| --- | --- | --- |
| Pool, also a zone pool of a gateway | The owner mark in the pool's application metadata, and the recorded pool id. | The pool list answers without that name. |
| CRUSH rule | The recorded rule id. | The rule list answers without it. |
| File system and its subvolume groups | The recorded file system id and each recorded group name in that system. | The relevant list answers without that member. |
| Subvolume | The owner mark in the subvolume's metadata, and the recorded path. | The subvolume list of its group answers without it. |
| RBD image | The owner mark in the image's metadata, and the recorded image id. | The image list of its pool answers without it. |
| CephX user | The recorded entity name, with the key that the keyring holds for it. It cannot carry a mark. | `ceph auth get` answers that the entity does not exist. |
| Realm, zone group, zone | The recorded ids. | The vendor's list answers without it. |
| Object user | The recorded user id, and a pair of it whose access key the record, the keyring or `prepared` names. If it has none of them, CEPH-RESOURCES-76 decides. | `radosgw-admin user info` answers that the user does not exist. |
| Bucket | The recorded bucket id. | `radosgw-admin bucket stats` answers that it does not exist. |
| NFS export | The recorded service key, pseudo path and export id. | The export list answers without that pseudo path. |
| SMB resource | The recorded resource type and id. It cannot carry a mark. | `ceph smb show` answers without that resource. |
| NVMe-oF subsystem | The recorded subsystem serial number and each namespace id with its backing image id. | The gateway lists no such NQN. |
| Mirroring relation | The peer identity and both pool ids of each recorded pair. | Both ends confirm that the recorded relation is gone. |

Verified loss of a cluster proves absence only within the lost FSID.
CEPH-RESOURCES-48 says what that means for the peer of a mirrored pool.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Change a pool, a file system or a CephX user | `ceph osd pool set` and `set-quota`; `ceph fs set` and `add_data_pool`; `ceph auth caps` | [Pools](https://docs.ceph.com/en/latest/rados/operations/pools/), [CephFS administration](https://docs.ceph.com/en/latest/cephfs/administration/), [User management](https://docs.ceph.com/en/latest/rados/operations/user-management/) |
| Resize | `rbd resize`; `ceph fs subvolumegroup resize`; `ceph fs subvolume resize` | [rbd(8)](https://docs.ceph.com/en/latest/man/8/rbd/), [FS volumes and subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/) |
| A new version of a gateway's bind password, CA bundle or STS key | `ceph orch apply -i -` with the `rgw` service specification, then `ceph orch redeploy` of its `rgw` service | [Service management](https://docs.ceph.com/en/latest/cephadm/services/), [Monitoring services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/) |
| Change or remove a bucket policy | S3 `PutBucketPolicy` and `DeleteBucketPolicy` over HTTPS | [Bucket policies](https://docs.ceph.com/en/latest/radosgw/bucketpolicy/) |
| Change the display name of an object user (CEPH-RESOURCES-46) | `radosgw-admin user modify` | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/) |
| Replace the keys of an object user (CEPH-RESOURCES-41) | `radosgw-admin key create`, then `key rm` | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/), [Admin guide](https://docs.ceph.com/en/latest/radosgw/admin/) |
| Remove a pool, a CRUSH rule | `ceph osd pool rm`; `ceph osd crush rule rm` | [Pools](https://docs.ceph.com/en/latest/rados/operations/pools/), [CRUSH maps](https://docs.ceph.com/en/latest/rados/operations/crush-map/) |
| Remove a file system | `ceph fs fail`, `ceph fs rm` | [CephFS administration](https://docs.ceph.com/en/latest/cephfs/administration/) |
| Remove a subvolume or its group | `ceph fs subvolume rm`; `ceph fs subvolumegroup rm` | [FS volumes and subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/) |
| Remove an RBD image, a CephX user, an NFS export | `rbd rm`; `ceph auth rm`; `ceph nfs export rm` | [rbd(8)](https://docs.ceph.com/en/latest/man/8/rbd/), [User management](https://docs.ceph.com/en/latest/rados/operations/user-management/), [NFS exports](https://docs.ceph.com/en/latest/mgr/nfs/) |
| Remove a bucket | `radosgw-admin bucket rm --purge-objects` | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/) |
| Remove an object user | `radosgw-admin user rm`, without `--purge-data` | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/) |
| Remove an object gateway (CEPH-RESOURCES-50, CEPH-RESOURCES-68) | `ceph orch rm` of its ingress and `rgw` service; `radosgw-admin zone rm`, `zonegroup rm`, `realm rm`; `ceph osd pool rm` | [Service management](https://docs.ceph.com/en/latest/cephadm/services/), [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/) |
| Remove an SMB resource | `ceph smb apply` with `intent: removed` | [SMB](https://docs.ceph.com/en/latest/mgr/smb/) |
| Remove an NVMe-oF subsystem | The command line of the NVMe-oF gateway | [NVMe-oF target](https://docs.ceph.com/en/latest/rbd/nvmeof-target-configure/) |
| Withdraw a replication (CEPH-RESOURCES-55) | `rbd mirror pool peer remove`, `rbd mirror image disable`, `rbd mirror pool disable`, `ceph auth rm`, `ceph config-key rm` | [RBD mirroring](https://docs.ceph.com/en/latest/rbd/rbd-mirroring/), [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/) |
| Remove a member of a resource | `ceph fs rm_data_pool`, `ceph fs subvolumegroup rm`, the namespace removal of the NVMe-oF gateway, `rbd mirror image disable`, `rbd mirror pool disable` | [CephFS administration](https://docs.ceph.com/en/latest/cephfs/administration/), [FS volumes and subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/), [NVMe-oF target](https://docs.ceph.com/en/latest/rbd/nvmeof-target-configure/), [RBD mirroring](https://docs.ceph.com/en/latest/rbd/rbd-mirroring/) |

## Rules

### Changes in place

- **CEPH-RESOURCES-35** If `config.sizeBytes` of an existing RBD image is
  smaller than the image, Bootwright MUST block the image with
  `ceph.resource-change-not-possible`.
- **CEPH-RESOURCES-36** When the read-back of a Ceph resource after its step
  acted differs from the declaration, Bootwright MUST record the step as
  `failed` with `apply.step-failed`.
- **CEPH-RESOURCES-37** Bootwright MUST compare the members of a resource by
  the key of this table. Reordering has no effect. An addition needs fresh
  checks. The remaining members are compared with their own recorded
  identities.

  | Member | Key |
  | --- | --- |
  | Additional data pool of a file system | Pool reference |
  | Subvolume group | Name |
  | NVMe namespace | `nsid` |
  | Pair of a replication | Primary pool reference |
  | Image of a pair | Image reference |

- **CEPH-RESOURCES-65** A member that the declaration no longer names MUST stay
  owned and block the removal of what it uses. Bootwright reports it
  (`apply.undeclared-owned`), and only CEPH-RESOURCES-53 removes it. A former
  key pair follows SECRETS-99.
- **CEPH-RESOURCES-44** Bootwright MUST refuse to replace in place the default
  data pool of a file system, the image of an existing namespace or the peer
  pool of a pair (`apply.immutable-field-changed`). It MUST compare native ids,
  also after a member was omitted and added again. A new identity under a
  reused name needs fresh ownership checks.
- **CEPH-RESOURCES-46** For a changed display name of an object user or policy
  of a bucket, Bootwright MUST verify the prior value and the recorded identity
  first, and keep the change pending until a fresh read proves its result. It
  MUST change a display name with `radosgw-admin user modify`, and change or
  remove a bucket policy through signed HTTPS requests of the owner.

### Grants

- **CEPH-RESOURCES-42** Bootwright MUST list each new or widened grant of this
  table as a `trust` effect and name the grantee and the scope. An uncertain
  comparison counts as widening.

  | Kind or type | Grant |
  | --- | --- |
  | `Bucket` | A statement of the bucket policy |
  | `client` | `spec.config.access` raised to `readWrite` |
  | `nfsExport` | A client added to or widened in `spec.config.native.clients`; a wider `access_type` or `squash` |
  | `nvmeofSubsystem` | A host added to `spec.config.hosts` |
  | `smbResource` | A new or wider access, such as a `login_control` entry |

### Changed credentials

- **CEPH-RESOURCES-41** When it replaces the keys of an object user, Bootwright
  MUST keep the working access until each consumer verified the new keys and an
  independent backup is proved. `secret rotate` starts it (SECRETS-98), and
  SECRETS-99 says when `radosgw-admin key rm` ends the former pair. A display
  name change MUST keep the keys and the user identity.
- **CEPH-RESOURCES-54** When a new version exists of the Secret of
  `spec.authentication.ldap.bindPasswordRef` or
  `spec.config.sts.keyRef` of a gateway, or of the `trustBundleRef` of
  its `LDAPServer`, the next `apply` MUST plan an update of that gateway. The
  update MUST apply the owned `rgw` service specification again with
  `ceph orch apply -i -`, and MUST redeploy the gateway's `rgw` daemons with
  `ceph orch redeploy` while a daemon runs with another value. An unchanged
  version plans no update.
- **CEPH-RESOURCES-66** In that update, Bootwright MUST send only the new
  version to the cluster. It MUST compare the stored and running values with
  the recorded version only through a keyed digest, under a key drawn for the
  attempt. A stored or running value equal to neither version blocks the
  gateway (`safety.unknown-state`).
- **CEPH-RESOURCES-67** Bootwright MUST record the new version only after every
  placed daemon is proved to run with it. An interrupted update repeats from
  what the cluster holds.

RGW reads the bind password and the CA bundle from files that cephadm writes at
deployment, and the STS key when the daemon starts. So a new specification
alone changes no running daemon. A new STS key ends the temporary credentials
that the old key signed. No service review applies (SECRETS-89).

### Removal

- **CEPH-RESOURCES-38** Bootwright MUST classify the removal of a pool, a file
  system, a subvolume, an RBD image, a bucket, an object user, a `client`
  and an object gateway as `data-loss`. These remove data, or end credentials
  that a holder outside the plan uses. Any other removal with either effect has
  the same class.
- **CEPH-RESOURCES-39** When `destroy` removes a Ceph cluster, Bootwright MUST
  NOT remove its Ceph resources one by one: the purge removes them (CEPH-67,
  DESTROY-61). A `replication` that names the cluster is never part of the
  purge. CEPH-RESOURCES-55 withdraws it first, and `destroy` of the cluster
  alone refuses with `destroy.in-use` while it stays. A surviving peer needs
  its own observed and authorized clean-up.
- **CEPH-RESOURCES-68** The removal of a gateway MUST check live consumers, and
  withdraw its recorded ingress before it stops its RGW service. Bootwright
  MUST NOT remove a pool that another resource still uses.
- **CEPH-RESOURCES-50** When `destroy` removes an `ObjectGateway`, Bootwright
  MUST list each implicit zone pool that CEPH-RESOURCES-18 created for it,
  except `.rgw.root`, as its own `data-loss` line. It MUST list the zone, the
  zone group and the realm, each as its own `data-loss` line, when no other
  resource uses them.
- **CEPH-RESOURCES-51** Bootwright MUST count every bucket of the zone of a
  gateway as a dependent of that gateway, and every bucket that a user owns as
  a dependent of that user, whether or not a declaration or a record names the
  bucket. It MUST refuse the removal with `destroy.in-use` while one exists.
- **CEPH-RESOURCES-52** Bootwright MUST remove an object user with
  `radosgw-admin user rm` and MUST NOT pass `--purge-data`.
- **CEPH-RESOURCES-53** `destroy --undeclared --kind <kind> --name <name>` MUST
  remove each part of this table that the declaration no longer names
  (DESTROY-5). It
  MUST list each removal with its class (CEPH-RESOURCES-38), block it while a
  dependent still uses the part, and leave a separately owned pool or image
  intact. A surviving replication peer follows CEPH-RESOURCES-39.

  | Kind or type | `parts` |
  | --- | --- |
  | `FileSystem` | An additional data pool attachment, a subvolume group |
  | `nvmeofSubsystem` | A namespace |
  | `ObjectUser` | A former key pair, under the conditions of SECRETS-99 |
  | `replication` | A pair, an image of an image-mode pair |

A bucket that is created again is no proof that its data was restored.

### Withdrawal of a replication

- **CEPH-RESOURCES-55** `destroy --kind StorageResource --name <name>`,
  `destroy --all`, and `destroy --undeclared` for a replication that no
  declaration names MUST withdraw the whole relation, and only while both
  clusters answer and their records still own it. Bootwright MUST run these
  vendor commands in this order, steps 1 and 2 for each pair:

  | Step | On | Commands |
  | --- | --- | --- |
  | 1 | Peer | `rbd mirror pool peer remove` of the peer id that the relation recorded, then `rbd mirror pool disable` |
  | 2 | Primary | `rbd mirror image disable` for each image of an image-mode pair, then `rbd mirror pool disable` |
  | 3, after the last pair | Primary | `ceph auth rm client.rbd-mirror-peer` and `ceph config-key rm rbd/mirror/peer_client_id`, only when the record of this relation shows that its own bootstrap created them |

- **CEPH-RESOURCES-69** Bootwright MUST repeat a withdrawal command only after
  it reads back the state that the command changes. A mirror state that no
  record of the relation names (a peer, an enabled image or a credential) MUST
  stop the step without a native change.
- **CEPH-RESOURCES-70** Bootwright MUST read back, for each pool, mirror mode
  `disabled` with no peer and, on the primary, no mirrored image and the
  absence of both names of step 3. Only then MUST it delete the ownership
  records of the relation and the retained bootstrap token, and the ownership
  record of the pair last.
- **CEPH-RESOURCES-56** Withdrawal MUST leave each `StoragePool` and each image
  of both clusters intact, and Bootwright MUST NOT delete the peer's images. No
  field chooses it: the operator deletes them with the vendor's tools.
  Bootwright MUST list the withdrawal as a `data-loss` effect, because the
  protection of the images ends.
- **CEPH-RESOURCES-71** Bootwright MUST keep the bootstrap token out of every
  plan, record, log and result, and delete the retained copy under
  `trust/secrets.md`.
- **CEPH-RESOURCES-57** `destroy --all` MUST plan the withdrawal of a recorded
  replication before the purge of either cluster that it names. A replication
  whose peer is lost, or whose cluster no longer proves its record, MUST NOT be
  withdrawn by Bootwright. The operator removes the mirror state with the
  vendor's tools and runs `forget`.

After a withdrawal, a replica image on the peer is an ordinary image that no
input names, and the peer pool no longer starts empty (CEPH-RESOURCES-49).
