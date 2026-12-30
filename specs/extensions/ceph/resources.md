# Objects in a Ceph cluster

- **Area:** `ceph-resources` (rules `CEPH-RESOURCES-n`, codes `ceph.*`)
- **Owns:** Pools, file systems, object gateways, object users and buckets in a Ceph
  cluster: how each is made, recognized, read and removed
- **Related:** [the cluster](cluster.md), `specs/core/calls.md`,
  `specs/lifecycle/safety.md`
- **Background:** the notes in `knowledge_base/ceph/`

## Model

| Kind | What it is in Ceph | Native id |
| --- | --- | --- |
| `StoragePool` | One replicated pool | The number of the pool |
| `FileSystem` | One CephFS over two pools, and its groups of subvolumes | The id of the file system |
| `ObjectGateway` | One realm, zone group and zone, the pools of the zone, and the `rgw` service with its ingress | The id of the zone |
| `ObjectUser` | One user of the gateway, with the key pair that Ceph makes | None |
| `Bucket` | One bucket of a user | The id of the bucket |

The native name is `metadata.name`, for a gateway the names in its `config`. Every
command runs on an administration host of the cluster. Two objects of one cluster are
never built at the same time, because `clusterRef` is exclusive (BUILD-10).

### Whose is it?

Most of these things cannot carry a mark. So the cluster keeps a list of what Bootwright
made: the entry `owner/<Kind>/<name>` of `ceph config-key`, with the owner mark and the
native id.

| In Ceph | Entry | `read` answers |
| --- | --- | --- |
| Not there | Any | `absent` |
| There | Our mark, with this native id or still without one | `present` when nothing of the table below is missing, else `partial` |
| There | None, another mark or another native id | `foreign` |

### How each is made

| Kind | Steps after CEPH-RESOURCES-85 | Done when |
| --- | --- | --- |
| `StoragePool` | `ceph osd pool create` with 32 placement groups, the autoscaler on and `--bulk` where declared; both sizes; the application, for `block` with `rbd pool init` | The sizes, the rule and the application are read back. |
| `FileSystem` | `ceph fs new` over the two pools; the metadata servers; each group with `ceph fs subvolumegroup create` | Every rank is active, and the wanted standby is there. |
| `ObjectGateway` | CEPH-RESOURCES-40 | CEPH-RESOURCES-90 |
| `ObjectUser` | `radosgw-admin user create` | The user has one key pair, and it is saved. |
| `Bucket` | CEPH-RESOURCES-92 | `radosgw-admin bucket stats` shows the owner. |

`create` completes what an earlier try left, so nothing is removed before the next one
(BUILD-15). A `FileSystem` that you destroyed is different: Ceph takes no pool with data
for a new one (CEPH-RESOURCES-15). So destroy its two pools too before you apply it
again.

## Rules

### What `validate` refuses

It refuses what breaks one of these rules with `ceph.invalid`.

- **CEPH-RESOURCES-1** Every object that the object names MUST be in the same cluster,
  and the user of a bucket at the same gateway.
- **CEPH-RESOURCES-72** The name of a file system MUST start with a letter. The name of
  a bucket MUST have at least 3 characters. No user has the name `dashboard`: Ceph makes
  that one itself.
- **CEPH-RESOURCES-5** A pool MUST have the role of its use: `fileMetadata` and `file`
  in a file system, `object` in a gateway.
- **CEPH-RESOURCES-6** Without stretch mode, the cluster MUST have at least as many
  members with OSDs as a pool has replicas. `minSize` is not above `size`.
- **CEPH-RESOURCES-9** In a stretch cluster, a pool MUST NOT declare `replicated`. Its
  sizes are fixed (CEPH-RESOURCES-8).
- **CEPH-RESOURCES-79** A file system MUST name its `metadataPoolRef`.
- **CEPH-RESOURCES-12** A file system MUST have the service `mds.<name>` in its cluster.
  A gateway names an `rgw` service that is the `backend_service` of exactly one ingress.
- **CEPH-RESOURCES-13** That `mds` service MUST place at least `activeCount` plus
  `standbyCountWanted` daemons, and with `standbyReplay` at least twice `activeCount`.
- **CEPH-RESOURCES-82** The ingress of a gateway MUST have `ssl: true`. The keys of
  users and passwords of the directory go over this connection.
- **CEPH-RESOURCES-80** The LDAP `filter` MUST NOT hold `@USERNAME@`. Bootwright adds
  it.

### Ownership

- **CEPH-RESOURCES-85** `create` MUST read that the name is free, then write the entry
  with the owner mark, then make the thing, then add its native id to the entry. A thing
  that is there without our entry is `foreign`, also when it is empty. When Ceph refuses
  to make the thing, `create` removes the entry again.
- **CEPH-RESOURCES-96** `create` MUST give the facts that others read: for a pool
  `nativeName`; for a gateway `tls`, which is `true`, `port`, the `frontend_port` of its
  ingress, and `objectGateway`, the `https` URL of its endpoint with this port. When
  somebody changes the port later, both facts stay as they were at the build.
- **CEPH-RESOURCES-91** A gateway MUST be made only when the cluster has no realm, zone
  group or zone yet. A cluster has at most one gateway.

### Pools

- **CEPH-RESOURCES-58** Without `replicated`, a pool MUST have 3 replicas and a minimum
  of 2.
- **CEPH-RESOURCES-8** In a stretch cluster, every pool MUST be on `stretch_rule` with
  size 4 and minimum 2.
- **CEPH-RESOURCES-83** When Ceph refuses a pool because an OSD would get too many
  placement groups, the message MUST say so and name the pools with `bulk`
  (`ceph.command`).

### File systems

- **CEPH-RESOURCES-15** `create` MUST NOT use `--force` or `ceph fs volume`. So Ceph
  itself refuses a pool that holds data or belongs to another file system. For data of a
  former one, the message names the two pools to destroy.
- **CEPH-RESOURCES-87** `allow_standby_replay` MUST be set with its own `ceph fs set`.
  In the `set` list of `ceph fs new` it ends the leading monitor.

### Gateways

- **CEPH-RESOURCES-40** `create` MUST do these steps in this order. A gateway that
  starts before step 3 makes a zone and pools of its own.

  1. In a stretch cluster, make the pool `.rgw.root` on `stretch_rule`. Its name needs
     `--yes-i-really-mean-it`, else Ceph says success and makes nothing.
  2. Make the realm, the zone group and the zone, each as the default one. Set the data
     pool of the zone, with the index in `<zone>.rgw.buckets.index` and the rest in
     `<zone>.rgw.buckets.non-ec`. In a stretch cluster, make these two on
     `stretch_rule`: the gateway makes them only with the first bucket.
  3. Commit the period once.
  4. Apply the `rgw` service with realm, zone group, zone and the options of
     `authentication` and `sts`, together with its ingress. The certificate goes in as
     separate `ssl_cert` and `ssl_key`.
  5. Wait until both services run as many daemons as they want.
  6. In a stretch cluster, bring every pool of the zone to CEPH-RESOURCES-8.

- **CEPH-RESOURCES-81** The option `rgw_ldap_searchfilter` MUST be
  `(&<filter>(<nameAttribute>=@USERNAME@))`. Without a declared filter it is left out.
- **CEPH-RESOURCES-94** The gateway MUST verify the certificate of the directory, with
  `TLS_REQCERT demand` and the `trustBundleRef` of the `LDAPServer` in its `ldap.conf`.
- **CEPH-RESOURCES-22** `create` MUST refuse an STS key that is not exactly 16 letters
  and digits, and a bind password that is empty, has a blank at its start or end, more
  than one line or more than 1023 bytes (`ceph.secret`). The gateway accepts both and
  then refuses every sign-in.
- **CEPH-RESOURCES-89** `create` MUST read each option of step 4 back from the running
  daemons. cephadm ignores an option that it does not know.
- **CEPH-RESOURCES-90** A gateway MUST be `present` only when, on the administration
  host, `endpoint.fqdn` resolves to the virtual IP of the ingress, the certificate is
  valid for this name with the authority of `certificateRef`, and an anonymous request
  for `/` is answered (`ceph.endpoint`).

### Users and buckets

- **CEPH-RESOURCES-73** Ceph MUST make the key pair of a user. `create` takes it from
  the answer of `radosgw-admin user create` and gives it as the output `access-key`. No
  key is ever an argument.
- **CEPH-RESOURCES-92** `create` MUST make a bucket with an S3 request that is signed
  with the key of its owner and goes from the administration host to a running daemon of
  the `rgw` service. The program reads the key there with `radosgw-admin`. It never
  leaves the host.

### Reading

- **CEPH-RESOURCES-98** Before its first command in `cephadm shell`, a call MUST choose
  one administration host, a member with the label `_admin`, for all of them: the first
  that answers and has the configuration and the key of the cluster. When none has both,
  it takes the first with the configuration, or else the first that answers, and what the
  command says there counts. A command that started MUST NOT start on another host. Only
  when no connection came about, the call chooses again.
- **CEPH-RESOURCES-95** For `declared`, CEPH-193 MUST hold here too. Another value of a
  field there is a difference (CALLS-4), and no reason for `partial`. Only a directory
  of a gateway that the input does not name is `partial`: nobody can read its Secret.
  The pools that Ceph and the gateway make, and the users that a client of the cluster
  made, are no difference.
- **CEPH-RESOURCES-97** A pool that breaks CEPH-RESOURCES-8 MUST be `partial`: the input
  of a stretch cluster has no field for that. So MUST a user when none of its key pairs
  is the saved one. After `secret set` there is no saved one (SECRETS-111), and the user
  is `present`.

### Removal

- **CEPH-RESOURCES-93** `remove` MUST delete the thing first and its entry last, by this
  table. The entry of a `Bucket` first says that its removal began. `create` ends that
  removal before it makes the bucket again. It deletes only what the table above calls ours.

  | Kind | Removal |
  | --- | --- |
  | `StoragePool` | `ceph osd pool rm`, with all data. `mon_allow_pool_delete` is on only for this command, in the memory of the monitors (`ceph tell`). The stored value does not change. |
  | `FileSystem` | `ceph fs fail`, then `ceph fs rm`. The two pools stay until their own removal. |
  | `ObjectGateway` | The ingress, the `rgw` service, the zone, zone group and realm, then the pools that step 1, step 2 and the gateway made |
  | `ObjectUser` | `radosgw-admin user rm`, without `--purge-data` |
  | `Bucket` | `radosgw-admin bucket rm --purge-objects` |

- **CEPH-RESOURCES-51** `remove` MUST refuse a gateway that still has a bucket, and a
  user that still owns one, and name the buckets (`ceph.in-use`). Others made them, and
  nobody confirmed their loss.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `ceph.secret` | CEPH-RESOURCES-22 | Store a value that fits with `bootwright secret set`. |
| `ceph.endpoint` | CEPH-RESOURCES-90 | Check the DNS record of the gateway, the certificate and the firewall in front of the virtual IP. |
| `ceph.in-use` | CEPH-RESOURCES-51 | Save or delete the named buckets with an S3 client or `radosgw-admin`, then run `destroy` again. |

## Kinds

- `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket`; the schemas of
  `config` are in `extensions/ceph/StorageObject/implementation.yaml`
