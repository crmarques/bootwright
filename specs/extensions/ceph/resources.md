# Ceph resources

- **Extension:** `ceph` (rules `CEPH-RESOURCES-n`, codes `ceph.*`)
- **Implements:** `StorageObject`, for the kinds and types below
- **Owns:** What a pool, file system, image, client, gateway, user, bucket,
  export, share, subsystem and replication need, and how they are created
- **Related:** [resource changes](resource-changes.md), [cluster](cluster.md),
  `infra/clusters.md`, `trust/secrets.md`,
  `lifecycle/safety.md`
- **Background:** `knowledge_base/ceph/object-gateway.md`,
  `knowledge_base/ceph/stretch-clusters.md`

## Model

A **Ceph resource** is a storage object whose `spec.clusterRef` names a cluster
of `ceph` or of an extension that extends it. It is a child object of that
cluster (CLUSTERS-24, CLUSTERS-25). What the native kinds do not have is a
`StorageResource`. This spec calls one by its type: a `client` is a
`StorageResource` with `type: client`. Each effect that can resume
on its own has its own step and record. A service reference selects a
declaration on that cluster. A gateway starts its selected service itself.

A file declares the whole resource, never a patch. `apply` handles each changed
field by its change class (`api/objects.md`). Only `destroy`
removes a resource.

| Kind or type | Declares | Needs |
| --- | --- | --- |
| `placementPolicy` | A CRUSH rule over hosts, and default replica counts. | The cluster. |
| `StoragePool` | One pool: its role, protection, autoscale, quota and compression. | The cluster; the policy that it names. |
| `FileSystem` | One CephFS file system and its subvolume groups. | Its pools, an `mds` service. |
| `subvolume` | One subvolume of a file system. | A file system. |
| `rbdImage` | One RBD image. | A pool. |
| `client` | One CephX user with access to one pool, file system or subvolume. | That scope. |
| `ObjectGateway` | A realm, a zone group and a zone, bound to one `rgw` service. | Its pools and a deferred `rgw` declaration. |
| `ObjectUser` | One S3 user. Ceph makes its keys, and a Secret holds them. | A gateway. |
| `Bucket` | One S3 bucket and its policy. | A gateway, a user. |
| `nfsExport` | One export of an `nfs` service. | A file system or a subvolume. |
| `smbResource` | One resource of the SMB manager. | A file system or a subvolume, for a share. |
| `nvmeofSubsystem` | One NVMe-oF subsystem of an `nvmeof` service. | RBD images. |
| `replication` | One-way journal RBD mirroring between two clusters. | Pools and images in both clusters. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: StoragePool
metadata:
  name: rbd

spec:
  clusterRef: ceph-stretch
  role: block

  config:
    autoscale:
      bulk: true
```

### Facts

| Kind | Facts |
| --- | --- |
| `StoragePool` | `name`, `nativeName`, `cluster` |
| `FileSystem`, `Bucket` | `name`, `cluster` |
| `ObjectGateway` | `name`, `cluster`, `realm`, `zoneGroup`, `zone`; `endpoint`: its endpoint name; `port`: the port of the service that terminates it, which is the single ingress of its `rgw` service, else the service itself; `tls`: whether that service ends TLS |

### Vendor tools

[Resource changes](resource-changes.md#vendor-tools) has the tools that change
or remove a thing.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Pool | `ceph osd pool create`, `set`, `application enable` and `set`, `set-quota`; `ceph osd erasure-code-profile set` | [Pools](https://docs.ceph.com/en/latest/rados/operations/pools/) |
| CRUSH rule of a policy | `ceph osd crush rule create-replicated` | [CRUSH maps](https://docs.ceph.com/en/latest/rados/operations/crush-map/) |
| File system | `ceph fs new`, `ceph fs add_data_pool`, `ceph fs set` | [CephFS administration](https://docs.ceph.com/en/latest/cephfs/administration/) |
| Subvolume group and subvolume | `ceph fs subvolumegroup create`; `ceph fs subvolume create`, `info`, `getpath`, `metadata set` | [FS volumes and subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/) |
| RBD image | `rbd create`, `rbd image-meta set` | [rbd(8)](https://docs.ceph.com/en/latest/man/8/rbd/) |
| RBD mirroring | `rbd mirror pool enable`, `rbd mirror pool peer bootstrap create` and `import`, `rbd mirror image enable` | [RBD mirroring](https://docs.ceph.com/en/latest/rbd/rbd-mirroring/), [rbd(8)](https://docs.ceph.com/en/latest/man/8/rbd/) |
| CephX user | `ceph auth add`, `ceph auth get` | [User management](https://docs.ceph.com/en/latest/rados/operations/user-management/) |
| Realm, zone group, zone | `radosgw-admin realm`, `zonegroup`, `zone`, `period update --commit` | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/) |
| Object user with its first key pair, and a second pair | `radosgw-admin user create`, `key create`, each with `--access-key` and `--gen-secret` (CEPH-RESOURCES-74) | [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/), [Admin guide](https://docs.ceph.com/en/latest/radosgw/admin/) |
| Authentication options of a gateway (CEPH-RESOURCES-81) | `ceph orch apply` with the `rgw` service specification | [Service management](https://docs.ceph.com/en/latest/cephadm/services/), [LDAP authentication](https://docs.ceph.com/en/latest/radosgw/ldap-auth/) |
| Bucket and its policy | S3 `CreateBucket`, `GetBucketPolicy`, `PutBucketPolicy` over HTTPS, signed with AWS Signature Version 4 | [Bucket operations](https://docs.ceph.com/en/latest/radosgw/s3/bucketops/), [Bucket policies](https://docs.ceph.com/en/latest/radosgw/bucketpolicy/) |
| NFS export | `ceph nfs export apply` | [NFS exports](https://docs.ceph.com/en/latest/mgr/nfs/) |
| SMB resource | `ceph mgr module enable smb`, `ceph smb apply` | [SMB](https://docs.ceph.com/en/latest/mgr/smb/) |
| NVMe-oF subsystem | The command line of the NVMe-oF gateway | [NVMe-oF target](https://docs.ceph.com/en/latest/rbd/nvmeof-target-configure/) |
| Observation | `ceph osd pool ls detail`, `ceph osd crush rule ls`, `ceph fs ls`, `ceph fs subvolume ls`, `rbd ls`, `radosgw-admin ... info`, `ceph auth get`, `ceph nfs export ls`, `ceph smb show`, `ceph orch ls` | [Pools](https://docs.ceph.com/en/latest/rados/operations/pools/), [FS volumes and subvolumes](https://docs.ceph.com/en/latest/cephfs/fs-volumes/), [rbd(8)](https://docs.ceph.com/en/latest/man/8/rbd/), [radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/), [NFS exports](https://docs.ceph.com/en/latest/mgr/nfs/), [SMB](https://docs.ceph.com/en/latest/mgr/smb/), [Service management](https://docs.ceph.com/en/latest/cephadm/services/) |

## Rules

Where a rule of this file says that Bootwright refuses the input, the code is
`ceph.resource-invalid`.

### References and names

- **CEPH-RESOURCES-1** If a `Ref` field of a Ceph resource names a Ceph object
  of another cluster than its `spec.clusterRef`, Bootwright MUST refuse the
  input. Only `peerClusterRef` and `peerPoolRef` of a `replication` name
  another cluster.
- **CEPH-RESOURCES-2** Bootwright MUST create a pool, a CRUSH rule, a file
  system, a subvolume, an RBD image, an object user and a bucket under the
  `metadata.name` of its resource, except a pool that declares
  `spec.nativeName`.
- **CEPH-RESOURCES-3** If two declared resources would own one native object,
  Bootwright MUST refuse the input.
- **CEPH-RESOURCES-72** `validate` MUST refuse an image that two NVMe-oF
  namespaces of a cluster name, a `FileSystem` whose name does not start
  with a letter, a `Bucket` whose name is shorter than 3 characters,
  a bucket policy of more than 65536 bytes as JSON, and a `displayName` of more
  than 256 bytes or with a line separator.
- **CEPH-RESOURCES-4** If an object user is named `dashboard`, or the endpoint
  name of a gateway equals that of another gateway, the name of a Ceph host or
  an endpoint name of any cluster (CLUSTERS-4), Bootwright MUST refuse the
  input.

### Pools

- **CEPH-RESOURCES-5** If a field names a pool whose role or protection does
  not fit the use that its definition states, Bootwright MUST refuse the
  input.
- **CEPH-RESOURCES-6** Where a replicated pool is on a cluster without stretch
  mode, Bootwright MUST refuse the input unless the hosts that the `osd`
  services of the cluster place number at least the effective size. In the
  one-host profile, CEPH-111 counts the disks of the host instead.
- **CEPH-RESOURCES-58** The effective counts come from the declared policy or
  the inline replication settings. Bootwright MUST resolve a missing count to
  3 replicas (4 in stretch mode, 2 in the one-host profile) and a minimum of 2.
  The plan shows the origin of each count and all pools that a policy change
  affects.
- **CEPH-RESOURCES-7** Where a pool is erasure coded, Bootwright MUST refuse
  the input unless those hosts number at least `dataChunks` plus
  `codingChunks`.
- **CEPH-RESOURCES-8** Where the cluster has stretch mode, Bootwright MUST
  create each pool with the stretch rule, size 4 and minimum size 2.
- **CEPH-RESOURCES-9** If a cluster has stretch mode, and a `placementPolicy`
  names it or a `StoragePool` of it declares `config.placementPolicyRef`,
  `replicated` or `erasure`, Bootwright MUST refuse the input.
- **CEPH-RESOURCES-10** Where the cluster has stretch mode, Bootwright MUST
  refuse an `nfsExport`, an `smbResource` and an `nvmeofSubsystem` of
  it.
- **CEPH-RESOURCES-11** When Bootwright creates an erasure-coded pool of role
  `block` or `file`, it MUST enable overwrites on it.

Ceph itself refuses a pool that would exceed its placement-group limit per
OSD. The step then fails with the vendor's message.

### Services and file systems

- **CEPH-RESOURCES-12** If a resource needs a native service that its cluster
  does not declare with the matching type, Bootwright MUST refuse the input. A
  file system needs the `mds` service `mds.<file system name>`. A gateway,
  export or subsystem selects a service of type `rgw`, `nfs` or `nvmeof` by
  its full [service key](cluster.md).
- **CEPH-RESOURCES-13** If the `mds` service of a file system places fewer
  daemons than it needs, Bootwright MUST refuse the input. It needs
  `activeCount` plus `standbyCountWanted`, and at least twice `activeCount`
  with `standbyReplay`.
- **CEPH-RESOURCES-14** If an `rgw` service of a cluster is bound by no
  gateway or by more than one, Bootwright MUST refuse the input. The cluster
  step leaves the daemon and its ingress to the gateway, also in a scoped
  apply of only the cluster.
- **CEPH-RESOURCES-79** If a `FileSystem` names no `metadataPoolRef`,
  Bootwright MUST refuse the input. Ceph keeps the metadata in its own pool.
- **CEPH-RESOURCES-80** If the LDAP `filter` of an `ObjectGateway` holds
  `@USERNAME@`, Bootwright MUST refuse the input. CEPH-RESOURCES-81 adds the
  name.
- **CEPH-RESOURCES-81** Bootwright MUST write the declared `filter` into
  `rgw_ldap_searchfilter` as `(&<filter>(<nameAttribute>=@USERNAME@))`. Without
  a `filter` it leaves the option out. A filter without `@USERNAME@` gets a
  second pair of parentheses from the gateway. That is no valid LDAP filter, and
  every sign-in then fails.
- **CEPH-RESOURCES-15** Bootwright MUST create a file system with `ceph fs new`
  over its declared pools, and MUST NOT use `ceph fs volume` or `--force` for
  it.
- **CEPH-RESOURCES-16** If one pool of role `fileMetadata`, `file` or
  `object` is used by two file systems or gateways, Bootwright MUST refuse the
  input.

### Object gateways

- **CEPH-RESOURCES-17** Bootwright MUST create the realm, the zone group and
  the zone of a gateway without `--default`.
- **CEPH-RESOURCES-18** Bootwright MUST create the zone pools that a gateway
  does not declare: the replicated pools `<zone>.rgw.buckets.index`,
  `<zone>.rgw.buckets.data` and `<zone>.rgw.buckets.non-ec` for the index, data
  and data-extra roles that it leaves out, and `<zone>.rgw.meta`,
  `<zone>.rgw.control`, `<zone>.rgw.log`, `<zone>.rgw.otp`, `<zone>.rgw.dedup`,
  and `.rgw.root` once per FSID.
- **CEPH-RESOURCES-19** If a gateway declares `authentication`, or a
  `Bucket` names it, and its terminating service does not end TLS,
  Bootwright MUST refuse the input.
- **CEPH-RESOURCES-40** A gateway MUST be the only writer of its
  [RGW service](https://docs.ceph.com/en/latest/cephadm/services/rgw/) and the
  associated ingress. Bootwright MUST complete these steps in order. A change
  of only the service follows the same dependency checks and keeps the zone
  identities.

  | Step | Work |
  | --- | --- |
  | 1 | Wait for the cluster, its upgrade hops and the declared pools. Create or verify the cluster-owned `.rgw.root` under an exclusive hold on the FSID and pool name. Keep this pool until the cluster is removed. |
  | 2 | Prepare the zone pools, then the realm, zone group and zone. Verify each native identity before going on or resuming a partial setup. |
  | 3 | Apply the bound service with its authentication settings. Check the observed daemon placement and zone. |
  | 4 | Start any ingress whose `backend_service` names that service. Verify the endpoint, the routing and any required TLS before a consumer starts. |

- **CEPH-RESOURCES-59** Bootwright MUST derive `rgw_realm`, `rgw_zonegroup` and
  `rgw_zone` from the gateway, and MUST refuse the input when the native
  service declares one of these keys.

The S3 key of an LDAP user carries the user's directory password, and STS
returns temporary credentials in its answer. Ceph administrators can read the
bind password and the STS key in the `rgw` service specification, so use a bind
account with least rights.

### Object users and buckets

- **CEPH-RESOURCES-73** Ceph MUST make the secret key of every key pair of an
  object user, also of the first one. The step stores the pair in the Secret
  that `spec.accessKeyRef` names (SECRETS-97). Bootwright chooses only the
  access key: 20 random characters of `A` to `Z` and `0` to `9`, new for each
  pair, which the call gives in `prepared` before it runs the command
  (PROTOCOL-11).
- **CEPH-RESOURCES-74** Bootwright MUST create a user and its first pair with
  one `radosgw-admin user create`, and a second pair with `radosgw-admin key
  create`, both with `--access-key` and `--gen-secret`. Right before `key
  create` it MUST read that the user exists, is its own and has no pair with
  that access key; right before `key rm`, that the user exists and has that
  pair. Else the vendor's command works on the user that owns the access key,
  or replaces the secret key of a pair in use.
- **CEPH-RESOURCES-75** After a cut, a pair of the user with the access key of
  `prepared` is the one that the call made: Bootwright MUST read it with
  `radosgw-admin user info` and store it, and MUST NOT make another one. When
  there is none, the next call takes the same access key.
- **CEPH-RESOURCES-76** Bootwright MUST do for an object user what this table
  says.

  | The user | The keyring | Bootwright |
  | --- | --- | --- |
  | Does not exist, for example after a rebuild | Any | Makes it with a new pair. |
  | Is recorded, with the pair whose access key is recorded | Has no value | Reads that pair and stores it (DATAFLOW-6). |
  | Is recorded | The current version is no active pair of it | Blocks a change (`secrets.value-unfit`). It blocks also a removal, when the user has no pair that the record, the keyring or `prepared` names. |
  | Has no record | Any | Treats it as `foreign`. |

  The third row happens after a restore of an older keyring, or when someone
  replaced the pair with the vendor's tool. The message names the user and its
  access keys, and asks whether it is still the same user. If it is, the
  operator reads the pair with `radosgw-admin user info` and stores it with
  `secret set`. If not, `forget` gives up the record.
- **CEPH-RESOURCES-77** Bootwright MUST leave a pair that neither its record
  nor the Secret names, and name its access key in a note (`ceph.other-key`).
- **CEPH-RESOURCES-78** What `radosgw-admin` prints about a user holds every
  secret key of it. The implementation MUST NOT print it, or put it in a
  record or an error.
- **CEPH-RESOURCES-21** SECRETS-3 MUST hold for every secret value that
  Bootwright gives to `ceph`, `rbd` or `radosgw-admin`: the STS key, a peer
  bootstrap token and an SMB password.
- **CEPH-RESOURCES-22** If the value of a Secret does not fit its use,
  Bootwright MUST block the resource with `secrets.value-unfit`.

  | Value | Fits |
  | --- | --- |
  | A key of an object user | 1 to 128 visible ASCII characters other than `&`, `<` and `>` |
  | The STS key | Exactly 16 letters and digits |
  | The bind password of the `LDAPServer` of a gateway | One line of 1 to 1023 bytes |

- **CEPH-RESOURCES-23** Bootwright MUST create a bucket and set its policy
  through the S3 API of the gateway, signed with the keys of the bucket's
  owner.
- **CEPH-RESOURCES-24** Bootwright MUST verify the certificate of a gateway for
  its `spec.endpoint.fqdn` against the `ca.crt` part of the `tlsCertificate`
  Secret that `config.serviceSecrets` of the cluster binds to its terminating
  service.

The vendor's commands change a user without a condition on its former state.
CEPH-RESOURCES-46 and CEPH-RESOURCES-74 put checks before and after.

### Clients, exports and subsystems

- **CEPH-RESOURCES-25** Bootwright MUST give a `client` exactly the
  capabilities that its one scope and its `access` derive. A pool scope covers
  the pool and the data pools of its images. A file system scope covers that
  file system. A subvolume scope covers the path of that subvolume.
- **CEPH-RESOURCES-26** Bootwright MUST keep the key that Ceph generates for a
  `client` in the keyring as a produced value of the object, and MUST NOT
  replace it while the client exists.
  `secret reveal --of StorageResource/<name> --part key` shows it.
- **CEPH-RESOURCES-27** If `config.native` of an `nfsExport` serves NFSv3, UDP
  or Kerberos, Bootwright MUST refuse the input.
- **CEPH-RESOURCES-60** For an export without explicit access settings,
  Bootwright MUST use read-only access, root squashing, an empty client list
  and no security labels. It derives the CephFS name from the selected file
  system. A given mount path MUST contain the export path. For a subvolume, the
  recorded native root MUST contain it too.
- **CEPH-RESOURCES-28** If a path of an export is not absolute or has a `..`
  segment, `validate` MUST refuse it. If its `path` lies outside the path of
  its file system or subvolume, Bootwright MUST block the export with
  `ceph.resource-change-not-possible`.
- **CEPH-RESOURCES-61** Bootwright MUST keep the service, the pseudo path and
  the recorded export id of an NFS export as its immutable identity. Before it
  exports, it MUST check `fsal.fs_name` against the selected file system and
  verify the live backing path.
- **CEPH-RESOURCES-29** If an NFS export and an SMB share serve the same file
  system or subvolume, Bootwright MUST refuse the input.
- **CEPH-RESOURCES-32** If `config.hosts` of an `nvmeofSubsystem` holds `*`,
  Bootwright MUST refuse the input.

### SMB

The identity of an [SMB](https://docs.ceph.com/en/latest/mgr/smb/) resource is
its type and native key within one FSID:

| Resource | `resource_type` | Key |
| --- | --- | --- |
| Cluster | `ceph.smb.cluster` | `cluster_id` |
| Share | `ceph.smb.share` | `cluster_id` and `share_id`; its `cluster_id` agrees with `smbClusterRef` |
| Join credentials | `ceph.smb.join.auth` | `auth_id` |
| Users and groups | `ceph.smb.usersgroups` | `users_groups_id` |

- **CEPH-RESOURCES-30** If `config.native` of an `smbResource` has
  `intent: removed`, a type other than these four, or a password, Bootwright
  MUST refuse the input.
- **CEPH-RESOURCES-31** Before the first step of an `smbResource` of a
  cluster, Bootwright MUST enable the `smb` manager module with
  `ceph mgr module enable smb`. The vendor does not enable it by default, and
  `ceph smb apply` needs it.
- **CEPH-RESOURCES-47** Bootwright MUST order the `smbResource` objects of a
  cluster by the `cluster_id` and `ref` values in `config.native`. It MUST
  resolve `domain_settings.join_sources` against join credentials, and
  `user_group_settings` against users and groups, in the same Ceph cluster, and
  mirror the SMB service placement from the cluster resource.
- **CEPH-RESOURCES-62** If the `spec.config.auxiliaryImages` of the cluster do
  not pin `samba` and `samba_metrics`, Bootwright MUST refuse an `smbResource`
  of it.
- **CEPH-RESOURCES-43** Bootwright MUST refuse a duplicate SMB identity, and a
  share whose `cluster_id`, `cephfs.volume` or `cephfs.subvolume` disagrees
  with its resolved cluster and backing.
- **CEPH-RESOURCES-63** Each password of an SMB resource MUST have exactly one
  binding, to the `password` part of a `usernamePassword` Secret or to an
  explicitly named part of an `opaque` Secret. Bootwright MUST refuse a
  destination outside the password fields of the resource, a join record
  without `auth.username`, and a users-and-groups record without an entry in
  `values.users`.

### Replication

`replication` mirrors RBD journals one way across one pair of clusters.
Each pool pair has its own identities and progress. The operator does fencing,
promotion and resynchronization.

- **CEPH-RESOURCES-64** Bootwright MUST NOT start a failover because of a
  replication declaration.
- **CEPH-RESOURCES-33** Bootwright MUST refuse the input if one of these holds:
  a pair does not join replicated pools of role `block` with matching native
  names in different clusters, either cluster belongs to another replication, or
  the peer declares no `rbd-mirror` service. Both pools MUST be unique across
  the pairs.
- **CEPH-RESOURCES-34** If a pair in image mode names no image, an image
  outside the primary pool, an image without `journaling`, or an image with a
  separate data pool, Bootwright MUST refuse the input.
- **CEPH-RESOURCES-48** Bootwright MUST observe the peer side of a mirrored
  pool independently of the primary cluster before any change to it, also after
  verified loss of the primary FSID. Verified loss proves absence only within
  the lost FSID, and the peer of a mirrored pool may survive.
- **CEPH-RESOURCES-49** Before it enables mirroring for a pair, Bootwright MUST
  block the pair (`ceph.peer-not-empty`) if the peer pool holds an image that
  the record of that pair does not name, or an image that is primary. A changed
  primary FSID makes a new relation, whose record names no image of the former
  one. Bootwright MUST NOT remove, demote or promote an image of the peer pool
  for this check.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.resource-invalid` | refused | CEPH-RESOURCES-1, CEPH-RESOURCES-3, CEPH-RESOURCES-4, CEPH-RESOURCES-5, CEPH-RESOURCES-6, CEPH-RESOURCES-7, CEPH-RESOURCES-72, CEPH-RESOURCES-9, CEPH-RESOURCES-10, CEPH-RESOURCES-12, CEPH-RESOURCES-13, CEPH-RESOURCES-14, CEPH-RESOURCES-16, CEPH-RESOURCES-19, CEPH-RESOURCES-27, CEPH-RESOURCES-29, CEPH-RESOURCES-30, CEPH-RESOURCES-32, CEPH-RESOURCES-33, CEPH-RESOURCES-34, CEPH-RESOURCES-43, CEPH-RESOURCES-59, CEPH-RESOURCES-60, CEPH-RESOURCES-62, CEPH-RESOURCES-63, CEPH-RESOURCES-79, CEPH-RESOURCES-80 | Correct the resource, the pool, the service or the host count that the message names, then run `bootwright validate`. |
| `ceph.resource-change-not-possible` | blocked | CEPH-RESOURCES-28, CEPH-RESOURCES-35 | Change the field that the message names, then run `bootwright apply`. |
| `ceph.other-key` | note | CEPH-RESOURCES-77: someone else made the key pair, or Bootwright did after the backup that was restored. | Run `bootwright apply` until nothing is blocked. If nobody uses the pair, remove it with `radosgw-admin key rm`. |
| `ceph.peer-not-empty` | blocked | CEPH-RESOURCES-49 | Check the images that the message names in the peer pool. Keep the data you need: promote and copy it back, or remove the images with the vendor's tools, or declare another empty peer pool. Bootwright removes no peer image. Then run `bootwright apply`. |

## Definitions

The `config` of each kind and type is in
`StorageObject/implementation.yaml`, the native fields in the definitions of
the kinds. `extension show --name ceph` lists both.
