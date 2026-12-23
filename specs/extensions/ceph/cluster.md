# Ceph clusters

- **Extension:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Implements:** `StorageCluster`. Features: `leave`, `replaceMember`,
  `replaceDisk`
- **Owns:** What a Ceph storage cluster may declare: hosts, networks, sites,
  disks, images, services and options
- **Related:** [build](build.md), [access](access.md), [changes](changes.md),
  [resources](resources.md), `infra/clusters.md`
- **Background:** `knowledge_base/ceph/stretch-clusters.md`,
  `knowledge_base/ceph/images-and-registries.md`,
  `knowledge_base/ceph/host-names.md`

## Model

### Two extensions, one product

A Ceph cluster is a `StorageCluster` with `extension: ceph`, which builds the
upstream release, or `extension: ibm-ceph`, which builds IBM Storage Ceph.
`ibm-ceph` `extends` `ceph` (INTERFACES-12), so these specs hold for both.
"The cluster" or "a Ceph cluster" means both here. Where only one is meant,
the text says "a cluster of `ceph`" or "a cluster of `ibm-ceph`". What
`ibm-ceph` adds, the licence, Call Home and where the images and packages come
from, stands in the spec of the extension `ibm-ceph`.

### Terms

| Term | Meaning |
| --- | --- |
| FSID | The identity of a Ceph cluster. Bootwright generates it before the bootstrap. |
| Ceph host | A member: a Machine that `spec.nodes` names. Bootwright installs its operating system, except on a `provided` Ceph host that holds no OSD. |
| cephadm label | A label of a Ceph host in cephadm, from `spec.nodes[].labels`. Service placement selects Ceph hosts by it. |
| service | One cephadm service specification in `spec.config.services`. Its key comes from its type and optional id (CEPH-70). Bootwright adds the declared Secret parts and gateway settings before it applies the document. |
| tiebreaker | In stretch mode, the Ceph host at a third site, which `spec.stretch.arbiterMachineRef` names. It runs only a monitor. |
| data site | In stretch mode, one of the two sites that hold the data. |
| login | A credential that a person or a client uses: the dashboard, the monitoring endpoints, Grafana, the keys of an object user. A declared Secret holds each one (SECRETS-6). Ceph makes the keys of an object user (CEPH-RESOURCES-73). |

Here the two data sites share a monitor service with a tiebreaker at a third
site. The labels of the hosts select the monitors. Other hosts are left out.

```yaml
spec:
  extension: ceph

  nodes:
    - machineRef: ceph-dc1-01
      labels:
        - _admin
        - mon
        - mgr
        - osd
        - monitoring

    - machineRef: ceph-dc3-arbiter
      labels:
        - mon

  stretch:
    siteRefs:
      - dc1
      - dc2

    arbiterMachineRef: ceph-dc3-arbiter

  config:
    services:
      - service_type: mon
        placement:
          label: mon
```

### Facts

Playbooks and other objects read these facts of the cluster.
[Access](access.md#access-facts) has the facts for `get`.

| Fact | Holds |
| --- | --- |
| `name` | The name of the object. |
| `fsid` | The identity of the cluster. |
| `allDaemons` | The complete sorted roster of the daemons that cephadm lists (PACKAGES-14 in [changes](changes.md)). |
| `imageDaemons` | The nonempty subset that shares the Ceph release image, such as `mon.a` (PACKAGES-14). |
| `packagesRepository` | The declared `spec.config.packageRepository.url`, or empty. |
| `cephxKeyType` | The declared `spec.config.cephx.keyType`, or empty. |

## Rules

`validate` refuses each case of this file with `ceph.invalid`, by the schema
of `config` or by the operation `validate` of the implementation. A Machine
that two clusters name is refused by CLUSTERS-1.

### Hosts

- **CEPH-1** `validate` MUST refuse a cluster with fewer than three Ceph
  hosts, except the one-host cluster of CEPH-110.
- **CEPH-166** `validate` MUST refuse a cluster without `spec.ssh`,
  `spec.adminRef` or `spec.registry`: cephadm reaches each host with that key,
  the dashboard needs a first administrator (CEPH-46), and the images need a
  source (CEPH-41). The default of `spec.ssh.user` is `cephadm`.
- **CEPH-2** `validate` MUST refuse a Ceph host whose Machine Bootwright does
  not install, unless it is a `provided` Machine that no `osd` service places.
- **CEPH-4** `validate` MUST refuse a `config.bootstrapMachineRef` that is not
  one of the Ceph hosts, is a Machine that Bootwright does not install, or gets
  no monitor from the `mon` service. The monitor address of the bootstrap is
  the install address of that Machine.
- **CEPH-84** `validate` MUST refuse a `spec.nodes[].hostname` on a Ceph host
  that Bootwright installs, because the install names that Machine, and one
  that is not a full DNS name. A service placement and the tiebreaker
  name a host by this name or by its Machine name. Two Ceph hosts MUST NOT
  share one name.
- **CEPH-175** `validate` MUST refuse a cluster in which the names of two Ceph
  hosts are equal up to the first dot, compared without case. cephadm names
  daemons, and Ceph names CRUSH buckets, by that short name.

On a `provided` Ceph host, for example the tiebreaker, cephadm adds its
packages and containers. Bootwright never erases a disk there.

### Networks

- **CEPH-5** `validate` MUST refuse a Ceph host whose Machine declares no
  address inside a Network of `networks.publicRefs`. For a Machine that
  Bootwright installs, that address is its install address, which cephadm uses
  as the host address. For a `provided` Machine, it is a declared contact
  address, and Bootwright MUST NOT configure its interface.
- **CEPH-6** Where `networks.privateRefs` is declared, `validate` MUST refuse a
  Ceph host that an `osd` service places and whose Machine has no address
  inside one of those Networks.
- **NETWORKS-28** If a Network of `networks.privateRefs` overlaps a Network of
  `networks.publicRefs`, `validate` MUST refuse the cluster.
- **CEPH-16** `validate` MUST refuse a virtual IP of a service that lies
  outside the Networks of `networks.publicRefs`, or equals an address that
  another object declares. A `keepalive_only` ingress and its own backend may
  share the virtual IP of that backend, which counts once.
- **CEPH-113** `validate` MUST refuse an ingress service whose
  `first_virtual_router_id`, or cephadm's default for it, equals that of
  another ingress service on a Network that both use.

Declare a separate routed subnet for a remote monitor. Prove the route in both
directions before a change of members. A changed monitor address does not move
the quorum by itself.

### OSD disks

- **CEPH-11** `validate` MUST refuse an `osd` service that selects devices in
  any way other than `paths`.
- **CEPH-12** On a physical Machine, `validate` MUST accept only these paths,
  each for a data disk that the Machine of the placed Ceph host declares:

  | Path | Disk |
  | --- | --- |
  | `/dev/disk/by-id/wwn-<wwn>` | Declared with that `wwn`. |
  | Another name in `/dev/disk/by-id/` | The name ends in the declared serial number. |
  | `/dev/disk/by-serial/<serial>`, exact | A disk without a WWN. Bootwright resolves it to one whole disk by serial number and size before use. |

- **CEPH-105** A Ceph host MAY be an `install` Machine that its provider
  creates as a virtual machine. There `validate` MUST accept only
  `/dev/sd<letter>`: the SCSI target that the provider gives to a data disk of
  the machine profile that declares `config.media`. The root disk is `sda`.
  Those disks follow from `sdb` in the order of the profile. The size of such
  a disk under CEPH-90 is its `sizeGiB`.
- **CEPH-114** On a virtual Machine, `validate` MUST refuse each of these
  cases and name the disk or the provider:

  | Refused | Why |
  | --- | --- |
  | A path that names no such disk, or a disk without `config.media` | The guest sees neither its declared target nor its rotation. |
  | An OSD path on a provider that gives a data disk no identity before the machine exists | Nothing declared could prove the disk. |
  | A Ceph host on a provider that has no data disks, or where Bootwright installs no operating system | Bootwright cannot build it. |

The disk serial of a virtual machine derives from the context id, which
`validate` never knows. So the path names the disk of the profile, and the
serial proves it at the build (CEPH-106). Such a disk is never proved as
physical hardware. The removal of the cluster clears its OSD disks
(CLUSTERS-23). `onRemoval` acts only when the Machine itself is removed.

### Services

- **CEPH-9** `validate` MUST refuse a cluster without a `mon` service and a
  `mgr` service.
- **CEPH-10** `validate` MUST refuse a service placement that selects no Ceph
  host. Every service MUST declare `placement` with exactly one of `label`,
  which selects the Ceph hosts that carry it, or `hosts`, a list of host names
  or Machine names of this cluster that names each host once. `count` and
  `count_per_host` MAY accompany it.
- **CEPH-115** `validate` MUST refuse any other placement field, including
  `host_pattern`, and a `hosts` entry that is not a string, such as a
  `hostname` object, or that names no Ceph host of the cluster. Bootwright
  writes each host into the cephadm specification with its full name. A host
  list needs no `siteRef` on the Machine: only the stretch rules need a site.
- **CEPH-70** `validate` MUST derive the key of a service as `service_type` or
  `service_type.service_id`. The type is a DNS label. An id starts and ends
  with a letter or digit, and may contain letters, digits, periods,
  underscores and dashes. It MUST refuse duplicate keys, a conflicting
  `service_name`, and an ingress whose `spec.backend_service` does not name a
  service of this cluster that is not an ingress.
- **CEPH-116** The key of a `nodes` entry MUST be its `machineRef`, and the key
  of a `serviceSecrets` entry its service key (`serviceRef`) and `path`. The
  order within `nodes`, `services` and `serviceSecrets` has no effect.
- **CEPH-15** `validate` MUST refuse a service of type `host`, `oauth2-proxy`,
  `smb`, `iscsi` or `cephfs-mirror`. Bootwright makes the `smb` service from
  `StorageResource` objects of the type `smbResource`
  ([resources](resources.md)), and `oauth2-proxy` from the sign-on
  ([access](access.md)).

### Secrets of services

- **CEPH-13** `validate` MUST refuse a service document that holds a secret
  value, such as a private key, a password or a token. It accepts only typed
  public service options. It MUST refuse unclassified services, extensions and
  nested fields before it shows an effective document. The credentials of
  Grafana come from `config.grafanaRef`. SNMP credentials are refused until a
  Secret can supply them.
- **CEPH-14** `validate` MUST refuse a `serviceSecrets` entry whose service is
  not declared, or whose Secret type does not hold the named part.
- **CEPH-71** `validate` MUST refuse conflicting or overlapping Secret
  destinations, an existing value at a destination, and a destination outside
  the table below. It checks service type, field, Secret type and part before
  any value is read. A value MUST NOT go into identity, placement, networking
  or the choice of a gateway, or into a field that the service schema of the
  selected release does not support.

  | Service type | Fields under `/spec/` | Secret and parts |
  | --- | --- | --- |
  | `rgw`, `ingress`, `mgmt-gateway` | `ssl_cert` and `ssl_key` | `tlsCertificate`: `tls.crt` and `tls.key` |
  | `nvmeof` | `server_cert` and `server_key`, or `client_cert` and `client_key` | `tlsCertificate`: `tls.crt` and `tls.key` |
  | `nvmeof` | `root_ca_cert` | `caBundle`: `ca.crt` |
  | `ingress` | `monitor_password` or `keepalived_password` | `usernamePassword`: `password`; `token`: `token`; or a named part of an `opaque` Secret |

Bind both members of a certificate and key pair from the same Secret. The
[service
schema](https://github.com/ceph/ceph/blob/tentacle/src/python-common/ceph/deployment/service_spec.py)
of the pinned release must support a field before it enters this table.

### Images

- **CEPH-83** `validate` MUST refuse a `spec.config.auxiliaryImages` key that
  is not in this table, and an entry that no declared service, SMB resource or
  sign-on needs.

  | Auxiliary image | Needed by |
  | --- | --- |
  | `alertmanager`, `alloy`, `grafana`, `loki`, `nvmeof`, `prometheus`, `promtail` | A service of the same type |
  | `haproxy`, `keepalived` | An `ingress` service; only `keepalived` where it sets `keepalive_only` |
  | `nginx` | A `mgmt-gateway` service |
  | `node_exporter` | A `node-exporter` service |
  | `snmp_gateway` | An `snmp-gateway` service |
  | `oauth2_proxy` | `config.dashboard.oidc`. Also accepted where a `mgmt-gateway` service is declared. |
  | `samba`, `samba_metrics` | A `StorageResource` of the type `smbResource` of the cluster |

- **CEPH-117** `validate` MUST refuse a needed image that
  `spec.config.auxiliaryImages` does not declare, unless `spec.registry` pulls
  straight from the vendor registry: it declares no mirror, does not set
  `NeverContactSource`, and its `registryRef` names an external Registry at
  `cp.icr.io`. An SMB resource needs its two images declared whatever the
  source.

Without that rule, cephadm would fall back to a default image that the site
may not be able to pull. The exception names the registry of IBM. So a cluster
with community images declares every auxiliary image that it needs.

### Security options

- **CEPH-7** Where `security.fips.enabled` is `true`, `validate` MUST refuse a
  Ceph host that Bootwright installs with a `MachineOS` that does not turn on
  FIPS mode.
- **CEPH-8** Where `security.fips.enabled` is `true`, `validate` MUST refuse a
  `spec.ssh.keyPairRef` Secret that generates an `ed25519` key or leaves
  the key type to its `ed25519` default. The type of a supplied key is checked
  under CEPH-92.
- **CEPH-81** `validate` MUST refuse a `spec.config.cephx.keyType` other than
  `aes256k`. Without the field, the selected build decides the key type, with
  no proof (CEPH-82).

RHEL in FIPS mode refuses Ed25519 keys. Use `rsa` or `ecdsaP256`.

### Ceph options

- **CEPH-85** `validate` MUST refuse a `spec.config.options` that holds a
  section or an option outside this table, one option of a pair without the
  other, or a value that is not a quoted string of this table:

  | Section | Pair | Value |
  | --- | --- | --- |
  | `global` | `osd_pool_default_size` and `osd_pool_default_min_size` | `"2"` for each |
  | `osd` | `osd_memory_target_autotune` and `osd_memory_target` | `"false"`, and canonical decimal bytes from 2147483648 through 18446744073709551615 |

No other `ceph config set` option passes through. Bootwright owns the rest of
the configuration database.

### One host for tests

- **CEPH-110** `spec.config.singleHostDefaults: true` selects a test and lab
  profile of exactly one Ceph host, the bootstrap host. There `validate` MUST
  refuse any other number of hosts, `spec.stretch`, and `osd`
  services that select fewer than two data disks on that host. Omitted or
  `false` keeps CEPH-1 and the ordinary profile, where the host is the failure
  domain.
- **CEPH-111** In that profile, `validate` MUST refuse a `StoragePool` that
  names a placement policy or declares erasure coding, and a replicated pool
  whose `size` exceeds the data disks of the host. A replicated pool without
  `size` has a `size` of 2 and a `minSize` of 2.

The profile has no host redundancy and is not for production. The minimum
stays two, so the loss of either OSD stops writes. Placement policies and
erasure coding need several hosts.

### Stretch mode

These rules hold where `spec.stretch` is declared.

- **CEPH-20** `validate` MUST refuse a cluster without exactly two data sites,
  each a site of the `Environment` with at least two monitors and two Ceph
  hosts that an `osd` service places.
- **CEPH-21** `validate` MUST refuse a tiebreaker that is not at a third site,
  that gets no monitor, or that a service other than `mon` places. One that
  `spec.nodes` does not name is refused by the definition of the kind.
- **CEPH-22** `validate` MUST refuse a Ceph host other than the tiebreaker
  whose Machine is not at a data site.
- **CEPH-87** `validate` MUST refuse an `nfs` or `nvmeof` service. Neither has
  a stretch profile. CEPH-15 already refuses an `smb` service, and
  CEPH-RESOURCES-10 ([resources](resources.md)) refuses their resources.
- **CEPH-88** `validate` MUST refuse an `mgr`, `mds` or `rgw` service that
  places no host at one of the data sites, and one whose `count`, set without
  `count_per_host`, does not exceed its hosts at each data site. Then every
  choice that cephadm can make leaves a daemon at each site.
- **CEPH-89** `validate` MUST refuse an `rgw` service that has more than one
  ingress service, and an ingress of an `rgw` service that places no host at
  one data site or whose `count`, if set, differs from its host count. An
  entry point at one site is lost with that site. One ingress per site is not
  supported.
- **CEPH-90** `validate` MUST refuse a cluster whose `osd` services select data
  disks that do not add up to the same declared `sizeBytes` at both data sites,
  or to none. The `db_devices` and `wal_devices` disks are not counted. Stretch
  mode needs equal CRUSH weight at both sites, and Bootwright never reweights
  an OSD.
- **CEPH-23** When Bootwright first builds the cluster, it MUST enable stretch
  mode with `ceph mon enable_stretch_mode` only after these steps:

  1. The bucket of the OSDs of each Ceph host is under the `datacenter` bucket
     of its site (CEPH-174).
  2. The location of each monitor is set.
  3. The vendor's stretch CRUSH rule exists.
  4. The election strategy is `connectivity`.

- **CEPH-174** An OSD joins the CRUSH bucket with the short name of its host,
  whatever name cephadm has for the host (CEPH-33). So Bootwright MUST move that
  bucket under its site with `ceph osd crush move`. Right before CEPH-23 enables
  the mode, and in the verification of a replacement (CEPH-165), it MUST read in
  the CRUSH map that every declared OSD is under the site of its host, and that
  both sites have the same weight, above zero. Otherwise the step fails
  (`stretch-weight`), and at the first build the mode stays off. The vendor's
  command itself also accepts two sites without any OSD.

- **CEPH-24** Bootwright MUST NOT run `ceph mon disable_stretch_mode`.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The daemons of the cluster on each Ceph host | `systemctl start` and `stop` of `ceph-<fsid>.target`; `ceph orch daemon restart` | Nothing to renew | `cephadm-preflight.yml` for the host packages, then `ceph orch upgrade start --image` | `ceph orch host add` and `ceph orch osd rm --replace` for a lost host or disk. A lost cluster has no backup. |
| The dashboard, monitoring and Grafana logins | With their services | `ceph dashboard ac-user-set-password`, `ceph orch prometheus set-credentials`, `ceph orch alertmanager set-credentials`, Grafana's password API | With the cluster | The same commands |
| The registry login of each Ceph host (CEPH-168) | Nothing to start | `podman login --authfile /etc/ceph/podman-auth.json` on each Ceph host, also on a new one | Nothing to upgrade | The same command |
| The gateway template of the sign-on (CEPH-170) | With the `mgmt-gateway` | Nothing to renew | Make the two changes again in the template of the new image, then `ceph config-key set` and `ceph orch reconfig mgmt-gateway`. Without them a signed-in user can become administrator. | The same commands |
| The TLS certificates of services and dashboard | With their services | `ceph orch apply` with the new certificate in the service, or `ceph dashboard set-ssl-certificate` | Nothing to upgrade | The same, from the operator's copy |
| The CephX keys and the S3 keys | Nothing to start | Nothing ends. `ceph auth`, and `radosgw-admin key create` and `key rm`, change them. | Nothing to upgrade | `ceph auth export` before; `ceph auth import`. `radosgw-admin user info` shows the S3 keys. |
| The firewall parts of `allowedSources` and of the sign-on (CEPH-101, CEPH-173) | With firewalld | Nothing to renew. A new host or client needs `firewall-cmd` on the listener hosts. | Nothing to upgrade | `firewall-cmd --permanent --new-service`, `--new-ipset`, `--add-rich-rule` |
| The RBD mirroring of a `StorageResource` of the type `replication` | `ceph orch stop` and `start` of `rbd-mirror` | `rbd mirror pool peer bootstrap create` and `import` for a new peer | With both clusters | `rbd mirror image resync` |

Vendor documents: [Operating a
cluster](https://docs.ceph.com/en/latest/rados/operations/operating/),
[Upgrading Ceph](https://docs.ceph.com/en/latest/cephadm/upgrade/),
[cephadm-ansible](https://github.com/ceph/cephadm-ansible), [Host
management](https://docs.ceph.com/en/latest/cephadm/host-management/), [OSD
service](https://docs.ceph.com/en/latest/cephadm/services/osd/), [Ceph
Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/), [Monitoring
services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/), [User
management](https://docs.ceph.com/en/latest/rados/operations/user-management/),
[radosgw-admin(8)](https://docs.ceph.com/en/latest/man/8/radosgw-admin/),
[firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html),
[RBD mirroring](https://docs.ceph.com/en/latest/rbd/rbd-mirroring/).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.invalid` | refused | A declaration breaks a rule of this file (CEPH-1, CEPH-2, CEPH-4, CEPH-5, CEPH-6, CEPH-7, CEPH-8, CEPH-9, CEPH-10, CEPH-11, CEPH-12, CEPH-13, CEPH-14, CEPH-15, CEPH-16, CEPH-20, CEPH-21, CEPH-22, CEPH-70, CEPH-71, CEPH-81, CEPH-83, CEPH-84, CEPH-85, CEPH-87, CEPH-88, CEPH-89, CEPH-90, CEPH-105, CEPH-110, CEPH-111, CEPH-113, CEPH-114, CEPH-115, CEPH-116, CEPH-117, CEPH-166, CEPH-175, NETWORKS-28), of [build](build.md) (CEPH-93) or of [access](access.md) (CEPH-17, CEPH-18, CEPH-19, CEPH-100). | Correct the field that the message names, then run `bootwright validate`. |

## Kinds

- `StorageCluster`
- `StorageCluster/implementation.yaml`: the implementation, with the `config`
  of `ceph`
