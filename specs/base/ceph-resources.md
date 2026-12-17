# Ceph resources

- **Area:** `ceph-resources` (rules `CEPH-RESOURCES-n`, codes `ceph-resources.*`)
- **Owns:** Ceph data resources, clients, exports, replication and removal inside a
  declared cluster
- **Related:** [ceph](ceph.md), [services](services.md), [secrets](../trust/secrets.md),
  [destroy](../lifecycle/destroy.md)

## Model

A Ceph resource is a built-in kind. Its input file names one `CephCluster` in
`spec.clusterRef`. Its work follows core cluster readiness, applicable upgrade
hops and the objects that its references require. Each independently
resumable effect has its own [step and record](../lifecycle/plan.md).
A service reference selects a declaration on that cluster. A gateway
starts its selected service itself. Independent steps may run in parallel.

A file declares the whole resource, never a patch. After the resource exists,
`apply` handles each changed field by its change class
([objects](../api/objects.md)). Only `destroy` removes a resource.

| Kind | Declares | Needs |
| --- | --- | --- |
| `CephPlacementPolicy` | A CRUSH rule over hosts, and default replica counts. | The cluster. |
| `CephPool` | One pool: its role, protection, autoscale, quota and compression. | The cluster; the policy that it names. |
| `CephFilesystem` | One CephFS file system and its subvolume groups. | Its pools, an `mds` service. |
| `CephSubvolume` | One subvolume of a file system. | A file system. |
| `CephRBDImage` | One RBD image. | A pool. |
| `CephClient` | One CephX user with access to one pool, file system or subvolume. | That scope. |
| `CephObjectGateway` | A realm, a zone group and a zone, bound to one `rgw` service. | Its pools and a deferred `rgw` declaration. |
| `CephObjectUser` | One S3 user with keys from a Secret. | A gateway, a Secret. |
| `CephObjectBucket` | One S3 bucket and its policy. | A gateway, a user. |
| `CephNFSExport` | One export of an `nfs` service. | A file system or a subvolume. |
| `CephSMBResource` | One resource of the SMB manager. | A file system or a subvolume, for a share. |
| `CephNVMeoFSubsystem` | One NVMe-oF subsystem of an `nvmeof` service. | RBD images. |
| `CephReplication` | One-way journal RBD mirroring between two clusters. | Pools and images in both clusters. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: CephPool
metadata:
  name: rbd

spec:
  clusterRef: ceph-stretch
  role: rbd

  autoscale:
    bulk: true
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Create or change a pool | `ceph osd pool create`, `ceph osd pool set`, `ceph osd pool application enable`, `ceph osd pool set-quota`, `ceph osd erasure-code-profile set` |
| Remove a pool | `ceph osd pool rm` |
| CRUSH rule of a policy | `ceph osd crush rule create-replicated`, `ceph osd crush rule rm` |
| Create or change a file system | `ceph fs new`, `ceph fs add_data_pool`, `ceph fs set` |
| Remove a file system | `ceph fs fail`, `ceph fs rm` |
| Subvolume group and subvolume | `ceph fs subvolumegroup create`, `resize`, `rm`; `ceph fs subvolume create`, `resize`, `info`, `getpath`, `metadata set`, `rm` |
| RBD image | `rbd create`, `rbd resize`, `rbd image-meta set`, `rbd rm` |
| RBD mirroring | `rbd mirror pool enable`, `rbd mirror pool peer bootstrap create` and `import`, `rbd mirror image enable`, and their `disable` forms |
| CephX user | `ceph auth add`, `ceph auth caps`, `ceph auth get`, `ceph auth rm` |
| Realm, zone group, zone, object user, keys | `radosgw-admin realm`, `zonegroup`, `zone`, `user`, `metadata get` and `metadata put` for the initial key pair |
| Authentication options of a gateway | `ceph orch apply` with the `rgw` service specification |
| A new version of a gateway's bind password, CA bundle or STS key | `ceph orch apply -i -` with the `rgw` service specification, `ceph orch redeploy` of its `rgw` service |
| Bucket and bucket policy | S3 `CreateBucket`, `GetBucketPolicy`, `PutBucketPolicy` and `DeleteBucketPolicy` over HTTPS, signed with AWS Signature Version 4 |
| Remove a bucket | `radosgw-admin bucket rm --purge-objects` |
| Remove an object user | `radosgw-admin user rm`, without `--purge-data` |
| Remove a member of a resource | `ceph fs rm_data_pool`, `ceph fs subvolumegroup rm`, the namespace removal of the NVMe-oF gateway, `rbd mirror image disable`, `rbd mirror pool disable` |
| NFS export | `ceph nfs export apply`, `ceph nfs export rm` |
| SMB resource | `ceph mgr module enable smb`, `ceph smb apply` |
| NVMe-oF subsystem | The command line of the NVMe-oF gateway |
| Observation | `ceph osd pool ls detail`, `ceph osd crush rule ls`, `ceph fs ls`, `ceph fs subvolume ls`, `rbd ls`, `radosgw-admin ... info`, `ceph auth get`, `ceph nfs export ls`, `ceph smb show`, `ceph orch ls` |

## Ownership proof

Each step observes before it acts ([plan](../lifecycle/plan.md)). "Absent"
always needs a list or a lookup that answers without the thing.

| Native object | Proof | What absent means |
| --- | --- | --- |
| Pool, also a zone pool of a gateway | The owner mark in the pool's application metadata, and the recorded pool id. | The pool list answers without that name. |
| CRUSH rule | The recorded rule id. | The rule list answers without it. |
| File system and its subvolume groups | The recorded file system id and each recorded group name in that system. | The relevant list answers without that member. |
| Subvolume | The owner mark in the subvolume's metadata, and the recorded path. | The subvolume list of its group answers without it. |
| RBD image | The owner mark in the image's metadata, and the recorded image id. | The image list of its pool answers without it. |
| CephX user | The recorded entity name, with the key that the keyring holds for it. | `ceph auth get` answers that the entity does not exist. |
| Realm, zone group, zone | The recorded ids. | The vendor's list answers without it. |
| Object user | The recorded user id and access key. | `radosgw-admin user info` answers that the user does not exist. |
| Bucket | The recorded bucket id. | `radosgw-admin bucket stats` answers that it does not exist. |
| NFS export | The recorded service key, pseudo path and export id. | The export list answers without that pseudo path. |
| SMB resource | The recorded resource type and id. It cannot carry a mark. | `ceph smb show` answers without that resource. |
| NVMe-oF subsystem | The recorded subsystem serial number and each namespace id with its backing image id. | The gateway lists no such NQN. |
| Mirroring relation | The peer identity and both pool ids of each recorded pair. | Both ends confirm the recorded relationship is gone. |

Verified loss only establishes absence within the lost FSID. CEPH-RESOURCES-48
states what that means for the peer of a mirrored pool.

## Rules

### References and names

- **CEPH-RESOURCES-1** If a `Ref` field of a Ceph resource names a Ceph object of another cluster than its `spec.clusterRef`, Bootwright MUST refuse the input with `ceph-resources.invalid`.

  Only `peerClusterRef` and `peerPoolRef` of a `CephReplication` name another cluster.
- **CEPH-RESOURCES-2** Bootwright MUST create a pool, a file system, a subvolume, an RBD image, an object user and a bucket under the `metadata.name` of its resource, except a pool that declares `spec.nativeName`.
- **CEPH-RESOURCES-3** If two declared resources would own one native object, Bootwright MUST refuse the input with `ceph-resources.invalid`.
- **CEPH-RESOURCES-4** If an object user is named `dashboard`, or the endpoint name of a gateway equals that of another gateway or the name of a Ceph host, Bootwright MUST refuse the input with `ceph-resources.invalid`.

### Pools

- **CEPH-RESOURCES-5** If a field names a pool whose role or protection does not fit the use that its field table states, Bootwright MUST refuse the input with `ceph-resources.invalid`.
- **CEPH-RESOURCES-6** Where a replicated pool is on a cluster without stretch mode, Bootwright MUST refuse the input with `ceph-resources.invalid` unless the hosts that the `osd` services of the cluster place number at least the effective size.

  Use the declared policy or inline replication settings. Resolve any missing
  count to 3 replicas (4 in stretch mode) and minimum 2. The plan shows
  the origin of each count and all pools affected by a policy change.
- **CEPH-RESOURCES-7** Where a pool is erasure coded, Bootwright MUST refuse the input with `ceph-resources.invalid` unless those hosts number at least `dataChunks` plus `codingChunks`.
- **CEPH-RESOURCES-8** Where the cluster has stretch mode, Bootwright MUST create each pool with the stretch rule, size 4 and minimum size 2.
- **CEPH-RESOURCES-9** If a cluster has stretch mode, and a `CephPlacementPolicy` names it or a `CephPool` of it declares `placementPolicyRef`, `replicated` or `erasure`, Bootwright MUST refuse the input with `ceph-resources.invalid`.
- **CEPH-RESOURCES-10** Where the cluster has stretch mode, Bootwright MUST refuse a `CephNFSExport`, a `CephSMBResource` and a `CephNVMeoFSubsystem` of it with `ceph-resources.invalid`.
- **CEPH-RESOURCES-11** When Bootwright creates an erasure-coded pool of role `rbd` or `cephfsData`, it MUST enable overwrites on it.

Ceph itself refuses a pool that would exceed its placement-group limit per
OSD; the step then fails with the vendor's message.

### Services and file systems

- **CEPH-RESOURCES-12** If a resource needs a native service that its `CephCluster` does not declare with the matching type, Bootwright MUST refuse the input with `ceph-resources.invalid`.

  A file system needs the `mds` service `mds.<file system name>`. A gateway, export or subsystem selects a service of type `rgw`, `nfs` or `nvmeof` respectively by its full [service key](ceph.md#input).
- **CEPH-RESOURCES-13** If the `mds` service of a file system places fewer daemons than it needs, Bootwright MUST refuse the input with `ceph-resources.invalid`. It needs `activeCount` plus `standbyCountWanted`, and at least twice `activeCount` with `standbyReplay`.
- **CEPH-RESOURCES-14** If an `rgw` service of a cluster is bound by no gateway or by more than one, Bootwright MUST refuse the input with `ceph-resources.invalid`.

  The core cluster step defers the daemon and its ingress to the gateway.
  A scoped apply that requests only the core cluster leaves them deferred.
- **CEPH-RESOURCES-15** Bootwright MUST create a file system with `ceph fs new` over its declared pools, and MUST NOT use `ceph fs volume` or `--force` for it.
- **CEPH-RESOURCES-16** If one pool of role `cephfsMetadata`, `cephfsData` or `rgw` is used by two file systems or gateways, Bootwright MUST refuse the input with `ceph-resources.invalid`.

### Object gateways

- **CEPH-RESOURCES-17** Bootwright MUST create the realm, the zone group and the zone of a gateway without `--default`.
- **CEPH-RESOURCES-18** Bootwright MUST create the zone pools that a gateway does not declare: a replicated pool for each placement role it leaves out, and `<zone>.rgw.meta`, `<zone>.rgw.control`, `<zone>.rgw.log`, `<zone>.rgw.otp`, `<zone>.rgw.dedup` and `.rgw.root` once per FSID.
- **CEPH-RESOURCES-19** If a gateway declares `authentication`, or a `CephObjectBucket` names it, and its terminating service does not end TLS, Bootwright MUST refuse the input with `ceph-resources.invalid`.

  The S3 key of an LDAP user carries the user's directory password, and STS returns temporary credentials in its answer. Ceph administrators can read the bind password and the STS key in the `rgw` service specification, so use a bind account with least rights.

- **CEPH-RESOURCES-40** A gateway MUST be the only writer of its
  [RGW service](https://docs.ceph.com/en/latest/cephadm/services/rgw/)
  and associated ingress. Bootwright MUST complete these steps in order.

  1. Wait for core readiness, upgrade hops and declared pools. Create or
     verify the cluster-owned `.rgw.root` under an exclusive hold on the
     FSID and pool name. Keep this pool until cluster removal.
  2. Prepare zone pools, then the realm, zone group and zone. Verify each
     native identity before continuing or resuming a partial setup.
  3. Derive `rgw_realm`, `rgw_zonegroup` and `rgw_zone` from the gateway.
     Refuse those keys in the native service (`ceph-resources.invalid`).
     Apply the bound service with its authentication settings and check
     the observed daemon placement and zone.
  4. Start any ingress whose `backend_service` names that service. Verify
     the endpoint, routing and any required TLS before admitting consumers.

  A service-only change follows the same dependency checks and preserves
  zone identities. A gateway removal checks live consumers and withdraws
  its recorded ingress before stopping its RGW service. Never remove a
  pool still used by another resource.

- **CEPH-RESOURCES-54** When a new version exists of the Secret of
  `spec.authentication.ldap.bindPasswordRef` or
  `spec.authentication.sts.keyRef` of a gateway, or of the `trustBundleRef`
  of its `LDAPServer`, the next `apply` MUST plan an update of that gateway.
  The update MUST re-apply the owned `rgw` service specification with
  `ceph orch apply -i -` and MUST redeploy the gateway's `rgw` daemons with
  `ceph orch redeploy` while a daemon runs with another value. Bootwright
  MUST send only the new version to the cluster. It MUST compare the stored
  and running values with the recorded version only through a keyed digest
  under a key drawn for the attempt. It MUST record the new version only
  after every placed daemon is proved to run with it. A stored or running
  value equal to neither version blocks the gateway
  (`safety.unknown-state`). An interrupted update repeats from what the
  cluster holds. An unchanged version plans no update.

  RGW reads the bind password and the CA bundle from files that cephadm
  writes at deployment, and the STS key when the daemon starts, so a
  re-apply alone changes no running daemon. A new STS key ends the
  temporary credentials that the old key signed. The service review of
  [SECRETS-62](../trust/secrets.md) does not apply.

### Object users and buckets

The native metadata write of a first key pair has no conditional update.
CEPH-RESOURCES-45 and CEPH-RESOURCES-46 replace it with checks before and after.

- **CEPH-RESOURCES-20** Bootwright MUST give an object user exactly the access key and the secret key of the Secret named by `spec.accessKeyRef`, and MUST NOT let Ceph generate a key for it.
- **CEPH-RESOURCES-21** Bootwright MUST give every secret value of a Ceph resource (an object user key, the STS key, a peer bootstrap token, an SMB password) to `ceph`, `rbd` or `radosgw-admin` only as [SECRETS-3](../trust/secrets.md) states.
- **CEPH-RESOURCES-22** If the value of a Secret does not fit its use in a Ceph resource, Bootwright MUST block the resource with `secrets.value-unfit`.

  A key of an object user holds 1 to 128 visible ASCII characters other than `&`, `<` and `>`. The STS key is exactly 16 letters and digits. The bind password of the `LDAPServer` of a gateway is one line of 1 to 1023 bytes.
- **CEPH-RESOURCES-23** Bootwright MUST create a bucket and set its policy through the S3 API of the gateway, signed with the keys of the bucket's owner.
- **CEPH-RESOURCES-24** Bootwright MUST verify the certificate of a gateway for its `spec.endpoint.fqdn` against the `ca.crt` part of the `tlsCertificate` Secret that `serviceSecrets` of the cluster binds to its terminating service.

- **CEPH-RESOURCES-45** Bootwright MUST write the first key pair of an object user only under exclusive administration of that user. It MUST reserve the UID without generating keys, verify the reservation of its own operation, and reread the user's empty and unchanged metadata, before it sends the key pair on standard input. It MUST NOT use this write for an existing account, a display name change or a rotation.
- **CEPH-RESOURCES-46** For a display name or policy change of an object user or bucket, Bootwright MUST verify the prior value and the recorded identity first, and keep the change pending until a fresh read proves its result. It MUST change a display name with `radosgw-admin user modify`, and MUST make a bucket policy change or policy removal through the owner's signed HTTPS requests.
- **CEPH-RESOURCES-41** When replacing an object user's keys, Bootwright
  MUST preserve working access until each consumer verifies the new
  keys and independent backup is proved under [rotation](../trust/secrets.md).
  A display name change MUST preserve keys and user identity.
- **CEPH-RESOURCES-42** Bootwright MUST list a new or widened grant as a
  `trust` effect and name the grantee and the scope. A grant is a bucket
  policy statement, a `CephClient` `spec.access` raised to `readWrite`, a
  client added to or widened in `native.clients` of a `CephNFSExport`, a
  wider `access_type` or `squash` of an export, a host added to `spec.hosts`
  of a `CephNVMeoFSubsystem`, and a new or wider access of a
  `CephSMBResource`, such as a `login_control` entry. Treat an uncertain
  comparison as widening. Recreating a bucket establishes no proof of data
  restoration.

### Clients, exports and subsystems

- **CEPH-RESOURCES-25** Bootwright MUST give a `CephClient` exactly the capabilities that its one scope and its `access` derive.

  A pool scope covers the pool and the data pools of its images. A file system scope covers that file system. A subvolume scope covers the path of that subvolume.
- **CEPH-RESOURCES-26** Bootwright MUST keep the key that Ceph generates for a `CephClient` in the keyring as a produced value of the object, and MUST NOT replace it while the client exists.

  `secret reveal --of CephClient/<name> --part key` reveals it.
- **CEPH-RESOURCES-27** If `native` of a `CephNFSExport` serves NFSv3, UDP or Kerberos, Bootwright MUST refuse the input with `ceph-resources.invalid`.
  For an export without explicit access settings the controller uses
  read-only access, root squashing, an empty client list and no security
  labels. It derives the CephFS name from the selected backing. A supplied
  mount path must contain the export path. For a subvolume, the recorded
  native root must also contain the export path.
- **CEPH-RESOURCES-28** If the `path` of an export lies outside the path of its file system or subvolume, Bootwright MUST block the export with `ceph-resources.change-not-possible`.
- **CEPH-RESOURCES-29** If an NFS export and an SMB share serve the same file system or subvolume, Bootwright MUST refuse the input with `ceph-resources.invalid`.
- **CEPH-RESOURCES-30** If `native` of a `CephSMBResource` has `intent: removed`, a type other than the four types of the SMB manager, or a password, Bootwright MUST refuse the input with `ceph-resources.invalid`.

  [SMB](https://docs.ceph.com/en/latest/mgr/smb/) identity is the resource
  type and its native key within one FSID. Use `cluster_id` for a cluster,
  `cluster_id` and `share_id` for a share, `auth_id` for join credentials,
  and `users_groups_id` for a users-and-groups record. The share's
  `cluster_id` must agree with `smbClusterRef`.
- **CEPH-RESOURCES-31** Before the first step of a `CephSMBResource` of a cluster, Bootwright MUST enable the `smb` manager module with `ceph mgr module enable smb`.

  The vendor does not enable this module by default, and `ceph smb apply` needs it.
- **CEPH-RESOURCES-32** If `hosts` of a `CephNVMeoFSubsystem` holds `*`, Bootwright MUST refuse the input with `ceph-resources.invalid`.

- **CEPH-RESOURCES-47** Bootwright MUST order the `CephSMBResource` objects of a cluster by the `cluster_id` and `ref` values in `native`, resolve `domain_settings.join_sources` against join credentials and `user_group_settings` against users and groups in the same Ceph cluster, and mirror the SMB service placement from the cluster resource. If the `spec.auxiliaryImages` of the cluster do not pin `samba` and `samba_metrics`, Bootwright MUST refuse the resource with `ceph-resources.invalid`.
- **CEPH-RESOURCES-43** Bootwright MUST reject a duplicate SMB identity,
  contradictory backing filesystem, or Secret destination outside the
  selected resource's password fields (`ceph-resources.invalid`). Require
  exactly one binding per password, each naming a `usernamePassword` Secret's
  `password` part or an explicitly named part of an `opaque` Secret.
  Join records require `auth.username`. Users-and-groups records require
  at least one entry in `values.users`. A share's `cephfs.volume` and
  any `cephfs.subvolume` must agree with its resolved backing.
  For an NFS export, preserve the service, pseudo path and recorded export
  id as its immutable identity. Check `fsal.fs_name` against the selected
  filesystem and verify the live backing path before exporting.

### Replication

- **CEPH-RESOURCES-33** If any pair in `CephReplication` does not join replicated `rbd` pools with matching native names in different clusters, either cluster belongs to another replication, or the peer declares no `rbd-mirror` service, Bootwright MUST refuse the input with `ceph-resources.invalid`.
- **CEPH-RESOURCES-34** If a pair in image mode names no image, an image outside the primary pool, an image without `journaling`, or an image with a separate data pool, Bootwright MUST refuse the input with `ceph-resources.invalid`.

- **CEPH-RESOURCES-48** Bootwright MUST observe the peer side of a mirrored pool independently of the primary cluster before any change to it, also after verified loss of the primary FSID. Verified loss establishes absence only within the lost FSID, and the peer of a mirrored pool may survive.
- **CEPH-RESOURCES-49** Before it enables mirroring for a pair, Bootwright MUST block the pair (`ceph-resources.peer-not-empty`) if the peer pool holds an image that the record of that pair does not name, or an image that is primary. A changed primary FSID makes a new relation, whose record names no image of the former one. Bootwright MUST NOT remove, demote or promote an image of the peer pool for this check.

### Changes and removal

- **CEPH-RESOURCES-35** If `sizeBytes` of an existing RBD image is smaller than the image, Bootwright MUST block the image with `ceph-resources.change-not-possible`.
- **CEPH-RESOURCES-36** When the read-back of a Ceph resource after its step acted differs from the declaration, Bootwright MUST record the step as `failed` with `apply.step-failed`.
- **CEPH-RESOURCES-37** Bootwright MUST compare additional data pools by
  pool reference, subvolume groups by name, NVMe namespaces by `nsid`,
  replication pairs by primary pool reference and the images of a pair by
  image reference. Reordering has no effect. Additions require fresh checks.
  A missing member stays owned and blocks removal of its dependencies. Report
  `apply.undeclared-owned` and compare the remaining declarations against
  their own recorded identities. CEPH-RESOURCES-53 removes such a member.
  Detaching a filesystem leaves its separately owned pools intact.
- **CEPH-RESOURCES-44** Bootwright MUST refuse in-place replacement of a
  filesystem's default data pool, an existing namespace's image or a
  pair's peer pool (`apply.immutable-field-changed`). Compare native ids,
  including after omission and re-addition. A new identity under a reused
  name requires fresh ownership checks.
- **CEPH-RESOURCES-38** Bootwright MUST classify the removal of a pool, a file system, a subvolume, an RBD image, a bucket, an object user, a `CephClient` and an object gateway as a `data-loss` effect ([safety](../lifecycle/safety.md)).

  These remove data or end credentials that a holder outside the plan uses.
  The same class applies to any other removal with either effect.
- **CEPH-RESOURCES-39** When `destroy` removes a `CephCluster`, Bootwright MUST NOT remove its Ceph resources one by one.

  The purge removes local resources ([ceph](ceph.md)). [Destroy](../lifecycle/destroy.md)
  checks dependents and governs record removal. A `CephReplication` that names
  the cluster is never a member of the purge. CEPH-RESOURCES-55 withdraws it
  first, and `destroy` of the cluster alone refuses with `destroy.in-use`
  while it stays. A surviving replication peer requires its own observed and
  authorized cleanup.
- **CEPH-RESOURCES-50** When `destroy` removes a `CephObjectGateway`, Bootwright MUST list each implicit zone pool that CEPH-RESOURCES-18 created for it, except `.rgw.root`, as its own `data-loss` line. It MUST list the zone, the zone group and the realm, each as its own `data-loss` line, when no other resource uses them.
- **CEPH-RESOURCES-51** Bootwright MUST count every bucket of the zone of a gateway as a dependent of that gateway, and every bucket that a user owns as a dependent of that user, whether or not a declaration or a record names the bucket, and MUST refuse the removal with `destroy.in-use` while one exists.
- **CEPH-RESOURCES-52** Bootwright MUST remove an object user with `radosgw-admin user rm` and MUST NOT pass `--purge-data`.
- **CEPH-RESOURCES-53** `destroy --undeclared --kind <kind> --name <name>` MUST remove each member that the declaration no longer names, for a `CephFilesystem` an additional data pool attachment or a subvolume group, for a `CephNVMeoFSubsystem` a namespace, and for a `CephReplication` a pair or an image of an image-mode pair, mirroring CEPH-56. It MUST list each removal with its class under CEPH-RESOURCES-38, MUST block it while a dependent still uses the member, and MUST leave a separately owned pool or image intact. A surviving replication peer keeps CEPH-RESOURCES-39.
- **CEPH-RESOURCES-55** `destroy --kind CephReplication --name <name>`, `destroy --all`, and `destroy --undeclared` for a replication that no declaration names MUST withdraw the whole relation, and only while both clusters answer and their records still own it. For each pair, in this order, Bootwright MUST run these vendor commands on the cluster that the step names:
  1. On the peer, `rbd mirror pool peer remove` of the peer id that the relation recorded, then `rbd mirror pool disable`.
  2. On the primary, `rbd mirror image disable` for each image of an image-mode pair, then `rbd mirror pool disable`.
  3. After the last pair, on the primary, `ceph auth rm client.rbd-mirror-peer` and `ceph config-key rm rbd/mirror/peer_client_id`, only when the record of this relation shows that its own bootstrap created them.

  Bootwright MUST repeat a command only after it reads back the state that the command changes. It MUST read back, for each pool, mirror mode `disabled` with no peer and, on the primary, no mirrored image, and for the primary the absence of both names. Only then MUST it delete the relation's own ownership records and the retained bootstrap token, and the ownership record of the pair last. A mirror state that no record of the relation names (a peer, an enabled image or a credential) MUST stop the step without a native change.
- **CEPH-RESOURCES-56** Withdrawal MUST leave each `CephPool` and each image of both clusters intact. A replica image on the peer becomes an ordinary image that no input names, and the peer pool no longer starts empty (CEPH-RESOURCES-49). Bootwright MUST NOT delete the peer's images, and no field chooses it: the operator deletes them with the vendor's tools. Bootwright MUST list the withdrawal as a `data-loss` effect, because the relation's protection of the images ends (CEPH-RESOURCES-38). It MUST keep the bootstrap token out of every plan, record, log and result, and delete the retained copy under [secrets](../trust/secrets.md).
- **CEPH-RESOURCES-57** `destroy --all` MUST plan the withdrawal of a recorded replication before the purge of either cluster that it names. A replication whose peer is lost, or whose cluster no longer proves its record, MUST NOT be withdrawn by Bootwright. The operator removes the mirror state with the vendor's tools and runs `forget`.

## Scenarios

### CEPH-RESOURCES-S1 First apply of the stretch resources

Proves: CEPH-RESOURCES-2, CEPH-RESOURCES-8, CEPH-RESOURCES-15, CEPH-RESOURCES-17, CEPH-RESOURCES-36, CEPH-RESOURCES-40.

- Given `ceph-stretch` is done and has stretch mode
- And input files declare the pools `cephfs-metadata`, `cephfs-data` and `rgw-default`, the file system `cephfs` and the gateway `rgw-default`
- When the operator runs `bootwright apply`
- Then Bootwright creates the three pools under their names, with the stretch rule, size 4 and minimum size 2
- And it creates `cephfs` with `ceph fs new` after its pools
- And it creates the realm, zone group and zone of `rgw-default` without `--default`
- And only then do the RGW service, ingress and endpoint checks run in order
- And each step is `done` only after the read-back equals the declaration

### CEPH-RESOURCES-S2 A pool in use is removed

Proves: CEPH-RESOURCES-38.

- Given the file system `cephfs` uses the pool `cephfs-data`
- When the operator runs `bootwright destroy --kind CephPool --name cephfs-data`
- Then Bootwright refuses with `destroy.in-use` and names `cephfs`
- When the operator destroys `cephfs`, then `cephfs-data`, and types the acceptance id each time
- Then each plan shows the removal as a `data-loss` effect

### CEPH-RESOURCES-S3 A placement policy on a stretch cluster

Proves: CEPH-RESOURCES-9.

- Given a `CephPool` on `ceph-stretch` declares `placementPolicyRef`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `ceph-resources.invalid` and no step starts

### CEPH-RESOURCES-S4 An erasure-coded pool on too few hosts

Proves: CEPH-RESOURCES-7.

- Given a cluster without stretch mode whose `osd` services place four hosts
- And a `CephPool` of it declares `dataChunks: 4` and `codingChunks: 2`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `ceph-resources.invalid` before any change

### CEPH-RESOURCES-S5 An image is made smaller

Proves: CEPH-RESOURCES-35.

- Given an RBD image in the pool `rbd` exists with 10 GiB
- When the operator declares a smaller `sizeBytes` and runs `bootwright apply`
- Then Bootwright blocks the image with `ceph-resources.change-not-possible`
- And every other object continues

### CEPH-RESOURCES-S6 A rebuilt Ceph cluster

Proves: CEPH-RESOURCES-20, CEPH-RESOURCES-26, CEPH-RESOURCES-39.

- Given an object user that names a `usernamePassword` Secret, and a `CephClient`, on `ceph-stretch`
- When the operator destroys `ceph-stretch`
- Then the purge removes the cluster, and Bootwright removes no resource one by one
- When the operator then runs `bootwright apply`
- Then the object user has the same keys as before, because they come from the Secret
- And the key of the `CephClient` is a new produced value

### CEPH-RESOURCES-S7 A user and a bucket

Proves: CEPH-RESOURCES-20, CEPH-RESOURCES-21, CEPH-RESOURCES-23, CEPH-RESOURCES-24.

- Given an object user of `rgw-default` and a bucket that it owns
- When the operator runs `bootwright apply`
- Then Bootwright creates the user with the keys of its Secret, and no key is a process argument
- And it verifies the certificate of `rgw-default` against the CA of its terminating service
- And it creates the bucket and its policy through the S3 API, signed with those keys

### CEPH-RESOURCES-S8 Two gateways after an interrupted zone creation

Proves: CEPH-RESOURCES-14, CEPH-RESOURCES-18, CEPH-RESOURCES-40.

- Given two gateways in one cluster and an interruption after recording one zone
- When the operator repeats the approved apply
- Then both gateways use the same verified `.rgw.root`
- And the first gateway reuses its recorded zone before activating its daemon
- And neither gateway starts its ingress before its own daemon is ready

### CEPH-RESOURCES-S9 A list changes after installation

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-44.

- Given two additional data pools and two existing NVMe namespaces
- When the operator reorders the pools and omits one namespace
- Then neither pool changes and the omitted namespace remains owned
- When that id returns with another image
- Then Bootwright blocks the replacement and leaves the original mapping intact

### CEPH-RESOURCES-S10 Scoped credentials and data

Proves: CEPH-RESOURCES-25, CEPH-RESOURCES-41, CEPH-RESOURCES-42, CEPH-RESOURCES-43.

- Given one bucket consumer still uses the old S3 keys
- When the operator changes the bucket policy to grant another reader
- Then the preview names the trust change and rotation keeps the old key
- And reducing a Ceph client's rights to `readOnly` verifies the resulting capabilities
- When an SMB share instead names a cluster with a different native id
- Then validation refuses the share before any credentials are read

### CEPH-RESOURCES-S11 Two pool pairs

Proves: CEPH-RESOURCES-33, CEPH-RESOURCES-34, CEPH-RESOURCES-37.

- Given two pool pairs between the same clusters with one pair already verified
- When a repeated apply observes both peers after interruption
- Then it preserves the completed pair and resumes the other from its own evidence
- And a repeated peer pool or an image from another primary pool fails validation

### CEPH-RESOURCES-S12 Retrying a resize after a lost reply

Proves: CEPH-RESOURCES-35, CEPH-RESOURCES-36.

- Given an RBD image approved for expansion and no response from the resize
- When the operator retries and the image id matches the record
- Then Bootwright checks the observed size before issuing another request
- And if the image already reached the requested size, it records success
- And if the image is larger, it blocks without shrinking the image

### CEPH-RESOURCES-S13 Changing filesystem attachments

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-44.

- Given a filesystem with two additional pools
- When the operator adds a third and reorders the other pools
- Then only the new attachment is planned
- When an attachment is omitted, it remains owned and blocks removal of its pool
- When the operator substitutes the default pool, the filesystem is blocked

### CEPH-RESOURCES-S14 Widening a grant in place

Proves: CEPH-RESOURCES-42.

- Given a `CephClient` with `access: readOnly` and a `CephNVMeoFSubsystem` with one host
- When the operator raises the client to `readWrite`, adds a host NQN to the subsystem and runs `bootwright apply`
- Then each plan shows a `trust` effect that names the grantee and the scope
- And no change happens before the operator types the acceptance id
- When the operator only lowers the client to `readOnly`
- Then the plan shows no `trust` effect

### CEPH-RESOURCES-S15 The primary is rebuilt and the peer survives

Proves: CEPH-RESOURCES-48, CEPH-RESOURCES-49.

- Given a `CephReplication` pair whose peer pool holds images of the former relation, and the primary cluster was rebuilt under a new FSID
- When the operator runs `bootwright apply`
- Then Bootwright observes the peer side independently and blocks the pair with `ceph-resources.peer-not-empty`
- And it does not enable mirroring and does not remove, demote or promote any image of the peer pool

### CEPH-RESOURCES-S16 A gateway and its object user are removed

Proves: CEPH-RESOURCES-50, CEPH-RESOURCES-51, CEPH-RESOURCES-52.

- Given the gateway `rgw-default` with implicit zone pools, an object user and a bucket that no input file names
- When the operator runs `bootwright destroy --kind CephObjectGateway --name rgw-default`
- Then Bootwright refuses with `destroy.in-use` and names the bucket
- When the bucket is gone and the operator repeats the command
- Then the plan lists each implicit zone pool, the zone, the zone group and the realm as its own `data-loss` line
- And removing the object user runs `radosgw-admin user rm` without `--purge-data`

### CEPH-RESOURCES-S17 A member is no longer declared

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-53.

- Given a `CephFilesystem` with two additional data pools and a `CephReplication` pair with two images
- When the operator omits one pool and one image and runs `bootwright apply`
- Then Bootwright reports `apply.undeclared-owned` for both and removes nothing
- When the operator runs `bootwright destroy --undeclared --kind CephFilesystem --name cephfs`
- Then only that attachment is removed, with its class, and the pool itself stays

### CEPH-RESOURCES-S18 A renewed gateway credential

Proves: CEPH-RESOURCES-54.

- Given the gateway `rgw-default` is `done` with LDAP and STS, and the operator
  ran `bootwright secret generate --name ceph-stretch-rgw-default-sts-key --renew`
- When the operator runs `bootwright apply`
- Then the plan shows an update of `CephObjectGateway/rgw-default` and asks
  for no service review
- And Bootwright re-applies the `rgw` service with the new key, redeploys its
  `rgw` daemons and records the new version only after each daemon runs with it
- And no request, record or output holds the old or the new key
- Given instead that the controller stopped after the re-apply
- When the operator runs `bootwright apply` again
- Then Bootwright finds the new key stored, redeploys and records it
- Given instead that the stored key equals neither version
- Then Bootwright blocks the gateway with `safety.unknown-state` and changes nothing
- Given instead that no gateway Secret has a new version
- Then the plan shows no update of the gateway

### CEPH-RESOURCES-S19 A replication is withdrawn

Proves: CEPH-RESOURCES-39, CEPH-RESOURCES-55, CEPH-RESOURCES-56, CEPH-RESOURCES-57.

- Given a synchronized `CephReplication` pair between `east` and `west`
- When the operator runs `bootwright destroy --kind CephCluster --name east`
- Then Bootwright refuses with `destroy.in-use` and names the replication
- When the operator runs `bootwright destroy --kind CephReplication --name mirror`
- Then the plan lists the withdrawal as a `data-loss` effect, and no command runs before the operator types the acceptance id
- And the peer id is removed, mirroring is disabled on both pools, and the primary credential of the relation is removed, each after its read-back
- And both pools and every image stay, the replicas on `west` as plain images that the operator deletes, and no token appears in any output
- When the operator repeats the command after an interruption
- Then Bootwright repeats no command whose read-back already shows its result
- When the operator runs `bootwright destroy --all` on a context with the same relation
- Then the withdrawal runs before the purge of either cluster

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph-resources.invalid` | refused | CEPH-RESOURCES-1, CEPH-RESOURCES-3, CEPH-RESOURCES-4, CEPH-RESOURCES-5, CEPH-RESOURCES-6, CEPH-RESOURCES-7, CEPH-RESOURCES-9, CEPH-RESOURCES-10, CEPH-RESOURCES-12, CEPH-RESOURCES-13, CEPH-RESOURCES-14, CEPH-RESOURCES-16, CEPH-RESOURCES-19, CEPH-RESOURCES-27, CEPH-RESOURCES-29, CEPH-RESOURCES-30, CEPH-RESOURCES-32, CEPH-RESOURCES-33, CEPH-RESOURCES-34, CEPH-RESOURCES-40, CEPH-RESOURCES-43, CEPH-RESOURCES-47 | Correct the resource, the pool, the service or the host count that the message names, then run `bootwright validate`. |
| `ceph-resources.change-not-possible` | blocked | CEPH-RESOURCES-28, CEPH-RESOURCES-35 | Change the field that the message names, then run `bootwright apply`. |
| `ceph-resources.peer-not-empty` | blocked | CEPH-RESOURCES-49 | Check the images that the message names in the peer pool. Keep the data you need: promote and copy it back, or remove the images with the vendor's tools, or declare another empty peer pool. Bootwright removes no peer image. Then run `bootwright apply`. |

## Fields

All kinds have `apiVersion: bootwright.io/v1alpha1`, `kind`, `metadata`
(`name`, `labels`) and `spec`. A reference field holds the name of an object or an entry
([objects](../api/objects.md)). A default marked "vendor" comes from the
vendor tool.

Declare bucket policies, native NFS and SMB documents, SMB Secret bindings
and NVMe-oF host lists on their resources. These fields cannot be inherited
from Environment defaults.

### CephPlacementPolicy

One replicated CRUSH rule with host failure domain, named after
`metadata.name`. A stretch cluster has none.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.crushDeviceClass` | string | no | all | immutable | `hdd`, `ssd`, `nvme` or a class that an `osd` service declares. |
| `spec.replicated.size` | integer | no | 3 | live | Replica count of the pools that name the policy. At least 2. |
| `spec.replicated.minSize` | integer | no | 2 | live | Not above `size`. At least 2. |

### CephPool

Use at most one of `placementPolicyRef`, `replicated` or `erasure`. With
none, the pool uses the cluster's default protection.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.nativeName` | string | no | `metadata.name` | immutable | DNS label that names the pool in Ceph. A replication needs the same native name in both clusters. |
| `spec.role` | string | yes | | immutable | `rbd`, `cephfsMetadata`, `cephfsData` or `rgw`. It sets the Ceph application (`rbd`, `cephfs` or `rgw`). |
| `spec.placementPolicyRef` | string | no | | live | A `CephPlacementPolicy` that supplies the protection settings. |
| `spec.replicated.size` | integer | no | 3 | live | Replica count. At least 2. |
| `spec.replicated.minSize` | integer | no | 2 | live | Not above `size`. At least 2. |
| `spec.erasure.dataChunks` | integer | with `erasure` | | immutable | Positive. |
| `spec.erasure.codingChunks` | integer | with `erasure` | | immutable | Positive. |
| `spec.erasure.plugin` | string | no | `isa` | immutable | `isa` or `jerasure`. |
| `spec.erasure.crushDeviceClass` | string | no | all | immutable | Device class of the chunks. |
| `spec.erasure.stripeUnit` | integer | no | 4096 | immutable | Bytes. A positive multiple of 4096. |
| `spec.autoscale.mode` | string | no | `on` | live | `on` or `off`. |
| `spec.autoscale.targetSizeRatio` | number | no | | live | Not negative. |
| `spec.autoscale.pgNumMin` | integer | no | | live | Not negative. |
| `spec.autoscale.bulk` | boolean | no | vendor | live | Start with many placement groups. |
| `spec.quota.maxBytes` | integer | no | 0 | live | 0 is no limit. |
| `spec.quota.maxObjects` | integer | no | 0 | live | 0 is no limit. |
| `spec.compression.mode` | string | no | `none` | live | `none`, `passive`, `aggressive` or `force`. |
| `spec.compression.algorithm` | string | no | vendor | live | `lz4`, `snappy`, `zlib` or `zstd`. |

### CephFilesystem

One CephFS file system. `metadata.name` starts with a letter. The cluster
declares the `mds` service `mds.<name>`.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: CephFilesystem
metadata:
  name: cephfs

spec:
  clusterRef: ceph-stretch
  metadataPoolRef: cephfs-metadata
  defaultDataPoolRef: cephfs-data

  subvolumeGroups:
    - name: csi

  mds:
    activeCount: 1
    standbyCountWanted: 1
    standbyReplay: true
```

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.metadataPoolRef` | string | yes | | immutable | A replicated `CephPool` of role `cephfsMetadata`. |
| `spec.defaultDataPoolRef` | string | yes | | immutable | The replicated `CephPool` of role `cephfsData` used at creation. |
| `spec.additionalDataPoolRefs` | list of string | no | none | live | Further `cephfsData` pools, excluding the default. Order has no effect. See CEPH-RESOURCES-37. |
| `spec.mds.activeCount` | integer | no | 1 | live | Active ranks. At least 1. |
| `spec.mds.standbyCountWanted` | integer | no | 0 | live | Nonnegative count of standby daemons wanted. |
| `spec.mds.standbyReplay` | boolean | no | false | live | Standby daemons follow the active ranks. |
| `spec.subvolumeGroups[].name` | string | yes | | live | Letters, digits, `_`, `.`, `-`. Not `_nogroup`, `_index`, `_deleting`, `_legacy`. A new name creates a group. |
| `spec.subvolumeGroups[].poolLayoutRef` | string | no | file system | initial | An attached data pool. |
| `spec.subvolumeGroups[].mode` | string | no | vendor | initial | Octal, quoted, for example `"0755"`. |
| `spec.subvolumeGroups[].uid` | integer | no | 0 | initial | Owner user id. |
| `spec.subvolumeGroups[].gid` | integer | no | 0 | initial | Owner group id. |
| `spec.subvolumeGroups[].sizeBytes` | integer | no | no quota | live | Positive. |

### CephSubvolume

One subvolume of a file system. `metadata.name` is its native name.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.filesystemRef` | string | yes | | immutable | A `CephFilesystem`. |
| `spec.groupRef` | string | no | vendor | immutable | A group that the file system declares. |
| `spec.sizeBytes` | integer | no | no quota | live | Positive. |
| `spec.poolLayoutRef` | string | no | group | initial | An attached data pool. |
| `spec.uid` | integer | no | 0 | initial | Owner user id. |
| `spec.gid` | integer | no | 0 | initial | Owner group id. |
| `spec.mode` | string | no | vendor | initial | Octal, quoted, for example `"0755"`. |

### CephRBDImage

One RBD image. `metadata.name` is its native name.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.poolRef` | string | yes | | immutable | A replicated `CephPool` of role `rbd`. |
| `spec.sizeBytes` | integer | yes | | live | Positive. It only grows. |
| `spec.dataPoolRef` | string | no | `poolRef` | immutable | A `CephPool` of role `rbd`, which may be erasure coded. Naming `poolRef` here is equivalent to omitting the field. |
| `spec.features` | list of string | no | vendor | initial | `layering`, `exclusive-lock`, `object-map`, `fast-diff`, `deep-flatten`, `journaling`. |

### CephClient

One CephX user `client.<metadata.name>` for exactly one scope. The operator
never writes capabilities.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.poolRef` | string | one of three | | immutable | Scope: a replicated `CephPool` of role `rbd`. |
| `spec.filesystemRef` | string | one of three | | immutable | Scope: a `CephFilesystem`. |
| `spec.subvolumeRef` | string | one of three | | immutable | Scope: a `CephSubvolume`. |
| `spec.access` | string | yes | | live | `readOnly` or `readWrite`. |

### CephObjectGateway

One gateway: a realm, a zone group and a zone, bound to one `rgw` service.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: CephObjectGateway
metadata:
  name: rgw-default

spec:
  clusterRef: ceph-stretch
  serviceRef: rgw.default
  realm: default
  zoneGroup: default
  zone: default

  pools:
    dataPoolRef: rgw-default

  endpoint:
    fqdn: rgw-default.ceph-stretch.clusters.example.test

  authentication:
    ldap:
      serverRef: ceph-ldap
      bindDN: "CN=svc ceph,OU=Service Accounts,DC=example,DC=test"
      bindPasswordRef: ceph-ldap-bind-password

      users:
        baseDN: "OU=People,DC=example,DC=test"
        nameAttribute: sAMAccountName
        filter: "(memberOf=CN=ceph-object-users,OU=Groups,DC=example,DC=test)"

    sts:
      keyRef: ceph-stretch-rgw-default-sts-key
```

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.serviceRef` | string | yes | | immutable | Full `rgw.<id>` service key of the selected cluster. |
| `spec.realm` | string | yes | | immutable | DNS label. Unique in the cluster. |
| `spec.zoneGroup` | string | yes | | immutable | DNS label. Unique in the cluster. |
| `spec.zone` | string | yes | | immutable | DNS label. Unique in the cluster. |
| `spec.pools.indexPoolRef` | string | no | none: Bootwright creates the replicated pool `<zone>.rgw.buckets.index` (CEPH-RESOURCES-18) | immutable | A replicated `CephPool` of role `rgw`. |
| `spec.pools.dataPoolRef` | string | no | none: Bootwright creates the replicated pool `<zone>.rgw.buckets.data` (CEPH-RESOURCES-18) | immutable | A `CephPool` of role `rgw`, replicated or erasure coded. |
| `spec.pools.dataExtraPoolRef` | string | no | none: Bootwright creates the replicated pool `<zone>.rgw.buckets.non-ec` (CEPH-RESOURCES-18) | immutable | A replicated `CephPool` of role `rgw`. |
| `spec.endpoint.fqdn` | string | no | `<name>.<cluster>.<clusters domain>` | live | The public DNS name. The certificate of the terminating service names it. Bootwright publishes no DNS record. |
| `spec.authentication` | object | no | | live | Enable LDAP, STS or both. Each enabled method requires its reference. |
| `spec.authentication.ldap.serverRef` | string | yes, in `ldap` | | live | An `LDAPServer` against which the gateway authenticates S3 users. |
| `spec.authentication.ldap.bindDN` | string | yes | | live | The DN that a consumer binds as. |
| `spec.authentication.ldap.bindPasswordRef` | string | yes | | live | `token` Secret whose part `token` is the password of `bindDN`. A new version reaches the running gateway (CEPH-RESOURCES-54). |
| `spec.authentication.ldap.users.baseDN` | string | yes | | live | Search base of the users. |
| `spec.authentication.ldap.users.nameAttribute` | string | yes | | live | Attribute that a sign-in name matches, for example `uid` or `sAMAccountName`. |
| `spec.authentication.ldap.users.filter` | string | no | none | live | Extra LDAP filter in balanced parentheses. It holds no `@USERNAME@` token. |
| `spec.authentication.sts.keyRef` | string | yes, in `sts` | | live | A `token` Secret that the operator sets with exactly 16 letters and digits. It turns on STS. A new version reaches the running gateway (CEPH-RESOURCES-54). |

`authentication` declares at least one of `ldap` and `sts`.

### CephObjectUser

One S3 user in the zone of a gateway. Accounts, tenants, subusers and quotas
do not exist.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.objectGatewayRef` | string | yes | | immutable | A `CephObjectGateway`. |
| `spec.accessKeyRef` | string | yes | | live | A `usernamePassword` Secret: `username` is the access key and `password` is the secret key. Rotate under CEPH-RESOURCES-41. |
| `spec.displayName` | string | no | `metadata.name` | live | At most 256 bytes, no control character, not starting with `-`. |

### CephObjectBucket

One S3 bucket. `metadata.name` is its native name, of at least 3 characters.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.objectGatewayRef` | string | yes | | immutable | A `CephObjectGateway`. |
| `spec.ownerRef` | string | yes | | immutable | A `CephObjectUser` of the same gateway. |
| `spec.policy` | object | no | none | live | An S3 bucket policy with `Version` and a non-empty `Statement`. At most 65536 bytes of JSON. The gateway judges the rest. |

### CephNFSExport

One export of an `nfs` service. It carries no credential.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.serviceRef` | string | yes | | immutable | Full `nfs.<id>` service key of the selected cluster. |
| `spec.filesystemRef` | string | one of two | | immutable | Backing: a `CephFilesystem`. |
| `spec.subvolumeRef` | string | one of two | | immutable | Backing: a `CephSubvolume`. |
| `spec.native` | object | yes | | live | The export in the JSON form of `ceph nfs export apply` (`pseudo`, `path`, `access_type`, `squash`, `protocols`, `transports`, `sectype`, `fsal`, `clients`). Use only protocol 4, transport `TCP` and `sys` security. Both paths must be absolute without traversal. The pseudo path is unique in the service. |

### CephSMBResource

One resource of the SMB manager, of type `ceph.smb.cluster`, `ceph.smb.share`,
`ceph.smb.join.auth` or `ceph.smb.usersgroups`. CEPH-RESOURCES-47 states how
Bootwright orders and resolves them. A Secret part fills `native` as
`serviceSecrets` fills a service document in [ceph](ceph.md).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.native` | object | yes | | live | The resource in the form of `ceph smb apply`, with `resource_type`. No password and no `intent: removed`. |
| `spec.smbClusterRef` | string | share only | | immutable | A `CephSMBResource` of type `ceph.smb.cluster`. |
| `spec.filesystemRef` | string | share, one of two | | immutable | Backing: a `CephFilesystem`. |
| `spec.subvolumeRef` | string | share, one of two | | immutable | Backing: a `CephSubvolume`. |
| `spec.secrets[].path` | string | yes | | live | JSON Pointer into `native`. Only `/auth/password` for join credentials or `/values/users/<index>/password` for users. |
| `spec.secrets[].secretRef` | string | yes | | live | A `usernamePassword` or `opaque` Secret. |
| `spec.secrets[].part` | string | yes | | live | The part of that Secret. |

### CephNVMeoFSubsystem

One NVMe-oF subsystem of an `nvmeof` service.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The `CephCluster`. |
| `spec.serviceRef` | string | yes | | immutable | Full `nvmeof.<id>` service key of the selected cluster. |
| `spec.nqn` | string | yes | | immutable | The subsystem NQN. Unique in the cluster. |
| `spec.listenerPort` | integer | no | 4420 | live | The NVMe/TCP port, 1 to 65535. Bootwright adds a listener on every Machine where the service places a gateway. |
| `spec.hosts` | list of string | yes | | live | One or more distinct initiator NQNs. Wildcards are forbidden. |
| `spec.namespaces` | list | yes | | live | One or more entries keyed by `nsid`. |
| `spec.namespaces[].nsid` | integer | yes | | live | Unique namespace key, 1 to 4294967294. Additions and omissions follow CEPH-RESOURCES-37. |
| `spec.namespaces[].imageRef` | string | yes | | immutable | A `CephRBDImage`. One image backs one namespace. |

### CephReplication

One-way RBD journal mirroring across a single pair of clusters. Verify
each pair's local and peer pool identities and record progress separately.
The operator is responsible for fencing, promotion and resynchronization.
A mirrored declaration never starts failover.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | | immutable | The primary `CephCluster`. |
| `spec.peerClusterRef` | string | yes | | immutable | The receiving `CephCluster`. It declares an `rbd-mirror` service. |
| `spec.poolPairs` | list | yes | | live | One or more pairs. Both pools must be unique across the pairs. |
| `spec.poolPairs[].poolRef` | string | yes | | immutable | Primary `CephPool` and key of this pair. |
| `spec.poolPairs[].peerPoolRef` | string | yes | | immutable | Receiving `CephPool`. It starts empty (CEPH-RESOURCES-49). |
| `spec.poolPairs[].mode` | string | yes | | immutable | `image` or `pool`. |
| `spec.poolPairs[].imageRefs` | list of string | image mode | | live | One or more `CephRBDImage` objects of the primary pool, keyed by image reference. Order has no effect. Omit in pool mode. Additions and omissions follow CEPH-RESOURCES-37. |
