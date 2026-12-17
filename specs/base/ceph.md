# Ceph clusters

- **Area:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Owns:** `CephCluster` bootstrap, topology, native services, access and member
  lifecycle
- **Related:** [ceph-resources](ceph-resources.md), [versions](../gitops/versions.md),
  [packages](../gitops/packages.md)

## Model

| Concept | Meaning |
| --- | --- |
| Ceph cluster | One `CephCluster` object. Its native identity is the FSID that Bootwright generates before the bootstrap. |
| Ceph host | A Machine that `spec.topology.hosts` names. Bootwright installs its OS, except on a `provided` Ceph host that holds no OSD. A Machine is a Ceph host of at most one cluster. |
| cephadm label | A label of a Ceph host in cephadm, from `spec.topology.hosts[].labels`. Service placement selects Ceph hosts by these labels. |
| service | One cephadm service specification in `spec.orchestration.services`. Its key comes from the native service type and optional id. Bootwright supplies the declared Secret parts and gateway settings before applying the native document. |
| tiebreaker | In stretch mode, the Ceph host at a third site (the arbiter). It runs only a monitor. |
| login | A credential that a person or a client uses on the cluster: the dashboard, the monitoring endpoints, Grafana. Each one comes from a declared Secret. |
| produced values | The cluster's administrator configuration (`ceph.conf`, part `admin-config`) and administrator keyring (`ceph.client.admin.keyring`, part `admin-keyring`), kept in the keyring under the `CephCluster` ([secrets](../trust/secrets.md)). |

In the [complete cluster declaration](../../examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml),
the two data sites share a monitor service with a tiebreaker at a third
site. This excerpt shows how the host labels select monitors. The full
file lists the other hosts, OSD disks and service placements.

```yaml
spec:
  topology:
    stretch:
      dataSiteRefs:
        - dc1
        - dc2

      tiebreakerMachineRef: ceph-dc3-arbiter

    hosts:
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

  orchestration:
    services:
      - service_type: mon
        placement:
          label: mon
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install the packages of a Ceph host | DNF, from `spec.sources.packageRepository.url` and the platform repositories of the Machine's install profile (CEPH-93): `cephadm`, `ceph-common`, `cephadm-ansible`, `podman`, `lvm2` and, on a host that an encrypted OSD is placed on, `cryptsetup`. |
| Prepare and check a Ceph host | `cephadm-preflight.yml` of `cephadm-ansible` and `cephadm check-host`. Use restricted OpenSSH authorization for the cluster key. |
| Observe a Ceph host and the cluster | `cephadm ls`; the LVM tags that `ceph-volume lvm list` shows; `ceph health detail`; `ceph orch host ls`; `ceph osd tree`. |
| Accept the licence | The vendor's licence package `ibm-storage-ceph-license` and its documented acceptance. |
| Create the cluster | `cephadm --image <image> bootstrap` with `--fsid`, `--mon-ip`, `--cluster-network`, `--skip-ssh`, `--skip-dashboard` and `--skip-monitoring-stack`. Disable Call Home when requested using the selected release's controls. |
| Configure manager access before adding hosts | `ceph cephadm set-priv-key`, `set-pub-key`, `set-ssh-config` and `set-user` with the cluster identity and pinned SSH configuration. |
| Write and read the owner mark | `ceph config-key set`; `ceph config-key get`. |
| Registry login and trust | `ceph cephadm registry-login -i <file>`; the CA bundle in podman's `/etc/containers/certs.d/<registry host>/ca.crt`. |
| Add a Ceph host and its labels | `ceph orch host add <host> <address> --labels`; `ceph orch host label add` and `rm`. |
| Apply services | `ceph orch apply -i -`. |
| Remove an undeclared service or OSD | `ceph orch rm <service>`; `ceph osd safe-to-destroy` and `ceph orch osd rm --replace <id>`. |
| Override an auxiliary image | `ceph config set mgr mgr/cephadm/container_image_<name>`. |
| Logins | `ceph dashboard ac-user-set-password <user> -i <file>`; `ceph orch prometheus set-credentials -i -`; `ceph orch alertmanager set-credentials -i -`. |
| Sign-on | The cephadm `oauth2-proxy` service; `ceph dashboard sso enable oauth2`. |
| Suspend and resume the sign-on | `ceph orch rm oauth2-proxy` and, where cephadm left it on, `ceph dashboard sso disable`; resuming applies the `oauth2-proxy` service and `ceph dashboard sso enable oauth2` again. |
| Limit the listener sources | firewalld: `firewall-cmd --permanent --new-service`, `--new-ipset`, `--add-rich-rule` and `--reload`; `firewall-cmd --remove-rich-rule`, `--delete-ipset` and `--delete-service`, or `firewall-offline-cmd` while firewalld does not run. |
| Stretch mode | `ceph osd crush add-bucket` and `ceph osd crush move` per site; `ceph mon set_location`; the vendor's stretch CRUSH rule; `ceph mon set election_strategy connectivity`; `ceph mon enable_stretch_mode`. |
| A Ceph host leaves | `ceph orch host ok-to-stop`; `ceph orch host drain`; `ceph osd safe-to-destroy`; `ceph orch host rm`; `ceph orch host rm --offline --force` only for verified loss under CEPH-64. |
| Remove the cluster | `ceph mgr module disable cephadm`; on every Ceph host `cephadm rm-cluster --force --zap-osds --fsid <fsid>`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Ceph cluster | The owner mark: an entry of the cluster's configuration-key store with the context id. The recorded FSID must match too. Until Bootwright writes the mark (CEPH-32), the recorded FSID and the recorded bootstrap request are the proof (CEPH-73). | Every Ceph host answered, and none holds a daemon or a data folder of the recorded FSID. |
| The cluster's part on one Ceph host | The recorded FSID: the daemons of that FSID and `/var/lib/ceph/<fsid>`. | The Ceph host answered and holds nothing of that FSID. |
| An OSD disk | The LVM tag `ceph.cluster_fsid` equals the recorded FSID. | The disk holds no OSD of that FSID. |
| A service | The verified cluster FSID, recorded service identity and last applied specification. A name alone is insufficient. | The orchestrator does not list it. |
| A listener firewall service or IP set (CEPH-101) | The cluster's owner mark in its description. | A positive answer of firewalld that none of that name exists. |

## Rules

### Input

- **CEPH-1** `validate` MUST refuse a cluster with fewer than three Ceph
  hosts (`ceph.invalid`), except the one-host cluster that
  `spec.topology.singleHostDefaults: true` selects (CEPH-110).
- **CEPH-2** `validate` MUST refuse a Ceph host whose Machine Bootwright does
  not install, unless it is a `provided` Machine that no `osd` service places
  (`ceph.invalid`).
- **CEPH-3** `validate` MUST refuse a Machine that two clusters name as a
  Ceph host (`ceph.invalid`).
- **CEPH-4** `validate` MUST refuse a cluster whose `bootstrapMachineRef` is
  not one of its Ceph hosts, is a Machine that Bootwright does not install,
  or gets no monitor from the `mon` service (`ceph.invalid`). The monitor
  address of the bootstrap is the install address of that Machine.
- **CEPH-5** `validate` MUST refuse a Ceph host whose Machine declares no
  address inside a Network of `publicNetworkRefs` (`ceph.invalid`).
  For a Machine that Bootwright installs, that address is its install
  address, the one cephadm uses as the host address. For a `provided`
  Machine, check a declared contact address. This does not authorize
  configuring its interface.
- **CEPH-6** Where `clusterNetworkRefs` is declared, `validate` MUST refuse a
  Ceph host that an `osd` service places and whose Machine has no address
  inside one of those Networks (`ceph.invalid`).
- **CEPH-7** Where `fips` is `true`, `validate` MUST refuse a Ceph host that
  Bootwright installs with a profile that does not turn on FIPS mode
  (`ceph.invalid`).
- **CEPH-8** Where `fips` is `true`, `validate` MUST refuse a
  `spec.access.ssh.keyPairRef` Secret that generates an `ed25519` key or
  leaves the key type to its `ed25519` default (`ceph.invalid`). A supplied
  key's type is checked under CEPH-92.

RHEL in FIPS mode refuses Ed25519 keys; use `rsa` or `ecdsaP256`. On a
`provided` Ceph host, for example the tiebreaker, cephadm adds its packages
and containers, and Bootwright never erases a disk there.

- **CEPH-9** `validate` MUST refuse a cluster without a `mon` service and a
  `mgr` service (`ceph.invalid`).
- **CEPH-10** `validate` MUST refuse a service placement that selects no Ceph
  host (`ceph.invalid`). Every service MUST declare `placement` with exactly
  one of `label`, which selects the Ceph hosts that carry it, or `hosts`, a
  list of host names or Machine names of this cluster's Ceph hosts that
  names each host once. `count` and `count_per_host` MAY accompany it.
  `validate` MUST refuse any other placement field, including `host_pattern`,
  and a `hosts` entry that is not a string, such as a `hostname` object, or
  that names no Ceph host of the cluster. Bootwright writes each host name
  of the cephadm specification as the host's full name. A host list needs
  no `siteRef` on the Machine: only the stretch rules (CEPH-20 to CEPH-22)
  need a site.
- **CEPH-11** `validate` MUST refuse an `osd` service that selects devices in
  any way other than `paths` (`ceph.invalid`).
- **CEPH-12** On a bare-metal Machine, `validate` MUST refuse an OSD device
  path that is not `/dev/disk/by-id/wwn-<wwn>` of a data disk declared with
  that `wwn` on the Machine of the Ceph host that the service places, or a
  `/dev/disk/by-id/` name that ends in the declared serial number of such a
  disk, or an exact `/dev/disk/by-serial/<serial>` selector for a disk
  without a WWN. Resolve a serial selector to one whole disk by serial and
  size before use (`ceph.invalid`). A virtual Machine follows CEPH-105.
- **CEPH-105** A Ceph host MAY be an `install` Machine of a libvirt or vSphere
  provider. On such a host, `validate` MUST accept as an OSD device path only
  `/dev/sd<letter>`, the SCSI target that Bootwright gives a data disk of the
  Machine's profile that declares `media`: the root is `sda` (MACHINES-73)
  and those disks follow from `sdb` in profile order (PROVIDERS-59). It MUST
  refuse a path that names no such disk, a profile disk without `media`, an
  OSD path on a vSphere Machine and a Ceph host on a KubeVirt Machine
  (`ceph.invalid`). The size of such a disk under CEPH-90 is its `sizeGiB`.
  The disk serial derives from the context id, which `validate` never knows,
  so the target names the profile disk and the serial proves it
  (CEPH-106). A virtio disk is refused because the guest neither names it by
  its libvirt target nor reports its declared rotation. vSphere gives a data
  disk no identity that Bootwright declares before the VM exists, and a
  KubeVirt profile declares no data disk and Bootwright installs no OS there.
- **CEPH-13** `validate` MUST refuse a service document that holds a secret
  value, such as a private key, a password or a token (`ceph.invalid`).
- **CEPH-14** `validate` MUST refuse a `serviceSecrets` entry whose service is
  not declared, or whose Secret type does not hold the named part
  (`ceph.invalid`).
- **CEPH-15** `validate` MUST refuse a service of type `host`, `oauth2-proxy`,
  `smb`, `iscsi` or `cephfs-mirror` (`ceph.invalid`). Bootwright creates the
  `smb` service from `CephSMBResource` objects ([ceph-resources](ceph-resources.md)).
- **CEPH-16** `validate` MUST refuse a virtual IP of a service that lies
  outside the Networks of `publicNetworkRefs` or equals an address that
  another object declares, and an ingress service whose
  `first_virtual_router_id`, or cephadm's default, equals that of another
  ingress service on a Network that both use (`ceph.invalid`).
  A `keepalive_only` ingress and its own backend may share that backend's
  virtual IP. Count it once when reserving addresses.
- **CEPH-17** `validate` MUST refuse a `prometheus` or `alertmanager` service
  without `spec.access.monitoringRef`, and a `grafana` service without
  `spec.access.grafanaRef` (`ceph.invalid`).
- **CEPH-18** Where `access.dashboard.oidc` is declared, `validate` MUST refuse a cluster
  without a `mgmt-gateway` service that sets `enable_auth: true` (`ceph.invalid`).
- **CEPH-19** `validate` MUST refuse a `access.dashboard.oidc.serviceSpec` that holds `client_id`, `oidc_issuer_url` or a secret value: Bootwright fills them (`ceph.invalid`).

- **CEPH-81** `validate` MUST refuse a `spec.security.cephx.keyType` other than
  `aes256k` (`ceph.invalid`). Omitting it leaves the key type to the selected
  build, with no proof (CEPH-82).

- **CEPH-83** `validate` MUST refuse a `spec.auxiliaryImages` key that is not a
  cephadm auxiliary image name, and an entry that no declared service, SMB
  resource or sign-on needs (`ceph.invalid`). The names and their services are
  in the table below. Where `spec.sources.images` does not pull straight from
  the vendor registry, `validate` MUST also refuse a needed image that
  `spec.auxiliaryImages` does not declare, because cephadm would fall back to
  a vendor default that the site cannot pull. The source pulls straight from the
  vendor registry only when it declares no mirror, does not set
  `NeverContactSource`, and its canonical Registry is an external one at
  `cp.icr.io`. A `CephSMBResource` of the cluster needs `samba` and
  `samba_metrics` whatever the source ([ceph-resources](ceph-resources.md)).

| Auxiliary image | Needed by |
| --- | --- |
| `alertmanager`, `alloy`, `grafana`, `loki`, `nvmeof`, `prometheus`, `promtail` | A service of the same type |
| `haproxy`, `keepalived` | An `ingress` service; only `keepalived` where it sets `keepalive_only` |
| `nginx` | A `mgmt-gateway` service |
| `node_exporter` | A `node-exporter` service |
| `snmp_gateway` | An `snmp-gateway` service |
| `oauth2_proxy` | `access.dashboard.oidc`. It is also admitted where a `mgmt-gateway` service is declared. |
| `samba`, `samba_metrics` | A `CephSMBResource` of the cluster |

- **CEPH-84** `validate` MUST refuse a `spec.topology.hosts[].hostname` on a
  Ceph host whose Machine Bootwright installs, because the install names that
  Machine, and one that is not a full DNS name (`ceph.invalid`). Every name
  that a service placement uses, and the stretch tiebreaker, refers to the
  host by this name or by its Machine name. Two Ceph hosts MUST NOT share one
  name.

- **CEPH-85** `validate` MUST refuse a `spec.config` that holds a section other
  than `global` and `osd`, an option other than the four in the field table,
  a pair of which one member is missing, a value that is not a quoted string,
  an `osd_pool_default_size` or `osd_pool_default_min_size` other than `"2"`, an
  `osd_memory_target_autotune` other than `"false"`, and an `osd_memory_target`
  that is not canonical decimal bytes from 2147483648 through
  18446744073709551615 (`ceph.invalid`). There is no pass-through of other
  `ceph config set` options: Bootwright owns the rest of the configuration
  database.

- **CEPH-70** `validate` MUST derive each service key as `service_type` or
  `service_type.service_id`. The type is a DNS label. An id starts and
  ends with a letter or digit and may contain letters, digits, periods,
  underscores and dashes. Reject duplicate keys,
  a conflicting `service_name` and an ingress whose `spec.backend_service`
  does not name a non-ingress service on this cluster (`ceph.invalid`).
  Key `hosts` by `machineRef` and `serviceSecrets` by service key and path.
  Order within these three lists has no effect.
- **CEPH-71** `validate` MUST refuse conflicting or overlapping Secret
  destinations, an existing value at a destination, or a destination
  outside a credential field of the selected service (`ceph.invalid`).
  Validate the service type, allowed field, Secret type and part before
  materializing the value. Never substitute into identity, placement,
  networking or gateway selection.

Only the following scalar destinations are available under `/spec/`.
Bind both members of each certificate and key pair from the same Secret.
Check the pinned release's [service schema](https://github.com/ceph/ceph/blob/tentacle/src/python-common/ceph/deployment/service_spec.py)
before use. Reject any credential or destination that it cannot support.

| Service type | Fields under `/spec/` | Secret and parts |
| --- | --- | --- |
| `rgw`, `ingress`, `mgmt-gateway` | `ssl_cert` and `ssl_key` | `tlsCertificate` with `tls.crt` and `tls.key` respectively |
| `nvmeof` | `server_cert` and `server_key` or `client_cert` and `client_key` | `tlsCertificate` with `tls.crt` and `tls.key` respectively |
| `nvmeof` | `root_ca_cert` | `caBundle` with `ca.crt` |
| `ingress` | `monitor_password` or `keepalived_password` | `usernamePassword` with `password`, `token` with `token`, or a named `opaque` part |

### Single-host testing

- **CEPH-110** `spec.topology.singleHostDefaults: true` selects a test and lab
  profile of exactly one Ceph host: the bootstrap host. Where it is `true`,
  `validate` MUST refuse a cluster with any other number of hosts, with
  `spec.topology.stretch`, or whose `osd` services select fewer than two data
  disks on that host (`ceph.invalid`). Omitted or `false` keeps CEPH-1 and the
  ordinary host-domain profile. The profile offers no host redundancy and is
  not for production use.
- **CEPH-111** Where `spec.topology.singleHostDefaults` is `true`, `validate`
  MUST refuse a `CephPool` that names a placement policy or declares erasure
  coding, and a replicated pool whose `size` exceeds the data disks of the
  host (`ceph.invalid`). A replicated pool without `size` has a size of 2 and a
  `minSize` of 2: the minimum remains two, so losing either OSD stops writes.
  Placement policies and erasure coding keep their host-domain rules, which one
  host cannot meet.

### Stretch mode

- **CEPH-20** Where `spec.topology.stretch` is declared, `validate` MUST refuse a cluster
  without exactly two data sites, each a site of the `Environment` with at
  least two monitors and two Ceph hosts that an `osd` service places
  (`ceph.invalid`).
- **CEPH-21** Where `spec.topology.stretch` is declared, `validate` MUST refuse a
  tiebreaker that `spec.topology.hosts` does not name, that is not at a third site,
  that gets no monitor, or that a service other than `mon` places
  (`ceph.invalid`).
- **CEPH-22** Where `spec.topology.stretch` is declared, `validate` MUST refuse a Ceph host
  other than the tiebreaker whose Machine is not at a data site
  (`ceph.invalid`).
- **CEPH-87** Where `spec.topology.stretch` is declared, `validate` MUST refuse
  an `nfs` or `nvmeof` service (`ceph.invalid`). Neither has a stretch profile.
  [CEPH-15](#input) already refuses an `smb` service, and
  [CEPH-RESOURCES-10](ceph-resources.md) refuses their resources.
- **CEPH-88** Where `spec.topology.stretch` is declared, `validate` MUST refuse
  an `mgr`, `mds` or `rgw` service that places no host at one of the data
  sites, and one whose `count`, set without `count_per_host`, does not exceed
  its hosts at each data site (`ceph.invalid`). Then every choice that cephadm
  can make leaves a daemon at each site.
- **CEPH-89** Where `spec.topology.stretch` is declared, `validate` MUST refuse
  an `rgw` service that has more than one ingress service, and an ingress of
  an `rgw` service that places no host at one data site or whose `count`, if
  set, differs from its host count (`ceph.invalid`). A front door at one site
  is lost with that site. One ingress per site is not supported: the gateway
  units serve one ingress per gateway.
- **CEPH-90** Where `spec.topology.stretch` is declared, `validate` MUST refuse
  a cluster whose `osd` services select data disks that do not add up to the
  same declared `sizeBytes` at both data sites, or to none (`ceph.invalid`).
  The `db_devices` and `wal_devices` disks are not counted. Stretch mode
  needs equal CRUSH weight at both sites, and Bootwright never reweights an OSD.
- **CEPH-23** When Bootwright first builds a stretched cluster, it MUST
  enable stretch mode with `ceph mon enable_stretch_mode` only after it placed
  each Ceph host under a `datacenter` bucket of its site, set each monitor's
  location, created the vendor's stretch CRUSH rule and set the connectivity
  election strategy.
- **CEPH-24** Bootwright MUST NOT run `ceph mon disable_stretch_mode`.

### Build

- **CEPH-72** After a manager restart or failover, Bootwright MUST configure
  and verify that cephadm reaches every managed Ceph host with the cluster
  credentials, the native SSH configuration and OpenSSH, and MUST NOT
  require a Bootwright executable or a controller route for it. Bootwright
  MUST verify the configuration and the read-only files on every eligible
  manager. An eligible manager is a Ceph host that the placement of the `mgr`
  service selects.
- **CEPH-76** `validate` MUST refuse a `spec.access.ssh.keyPairRef` Secret
  whose key resolves to any host lifecycle key, even under another Secret
  name (`ceph.invalid`).
- **CEPH-77** Bootwright MUST give cephadm only pinned host keys, and MUST
  refuse a destination that the pinned SSH configuration does not name.
- **CEPH-91** The SSH configuration that Bootwright sets with
  `ceph cephadm set-ssh-config` MUST carry the `Ciphers`, `MACs` and
  `KexAlgorithms` of the crypto policy that the selected Ceph image reports
  on the manager host, and as `HostKeyAlgorithms` that policy's
  `HostKeyAlgorithms`, or its `PubkeyAcceptedAlgorithms` when the first is
  absent. Each list MUST keep only the policy's names, in policy order,
  that the image's AsyncSSH reports it implements, and MUST record the
  names it leaves out in the host evidence. A list the image cannot
  report stays at AsyncSSH's default. A list that keeps no name refuses
  with `tunnel-algorithms-excluded`. The OpenSSH hop under it MUST pin only
  the algorithms of each pinned host key that the policy's list admits,
  and refuse with `tunnel-host-key-excluded` when none remains. Bootwright
  MUST prove the stored configuration by reading it back with
  `ceph cephadm get-ssh-config` on every eligible manager. Where `fips` is
  `true`, Bootwright MUST refuse with `fips-policy`, before it writes the
  tunnel, a manager policy that does not state each of these four as an
  explicit list, a list the image cannot report, and a list that keeps no
  name.
- **CEPH-92** Bootwright MUST refuse a cluster key whose type that policy's
  `PubkeyAcceptedAlgorithms` excludes, and where `fips` is `true` an
  Ed25519 cluster key, with `tunnel-identity-excluded` before it writes the
  tunnel.
- **CEPH-94** An installed cluster whose cephadm SSH configuration predates
  CEPH-91 MUST observe as a pending change, and `bootwright plan` MUST
  plan an update of its `CephCluster` that names the policy names the
  image's AsyncSSH lacks, when the manager's runtime profile already lists
  them. This holds for exactly three earlier shapes: a host runtime profile
  without the image's AsyncSSH algorithms, a cluster without a recorded
  narrowing, and a stored configuration equal to the earlier build's file
  while no narrowing is recorded. Any other stored configuration, and any
  narrowing record that does not match the published tunnel bundle, still
  refuses. The update MUST re-run the read-only image probes on each host
  and add the algorithms to its profile only when the probes reproduce
  every fact the profile holds. It MUST then record the narrowing's
  intent, set the narrowed file with `ceph cephadm set-ssh-config`, read it
  back, and record the narrowing last. It MUST NOT change the tunnel
  bundle, its mount, a daemon, a host or any data, and an interrupted
  update MUST resume at the next `bootwright apply`.

cephadm opens its sessions with AsyncSSH, which reads only its own SSH
configuration and never the host's crypto-policies include. Without these
directives a FIPS cluster negotiates AsyncSSH's defaults, which include
Curve25519 and ChaCha20. The same policy already governs the OpenSSH hop,
so both layers of a session narrow alike. A host policy can name an
algorithm that the image's AsyncSSH lacks, such as a newer hybrid key
exchange, so Bootwright never hands AsyncSSH a name it does not implement.
The manager reads cephadm's configuration from the monitors' key store,
never from the tunnel mount, so the narrowing needs no manager redeploy.
When `set-ssh-config` cannot reach a held host with the new file, cephadm
keeps the file it held and the update fails without a change.

- **CEPH-25** Bootwright MUST generate the FSID of a cluster and record it
  before the first remote effect of that cluster.
- **CEPH-26** If a Ceph host holds a daemon or a data folder of another FSID
  before the bootstrap, Bootwright MUST report the cluster as `foreign`
  (`safety.foreign`) and MUST NOT clean the Ceph host.
- **CEPH-27** Bootwright MUST prepare the Ceph hosts of a cluster in
  parallel.
- **CEPH-28** If a Ceph host fails `cephadm check-host`, Bootwright MUST NOT
  start the bootstrap.
- **CEPH-29** Bootwright MUST install `cephadm` and `ceph-common` from
  `spec.sources.packageRepository.url`, at the `to.hostPackageVersion` of the last `done`
  `ceph-upgrade` hop verified for this FSID, otherwise at
  `spec.release.hostPackageVersion`. An unfinished [upgrade](../gitops/versions.md)
  owns the affected hosts until its package state is resolved. Never
  downgrade them during installation checks.
- **CEPH-79** When an `osd` service with `spec.encrypted: true` is placed on a
  Ceph host, Bootwright MUST install `cryptsetup` on that host with the same
  frozen package transaction as `cephadm` (CEPH-29), from the same sources. It
  MUST NOT refuse the host for a missing `cryptsetup` before that installation
  and MUST NOT ask the operator to install it. A host with no encrypted OSD
  gets no `cryptsetup` from Bootwright.
- **CEPH-30** Bootwright MUST run `cephadm bootstrap` on the bootstrap Machine
  with the recorded FSID, `spec.release.daemonImage`, and as monitor address the Machine's
  address in a public Network.
- **CEPH-31** Bootwright MUST bootstrap with `--skip-monitoring-stack`, so
  that only the services of `spec.orchestration.services` run.
- **CEPH-112** Where `spec.topology.singleHostDefaults` is `true`, Bootwright
  MUST send `singleHostDefaults: true` in the cluster request, and nowhere
  else absent it: a cluster that does not declare it carries no such key. The
  bootstrap then passes `--single-host-defaults`, and Bootwright MUST NOT
  record the cluster step `done` before it proves in the monitors'
  configuration database `global/osd_crush_chooseleaf_type=0`,
  `global/osd_pool_default_size=2`, `global/osd_pool_default_min_size=2` and
  `mgr/mgr_standby_modules=false`. The worker MUST refuse the request with
  more or fewer than one host, with a stretch declaration or with fewer than
  two OSD data disks.
- **CEPH-32** Bootwright MUST write the owner mark into the cluster before any
  other step of that cluster acts.
- **CEPH-104** The cluster journal on a Ceph host is the directory named by the
  FSID that holds the cluster owner record. When that directory also holds a
  host owner record (`owner.json`), as a journal of an earlier or mixed layout
  does, Bootwright MUST refuse both reading and writing the cluster owner
  record with the reason `ownership`. It MUST NOT treat the cluster as
  unowned and MUST change nothing in that directory. The host journals keep
  `owner.json` in their own directories and are not affected.
- **CEPH-33** Bootwright MUST add each Ceph host with `ceph orch host add`,
  under the host name that its system reports, with its public address and
  its declared labels. The host name is `spec.topology.hosts[].hostname` of a
  `provided` Ceph host that declares one, else the Machine's name in the
  machines domain of the Environment. Bootwright MUST refuse the host
  (`hostname-mismatch`) before it adds it when its system reports another
  name.
- **CEPH-34** Bootwright MUST set only the cephadm labels that `spec.topology.hosts`
  declares.
- **CEPH-35** Bootwright MUST apply the services with `ceph orch apply -i -`.
  Defer `rgw` services and their ingress to the [gateway activation
  steps](ceph-resources.md#object-gateways). The core cluster step and
  upgrade hops do not wait for these new daemons. Existing gateways remain
  subject to the [live upgrade checks](../gitops/versions.md).
- **CEPH-36** Bootwright MUST give every secret value to a `cephadm` or
  `ceph` command only as [SECRETS-3](../trust/secrets.md) states.
- **CEPH-37** Before it creates an OSD, and before it runs
  `cephadm rm-cluster --zap-osds` on a Ceph host, Bootwright MUST record an
  intent that names the Machine and each disk that the effect touches
  ([safety](../lifecycle/safety.md)).
- **CEPH-38** Before those effects, Bootwright MUST prove the identity of the
  Machine and of each disk (`SAFETY-6`).
- **CEPH-106** For a Ceph host on a libvirt Machine, the host request MUST
  carry each `media` data disk of the profile by its target path, the serial
  that the domain gives it (PROVIDERS-59), its size in bytes and its
  rotation, where `hdd` rotates. Before it records the device identities,
  the host MUST prove that the path resolves to one whole disk that reports
  that serial, size and rotation and the QEMU SCSI identity
  `QEMU_QEMU_HARDDISK_<serial>`, and cephadm MUST receive
  `/dev/disk/by-id/scsi-0QEMU_QEMU_HARDDISK_<serial>`, never the kernel name.
  A path that resolves to another disk refuses (`device-identity`). This
  proves the guest disk that the provider declared, never hardware: the
  request MUST NOT mark the host physical, and no BMC inventory,
  BareMetalHost or hardware UUID stands in for the proof (DEC-32,
  PROVIDERS-11).
- **CEPH-107** Before it prepares a Ceph host on a virtual Machine, Bootwright
  MUST prove that the Machine's allocation is `done` under the current
  allocation request with the provider's receipt of that VM, the libvirt
  domain or the vSphere VM, and that its install is `done` with the host key
  that the controller trusts. A host without those records or receipts, or
  whose allocation request moved, MUST NOT be prepared.
- **CEPH-39** If a declared OSD disk holds partitions, a file system or LVM
  data that is not of the recorded FSID, Bootwright MUST block the cluster
  (`ceph.disk-not-empty`) and MUST NOT clear the disk.
- **CEPH-40** Bootwright MUST record a cluster step `done` only when the
  health is `HEALTH_OK` or names nothing that the step created, every
  declared Ceph host is online, and every declared OSD is `up` and `in`.
- **CEPH-82** Where `spec.security.cephx.keyType` is declared, Bootwright MUST
  send it in the cluster request. Before it records the cluster step `done`,
  and before it publishes a client key that it generated, Bootwright MUST prove
  that each CephX key is of that type: for `aes256k`, type 2 with a 32-byte
  secret. A key that does not prove it MUST fail the step with the reason
  `cephx-policy`, keep the cluster owned and disclose no key material.
  Bootwright MUST NOT change the cipher policy of the monitors to make a key
  prove. Without a declared type, no key-type proof runs. FIPS mode implies no
  key type.
- **CEPH-86** Bootwright MUST write the options of `spec.config` into the
  initial configuration of the bootstrap, so that the monitors assimilate them
  before any OSD exists. It MUST NOT record the cluster step `done` before it
  proves each option against the monitors' configuration database, in its own
  section and with no mask, and the memory target against the value that each
  running OSD reports. A difference fails the step with the reason
  `config-drift`. The pool defaults affect only pools created afterwards; they
  do not resize a declared `CephPool`. The memory target is a best-effort OSD
  target, neither a process limit nor a sizing of the host.
- **CEPH-78** When a read-only observation of the cluster finds a check of
  CEPH-40 unmet, Bootwright MUST NOT record the cluster step `done` and MUST
  report each unmet check as a note. A health check that names a pool or a
  file system is `ceph.unhealthy`. Every other unmet check is `ceph.unready`.

### Interrupted bootstrap

- **CEPH-73** When the build of a cluster ends without an outcome after the
  bootstrap request was sent, and no owner mark exists yet, the FSID recorded
  under CEPH-25 and the recorded bootstrap request are the ownership proof
  ([safety](../lifecycle/safety.md), SAFETY-45, SAFETY-46). If the cluster
  answers with that FSID, or every Ceph host that answers holds only daemons
  and data folders of that FSID, Bootwright MUST resume the build under that
  FSID and request, MUST write the owner mark before any other step acts
  (CEPH-32) and MUST NOT report the cluster as `foreign` (`safety.foreign`)
  for the missing mark alone.
- **CEPH-74** If the cluster that answers carries an owner mark of another
  context or another FSID, SAFETY-2 and CEPH-26 apply. If an interrupted
  bootstrap cannot be resumed under CEPH-73, Bootwright MUST block the cluster
  (`safety.unknown-state`), MUST NOT start a second bootstrap under a new
  FSID, and MUST name `destroy --kind CephCluster --name <cluster>` as the
  way out, with the `data-loss` effect of CEPH-65.
- **CEPH-75** After verified loss of a cluster, Bootwright MUST rebuild it
  under a new FSID (CEPH-25). [Planning](../lifecycle/plan.md) re-evaluates
  resources, upgrade hops and dependent add-ons against that identity.
  Recreating declarations does not restore data: observe surviving peers and
  consumers before reconnecting them.

### Registry, licence and Call Home

- **CEPH-41** Bootwright MUST resolve daemon and auxiliary images relative to
  `spec.sources.images`. Use only the selected Registry's pull credential.
  A mirror change MUST preserve the canonical repository, digest and FSID.
  Refuse unverified images and undeclared aliases before any upgrade.
- **CEPH-42** Bootwright MUST install the selected Registry's trust bundle on
  each host before its first pull. Scope custom trust to that registry.
- **CEPH-43** The current distribution, IBM Storage Ceph, requires the operator
  to accept its licence. Bootwright MUST refuse to build any Ceph request
  unless `spec.vendor.license.accept` is `true`. Where it is `true`,
  Bootwright MUST accept the licence the vendor's documented way on each Ceph
  host before the bootstrap, and MUST NOT accept it otherwise.
- **CEPH-44** While `spec.vendor.callHome` is `disabled`, Bootwright MUST bootstrap
  with Call Home off and MUST NOT turn it on.
- **CEPH-45** Where `spec.networking.egressProfileRef` is declared, Bootwright MUST send
  the package fetches, the image pulls and Call Home through that Proxy,
  except to the names and CIDRs of the selected profile’s `spec.noProxy`.

### Logins and sign-on

- **CEPH-46** Bootwright MUST set the dashboard password from
  `spec.access.dashboard.adminRef` right after the bootstrap, before it
  applies any service.
- **CEPH-47** Bootwright MUST set the Prometheus and Alertmanager logins from
  `spec.access.monitoringRef` before it applies a `mgmt-gateway` service.
- **CEPH-48** Bootwright MUST fill `spec.access.grafanaRef` into the
  `initial_admin_password` of the `grafana` document.
- **CEPH-49** When a new version of the Secret of `spec.access.dashboard.adminRef`,
  `spec.access.monitoringRef` or `spec.access.grafanaRef` exists, or
  `adminRef` or `monitoringRef` names another Secret, the next
  `apply` MUST plan an update of the CephCluster that changes the running
  login in place with the vendor's own path: `ceph dashboard
  ac-user-set-password` with the value on standard input for the dashboard;
  `ceph orch prometheus set-credentials -i -` and `ceph orch alertmanager
  set-credentials -i -` for the monitoring login; and for Grafana the
  password change of each Grafana daemon through its HTTP API, the stored
  `initial_admin_password` of the `grafana` document and `ceph dashboard
  set-grafana-api-password`. Bootwright MUST prove each change by a login or
  the vendor's read-back before it records the new version, and MUST resume
  an interrupted change from the guard it recorded before the first change.
  An unchanged version plans no update.
- **CEPH-80** When Bootwright verifies a cluster, it MUST record the access
  facts of [state](../lifecycle/state.md#access-facts): the dashboard URL
  with the SHA-256 of the leaf certificate that the proof read and whether
  the dashboard answered, each monitor with its address and host, the
  `cluster exec` prefix that runs `ceph` as the administrator on the
  bootstrap Machine with the configuration and keyring that Bootwright keeps
  there, and, where a `mgmt-gateway` service is declared, its URL and leaf
  fingerprint. When it verifies a `CephObjectGateway` it MUST record the
  gateway endpoint with the fingerprint that the proof read. When it
  verifies a `CephNFSExport` it MUST record the endpoint of its service:
  the ingress virtual IP and port, else the service virtual IP, else each
  placement host, at the service port (default 2049). Each fact names the
  Secret of its login, and no fact holds a secret value.
- **CEPH-93** Bootwright MUST take the platform packages (BaseOS and
  AppStream) of an installed Ceph host from its `MachineInstallProfile`, and
  never from a Satellite alone. Where the profile's Entitlement declares a
  Satellite, the source is the content of that Satellite that the host's
  registration selects. Otherwise the source is the profile's
  `spec.customizations.repositories.configure[]` entries whose `baseURL` ends
  in `/BaseOS` or `/baseos/os`, and in `/AppStream` or `/appstream/os`
  (compared without case), exactly one of each. Bootwright reads those
  repositories itself over HTTPS with the host's trust store, verifies every
  package by the declared platform signers, and reaches each repository
  directly when the cluster's EgressProfile bypasses its host, otherwise
  through the route that the Ceph package repository takes. A
  host registered only to Red Hat's hosted service with no such entries has
  no platform source: Bootwright does not register a Ceph host directly to
  the Red Hat CDN ([DEC-132](../decisions.md), B64). `validate` MUST refuse an installed Ceph host whose
  profile gives neither source (`ceph.invalid`), and the build MUST refuse a
  repository that the EgressProfile would proxy when the cluster has no
  package proxy route. A `provided` host takes the source of the one profile
  that the installed hosts share.
- **CEPH-50** Where `access.dashboard.oidc` is declared, Bootwright MUST deploy an
  `oauth2-proxy` service on the Ceph hosts of the `mgmt-gateway` service,
  with the issuer and the CA bundle of the `OIDCProvider` and the members of
  `access.dashboard.oidc.serviceSpec` as they are written.
- **CEPH-51** Bootwright MUST run `ceph dashboard sso enable oauth2` only
  after the `oauth2-proxy` and `mgmt-gateway` services are ready.
- **CEPH-97** While `spec.access.dashboard.oidc.suspended` is `true`, `apply`
  MUST suspend the sign-on of the cluster without contacting the identity
  provider and without lending a sign-on Secret. Before any change it MUST
  read, on the bootstrap Machine, the configuration time of each
  `mgmt-gateway`, `grafana`, `prometheus` and `alertmanager` daemon and record
  that baseline; a repeat after an interruption MUST reuse it. It MUST then
  run `ceph orch rm oauth2-proxy` only for the proxy that this cluster's
  sign-on applied, and wait until cephadm lists no `oauth2-proxy` service or
  daemon, the manager option `mgr/dashboard/sso_oauth2` reads false (running
  `ceph dashboard sso disable` once if cephadm left it on), each dependent
  daemon was configured after its baseline time, and the dashboard's local
  sign-in answers through
  the management gateway with the login of `spec.access.dashboard.adminRef`.
  A wait that ends MUST fail the step and name what it waited for
  (`sign-on-suspend-unproved`). A first build with `suspended: true` builds
  the sign-on and suspends it in the same step.
- **CEPH-98** When `suspended` is `false` or absent again for a suspended
  sign-on, `apply` MUST resume it: every `oauth2-proxy` host reads the
  issuer's discovery document before any change, and while the identity
  provider does not answer the step fails (`sign-on-provider-unreachable`)
  and the sign-on stays suspended. Then Bootwright MUST apply the same sign-on
  again under CEPH-50 and CEPH-51, lending the client and cookie secrets only
  as CEPH-36 states, and MUST record it active only after its readiness proof.
- **CEPH-99** While the sign-on is suspended, an observation of the cluster
  MUST read, without contacting the identity provider, that no
  `oauth2-proxy` service or daemon came back and that the dashboard's single
  sign-on is off, and MUST report the cluster with a note that names the
  suspension. If either came back, the next `apply` MUST plan an update that
  suspends the sign-on again.

Who may sign in is decided at the identity provider: restrict the client
there. Bootwright leaves no vendor default login in place. Rotating a login
means `secret generate --renew` or `secret set`, then `apply` ([secrets](../trust/secrets.md)).
A login Secret that only its CephCluster consumes needs no service review:
the cluster's update step is the vendor transition (SECRETS-62). A login
Secret that another object also consumes stays under SECRETS-62.

### Listener sources

The dashboard and the monitoring stack listen on every host that runs them,
and cephadm opens their ports in firewalld for every source. While the
dashboard's sign-on is OAuth2 the dashboard accepts an unsigned token
([forged dashboard token](../../.agents/knowledge/ceph-forged-dashboard-token.md)),
so a client that reaches a manager's port directly can sign in as the
administrator. `spec.access.allowedSources` narrows who reaches them.

| Listener | Hosts | Ports |
| --- | --- | --- |
| Dashboard | the `mgr` hosts | TCP 8443 |
| Prometheus manager module | the `mgr` hosts | TCP 9283 |
| `prometheus` | its hosts | TCP `spec.port`, else 9095 |
| `alertmanager` | its hosts | TCP `spec.port`, else 9093; TCP and UDP 9094 |
| `grafana` | its hosts | TCP `spec.port`, else 3000 |
| `mgmt-gateway`, front | its hosts | TCP `spec.port`, else 443 |
| `mgmt-gateway`, internal | its hosts | TCP `spec.internal_port`, else 29443 |

Two source sets apply. The client set holds the entries of
`spec.access.allowedSources`, every address that a Ceph host's Machine
declares, and the controller's addresses. The internal set holds the Ceph
hosts' addresses, the controller's addresses and the virtual IP of the
`mgmt-gateway` and of its ingress. With a `mgmt-gateway` service, its front
port takes the client set and every other listener the internal set, so a
client reaches the dashboard and the monitoring stack only through the
gateway. Without one, every listener takes the client set.

- **CEPH-100** Where `spec.access.allowedSources` is declared, `validate`
  MUST refuse an entry that is neither a CIDR with a nonzero prefix length
  nor a Machine that declares an address, and an installed Ceph host that
  runs a listener of the table whose installation profile does not enable
  the firewall (`ceph.invalid`).
- **CEPH-101** Where `spec.access.allowedSources` is declared, Bootwright MUST,
  on each Ceph host that runs a listener of the table, make firewalld reject
  each listener's ports from every source outside its source set, in every
  zone, permanently and at runtime. Per source set it MUST use one firewall
  service with those ports, one IP set per address family with those
  sources, and one rich rule per zone and family that rejects the service
  from sources outside the set; each service and IP set carries the
  cluster's owner mark in its description. It MUST read them back, MUST NOT
  accept any traffic itself and MUST NOT change another firewall service, IP
  set, zone entry or rule. The SSH rule stays as the installer wrote it.
- **CEPH-102** On a Ceph host that CEPH-101 names, the host step MUST refuse
  before any change of that host's firewall when firewalld does not run
  (`listener-firewall`), and MUST NOT start firewalld. It MUST also refuse a
  service or IP set of the same name without the owner mark.
- **CEPH-103** Bootwright MUST record, per Ceph host, a receipt of the
  narrowing that it proved. When the declared narrowing of a host differs
  from its receipt, including on a cluster recorded before this field
  existed, or a read-only observation finds a rule, service or IP set of
  CEPH-101 missing or different, the next `apply` MUST plan an update of
  the CephCluster that narrows, or widens, only the hosts concerned, and
  MUST NOT refuse it. A host without a narrowing and without a receipt
  plans nothing. The removal of the cluster MUST remove, on each Ceph host
  and before `cephadm rm-cluster`, every rule, IP set and service of
  CEPH-101 that carries its owner mark, through `firewall-offline-cmd`
  while firewalld does not run.

Without `spec.access.allowedSources`, Bootwright writes no listener rule: the
listeners stay reachable from every source that the host firewall and
cephadm's own openings admit, as before this field existed. Declare it with
`access.dashboard.oidc`. The rules only narrow; what cephadm opens stays
cephadm's.

### Changes after the build

- **CEPH-52** When the declaration of a built cluster changes in a way that
  no rule of this file applies in place, `apply` MUST block the cluster
  before any remote effect and MUST name the field that changed, with
  `ceph.change-unsupported`. A new or removed Ceph host, a changed cephadm
  label, a changed service document and a change of an applied sign-on are
  such changes until Bootwright applies them in place (B50). The order of
  hosts, labels, services and service secrets has no effect, and neither
  has the `enable_auth` of the `mgmt-gateway` document, which only a sign-on
  addition changes (CEPH-95).
- **CEPH-96** Bootwright MUST record, with each observation of a built
  cluster, a digest of each group of fields that the
  [field table](#cephcluster) marks `immutable` beyond its identity:
  sources, auxiliary images, egress profile, SSH access, `grafanaRef`, hosts
  with their labels, services, service secrets and the sign-on. CEPH-52
  compares the declaration with these digests. A record without them, such
  as a cluster built by an earlier build, takes the declaration it is
  observed with as its baseline at its next `apply`, with no effect on the
  cluster and no acceptance; a change made before that baseline is not
  detected.
- **CEPH-55** When the declaration no longer names a service that Bootwright
  applied, a Ceph host or an OSD device, `apply` MUST report it
  (`apply.undeclared-owned`) and MUST NOT remove it.
- **CEPH-95** When `spec.access.dashboard.oidc` is added to a built cluster and
  nothing else of the cluster's request changed but the `enable_auth` of the
  `mgmt-gateway` document, the next `apply` MUST plan an update of the
  CephCluster. The update MUST apply the `mgmt-gateway` service again, then
  deploy the sign-on under CEPH-50 and CEPH-51, and MUST NOT change another
  service, a Ceph host or a dependent object. Bootwright MUST record the
  sign-on only after its readiness proof, and MUST resume an interrupted
  addition by applying the same sign-on again. A declared sign-on lists
  `oauth2-proxy` as a delegated service on every Ceph host in each request
  that carries the cluster; a request without a sign-on lists nothing for it,
  so an installed cluster without a sign-on keeps its requests. A request of
  the cluster's other services or of a dependent object that was frozen
  before the addition and differs only by that listing MUST read as current,
  without an effect.

### Owned parts that the declaration no longer names

- **CEPH-56** `destroy --undeclared --kind CephCluster --name <cluster>` MUST
  remove with `ceph orch rm` each service that Bootwright applied and that
  `spec.orchestration.services` no longer names, except an `osd` service. Block removal
  while any dependent still uses the service. A gateway's own removal
  accounts for its recorded ingress and RGW services first.
  See DEC-98.
- **CEPH-57** That command MUST also select each Ceph host that `spec.topology.hosts`
  no longer names, and each OSD on a remaining Ceph host whose device no
  `osd` service names.
  See DEC-98.
- **CEPH-58** Bootwright MUST remove such an OSD with
  `ceph orch osd rm --replace` only after `ceph osd safe-to-destroy` passes
  for it.
  See DEC-98.

A failed disk has two paths. Use `destroy --undeclared` when the declaration
moves the `osd` service from the old device to another declared disk of the
Machine: `destroy --undeclared` removes the old OSD, and the next `apply`
creates the new one. Use [member replacement](../lifecycle/maintenance.md)
(`maintenance replace disk`) when one attended procedure must change the serial
number of one disk and keep its persistent device mapping, the root device and
every other device.

### A Ceph host leaving

A host leaves before its Machine is destroyed or, after removal from
`spec.topology.hosts`, during `destroy --undeclared --kind CephCluster --name <cluster>`.
[Destroy](../lifecycle/destroy.md) drains a reachable host first.

- **CEPH-59** If `ceph orch host ok-to-stop` does not pass for a reachable
  Ceph host, `destroy` MUST refuse before any change (`destroy.leave-unsafe`,
  [destroy](../lifecycle/destroy.md)).
- **CEPH-60** `destroy` MUST refuse a leave that would remove the tiebreaker
  or leave the cluster with fewer than three Ceph hosts
  (`destroy.leave-unsafe`).
- **CEPH-61** When a Ceph host leaves because `spec.topology.hosts` no longer names
  it, Bootwright MUST NOT remove its Machine.
  See DEC-98.
- **CEPH-62** Bootwright MUST run `ceph orch host rm` only after
  `ceph osd safe-to-destroy` passes for each OSD of the drained Ceph host.
- **CEPH-63** If `ceph osd safe-to-destroy` does not pass within the time of
  the leave step, Bootwright MUST fail the step (`apply.step-failed`) and
  MUST NOT run `ceph orch host rm` or remove the Machine.
- **CEPH-64** Bootwright MUST refuse an offline leave (`destroy.leave-unsafe`)
  unless the identified host is proved lost and fenced under [destroy](../lifecycle/destroy.md),
  the vendor safety checks pass and the operator accepts the `data-loss`
  effect. A timeout or a failed drain cannot authorize `--offline --force`.

### Removal

- **CEPH-65** Bootwright MUST list the removal of a Ceph cluster as one
  `data-loss` effect that names the cluster, its FSID, its Ceph hosts and
  each OSD disk by Machine and serial number or WWN.
- **CEPH-66** While the cluster answers, Bootwright MUST disable the cephadm
  module before it removes anything on a Ceph host.
- **CEPH-67** Bootwright MUST remove the cluster on every Ceph host with
  `cephadm rm-cluster --force --zap-osds --fsid <fsid>`, with the recorded
  FSID.
- **CEPH-68** If a Ceph host does not answer during the removal, Bootwright
  MUST record the removal step `unknown` and MUST keep the cluster's record.

The purge zaps every OSD disk of the cluster, whatever that disk's
`onRemoval`; the root disk and every other disk follow `onRemoval` when their
Machine is destroyed ([machines](machines.md)). The Machines stay, and the
Ceph resources and add-on runs that target the cluster go with it. An add-on
run that binds the cluster as an input is a dependent ([destroy](../lifecycle/destroy.md)).

- **CEPH-108** `destroy` MUST remove a cluster whose Ceph hosts are virtual
  Machines as CEPH-65 to CEPH-68 state, while the VMs run and before it
  removes any of those Machines. The removal of each Machine then deletes
  its VM with every OSD disk ([machines](machines.md)).

### Sensitive effects

- **CEPH-69** Bootwright MUST list each effect of this table as a sensitive
  effect of its class, naming the identities of the last column.

| Effect | Class | Names |
| --- | --- | --- |
| An OSD created on a disk that holds no OSD of this cluster | `data-loss` | The Machine and the disk's serial number or WWN. |
| An OSD removed with `ceph orch osd rm --replace` | `data-loss` | The Ceph host, the OSD id and the disk's serial number or WWN. |
| A Ceph host removed as offline | `data-loss` | The Ceph host and its OSDs. |
| The removal of the cluster | `data-loss` | What CEPH-65 names. |
| Taking back a marked cluster that has no record | `trust` | The cluster and its FSID. |

[safety](../lifecycle/safety.md) defines the classes.

## Scenarios

### CEPH-S1 First build of a stretched cluster

Proves: CEPH-23, CEPH-25, CEPH-27, CEPH-30, CEPH-32, CEPH-40.

- Given `ceph-stretch` as declared above, and its seven Machines `done`
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright records a new FSID and prepares the seven Ceph hosts in
  parallel
- And it bootstraps on `ceph-dc1-01`, writes the owner mark, adds the Ceph
  hosts, applies the core services and enables stretch mode
- And it records the cluster `done` when the health is `HEALTH_OK`

### CEPH-S2 A Ceph host that holds another cluster

Proves: CEPH-26.

- Given `ceph-dc2-03` holds `/var/lib/ceph/<fsid>` of another FSID
- When the operator runs `bootwright apply`
- Then `ceph-stretch` is blocked with `safety.foreign`, and nothing on
  `ceph-dc2-03` changes

### CEPH-S3 A Ceph host leaves and its Machine stays

Proves: CEPH-59, CEPH-62, CEPH-57, CEPH-61.

- Given a person removed `ceph-dc1-03` from `spec.topology.hosts` and its `osd`
  service from `spec.orchestration.services` of `ceph-stretch`
- When the operator runs `bootwright destroy --undeclared --kind CephCluster --name ceph-stretch`
- Then Bootwright checks `ok-to-stop`, drains the Ceph host and removes it
  after `safe-to-destroy` passes for its OSDs
- And the Machine `ceph-dc1-03` stays installed

### CEPH-S4 The tiebreaker cannot leave

Proves: CEPH-60.

- When the operator runs `bootwright destroy --kind Machine --name ceph-dc3-arbiter`
- Then the command is refused with `destroy.leave-unsafe` before any change

### CEPH-S5 Removing the cluster with a Ceph host down

Proves: CEPH-65, CEPH-67, CEPH-68.

- Given every host has been verified and no add-on run binds `ceph-stretch`
- When the operator runs `bootwright destroy --kind CephCluster --name ceph-stretch`
  and types the acceptance id, which covers each OSD disk of the cluster
- And `ceph-dc2-02` stops answering after the six other hosts were purged
- Then Bootwright records the removal `unknown` and keeps the evidence for the next
  observation. A timeout alone does not prove loss.

### CEPH-S6 A host stops answering before a leave

Proves: CEPH-64.

- Given a Ceph host that times out with no independent proof of loss
- When the operator requests its removal
- Then Bootwright refuses with `destroy.leave-unsafe` and keeps the host

### CEPH-S7 A service is referenced by its native key

Proves: CEPH-14, CEPH-70, CEPH-71.

- Given the entry `ingress.rgw.default` selects `rgw.default` and takes
  a serving certificate from a Secret
- When the operator reorders `services` and previews the plan
- Then no service changes
- When a service is renamed without updating its references, two services
  resolve to the same key or a Secret targets `/spec/backend_service`
- Then validation refuses the cluster before any credential is read

### CEPH-S8 Operate without the controller

Proves: CEPH-72, CEPH-77.

- Given a running cluster with two eligible managers and the controller disconnected
- When the active manager fails over to the other one
- Then the new manager reaches every Ceph host with the cluster credentials and OpenSSH
- And Bootwright has verified the configuration and read-only files on both managers
- And a destination that the pinned SSH configuration does not name fails closed
- And the manager needs neither the controller keyring nor a custom SSH program

### CEPH-S9 A declared OSD disk holds other data

Proves: CEPH-37, CEPH-38, CEPH-39.

- Given a declared OSD disk of `ceph-dc2-03` holds an LVM volume that is not of the recorded FSID
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright records an intent that names the Machine and the disk, and proves the identity of both
- And it blocks the cluster with `ceph.disk-not-empty` and does not clear the disk

### CEPH-S10 An OSD that is not safe to destroy

Proves: CEPH-58, CEPH-62, CEPH-63.

- Given an OSD of a remaining Ceph host that no `osd` service names, and `ceph osd safe-to-destroy` does not pass for it
- When the operator runs `bootwright destroy --undeclared --kind CephCluster --name ceph-stretch`
- Then Bootwright does not run `ceph orch osd rm --replace` for that OSD
- Given a leaving Ceph host whose `ceph osd safe-to-destroy` does not pass within the time of the leave step
- When the operator repeats the command
- Then the step fails with `apply.step-failed`, and Bootwright runs no `ceph orch host rm` and does not remove the Machine

### CEPH-S11 The bootstrap is interrupted before the owner mark

Proves: CEPH-25, CEPH-32, CEPH-73, CEPH-74.

- Given the controller stopped after `cephadm bootstrap` created the cluster, with its FSID and request recorded and no owner mark
- When the operator runs `bootwright apply` again
- Then the cluster is not `foreign`, and Bootwright resumes under the recorded FSID
- And it writes the owner mark before any other step of the cluster acts
- Given instead that the cluster carries an owner mark of another context
- Then Bootwright reports `safety.foreign` and changes nothing on the cluster
- Given instead that no Ceph host answers with the recorded FSID and the bootstrap cannot resume
- Then Bootwright blocks the cluster with `safety.unknown-state` and starts no second bootstrap

### CEPH-S12 An encrypted OSD on a host without cryptsetup

Proves: CEPH-79.

- Given a Ceph host whose root disk is not encrypted, so the OS lacks `cryptsetup`, and an `osd` service with `spec.encrypted: true` placed on it
- When the operator runs `bootwright apply`
- Then the package step of the host installs `cryptsetup` from the same sources as `cephadm`, and the OSD is created encrypted
- Given instead a host that no encrypted OSD is placed on
- Then Bootwright installs no `cryptsetup` on it

### CEPH-S13 A service places hosts in a form that cephadm accepts but Bootwright does not

Proves: CEPH-4, CEPH-5, CEPH-10, CEPH-15.

- Given a cluster none of whose Machines declares a `siteRef`, and a service that places `hosts` by their full names
- When the operator runs `bootwright validate` and `bootwright apply`
- Then both accept the service, and the cephadm specification lists the same host names
- Given instead that a service places `host_pattern`, `hosts` as `hostname` objects, no placement, or a host that is no Ceph host of the cluster
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and the field path, and nothing runs on a Ceph host
- Given instead a service of type `smb`, `iscsi` or `cephfs-mirror`
- Then `bootwright validate` refuses it with `ceph.invalid`
- Given instead that a Ceph host's install address lies outside every network of `publicNetworkRefs`, although another address of it lies inside
- Then `bootwright validate` refuses the host with `ceph.invalid`

### CEPH-S14 A renewed login

Proves: CEPH-49.

- Given `ceph-stretch` is `done` and the operator ran
  `bootwright secret generate --name ceph-stretch-dashboard-admin --renew`
- When the operator runs `bootwright apply`
- Then the plan shows an update of `CephCluster/ceph-stretch` and asks for no
  service review
- And Bootwright sets the new dashboard password with `ceph dashboard
  ac-user-set-password`, proves it against the dashboard's account and
  records the new version
- Given instead that the controller stopped after the password changed
- When the operator runs `bootwright apply` again
- Then Bootwright resumes the same change from its recorded guard and sets
  nothing twice
- Given instead that no login Secret has a new version
- Then the plan shows `CephCluster/ceph-stretch` unchanged

### CEPH-S15 A declared CephX key type

Proves: CEPH-81, CEPH-82.

- Given `spec.security.cephx.keyType: aes256k`
- When the operator runs `bootwright apply`
- Then the cluster request carries the key type, and Bootwright records the
  cluster `done` only after every native auth key proves type 2 with a 32-byte secret
- Given instead that a key of another type exists
- Then the cluster step fails with the reason `cephx-policy`, the cluster stays
  owned and the monitors' cipher policy is unchanged
- Given instead a key type other than `aes256k`
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S16 An auxiliary image that a disconnected site cannot pull

Proves: CEPH-83.

- Given a cluster that places a `grafana` service and an `ingress` service, and
  whose `spec.sources.images` declares a mirror or `NeverContactSource`
- When `spec.auxiliaryImages` lacks `grafana`, `haproxy` or `keepalived`
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and names the missing image, and nothing runs on a Ceph host
- Given instead that the source pulls straight from the vendor registry
- Then `bootwright validate` accepts the cluster without those images
- Given instead an entry `loki` that no service of the cluster needs
- Then `bootwright validate` refuses it with `ceph.invalid`

### CEPH-S17 A provided Ceph host with its own name

Proves: CEPH-33, CEPH-84.

- Given the tiebreaker is a `provided` Machine whose system reports `arbiter.dc3.example.test`, and its host entry declares that `hostname`
- When the operator runs `bootwright validate` and `bootwright apply`
- Then a service may place it by that name or by its Machine name, the cephadm specification lists `arbiter.dc3.example.test`, and Bootwright adds the host under that name
- Given instead that the system reports another name
- Then the cluster step refuses the host with `hostname-mismatch` before it is added
- Given instead a `hostname` on a Machine that Bootwright installs
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S18 A small lab sets its pool and memory defaults

Proves: CEPH-85, CEPH-86.

- Given `spec.config.global` with both pool defaults `"2"` and `spec.config.osd` with autotuning `"false"` and a target of `"4294967296"`
- When the operator runs `bootwright apply`
- Then the bootstrap configuration carries the four options, and the cluster is `done` only after the configuration database and each running OSD show them
- Given instead an option of `spec.config` that the table does not list, or a target below 2 GiB
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S19 A stretch cluster that cannot survive the loss of a site

Proves: CEPH-87, CEPH-88, CEPH-89, CEPH-90.

- Given a stretch cluster whose `mgr` service places hosts at one data site only
- When the operator runs `bootwright validate`
- Then the cluster is refused with `ceph.invalid`, and so is a `count` of 2 over two hosts at each site
- Given instead an `nfs` or `nvmeof` service, one `rgw` ingress that places hosts at one site, or two ingress services for one `rgw` service
- Then each is refused with `ceph.invalid`
- Given instead that one data site's OSD data disks declare a smaller total `sizeBytes`
- Then the cluster is refused with `ceph.invalid` before any host changes

### CEPH-S20 A FIPS cluster's own SSH sessions

Proves: CEPH-8, CEPH-91, CEPH-92.

- Given `ceph-stretch` with `fips: true`, whose image reports the FIPS
  crypto policy on the manager host, and an ECDSA cluster key
- When the operator runs `bootwright apply`
- Then the configuration that `ceph cephadm get-ssh-config` returns names
  the policy's ciphers, MACs and key exchange, and its signature list as
  `HostKeyAlgorithms`, and no Ed25519 or ChaCha20 algorithm
- And the OpenSSH hop pins `ecdsa-sha2-nistp256` for an ECDSA host key
- Given instead a host policy whose key exchange also names an algorithm
  that the image's AsyncSSH lacks
- Then the configuration leaves that name out, keeps the others in policy
  order, and the host evidence names the name it left out
- Given instead that the image's AsyncSSH implements no key exchange of
  the policy
- Then the Ceph step fails with `fips-policy` before any tunnel is written
- Given instead a Ceph host whose pinned host key is Ed25519
- Then the Ceph step fails with `tunnel-host-key-excluded`, naming the host
  and `ssh-ed25519`, before any tunnel is written
- Given instead a supplied Ed25519 cluster key
- Then the Ceph step fails with `tunnel-identity-excluded` before any tunnel
  is written
- Given instead a cluster key Secret that generates the default key type
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S21 A Ceph host with no Satellite

Proves: CEPH-93.

- Given Ceph hosts that a profile installs from the media, registers to no Satellite and gives `repositories.configure` entries for an operator-hosted `BaseOS` and `AppStream` tree
- When the operator runs `bootwright apply`
- Then each host installs `cephadm` and its dependencies from those two repositories and the Ceph repository, after the declared signers verify every package
- Given instead a profile whose Entitlement declares a Satellite
- Then the Satellite content is the platform source, as before
- Given instead a profile with neither a Satellite nor both repositories, even if the host registers to Red Hat's hosted service
- Then `bootwright validate` refuses the cluster with `ceph.invalid` naming the profile

### CEPH-S22 An installed FIPS cluster narrows its own SSH sessions in place

Proves: CEPH-94.

- Given `ceph-stretch`, which an earlier build installed with `fips: true`,
  whose host runtime profiles list no AsyncSSH algorithms and whose cephadm
  configuration is the earlier build's file
- When the operator runs `bootwright plan`
- Then the plan shows an update of `CephCluster/ceph-stretch` to narrow
  cephadm's SSH sessions, and no reinstall or data change
- When the operator runs `bootwright apply`
- Then each host's profile gains the image's AsyncSSH algorithms,
  `ceph cephadm get-ssh-config` returns the narrowed file, and the next plan
  shows the cluster unchanged and names any policy name the image lacks
- Given instead that the apply stops after any step of that update
- Then the next `bootwright apply` resumes it and sets nothing twice
- Given instead a recorded narrowing that does not match the published
  tunnel bundle, or a stored configuration that is neither file
- Then the Ceph step refuses, as before this build

### CEPH-S23 Adding the dashboard sign-on to a built cluster

Proves: CEPH-95, CEPH-50, CEPH-51, CEPH-52.

- Given `ceph-stretch` is `done` with a `mgmt-gateway` service and no
  `spec.access.dashboard.oidc`
- When the operator adds the `oidc` block, sets `enable_auth: true` in the
  `mgmt-gateway` document and runs `bootwright apply`
- Then the plan shows an update of `CephCluster/ceph-stretch` and of no
  other object
- And Bootwright applies the `mgmt-gateway` service again, deploys
  `oauth2-proxy`, runs `ceph dashboard sso enable oauth2` after both are ready
  and records the sign-on after its readiness proof
- Given instead that the controller stopped after `oauth2-proxy` was deployed
- When the operator runs `bootwright apply` again
- Then Bootwright applies the same sign-on again and records it
- Given instead that the same change also adds a Ceph host
- Then the plan blocks `CephCluster/ceph-stretch` with
  `ceph.change-unsupported` and nothing runs on a Ceph host

### CEPH-S24 A change that a built cluster cannot take

Proves: CEPH-52, CEPH-96.

- Given `ceph-stretch` was built by an earlier build, so its record holds no
  digest of its fixed fields
- When the operator runs `bootwright apply` with the same declaration
- Then the plan shows `CephCluster/ceph-stretch` unchanged, and the record
  takes the declaration as its baseline
- When the operator then changes the labels of a Ceph host, its
  `spec.access.ssh.user` or the `clientId` of its applied sign-on and runs
  `bootwright apply`
- Then the plan blocks `CephCluster/ceph-stretch` with
  `ceph.change-unsupported`, its note names the field, and nothing runs on a
  Ceph host
- Given instead that only the order of its hosts or services changed
- Then the plan shows `CephCluster/ceph-stretch` unchanged

### CEPH-S25 The identity provider is down

Proves: CEPH-97, CEPH-98, CEPH-99.

- Given `ceph-stretch` is `done` with its sign-on applied and its identity
  provider does not answer
- When the operator sets `spec.access.dashboard.oidc.suspended: true` and runs
  `bootwright apply`
- Then the plan shows an update of `CephCluster/ceph-stretch`, Bootwright
  removes `oauth2-proxy`, proves that the dashboard's single sign-on is off
  and that the local `admin` login works through the management gateway,
  and never contacts the identity provider
- And `bootwright diff --observe` shows the cluster unchanged with a note
  that its sign-on is suspended
- Given instead that the controller stopped after the removal
- When the operator runs `bootwright apply` again
- Then Bootwright finishes the suspension with the baseline it recorded
- Given instead that someone deploys `oauth2-proxy` again while suspended
- Then the next `bootwright apply` plans an update that suspends it again
- When the operator sets `suspended: false` while the identity provider
  still does not answer and runs `bootwright apply`
- Then the step fails with `sign-on-provider-unreachable` before any change,
  and the sign-on stays suspended
- When the identity provider answers and the operator runs `bootwright apply`
- Then Bootwright applies the sign-on again, enables it after the proxy and
  the gateway are ready and records it active

### CEPH-S30 Only the gateway reaches the dashboard

Proves: CEPH-100, CEPH-101, CEPH-102, CEPH-103.

- Given a cluster with a `mgmt-gateway`, `access.dashboard.oidc` and `spec.access.allowedSources` that names the CIDR `192.0.2.64/26`, on Ceph hosts whose profile enables the firewall
- When the operator runs `bootwright apply`
- Then each `mgr` host rejects TCP 8443 and 9283 from every source but the Ceph hosts, the controller and the gateway's virtual IP, in every zone, permanently and at runtime, and each gateway host also rejects its front port from every source outside `192.0.2.64/26`, the Ceph hosts and the controller
- And the SSH rule, cephadm's own openings and every other firewall service stay as they were
- Given instead a provided Ceph host that runs a `mgr` and whose firewalld is stopped
- Then the host step refuses with `listener-firewall` before it changes that host's firewall, and firewalld stays stopped
- Given instead an installed Ceph host that runs a `mgr` and whose profile does not enable the firewall
- Then `bootwright validate` refuses the cluster with `ceph.invalid`
- Given instead that someone removes one rich rule after the build
- Then `bootwright diff --observe` reports a live change of the cluster, and the next `apply` restores the rule as an update
- Given instead a cluster that the current build recorded without `spec.access.allowedSources`
- Then its plan is unchanged; once the operator declares the field, `apply` plans an update that narrows each listener host and records its receipt
- When the operator destroys the cluster
- Then each host's marked rules, IP sets and services are gone before `cephadm rm-cluster` runs there

### CEPH-S31 A cluster journal of an earlier layout

Proves: CEPH-104.

- Given a Ceph host whose cluster journal directory holds a host owner record `owner.json`, with or without a cluster owner record
- When the operator runs `bootwright diff --observe` or `bootwright apply`
- Then the cluster step refuses with the reason `ownership`, does not report the cluster as unowned and changes nothing in the journal
- Given instead a journal that the current build wrote, with only its cluster owner record
- Then the cluster observes and plans as before

### CEPH-S40 A one-host Ceph cluster for a lab

Proves: CEPH-1, CEPH-110, CEPH-111, CEPH-112.

- Given a `CephCluster` with `spec.topology.singleHostDefaults: true`, one host that is the bootstrap host, and `osd` services that select two data disks of that host
- When the operator runs `bootwright apply`
- Then the bootstrap passes `--single-host-defaults`, and the cluster is `done` only after the configuration database shows the four frozen options
- And a replicated `CephPool` without `size` has a size of 2
- Given instead a second host, a `stretch` declaration, only one selected data disk, or a pool with a placement policy or erasure coding
- Then `bootwright validate` refuses the cluster or the pool with `ceph.invalid`
- Given a cluster that does not declare the field
- Then its request carries no `singleHostDefaults` key and its plan does not change

### CEPH-S32 A lab cluster on libvirt guests

Proves: CEPH-105, CEPH-106, CEPH-107, CEPH-108.

- Given three `install` Machines of a libvirt provider whose profile declares
  two data disks with `media: ssd`, and an `osd` service whose paths are
  `/dev/sdb` and `/dev/sdc`
- When the operator runs `bootwright validate`
- Then the cluster validates, and its declared OSD capacity is the two disks'
  `sizeGiB`
- When the operator runs `bootwright apply` after the three Machines are `done`
- Then each host request names `/dev/sdb` and `/dev/sdc` with the serials of
  the domain's disks, is not physical, and the host proves each serial at
  its path before cephadm receives the disk's QEMU SCSI name
- And the apply lists one `data-loss` effect per OSD disk that names the
  Machine and its serial
- When the operator later runs `bootwright destroy`
- Then the cluster is removed on its running guests before any Machine

### CEPH-S33 An OSD on a disk that a VM cannot prove

Proves: CEPH-105.

- Given a libvirt Ceph host whose `osd` service names `/dev/vdb`, a profile
  disk without `media`
- When the operator runs `bootwright validate`
- Then it refuses with `ceph.invalid` and names the disk
- Given instead an `osd` service on a vSphere Machine, or a Ceph host on a
  KubeVirt Machine
- Then `validate` refuses with `ceph.invalid` and names the provider
- Given instead a bare-metal Ceph host whose data disks and records are
  unchanged
- Then its cluster plans with the same requests as before

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.invalid` | refused | Invalid hosts, networks, stretch topology, services, keys or login references under CEPH-1, CEPH-2, CEPH-3, CEPH-4, CEPH-5, CEPH-6, CEPH-7, CEPH-8, CEPH-9, CEPH-10, CEPH-11, CEPH-12, CEPH-13, CEPH-14, CEPH-15, CEPH-16, CEPH-17, CEPH-18, CEPH-19, CEPH-20, CEPH-21, CEPH-22, CEPH-70, CEPH-71, CEPH-76, CEPH-81, CEPH-83, CEPH-84, CEPH-85, CEPH-87, CEPH-88, CEPH-89, CEPH-90, CEPH-93, CEPH-100, CEPH-105, CEPH-110 or CEPH-111. | Correct the field that the message names, then run `bootwright validate`. |
| `ceph.unhealthy` | note | CEPH-78: a health check of the cluster names a pool or a file system. | Repair the pool or file system that the note names with the vendor's tools, then run `bootwright diff --observe`. |
| `ceph.unready` | note | CEPH-40, CEPH-78: a daemon, an OSD, a service or a health check keeps the cluster from ready. | Wait for what the note names, or repair it, then run `bootwright diff --observe`. |
| `ceph.change-unsupported` | blocked | CEPH-52, CEPH-96: the declaration of a built cluster changed in a way that this build cannot apply in place, such as a changed host label or a change of an applied sign-on. The note names the field. | Put the declaration back to what the cluster was built with and run `bootwright apply`, or rebuild the cluster with `bootwright destroy --kind CephCluster --name <cluster>` and `bootwright apply`. |
| `ceph.disk-not-empty` | blocked | CEPH-39 | Check that the named disk holds nothing that is needed, then clear it the vendor's way or declare another disk, and run `bootwright apply`. |

## Fields

### CephCluster

One Ceph cluster, built with cephadm on declared Machines.
Declare `spec.release.daemonImage`, `spec.auxiliaryImages`, `spec.sources.packageRepository.url`, `spec.vendor.license.accept`,
`spec.orchestration.services`, `spec.orchestration.serviceSecrets` and `spec.access.dashboard.oidc.serviceSpec` on the cluster.
These fields cannot be inherited from Environment defaults.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.release.daemonImage` | string | yes | | initial | The Ceph container image of the install: a tag or a digest. `latest` is refused. |
| `spec.auxiliaryImages.<name>` | string | no | the vendor's default, where the source pulls from the vendor registry | immutable | Overrides one auxiliary image. The key is cephadm's name, for example `grafana`. Required for each needed image where the source does not pull from the vendor registry, and refused for one that nothing needs (CEPH-83). |
| `spec.release.hostPackageVersion` | string | yes | | initial | The version of the `cephadm` and `ceph-common` packages of the install. A `ceph-upgrade` hop moves them ([versions](../gitops/versions.md)). |
| `spec.sources.packageRepository.url` | string | yes, when set | the vendor's repository | immutable | The HTTPS address of the Ceph package repository. Another value is a declared source ([trust](../trust/trust.md)). |
| `spec.sources.packageRepository.trustBundleRef` | string | no | | immutable | A `Secret` that verifies `repository`. Accepts `caBundle`. |
| `spec.networking.egressProfileRef` | string | no | direct | immutable | Select one EgressProfile. Null suppresses inheritance. |
| `spec.sources.images.registryRef` | string | yes | | immutable | Canonical Registry. |
| `spec.sources.images.endpointRef` | string | no | | immutable | Managed endpoint. |
| `spec.sources.images.repositoryPrefix` | string | no | | immutable | Relative repository prefix. |
| `spec.sources.images.sourcePolicy` | string | no | | immutable | `AllowContactingSource` or `NeverContactSource`. |
| `spec.sources.images.mirrors[].registryRef` | string | yes | | immutable | Ordered mirror Registry. |
| `spec.sources.images.mirrors[].endpointRef` | string | no | | immutable | Managed mirror endpoint. |
| `spec.sources.images.mirrors[].repositoryPrefix` | string | no | | immutable | Relative destination prefix. |
| `spec.vendor.license.accept` | boolean | no | `false` | immutable | The operator accepts the vendor's licence of the image. The current distribution requires `true`, so `false` or an omitted field refuses the cluster (CEPH-43). |
| `spec.vendor.callHome` | `enabled`, `disabled` | no | `disabled` | immutable | Whether the vendor's Call Home reporting runs. |
| `spec.access.ssh.user` | string | no | `cephadm` | immutable | The user that cephadm uses on the Ceph hosts. |
| `spec.access.ssh.keyPairRef` | string | yes | | immutable | A `Secret`: the key pair that cephadm uses on the Ceph hosts. Accepts `sshKeyPair`. |
| `spec.topology.bootstrapMachineRef` | string | yes | | immutable | A `Machine`: the bootstrap Machine, where `cephadm bootstrap` runs. It is one of the Ceph hosts. |
| `spec.topology.hosts[].hostname` | string | no | the Machine's name in the machines domain | initial | The full host name that the system of a `provided` Ceph host reports, for a host that another team named outside that pattern. Refused on an installed Machine (CEPH-84). |
| `spec.topology.hosts[].machineRef` | string | yes | | immutable | A `Machine`: a Ceph host. A Ceph host leaves only through `destroy` and changes only through [`maintenance replace`](../lifecycle/maintenance.md). |
| `spec.topology.hosts[].labels` | list of strings | no | | immutable | The cephadm labels of that Ceph host. Order has no effect. |
| `spec.networking.publicNetworkRefs` | list of strings | yes | | immutable | `Network` objects: the public networks of the cluster. |
| `spec.networking.clusterNetworkRefs` | list of strings | no | | immutable | `Network` objects: the networks for replication between OSDs. |
| `spec.security.fips` | boolean | no | `false` | immutable | The cluster runs in FIPS mode. |
| `spec.security.cephx.keyType` | `aes256k` | yes, in the block | | immutable | The CephX key type that every key of the cluster must prove (CEPH-82). Kernel RBD and CephFS clients need Linux 7.0 or later for this type. |
| `spec.config.global.osd_pool_default_size`, `spec.config.global.osd_pool_default_min_size` | `2` | yes, in the block | | immutable | The default replica count and minimum of pools that are created later. Declare both as the quoted string `"2"`, for a small lab. Omitted, the vendor's defaults apply (CEPH-85). |
| `spec.config.osd.osd_memory_target_autotune` | `false` | yes, in the block | | immutable | Turns off automatic memory tuning so that the target below holds. Declare the quoted string `"false"`. |
| `spec.config.osd.osd_memory_target` | string | yes, in the block | | immutable | The OSD memory target in canonical decimal bytes, at least `"2147483648"` (CEPH-86). |
| `spec.topology.singleHostDefaults` | boolean | no | `false` | immutable | A test and lab profile: one Ceph host with at least two OSD data disks, no stretch. The bootstrap passes `--single-host-defaults` and replicas spread over OSDs, so the cluster has no host redundancy (CEPH-110, CEPH-111, CEPH-112). |
| `spec.topology.stretch.dataSiteRefs` | list of strings | yes, in the block | | immutable | The two data sites, by `Environment` site name. |
| `spec.topology.stretch.tiebreakerMachineRef` | string | yes, in the block | | immutable | A `Machine`: the tiebreaker. It is also an entry of `spec.topology.hosts`. Immutable except through [`maintenance replace`](../lifecycle/maintenance.md). |
| `spec.orchestration.preflightPackageVersion` | string | yes | | initial | Exact RPM version-release of `cephadm-ansible` for the vendor preflight playbook. Supply this independently of the `cephadm` and `ceph-common` release. |
| `spec.orchestration.services` | list of objects | yes | | immutable | Native cephadm documents keyed by CEPH-70. Order has no effect. Keep gateway realm and zone settings in the gateway. The `enable_auth` of the `mgmt-gateway` document changes only with a sign-on addition (CEPH-95); another change of it blocks the cluster (CEPH-52). |
| `spec.orchestration.serviceSecrets[].serviceRef` | string | yes | | immutable | The service name: `<type>` or `<type>.<id>`. |
| `spec.orchestration.serviceSecrets[].path` | string | yes | | immutable | A JSON Pointer to an absent credential field under `/spec/` of that service. |
| `spec.orchestration.serviceSecrets[].secretRef` | string | yes | | immutable | A `Secret` that fills the path. Bootwright fills the value into the document that it passes on standard input. Accepts `tlsCertificate`, `caBundle`, `token`, `usernamePassword`, `opaque`. |
| `spec.orchestration.serviceSecrets[].part` | string | yes | | immutable | The part of that Secret. |
| `spec.access.dashboard.adminRef` | string | yes | | live | A `Secret`: the dashboard administrator login. Its `username` names the user. Accepts `usernamePassword`. Another Secret or a new version changes the running login (CEPH-49). |
| `spec.access.monitoringRef` | string | with `prometheus` or `alertmanager` | | live | A `Secret`: the Prometheus and Alertmanager login. Accepts `usernamePassword`. Another Secret or a new version changes the running login (CEPH-49). |
| `spec.access.grafanaRef` | string | with `grafana` | | immutable | A `Secret`: the password of Grafana's administrator. Accepts `token`. A new version of that Secret changes the running login (CEPH-49). |
| `spec.access.allowedSources` | list of strings | no | none | live | CIDRs and Machine names that may reach the dashboard and monitoring listeners, through the `mgmt-gateway` where one is declared (CEPH-101). A Machine name stands for every address that the Machine declares; the Ceph hosts and the controller are always added. When absent, no listener rule is written. |
| `spec.access.dashboard.oidc.providerRef` | string | yes, in the block | | immutable | An `OIDCProvider`: the identity provider of the dashboard sign-on. Adding the block to a built cluster deploys the sign-on in place (CEPH-95). A change of an applied sign-on blocks the cluster (CEPH-52). |
| `spec.access.dashboard.oidc.clientId` | string | yes, in the block | | immutable | The client id at the identity provider. |
| `spec.access.dashboard.oidc.clientSecretRef` | string | yes, in the block | | immutable | A `Secret`: the client secret. Accepts `token`. |
| `spec.access.dashboard.oidc.cookieSecretRef` | string | yes, in the block | | immutable | A `Secret`: the cookie secret of the proxy: 16, 24 or 32 bytes. Accepts `token`. |
| `spec.access.dashboard.oidc.serviceSpec` | map | no | | immutable | More members of the `spec` of the vendor's `oauth2-proxy` service document, passed as written, such as `provider_display_name`, `redirect_url` and `allowlist_domains`. |
| `spec.access.dashboard.oidc.suspended` | boolean | no | `false` | live | `true` turns the sign-on off and the local logins back on, for example while the identity provider is down (CEPH-97). `false` turns the sign-on back on (CEPH-98). |
