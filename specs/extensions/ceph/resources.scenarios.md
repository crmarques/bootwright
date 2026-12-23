# Ceph resources: scenarios

Rules: [Ceph resources](resources.md).

### CEPH-RESOURCES-S1 First apply of the stretch resources

Proves: CEPH-RESOURCES-2, CEPH-RESOURCES-8, CEPH-RESOURCES-15,
CEPH-RESOURCES-17, CEPH-RESOURCES-36, CEPH-RESOURCES-40.

- Given `ceph-stretch` is done and has stretch mode
- And input files declare the pools `cephfs-metadata`, `cephfs-data` and
  `rgw-default`, the file system `cephfs` and the gateway `rgw-default`
- When the operator runs `bootwright apply`
- Then Bootwright creates the three pools under their names, with the stretch
  rule, size 4 and minimum size 2
- And it creates `cephfs` with `ceph fs new` after its pools
- And it creates the realm, zone group and zone of `rgw-default` without
  `--default`
- And only then do the RGW service, ingress and endpoint checks run in order
- And each step is `done` only after the read-back equals the declaration

### CEPH-RESOURCES-S3 A placement policy on a stretch cluster

Proves: CEPH-RESOURCES-9.

- Given a `StoragePool` on `ceph-stretch` declares `placementPolicyRef`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `ceph.resource-invalid` and no step starts

### CEPH-RESOURCES-S4 An erasure-coded pool on too few hosts

Proves: CEPH-RESOURCES-7.

- Given a cluster without stretch mode whose `osd` services place four hosts
- And a `StoragePool` of it declares `dataChunks: 4` and `codingChunks: 2`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `ceph.resource-invalid` before any change

### CEPH-RESOURCES-S6 A rebuilt Ceph cluster

Proves: CEPH-RESOURCES-26, CEPH-RESOURCES-39, CEPH-RESOURCES-76, SECRETS-101.

- Given an object user that names a `usernamePassword` Secret, and a
  `client`, on `ceph-stretch`
- When the operator destroys `ceph-stretch`
- Then the purge removes the cluster, and Bootwright removes no resource one by
  one
- When the operator then runs `bootwright apply`
- Then the object user has a new key pair, as a new version of the same Secret,
  and each reader of that Secret moves to it without an overlap
- And the key of the `client` is a new produced value

### CEPH-RESOURCES-S7 A user and a bucket

Proves: CEPH-RESOURCES-23, CEPH-RESOURCES-24, CEPH-RESOURCES-73,
CEPH-RESOURCES-74, CEPH-RESOURCES-78.

- Given an object user of `rgw-default` and a bucket that it owns
- When the operator runs `bootwright apply`
- Then Ceph creates the user with one key pair, and the pair is a version of the
  Secret that `accessKeyRef` names
- And the access key is a process argument, but no secret key is in a process
  argument, a record or a log
- And it verifies the certificate of `rgw-default` against the CA of its
  terminating service
- And it creates the bucket and its policy through the S3 API, signed with
  those keys

### CEPH-RESOURCES-S8 Two gateways after an interrupted zone creation

Proves: CEPH-RESOURCES-14, CEPH-RESOURCES-18, CEPH-RESOURCES-40.

- Given two gateways in one cluster and an interruption after recording one
  zone
- When the operator repeats the approved apply
- Then both gateways use the same verified `.rgw.root`
- And the first gateway reuses its recorded zone before activating its daemon
- And neither gateway starts its ingress before its own daemon is ready

### CEPH-RESOURCES-S10 Scoped credentials and data

Proves: CEPH-RESOURCES-25, CEPH-RESOURCES-41, CEPH-RESOURCES-42,
CEPH-RESOURCES-43.

- Given one bucket consumer still uses the old S3 keys
- When the operator changes the bucket policy to grant another reader
- Then the preview names the trust change, and the rotation keeps the old key
- And reducing a Ceph client's rights to `readOnly` verifies the resulting
  capabilities
- When an SMB share instead names a cluster with a different native id
- Then validation refuses the share before any credentials are read

### CEPH-RESOURCES-S11 Two pool pairs

Proves: CEPH-RESOURCES-33, CEPH-RESOURCES-34, CEPH-RESOURCES-37.

- Given two pool pairs between the same clusters with one pair already verified
- When a repeated apply observes both peers after an interruption
- Then it preserves the completed pair and resumes the other from its own
  evidence
- And a repeated peer pool or an image from another primary pool fails
  validation

### CEPH-RESOURCES-S15 The primary is rebuilt and the peer survives

Proves: CEPH-RESOURCES-48, CEPH-RESOURCES-49.

- Given a `replication` pair whose peer pool holds images of the former
  relation, and the primary cluster was rebuilt under a new FSID
- When the operator runs `bootwright apply`
- Then Bootwright observes the peer side independently and blocks the pair with
  `ceph.peer-not-empty`
- And it does not enable mirroring and does not remove, demote or promote any
  image of the peer pool

### CEPH-RESOURCES-S21 Names and policies that Ceph refuses

Proves: CEPH-RESOURCES-72.

- Given two NVMe-oF namespaces of `ceph-stretch` that name the same image
- When the operator runs `bootwright validate`
- Then Bootwright refuses them with `ceph.resource-invalid` and names both
- And it refuses a `FileSystem` named `1st`, a `Bucket` named
  `ab`, a bucket policy of more than 65536 bytes and a `displayName` of more
  than 256 bytes

### CEPH-RESOURCES-S22 The keys of an object user are replaced

Proves: CEPH-RESOURCES-41, CEPH-RESOURCES-73, CEPH-RESOURCES-74.

- Given the object user `gitlab`, whose Secret `gitlab-object-key` GitLab reads
- When the operator runs `bootwright secret rotate --name gitlab-object-key`
  and types the acceptance id
- Then Ceph adds a second pair with another access key, the Secret gets a new
  version, and GitLab proves its access with it
- And the former pair still works, and the command ends with
  `apply.pending-object`
- When the operator stores a backup outside the platform, gives its receipt to
  `bootwright recovery backup --evidence <f>`, repeats the command and confirms
  `credential-released` for both access keys
- Then `radosgw-admin key rm` ends only the former pair

### CEPH-RESOURCES-S23 A cut while a second key pair is made

Proves: CEPH-RESOURCES-74, CEPH-RESOURCES-75.

- Given the controller stopped after `radosgw-admin key create`, before the pair
  was stored
- When the operator repeats the command
- Then Bootwright finds the pair with the access key of the cut call, stores it
  and makes no third pair
- Given instead that the user was removed with the vendor's tool, and another
  user owns that access key
- Then Bootwright runs neither `key create` nor `key rm`

### CEPH-RESOURCES-S24 Someone changed the keys with the vendor's tool

Proves: CEPH-RESOURCES-76, CEPH-RESOURCES-77.

- Given an operator added a pair to `gitlab` with `radosgw-admin key create`
- When the operator runs `bootwright apply`
- Then the note `ceph.other-key` names its access key, and the pair stays
- When the operator removes the pair that `gitlab-object-key` holds, and runs
  `bootwright apply`
- Then Bootwright blocks `gitlab` with `secrets.value-unfit`, not with
  `safety.foreign`
- When the operator stores the other pair with `bootwright secret set`
- Then the next `apply` moves GitLab to it

### CEPH-RESOURCES-S25 A native field that Ceph needs or cannot take

Proves: CEPH-RESOURCES-79, CEPH-RESOURCES-80.

- Given a `FileSystem` without `metadataPoolRef`, or an `ObjectGateway` whose
  LDAP `filter` is `(uid=@USERNAME@)`
- When the operator runs `bootwright validate`
- Then validation refuses with `ceph.resource-invalid` and names the field

### CEPH-RESOURCES-S26 A gateway admits one group of the directory

Proves: CEPH-RESOURCES-81.

- Given an `ObjectGateway` with the LDAP `nameAttribute` `sAMAccountName` and
  the `filter` `(memberOf=CN=object-users,DC=example,DC=test)`
- When the operator runs `bootwright apply`
- Then each daemon of the gateway reports the search filter
  `(&(memberOf=CN=object-users,DC=example,DC=test)(sAMAccountName=@USERNAME@))`
- And a member of the group signs in, and another user of the directory does not
- Given instead no `filter`
- Then no daemon of the gateway has a search filter, and each user signs in
