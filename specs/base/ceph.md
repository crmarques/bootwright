# Ceph clusters

Bootwright provisions and manages a `CephCluster` with cephadm.

- **Area:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Owns:** the `CephCluster` kind; the bootstrap; Ceph hosts and labels;
  networks; services by the vendor's service specification; stretch mode;
  the registry login, the licence and Call Home; logins and sign-on; changes
  in place; owned parts no longer declared; a Ceph host leaving; removal.
- **Related:** [ceph-resources](ceph-resources.md),
  [versions](../gitops/versions.md), [machines](machines.md), [os](os.md),
  [networks](networks.md), [services](services.md), [plan](../lifecycle/plan.md),
  [destroy](../lifecycle/destroy.md), [safety](../lifecycle/safety.md),
  [secrets](../trust/secrets.md), [trust](../trust/trust.md)

## Scope

- Ceph resources: [ceph-resources](ceph-resources.md). Upgrades, each a
  `ceph-upgrade` hop: [versions](../gitops/versions.md).
- Machines, disks and `onRemoval`: [machines](machines.md). The RHEL install
  and the registration of a Ceph host: [os](os.md).
- `Network`: [networks](networks.md). `Proxy` and `OIDCProvider`:
  [services](services.md). The Ceph users of an OpenShift cluster: the
  `fdf-external-ceph` add-on ([packages](../gitops/packages.md)).
- Ownership, sensitive effects, intent records and holds:
  [safety](../lifecycle/safety.md). Selection, dependents and `forget`:
  [destroy](../lifecycle/destroy.md).
- Secret types, the keyring and produced values:
  [secrets](../trust/secrets.md). Sources and TLS: [trust](../trust/trust.md).

## Model

| Concept | Meaning |
| --- | --- |
| Ceph cluster | One `CephCluster` object. Its native identity is the FSID that Bootwright generates before the bootstrap. |
| Ceph host | A Machine that `spec.hosts` names. Bootwright installs its OS, except on a `provided` Ceph host that holds no OSD. A Machine is a Ceph host of at most one cluster. |
| cephadm label | A label of a Ceph host in cephadm, from `spec.hosts[].labels`. Service placement selects Ceph hosts by these labels. |
| service | One cephadm service specification in `spec.services`. Bootwright passes it to the vendor tool as it is written. |
| tiebreaker | In stretch mode, the Ceph host at a third site (the arbiter). It runs only a monitor. |
| login | A credential that a person or a client uses on the cluster: the dashboard, the monitoring endpoints, Grafana. Each one comes from a declared Secret. |
| produced values | The cluster's administrator configuration (`ceph.conf`, part `admin-config`) and administrator keyring (`ceph.client.admin.keyring`, part `admin-keyring`), kept in the keyring under the `CephCluster` ([secrets](../trust/secrets.md)). |

```yaml
# excerpt of examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml
apiVersion: bootwright.io/v1alpha1
kind: CephCluster
metadata:
  name: ceph-stretch
  labels:
    role: ceph
spec:
  image: cp.icr.io/cp/ibm-ceph/ceph-9-rhel9:v9.9.1-27200
  packages:
    version: "20.2.1-405.el9cp"
  registry:
    credentialsRef: ceph-registry-credentials
  license:
    accept: true
  callHome: enabled
  ssh:
    keyPairRef: ceph-stretch-cephadm-ssh-key
  bootstrapMachineRef: ceph-dc1-01
  publicNetworkRefs: [ceph-public, ceph-dc3-arbiter-public]
  clusterNetworkRefs: [ceph-cluster]
  fips: true
  stretch:
    dataSites: [dc1, dc2]
    tiebreakerMachineRef: ceph-dc3-arbiter
  hosts:
    - {machineRef: ceph-dc1-01, labels: [_admin, mon, mgr, osd, monitoring]}
    - {machineRef: ceph-dc1-02, labels: [_admin, mon, mgr, osd, monitoring]}
    - {machineRef: ceph-dc1-03, labels: [osd]}
    - {machineRef: ceph-dc2-01, labels: [_admin, mon, mgr, osd, monitoring]}
    - {machineRef: ceph-dc2-02, labels: [_admin, mon, mgr, osd, monitoring]}
    - {machineRef: ceph-dc2-03, labels: [osd]}
    - {machineRef: ceph-dc3-arbiter, labels: [mon]}
  services:
    - service_type: mon
      placement: {label: mon}
    - service_type: mgr
      placement: {label: mgr}
    - service_type: osd
      service_id: data-ceph-dc1-01
      placement:
        hosts: [ceph-dc1-01.machines.example.test]
      spec:
        data_devices:
          paths:
            - /dev/disk/by-id/wwn-0x5000c500000000d1
            - /dev/disk/by-id/wwn-0x5000c500000000d2
  logins:
    dashboardRef: ceph-stretch-dashboard-admin
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install the packages of a Ceph host | DNF, from `spec.packages.repository` and the Machine's registered RHEL repositories: `cephadm`, `ceph-common`, `cephadm-ansible`, `podman`, `lvm2`, `cryptsetup`. |
| Prepare and check a Ceph host | `cephadm-preflight.yml` and `cephadm-distribute-ssh-key.yml` of `cephadm-ansible`; `cephadm check-host`. |
| Observe a Ceph host and the cluster | `cephadm ls`; the LVM tags that `ceph-volume lvm list` shows; `ceph health detail`; `ceph orch host ls`; `ceph osd tree`. |
| Accept the licence | The vendor's licence package `ibm-storage-ceph-license` and its documented acceptance. |
| Create the cluster | `cephadm --image <image> bootstrap` with `--fsid`, `--mon-ip`, `--cluster-network`, `--ssh-user`, `--ssh-private-key`, `--ssh-public-key`, `--registry-json`, `--initial-dashboard-user`, `--skip-monitoring-stack`, and `--disable-ibm-call-home` while Call Home is off. |
| Write and read the owner mark | `ceph config-key set`; `ceph config-key get`. |
| Registry login and trust | `ceph cephadm registry-login -i <file>`; the CA bundle in podman's `/etc/containers/certs.d/<registry host>/ca.crt`. |
| Add a Ceph host and its labels | `ceph orch host add <host> <address> --labels`; `ceph orch host label add` and `rm`. |
| Apply services | `ceph orch apply -i -`. |
| Remove an undeclared service or OSD | `ceph orch rm <service>`; `ceph osd safe-to-destroy` and `ceph orch osd rm --replace <id>`. |
| Override an auxiliary image | `ceph config set mgr mgr/cephadm/container_image_<name>`. |
| Logins | `ceph dashboard ac-user-set-password <user> -i <file>`; `ceph orch prometheus set-credentials -i -`; `ceph orch alertmanager set-credentials -i -`. |
| Sign-on | The cephadm `oauth2-proxy` service; `ceph dashboard sso enable oauth2`. |
| Stretch mode | `ceph osd crush add-bucket` and `ceph osd crush move` per site; `ceph mon set_location`; the vendor's stretch CRUSH rule; `ceph mon set election_strategy connectivity`; `ceph mon enable_stretch_mode`. |
| A Ceph host leaves | `ceph orch host ok-to-stop`; `ceph orch host drain`; `ceph osd safe-to-destroy`; `ceph orch host rm`; `ceph orch host rm --offline --force` for a Ceph host that cannot be reached. |
| Remove the cluster | `ceph mgr module disable cephadm`; on every Ceph host `cephadm rm-cluster --force --zap-osds --fsid <fsid>`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Ceph cluster | The owner mark: an entry of the cluster's configuration-key store with the context id. The recorded FSID must match too. | Every Ceph host answered, and none holds a daemon or a data folder of the recorded FSID. |
| The cluster's part on one Ceph host | The recorded FSID: the daemons of that FSID and `/var/lib/ceph/<fsid>`. | The Ceph host answered and holds nothing of that FSID. |
| An OSD disk | The LVM tag `ceph.cluster_fsid` equals the recorded FSID. | The disk holds no OSD of that FSID. |
| A service | Its name in the record of the services that Bootwright applied. It is content of an owned cluster and is never `foreign`. | The orchestrator does not list it. |

## Rules

### Input

- **CEPH-1** `validate` MUST refuse a cluster with fewer than three Ceph
  hosts (`ceph.invalid`).
- **CEPH-2** `validate` MUST refuse a Ceph host whose Machine Bootwright does
  not install, unless it is a `provided` Machine that no `osd` service places
  (`ceph.invalid`).
  Rests on DEC-92.
- **CEPH-3** `validate` MUST refuse a Machine that two clusters name as a
  Ceph host (`ceph.invalid`).
- **CEPH-4** `validate` MUST refuse a cluster whose `bootstrapMachineRef` is
  not one of its Ceph hosts, or gets no monitor from the `mon` service
  (`ceph.invalid`).
- **CEPH-5** `validate` MUST refuse a Ceph host whose Machine declares no
  address inside a Network of `publicNetworkRefs` (`ceph.invalid`).
- **CEPH-6** Where `clusterNetworkRefs` is declared, `validate` MUST refuse a
  Ceph host that an `osd` service places and whose Machine has no address
  inside one of those Networks (`ceph.invalid`).
- **CEPH-7** Where `fips` is `true`, `validate` MUST refuse a Ceph host that
  Bootwright installs with a profile that does not turn on FIPS mode
  (`ceph.invalid`).
- **CEPH-8** Where `fips` is `true`, `validate` MUST refuse a
  `spec.ssh.keyPairRef` Secret whose key type is `ed25519` (`ceph.invalid`).

RHEL in FIPS mode refuses Ed25519 keys; use `rsa` or `ecdsaP256`. On a
`provided` Ceph host, for example the tiebreaker, cephadm adds its packages
and containers, and Bootwright never erases a disk there.

- **CEPH-9** `validate` MUST refuse a cluster without a `mon` service and a
  `mgr` service (`ceph.invalid`).
- **CEPH-10** `validate` MUST refuse a service placement that selects no Ceph
  host (`ceph.invalid`).
- **CEPH-11** `validate` MUST refuse an `osd` service that selects devices in
  any way other than `paths` (`ceph.invalid`).
- **CEPH-12** `validate` MUST refuse an OSD device path that is not
  `/dev/disk/by-id/wwn-<wwn>` of a data disk declared with that `wwn` on the
  Machine of the Ceph host that the service places, or a `/dev/disk/by-id/`
  name that ends in the declared serial number of such a disk
  (`ceph.invalid`).
- **CEPH-13** `validate` MUST refuse a service document that holds a secret
  value, such as a private key, a password or a token (`ceph.invalid`).
- **CEPH-14** `validate` MUST refuse a `serviceSecrets` entry whose service is
  not declared, or whose Secret type does not hold the named part
  (`ceph.invalid`).
- **CEPH-15** `validate` MUST refuse a service of type `host` or
  `oauth2-proxy` (`ceph.invalid`).
- **CEPH-16** `validate` MUST refuse a virtual IP of a service that lies
  outside the Networks of `publicNetworkRefs` or equals an address that
  another object declares, and an ingress service whose
  `first_virtual_router_id`, or cephadm's default, equals that of another
  ingress service on a Network that both use (`ceph.invalid`).
- **CEPH-17** `validate` MUST refuse a `prometheus` or `alertmanager` service
  without `logins.monitoringRef`, and a `grafana` service without
  `logins.grafanaRef` (`ceph.invalid`).
- **CEPH-18** Where `signOn` is declared, `validate` MUST refuse a cluster
  without a `mgmt-gateway` service that sets `enable_auth: true` (`ceph.invalid`).
- **CEPH-19** `validate` MUST refuse a `signOn.serviceSpec` that holds `client_id`, `oidc_issuer_url` or a secret value: Bootwright fills them (`ceph.invalid`).

### Stretch mode

- **CEPH-20** Where `stretch` is declared, `validate` MUST refuse a cluster
  without exactly two data sites, each a site of the `Environment` with at
  least two monitors and two Ceph hosts that an `osd` service places
  (`ceph.invalid`).
- **CEPH-21** Where `stretch` is declared, `validate` MUST refuse a
  tiebreaker that `spec.hosts` does not name, that is not at a third site,
  that gets no monitor, or that a service other than `mon` places
  (`ceph.invalid`).
- **CEPH-22** Where `stretch` is declared, `validate` MUST refuse a Ceph host
  other than the tiebreaker whose Machine is not at a data site
  (`ceph.invalid`).
- **CEPH-23** When Bootwright first builds a stretched cluster, it MUST
  enable stretch mode with `ceph mon enable_stretch_mode` only after it placed
  each Ceph host under a `datacenter` bucket of its site, set each monitor's
  location, created the vendor's stretch CRUSH rule and set the connectivity
  election strategy.
- **CEPH-24** Bootwright MUST NOT run `ceph mon disable_stretch_mode`.

### Build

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
  `spec.packages.repository`, at the `packagesVersion` of the last `done`
  `ceph-upgrade` hop verified for this FSID, otherwise at
  `spec.packages.version`. An unfinished [upgrade](../gitops/versions.md)
  owns the affected hosts until its package state is resolved. Never
  downgrade them during installation checks.
- **CEPH-30** Bootwright MUST run `cephadm bootstrap` on the bootstrap Machine
  with the recorded FSID, `spec.image`, and as monitor address the Machine's
  address in a public Network.
- **CEPH-31** Bootwright MUST bootstrap with `--skip-monitoring-stack`, so
  that only the services of `spec.services` run.
- **CEPH-32** Bootwright MUST write the owner mark into the cluster before any
  other step of that cluster acts.
- **CEPH-33** Bootwright MUST add each Ceph host with `ceph orch host add`,
  under the host name that its system reports, with its public address and
  its declared labels.
- **CEPH-34** Bootwright MUST set only the cephadm labels that `spec.hosts`
  declares.
- **CEPH-35** Bootwright MUST apply the services with `ceph orch apply -i -`.
- **CEPH-36** Bootwright MUST pass every secret value to a cephadm or `ceph`
  command on standard input or in a file that only root can read, never as a
  command argument.
- **CEPH-37** Before it creates an OSD, and before it runs
  `cephadm rm-cluster --zap-osds` on a Ceph host, Bootwright MUST record an
  intent that names the Machine and each disk that the effect touches
  ([safety](../lifecycle/safety.md)).
- **CEPH-38** Before those effects, Bootwright MUST prove the identity of the
  Machine and of each disk (`SAFETY-6`).
- **CEPH-39** If a declared OSD disk holds partitions, a file system or LVM
  data that is not of the recorded FSID, Bootwright MUST block the cluster
  (`ceph.disk-not-empty`) and MUST NOT clear the disk.
- **CEPH-40** Bootwright MUST record a cluster step `done` only when the
  health is `HEALTH_OK` or names nothing that the step created, every
  declared Ceph host is online, and every declared OSD is `up` and `in`.

An interrupted bootstrap continues under its recorded FSID and request
([plan](../lifecycle/plan.md)). A cluster that never completed is removed with
`destroy --kind CephCluster --name <name>` and built again; its Machines stay.

A `done` cluster that is observed `absent` is built again under a new FSID
(CEPH-25) and holds no data of the lost one. Its resources and its hops act
again, and so do the add-on runs that bind it, because its identity changed
([plan](../lifecycle/plan.md)).

### Registry, licence and Call Home

- **CEPH-41** Bootwright MUST log cephadm in to the image registry with the
  Secret of `spec.registry.credentialsRef`: `--registry-json` at the
  bootstrap, `ceph cephadm registry-login` after it.
  Rests on DEC-75.
- **CEPH-42** Where `spec.registry.trustBundleRef` is declared, Bootwright MUST
  install that CA bundle for the registry host of `spec.image` on every Ceph
  host before the first image pull.
- **CEPH-43** Where `spec.license.accept` is `true`, Bootwright MUST accept
  the licence the vendor's documented way on each Ceph host before the
  bootstrap, and MUST NOT accept it otherwise.
  Rests on DEC-75.
- **CEPH-44** While `spec.callHome` is `disabled`, Bootwright MUST bootstrap
  with Call Home off and MUST NOT turn it on.
- **CEPH-45** Where `spec.proxy.proxyRef` is declared, Bootwright MUST send
  the package fetches, the image pulls and Call Home through that Proxy,
  except to the names and CIDRs of `spec.proxy.noProxy`.

### Logins and sign-on

- **CEPH-46** Bootwright MUST set the dashboard password from
  `logins.dashboardRef` right after the bootstrap, before it applies any
  service.
- **CEPH-47** Bootwright MUST set the Prometheus and Alertmanager logins from
  `logins.monitoringRef` before it applies a `mgmt-gateway` service.
- **CEPH-48** Bootwright MUST fill `logins.grafanaRef` into the
  `initial_admin_password` of the `grafana` document.
- **CEPH-49** When a new version of the dashboard or monitoring login Secret
  exists, Bootwright MUST set the new value with the same vendor command at
  the next `apply`.
- **CEPH-50** Where `signOn` is declared, Bootwright MUST deploy an
  `oauth2-proxy` service on the Ceph hosts of the `mgmt-gateway` service,
  with the issuer and the CA bundle of the `OIDCProvider` and the members of
  `signOn.serviceSpec` as they are written.
- **CEPH-51** Bootwright MUST run `ceph dashboard sso enable oauth2` only
  after the `oauth2-proxy` and `mgmt-gateway` services are ready.

Who may sign in is decided at the identity provider: restrict the client
there. Bootwright leaves no vendor default login in place. Rotating a login
means `secret generate --renew` or `secret set`, then `apply` ([secrets](../trust/secrets.md)).

### Changes after the build

- **CEPH-52** When a service document changes, Bootwright MUST apply the
  changed document with `ceph orch apply -i -` and MUST NOT remove the
  service first.
- **CEPH-53** When `spec.hosts` names a new Machine, Bootwright MUST prepare
  that Ceph host and add it with its labels.
- **CEPH-54** When the labels of a Ceph host change, Bootwright MUST add and
  remove exactly the changed labels with `ceph orch host label`.
- **CEPH-55** When the declaration no longer names a service that Bootwright
  applied, a Ceph host or an OSD device, `apply` MUST report it
  (`apply.undeclared-owned`) and MUST NOT remove it.

### Owned parts that the declaration no longer names

- **CEPH-56** `destroy --undeclared --kind CephCluster --name <cluster>` MUST
  remove with `ceph orch rm` each service that Bootwright applied and that
  `spec.services` no longer names, except an `osd` service.
  Rests on DEC-98.
- **CEPH-57** That command MUST also select each Ceph host that `spec.hosts`
  no longer names, and each OSD on a remaining Ceph host whose device no
  `osd` service names.
  Rests on DEC-98.
- **CEPH-58** Bootwright MUST remove such an OSD with
  `ceph orch osd rm --replace` only after `ceph osd safe-to-destroy` passes
  for it.
  Rests on DEC-98.

One failed disk is replaced this way: a person moves the `osd` service from
the old device to a newly declared disk of the Machine, `destroy --undeclared`
removes the old OSD, and the next `apply` creates the new one.

### A Ceph host leaving

A Ceph host leaves when `destroy` removes its Machine, or when `spec.hosts`
no longer names it and the operator runs
`destroy --undeclared --kind CephCluster --name <cluster>`. The leave step
comes first and drains the host ([destroy](../lifecycle/destroy.md)).

- **CEPH-59** If `ceph orch host ok-to-stop` does not pass for a reachable
  Ceph host, `destroy` MUST refuse before any change (`destroy.leave-unsafe`,
  [destroy](../lifecycle/destroy.md)).
- **CEPH-60** `destroy` MUST refuse a leave that would remove the tiebreaker
  or leave the cluster with fewer than three Ceph hosts
  (`destroy.leave-unsafe`).
- **CEPH-61** When a Ceph host leaves because `spec.hosts` no longer names
  it, Bootwright MUST NOT remove its Machine.
  Rests on DEC-98.
- **CEPH-62** Bootwright MUST run `ceph orch host rm` only after
  `ceph osd safe-to-destroy` passes for each OSD of the drained Ceph host.
- **CEPH-63** If `ceph osd safe-to-destroy` does not pass within the time of
  the leave step, Bootwright MUST fail the step (`apply.step-failed`) and
  MUST NOT run `ceph orch host rm` or remove the Machine.
- **CEPH-64** When the leaving Ceph host cannot be reached, Bootwright MUST
  remove it with `ceph orch host rm --offline --force`.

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
  hosts, applies the services and enables stretch mode
- And it records the cluster `done` when the health is `HEALTH_OK`

### CEPH-S2 A Ceph host that holds another cluster

Proves: CEPH-26.

- Given `ceph-dc2-03` holds `/var/lib/ceph/<fsid>` of another FSID
- When the operator runs `bootwright apply`
- Then `ceph-stretch` is blocked with `safety.foreign`, and nothing on
  `ceph-dc2-03` changes

### CEPH-S3 A Ceph host leaves and its Machine stays

Proves: CEPH-59, CEPH-62, CEPH-57, CEPH-61.

- Given a person removed `ceph-dc1-03` from `spec.hosts` and its `osd`
  service from `spec.services` of `ceph-stretch`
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

- Given no add-on run binds `ceph-stretch`, and `ceph-dc2-02` does not answer
- When the operator runs `bootwright destroy --kind CephCluster --name ceph-stretch`
  and types the acceptance id, which covers each OSD disk of the cluster
- Then Bootwright runs `cephadm rm-cluster` on the six Ceph hosts that answer
- And it records the removal `unknown`, keeps the record, and names
  `bootwright forget` as the way out when the Machine is lost

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.invalid` | refused | CEPH-1 to CEPH-22, CEPH-8: the hosts, networks, sites, stretch block, services, service Secrets, logins or key pair of a `CephCluster` break a rule of this file | Correct the field that the message names, then run `bootwright validate`. |
| `ceph.disk-not-empty` | blocked | CEPH-39 | Check that the named disk holds nothing that is needed, then clear it the vendor's way or declare another disk, and run `bootwright apply`. |

## Fields

### CephCluster

One Ceph cluster, built with cephadm on declared Machines.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.image` | string | yes | | initial | The Ceph container image of the install: a tag or a digest. `latest` is refused. |
| `spec.images.<name>` | map of string | no | the vendor's default | live | Overrides one auxiliary image. The key is cephadm's name, for example `grafana`. |
| `spec.packages.version` | string | yes | | initial | The version of the `cephadm` and `ceph-common` packages of the install. A `ceph-upgrade` hop moves them ([versions](../gitops/versions.md)). |
| `spec.packages.repository` | string | no | the vendor's repository | live | The HTTPS address of the Ceph package repository. Another value is a declared source ([trust](../trust/trust.md)). |
| `spec.packages.trustBundleRef` | string | no | | live | A `Secret` that verifies `repository`. Accepts `caBundle`. |
| `spec.proxy.proxyRef` | string | no | | live | A `Proxy` for package fetches, image pulls and Call Home. |
| `spec.proxy.endpointRef` | string | with a managed Proxy that has several endpoints | | live | One endpoint of that `Proxy` ([services](services.md)); refused for an external one. |
| `spec.proxy.noProxy` | list of strings | no | `[]` | live | Names and CIDRs that the Ceph hosts reach without the proxy. |
| `spec.registry.credentialsRef` | string | yes | | live | A `Secret`: the login of the image registry. Accepts `usernamePassword`. |
| `spec.registry.trustBundleRef` | string | no | | live | A `Secret` that verifies the registry of `spec.image`. Accepts `caBundle`. |
| `spec.license.accept` | boolean | no | `false` | initial | The operator accepts the vendor's licence of the image. |
| `spec.callHome` | `enabled`, `disabled` | no | `disabled` | initial | Whether the vendor's Call Home reporting runs. |
| `spec.ssh.user` | string | no | `cephadm` | initial | The user that cephadm uses on the Ceph hosts. |
| `spec.ssh.keyPairRef` | string | yes | | initial | A `Secret`: the key pair that cephadm uses on the Ceph hosts. Accepts `sshKeyPair`. |
| `spec.bootstrapMachineRef` | string | yes | | initial | A `Machine`: the bootstrap Machine, where `cephadm bootstrap` runs. It is one of the Ceph hosts. |
| `spec.hosts[].machineRef` | string | yes | | live | A `Machine`: a Ceph host. A new entry is added in place. A Ceph host leaves only through `destroy`. |
| `spec.hosts[].labels` | list of strings | no | | live | The cephadm labels of that Ceph host. |
| `spec.publicNetworkRefs` | list of strings | yes | | immutable | `Network` objects: the public networks of the cluster. |
| `spec.clusterNetworkRefs` | list of strings | no | | immutable | `Network` objects: the networks for replication between OSDs. |
| `spec.fips` | boolean | no | `false` | immutable | The cluster runs in FIPS mode. |
| `spec.stretch.dataSites` | list of strings | yes, in the block | | immutable | The two data sites, by `Environment` site name. |
| `spec.stretch.tiebreakerMachineRef` | string | yes, in the block | | immutable | A `Machine`: the tiebreaker. It is also an entry of `spec.hosts`. |
| `spec.services` | list of objects | yes | | live | cephadm service specifications, written in the vendor's format. |
| `spec.serviceSecrets[].service` | string | yes | | live | The service name: `<type>` or `<type>.<id>`. |
| `spec.serviceSecrets[].path` | string | yes | | live | A JSON pointer into that service document. |
| `spec.serviceSecrets[].secretRef` | string | yes | | live | A `Secret` that fills the path. Bootwright fills the value into the document that it passes on standard input. Accepts `tlsCertificate`, `caBundle`, `token`, `usernamePassword`, `opaque`. |
| `spec.serviceSecrets[].part` | string | yes | | live | The part of that Secret. |
| `spec.logins.dashboardRef` | string | yes | | live | A `Secret`: the dashboard administrator login. Its `username` names the user. Accepts `usernamePassword`. |
| `spec.logins.monitoringRef` | string | with `prometheus` or `alertmanager` | | live | A `Secret`: the Prometheus and Alertmanager login. Accepts `usernamePassword`. |
| `spec.logins.grafanaRef` | string | with `grafana` | | initial | A `Secret`: the password of Grafana's administrator. Accepts `token`. |
| `spec.signOn.oidcProviderRef` | string | yes, in the block | | live | An `OIDCProvider`: the identity provider of the dashboard sign-on. |
| `spec.signOn.clientId` | string | yes, in the block | | live | The client id at the identity provider. |
| `spec.signOn.clientSecretRef` | string | yes, in the block | | live | A `Secret`: the client secret. Accepts `token`. |
| `spec.signOn.cookieSecretRef` | string | yes, in the block | | live | A `Secret`: the cookie secret of the proxy: 16, 24 or 32 bytes. Accepts `token`. |
| `spec.signOn.serviceSpec` | map | no | | live | More members of the `spec` of the vendor's `oauth2-proxy` service document, passed as written, such as `provider_display_name`, `redirect_url` and `allowlist_domains`. |
