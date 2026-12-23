# Changes of Ceph resources: scenarios

Rules: [changes of Ceph resources](resource-changes.md).

### CEPH-RESOURCES-S2 A pool in use is removed

Proves: CEPH-RESOURCES-38.

- Given the file system `cephfs` uses the pool `cephfs-data`
- When the operator runs `bootwright destroy --kind StoragePool --name
  cephfs-data`
- Then Bootwright refuses with `destroy.in-use` and names `cephfs`
- When the operator destroys `cephfs`, then `cephfs-data`, and types the
  acceptance id each time
- Then each plan shows the removal as a `data-loss` effect

### CEPH-RESOURCES-S5 An image is made smaller

Proves: CEPH-RESOURCES-35.

- Given an RBD image in the pool `rbd` exists with 10 GiB
- When the operator declares a smaller `sizeBytes` and runs `bootwright apply`
- Then Bootwright blocks the image with `ceph.resource-change-not-possible`
- And every other object continues

### CEPH-RESOURCES-S9 A list changes after installation

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-44, CEPH-RESOURCES-65.

- Given two additional data pools and two existing NVMe namespaces
- When the operator reorders the pools and omits one namespace
- Then neither pool changes and the omitted namespace remains owned
- When that id returns with another image
- Then Bootwright blocks the replacement and leaves the original mapping intact

### CEPH-RESOURCES-S12 Retrying a resize after a lost reply

Proves: CEPH-RESOURCES-35, CEPH-RESOURCES-36.

- Given an RBD image approved for expansion and no response from the resize
- When the operator retries and the image id matches the record
- Then Bootwright checks the observed size before it issues another request
- And if the image already reached the requested size, it records success
- And if the image is larger, it blocks without shrinking the image

### CEPH-RESOURCES-S13 Changing filesystem attachments

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-44, CEPH-RESOURCES-65.

- Given a file system with two additional pools
- When the operator adds a third and reorders the other pools
- Then only the new attachment is planned
- When an attachment is omitted, it remains owned and blocks removal of its
  pool
- When the operator substitutes the default pool, the file system is blocked

### CEPH-RESOURCES-S14 Widening a grant in place

Proves: CEPH-RESOURCES-42.

- Given a `client` with `access: readOnly` and an `nvmeofSubsystem` with
  one host
- When the operator raises the client to `readWrite`, adds a host NQN to the
  subsystem and runs `bootwright apply`
- Then each plan shows a `trust` effect that names the grantee and the scope
- And no change happens before the operator types the acceptance id
- When the operator only lowers the client to `readOnly`
- Then the plan shows no `trust` effect

### CEPH-RESOURCES-S16 A gateway and its object user are removed

Proves: CEPH-RESOURCES-50, CEPH-RESOURCES-51, CEPH-RESOURCES-52.

- Given the gateway `rgw-default` with implicit zone pools, an object user and
  a bucket that no input file names
- When the operator runs `bootwright destroy --kind ObjectGateway --name
  rgw-default`
- Then Bootwright refuses with `destroy.in-use` and names the bucket
- When the bucket is gone and the operator repeats the command
- Then the plan lists each implicit zone pool, the zone, the zone group and the
  realm as its own `data-loss` line
- And removing the object user runs `radosgw-admin user rm` without
  `--purge-data`

### CEPH-RESOURCES-S17 A member is no longer declared

Proves: CEPH-RESOURCES-37, CEPH-RESOURCES-53, CEPH-RESOURCES-65.

- Given a `FileSystem` with two additional data pools and a
  `replication` pair with two images
- When the operator omits one pool and one image and runs `bootwright apply`
- Then Bootwright reports `apply.undeclared-owned` for both and removes nothing
- When the operator runs `bootwright destroy --undeclared --kind FileSystem
  --name cephfs`
- Then only that attachment is removed, with its class, and the pool itself
  stays

### CEPH-RESOURCES-S18 A renewed gateway credential

Proves: CEPH-RESOURCES-54, CEPH-RESOURCES-66, CEPH-RESOURCES-67.

- Given the gateway `rgw-default` is `done` with LDAP and STS, and the operator
  ran `bootwright secret generate --name ceph-stretch-rgw-default-sts-key
  --renew`
- When the operator runs `bootwright apply`
- Then the plan shows an update of `ObjectGateway/rgw-default` and asks
  for no service review
- And Bootwright applies the `rgw` service again with the new key, redeploys
  its `rgw` daemons and records the new version only after each daemon runs
  with it
- And no request, record or output holds the old or the new key
- Given instead that the controller stopped after the service was applied again
- When the operator runs `bootwright apply` again
- Then Bootwright finds the new key stored, redeploys and records it
- Given instead that the stored key equals neither version
- Then Bootwright blocks the gateway with `safety.unknown-state` and changes
  nothing
- Given instead that no gateway Secret has a new version
- Then the plan shows no update of the gateway

### CEPH-RESOURCES-S19 A replication is withdrawn

Proves: CEPH-RESOURCES-39, CEPH-RESOURCES-55, CEPH-RESOURCES-56,
CEPH-RESOURCES-57, CEPH-RESOURCES-69, CEPH-RESOURCES-70, CEPH-RESOURCES-71.

- Given a synchronized `replication` pair between `east` and `west`
- When the operator runs `bootwright destroy --kind StorageCluster --name east`
- Then Bootwright refuses with `destroy.in-use` and names the replication
- When the operator runs `bootwright destroy --kind StorageResource --name
  mirror`
- Then the plan lists the withdrawal as a `data-loss` effect, and no command
  runs before the operator types the acceptance id
- And the peer id is removed, mirroring is disabled on both pools, and the
  primary credential of the relation is removed, each after its read-back
- And both pools and every image stay, the replicas on `west` as plain images
  that the operator deletes, and no token appears in any output
- When the operator repeats the command after an interruption
- Then Bootwright repeats no command whose read-back already shows its result
- When the operator runs `bootwright destroy --all` on a context with the same
  relation
- Then the withdrawal runs before the purge of either cluster

### CEPH-RESOURCES-S20 A mirror state that no record names

Proves: CEPH-RESOURCES-69.

- Given a recorded `replication` whose peer pool also has a second mirror
  peer that no record of the relation names
- When the operator runs `bootwright destroy --kind StorageResource --name
  mirror` with the acceptance id
- Then the step stops without a native change
