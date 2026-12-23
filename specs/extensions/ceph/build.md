# Ceph cluster build

- **Extension:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Implements:** `prepare`, `mirror`, `act` and `observe` of `StorageCluster`
- **Owns:** Host preparation, packages, images, the bootstrap, OSD disks and
  the proof that a cluster is complete
- **Related:** [cluster](cluster.md), [access](access.md),
  [resources](resources.md), `infra/clusters.md`,
  `lifecycle/safety.md`
- **Background:** `knowledge_base/ceph/packages.md`,
  `knowledge_base/ceph/images-and-registries.md`,
  `knowledge_base/ceph/licence-and-call-home.md`,
  `knowledge_base/ceph/host-names.md`,
  `knowledge_base/ceph/stretch-clusters.md`,
  `knowledge_base/ceph/cephx-key-types.md`,
  `knowledge_base/ceph/reading-tool-output.md`

## Model

The Ceph hosts run before the build starts: a Ceph cluster is a cluster on
running machines (`infra/clusters.md`). The build then goes
through these phases.

| Phase | Result |
| --- | --- |
| Hosts | Packages, registry trust and login, SSH access and disk proofs on every Ceph host, in parallel. |
| Bootstrap | One monitor and one manager on the bootstrap host, with the recorded FSID, the licence accepted in a cluster of `ibm-ceph`, and the owner mark. |
| Members | Every Ceph host is in the cluster with its labels. |
| Services | The core services run. In stretch mode, CEPH-23 follows. |
| Proof | CEPH-40, and the declared key types and options. |

A refusal or a failure on a host carries a **reason**: a fixed word such as
`hostname-mismatch`. The message of the failed step shows it.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the packages of a Ceph host | DNF, from `spec.config.packageRepository.url` and the platform repositories of the Machine's `MachineOS` (CEPH-93): `cephadm`, `ceph-common`, `cephadm-ansible`, `podman`, `lvm2` and, on a host that an encrypted OSD is placed on, `cryptsetup`. | [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html) |
| Prepare and check a Ceph host | `cephadm-preflight.yml` of `cephadm-ansible`, and `cephadm check-host`. The cluster key gets a restricted OpenSSH authorization. | [cephadm-ansible](https://github.com/ceph/cephadm-ansible), [cephadm(8)](https://docs.ceph.com/en/latest/man/8/cephadm/) |
| Observe a Ceph host and the cluster | `cephadm ls`; the LVM tags that `ceph-volume lvm list` shows; `ceph health detail`; `ceph orch host ls`; `ceph osd tree`. | [cephadm(8)](https://docs.ceph.com/en/latest/man/8/cephadm/), [ceph-volume lvm list](https://docs.ceph.com/en/latest/ceph-volume/lvm/list/), [Host management](https://docs.ceph.com/en/latest/cephadm/host-management/) |
| Create the cluster | `cephadm --image <image> bootstrap` with `--fsid`, `--mon-ip`, `--cluster-network`, `--config` (CEPH-86), `--skip-ssh`, `--skip-dashboard` and `--skip-monitoring-stack`. | [Deploying with cephadm](https://docs.ceph.com/en/latest/cephadm/install/), [cephadm(8)](https://docs.ceph.com/en/latest/man/8/cephadm/) |
| Configure manager access before hosts are added | `ceph cephadm set-priv-key`, `set-pub-key`, `set-ssh-config` and `set-user`, with the cluster identity and the pinned SSH configuration. | [Host management](https://docs.ceph.com/en/latest/cephadm/host-management/), [Manager commands](https://docs.ceph.com/en/latest/api/mon_command_api/) |
| Write and read the owner mark | `ceph config-key set`; `ceph config-key get`. | [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/) |
| Registry login and trust (CEPH-168, CEPH-42) | `podman login --authfile /etc/ceph/podman-auth.json --password-stdin` on each Ceph host; the CA bundle in podman's `/etc/containers/certs.d/<registry host>/ca.crt`. | [podman login](https://docs.podman.io/en/latest/markdown/podman-login.1.html), [Container certificates](https://github.com/containers/image/blob/main/docs/containers-certs.d.5.md) |
| Add a Ceph host and its labels | `ceph orch host add <host> <address> --labels`; `ceph orch host label add` and `rm`. | [Host management](https://docs.ceph.com/en/latest/cephadm/host-management/) |
| Apply services | `ceph orch apply -i -`. | [Service management](https://docs.ceph.com/en/latest/cephadm/services/) |
| Remove an undeclared service or OSD | `ceph orch rm <service>`; `ceph osd safe-to-destroy` and `ceph orch osd rm --replace <id>`. | [Service management](https://docs.ceph.com/en/latest/cephadm/services/), [OSD service](https://docs.ceph.com/en/latest/cephadm/services/osd/) |
| Copy the images into a private registry (CEPH-167) | `skopeo copy` | [Private registry for a disconnected installation](https://www.ibm.com/docs/en/storage-ceph/8.1.0?topic=installation-configuring-private-registry-disconnected), [skopeo copy](https://github.com/containers/skopeo/blob/main/docs/skopeo-copy.1.md) |
| Override an auxiliary image | `ceph config set mgr mgr/cephadm/container_image_<name>`. | [Monitoring services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/) |
| Override a service template | `ceph config-key set mgr/cephadm/services/<service>/<template>` | [Monitoring services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/) |
| Clear a disk that an interrupted OSD creation left | `cephadm ceph-volume -- lvm zap --destroy`; `ceph osd purge-new` | [ceph-volume lvm zap](https://docs.ceph.com/en/latest/ceph-volume/lvm/zap/), [Manager commands](https://docs.ceph.com/en/latest/api/mon_command_api/) |
| Stretch mode | `ceph osd crush add-bucket` and `ceph osd crush move` per site; `ceph mon set_location`; the vendor's stretch CRUSH rule; `ceph mon set election_strategy connectivity`; `ceph mon enable_stretch_mode`. | [Stretch mode](https://docs.ceph.com/en/latest/rados/operations/stretch-mode/) |
| A Ceph host leaves | `ceph orch host ok-to-stop`; `ceph orch host drain`; `ceph osd safe-to-destroy`; `ceph orch host rm`; `ceph orch host rm --offline --force` only for verified loss under CEPH-64. | [Host management](https://docs.ceph.com/en/latest/cephadm/host-management/), [Manager commands](https://docs.ceph.com/en/latest/api/mon_command_api/) |
| Remove the cluster | `ceph mgr module disable cephadm`; on every Ceph host `cephadm rm-cluster --force --zap-osds --fsid <fsid>`. | [cephadm operations](https://docs.ceph.com/en/latest/cephadm/operations/) |
| Stop a cluster that does not answer, before its removal (CEPH-160) | `systemctl stop ceph-<fsid>.target` on each Ceph host | [Operating a cluster](https://docs.ceph.com/en/latest/rados/operations/operating/) |

[Access](access.md) has the tools for logins, sign-on and the firewall.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Ceph cluster | The owner mark: an entry of the cluster's configuration-key store with the context id. The recorded FSID must match too. Until Bootwright writes the mark (CEPH-32), the recorded FSID and the recorded bootstrap request are the proof (CEPH-73). | Every Ceph host answered, and none holds a daemon or a data folder of the recorded FSID, or a registry login that Bootwright wrote (CEPH-176). |
| The part of the cluster on one Ceph host | The recorded FSID: the daemons of that FSID and `/var/lib/ceph/<fsid>`. | The Ceph host answered and holds nothing of that FSID, and no registry login that Bootwright wrote (CEPH-176). |
| An OSD disk | The LVM tag `ceph.cluster_fsid` equals the recorded FSID. | The disk holds no OSD of that FSID. |
| A service | The verified cluster FSID, the recorded service identity and the last applied specification. A name alone is not enough. | The orchestrator does not list it. |
| A firewall service or IP set of a listener (CEPH-101) | The owner mark of the cluster in its description. | A positive answer of firewalld that none of that name exists. |

## Rules

### Identity and first contact

- **CEPH-25** Bootwright MUST generate the FSID. It is the cluster identity
  that CLUSTERS-9 records before the first remote
  effect.
- **CEPH-26** A Ceph host that holds a daemon or a data folder of another FSID
  before the bootstrap makes the cluster `foreign` (`safety.foreign`).
  Bootwright MUST NOT clean the Ceph host.
- **CEPH-32** The owner mark of CLUSTERS-9 MUST be the entry of the
  configuration-key store. Bootwright writes it right after the bootstrap.

### Packages of a host

- **CEPH-27** Bootwright MUST prepare the Ceph hosts of a cluster in parallel.
- **CEPH-28** If a Ceph host fails `cephadm check-host`, Bootwright MUST NOT
  start the bootstrap.
- **CEPH-29** Bootwright MUST install `cephadm` and `ceph-common` from
  `spec.config.packageRepository.url`. The version is the
  `to.hostPackageVersion` of the last `done` `ceph-upgrade` hop that is
  verified for this FSID, otherwise `spec.config.release.hostPackageVersion`. An
  unfinished hop owns the affected hosts until their package state is
  resolved. An installation check MUST NOT downgrade them.
- **CEPH-79** When an `osd` service with `encrypted: true` is placed on a
  Ceph host, Bootwright MUST install `cryptsetup` there, in the same frozen
  package transaction as `cephadm` and from the same sources. It MUST NOT
  refuse the host for a missing `cryptsetup` before that, or ask the operator
  to install it. A host with no encrypted OSD gets no `cryptsetup` from
  Bootwright.
- **CEPH-93** Bootwright MUST take the platform packages (BaseOS and
  AppStream) of an installed Ceph host from its `MachineOS`, by the first row
  that holds. `validate` MUST refuse a `MachineOS` that gives neither
  (`ceph.invalid`).

  | The `MachineOS` | Platform source |
  | --- | --- |
  | Its `config.subscription` declares a `satellite` | The content of that Satellite that the registration of the host selects. |
  | Its `spec.config.repositories.configure[]` has exactly one entry whose `baseURL` ends in `/BaseOS` or `/baseos/os`, and exactly one in `/AppStream` or `/appstream/os`, compared without case | Those two repositories. |

- **CEPH-120** Bootwright MUST read those two repositories itself, over HTTPS
  with the trust store of the host. When the `EgressProfile` of the cluster
  bypasses the host of a repository, it goes there directly, otherwise through
  the route of the Ceph package repository. The build MUST refuse a repository
  that the profile would proxy when the cluster has no proxy route for
  packages.

A `provided` host takes the source of the one `MachineOS` that the installed
hosts share. A host that is registered only to Red Hat's hosted service, with no
such entries, has no platform source: Bootwright does not register a Ceph host
directly to the Red Hat CDN (DEC-132).

### Keys that verify packages

- **TRUST-42** Before a Ceph step changes a host, Bootwright MUST read the
  public keys that verify its packages from two directories that the
  controller administrator supplies. If a condition of this table fails, it
  MUST block that step before any host change
  (`compatibility.source-unknown`).

  | What | Condition |
  | --- | --- |
  | `/etc/bootwright/trust/rpm/ceph` | Holds the vendor keys. |
  | `/etc/bootwright/trust/rpm/platform` | Holds the operating system keys. |
  | Each directory and each file in it | Owned by root, not writable by group or other, reached through no symbolic link. |
  | Files | One to eight in each directory, ASCII-armored public keys, names ending in `.asc`, each at most 64 KiB. |

- **CEPH-118** Bootwright MUST itself verify the signature of every Ceph and
  platform package with those keys, before DNF installs one. It MUST NOT write
  the keys to Git.
- **CEPH-169** DNF MUST check the same packages again. Bootwright installs them
  from a repository definition with `gpgcheck=1` and a `gpgkey`, so that DNF
  itself takes the key that it needs into the RPM keyring (TRUST-11):

  | Packages | Definition | Key |
  | --- | --- | --- |
  | Content of a Satellite | The one of `subscription-manager` | The vendor's key, which the system has |
  | All others | One that Bootwright writes | The key files of TRUST-42. Bootwright puts them below `/etc/pki/rpm-gpg/` of each Ceph host, under names that do not carry its own. |

  Bootwright MUST NOT import a key in another way, or give DNF the packages as
  local files. By default DNF does not check those. With its check on it takes
  no key for them, so on a fresh host each one fails. See DEC-235.
- **CEPH-119** For COMPATIBILITY-14, the
  implementation MUST verify the declared Ceph package and image sources of a
  rebuild. A missing source fails that route.

### Images, licence and egress

- **CEPH-41** Bootwright MUST resolve daemon and auxiliary images relative to
  `spec.registry`, and use only the pull credential of the selected
  Registry. A source without mirrors follows
  SERVICES-69. A mirror change MUST keep the
  canonical repository, the digest and the FSID. Bootwright MUST refuse
  unverified images and undeclared aliases before any upgrade.
- **CEPH-167** Where a mirror of `spec.registry` is a managed Registry, `mirror`
  MUST copy the daemon image and each image that CEPH-117 needs from the
  canonical repository into it, before the first host pulls (SERVICES-50). It
  uses `skopeo copy` with `--all` and `--preserve-digests`, so that the digests
  stay the same. As IBM documents it, the copy drops the signatures
  (`--remove-signatures`): the digests of SERVICES-66 prove the content. It runs
  on the controller, with no right on a Ceph host.
- **CEPH-42** Bootwright MUST install the trust bundle of the selected
  Registry on each host before its first pull, valid for that registry only.
- **CEPH-168** Where a Registry of CEPH-41 asks for a login, Bootwright MUST
  write it on each Ceph host with `podman login`, before the first pull, into
  `/etc/ceph/podman-auth.json`, owned by root with mode `0600`. The password
  goes to standard input. cephadm uses this file for each pull when it exists.
  When a new version of the login exists, the next `apply` MUST plan an update
  of the cluster that writes it on each Ceph host and changes nothing else. This
  is no change of CEPH-52 or CEPH-96. Bootwright MUST NOT use `ceph cephadm
  registry-login` or a `--registry-` option of the bootstrap: with both, cephadm
  gives podman the password as a process argument (SECRETS-3). It leaves the
  stored login of the manager, `mgr/cephadm/registry_credentials`, unset. See
  DEC-233.
- **CEPH-43** For a cluster of `ibm-ceph`, Bootwright MUST refuse to build any
  Ceph request unless `spec.config.license.accept` is `true`. Where it is
  `true`, it MUST accept the licence in the vendor's documented way on each
  Ceph host before the bootstrap. It MUST NOT accept it otherwise.
- **CEPH-44** For a cluster of `ibm-ceph`, while `spec.config.callHome` is
  `disabled`, Bootwright MUST bootstrap with Call Home off and MUST NOT turn it
  on.
- **CEPH-45** Where `spec.egressProfileRef` is declared, Bootwright
  MUST send the package fetches, the image pulls and Call Home through that
  proxy, except to the names and CIDRs of `spec.noProxy` of the profile.

### Bootstrap

- **CEPH-30** Bootwright MUST run `cephadm bootstrap` on the bootstrap Machine
  with the recorded FSID, `spec.config.release.daemonImage`, and as monitor
  address
  the Machine's address in a public Network (CEPH-4).
- **CEPH-31** Bootwright MUST bootstrap with `--skip-monitoring-stack`, so that
  only the services of `spec.config.services` run.
- **CEPH-86** Bootwright MUST write the options of `spec.config.options` into
  the initial configuration of the bootstrap, so that the monitors take them
  before any OSD exists.
- **CEPH-112** Bootwright MUST send `singleHostDefaults` in every cluster
  request: `true` where `spec.config.singleHostDefaults` is `true`, else
  `false`. Where it is `true`, the bootstrap passes `--single-host-defaults`,
  and the worker MUST refuse the request with more or fewer than one host, with
  a stretch declaration, or with fewer than two OSD data disks.
- **CEPH-121** A Ceph cluster MUST produce the parts `admin-config`
  (`ceph.conf`) and `admin-keyring` (`ceph.client.admin.keyring`), made by
  `cephadm bootstrap`. They are stored under
  CLUSTERS-10. A `StorageResource` of the type `client` MUST produce the part
  `key`, made by `ceph auth add`.

The pool defaults of `spec.config.options` affect only pools that are created
later; they do not resize a declared `StoragePool`. The memory target is a
best-effort target of an OSD, neither a limit of the process nor a sizing of
the host.

### Interrupted bootstrap

These rules say how CLUSTERS-12 works for Ceph.

- **CEPH-73** When a build ends without an outcome after the bootstrap request
  was sent, and no owner mark exists yet, the recorded FSID and bootstrap
  request are the ownership proof (`lifecycle/evidence.md`,
  SAFETY-45, SAFETY-46). If the cluster answers with that FSID, or every Ceph
  host that answers holds only daemons and data folders of that FSID,
  Bootwright MUST resume under that FSID and request. It writes the owner mark
  before any other step acts. The missing mark alone MUST NOT make the cluster
  `foreign`.
- **CEPH-74** If the cluster that answers has an owner mark of another context
  or another FSID, SAFETY-2 and CEPH-26 apply. If the bootstrap cannot be
  resumed, Bootwright MUST block the cluster (`safety.unknown-state`), MUST NOT
  start a second bootstrap under a new FSID, and MUST name
  `destroy --kind StorageCluster --name <cluster>` as the way out, with the
  `data-loss` effect of CEPH-65.
- **CEPH-75** After verified loss of a cluster, Bootwright MUST rebuild it under
  a new FSID. Planning (`lifecycle/plan.md`) decides again on resources,
  upgrade hops and dependent add-ons against that identity. A rebuild makes the
  declarations again, not the data: Bootwright MUST observe each surviving peer
  and consumer before it connects it again.

### Hosts and services

- **CEPH-33** Bootwright MUST add each Ceph host with `ceph orch host add`,
  under the host name that its system reports, with its public address and its
  declared labels. The expected name is `spec.nodes[].hostname` of a
  `provided` Ceph host that declares one, else the name of the Machine in the
  machines domain of the Environment.
- **CEPH-122** Bootwright MUST refuse a Ceph host before it adds it when its
  system reports another name than CEPH-33 expects (`hostname-mismatch`).
- **CEPH-34** Bootwright MUST set only the cephadm labels that
  `spec.nodes` declares.
- **CEPH-35** Bootwright MUST apply the services with `ceph orch apply -i -`.
  `rgw` services and their ingress wait for the gateway steps
  (CEPH-RESOURCES-40 in [resources](resources.md)). The step of the cluster and
  its upgrade hops do not wait for these new daemons. Gateways that already
  run stay part of the live checks of an [upgrade](changes.md).

### OSD disks

- **CEPH-37** Before it creates an OSD, and before it runs
  `cephadm rm-cluster --zap-osds` on a Ceph host, Bootwright MUST record an
  intent that names the Machine and each disk that the effect touches, and
  prove both under SAFETY-6.
- **CEPH-39** If a declared OSD disk holds partitions, a file system or LVM
  data that is not of the recorded FSID, Bootwright MUST block the cluster
  (`ceph.disk-not-empty`) and MUST NOT clear the disk.
- **CEPH-107** Before it prepares a Ceph host on a virtual Machine, Bootwright
  MUST prove two records. The allocation is `done` under the current allocation
  request, with the provider's receipt of that machine. The install is `done`,
  with the host key that the controller trusts. A host without those records or
  receipts, or whose allocation request changed, MUST NOT be prepared.
- **CEPH-106** For a virtual Machine, the host request MUST carry each data
  disk of CEPH-105 by its target path, the serial that the provider gave it,
  its size in bytes and its rotation, where `hdd` rotates. The request MUST NOT
  mark the host as physical. No BMC inventory, `BareMetalHost` or hardware UUID
  stands in for the proof (DEC-32,
  PROVIDERS-11).
- **CEPH-123** Before it records the device identities, the host MUST prove
  that each path of CEPH-106 leads to one whole disk with that serial, size,
  rotation and the SCSI identity `QEMU_QEMU_HARDDISK_<serial>`. cephadm MUST
  get `/dev/disk/by-id/scsi-0QEMU_QEMU_HARDDISK_<serial>`, never the kernel
  name. A path that leads to another disk is refused (`device-identity`).

CEPH-106 and CEPH-123 prove the disk that the provider declared for the guest,
never hardware.

### Proof that the cluster is complete

- **CEPH-40** Bootwright MUST record a step of the cluster `done`, for an
  install (CLUSTERS-11) or an update, only when its
  health is `HEALTH_OK` or names nothing that the step created, every declared
  Ceph host is online, and every declared OSD is `up` and `in`.
- **CEPH-78** When a read-only observation finds a check of CEPH-40 unmet,
  Bootwright MUST NOT record the step `done`, and MUST report each unmet check
  as a note. A health check that names a pool or a file system is
  `ceph.unhealthy`. Every other one is `ceph.unready`.
- **CEPH-82** Bootwright MUST send `security.cephxKeyType` in every cluster
  request: the declared `spec.config.cephx.keyType`, else empty. Where a type
  is declared, it MUST prove that each CephX key is of that type before it
  records the step `done`, and before it publishes a client key that it
  generated. For `aes256k`, that is type 2 with a 32-byte secret.
- **CEPH-124** A key that does not prove its type MUST fail the step with the
  reason `cephx-policy`, keep the cluster owned and disclose no key material.
  Bootwright MUST NOT change the cipher policy of the monitors to make a key
  prove. Without a declared type, no such proof runs. FIPS mode implies no key
  type.
- **CEPH-125** Before it records the step `done`, Bootwright MUST prove each
  option of `spec.config.options` in the configuration database of the
  monitors, in its own section and with no mask, and the memory target also
  against the value that each running OSD reports. A difference fails the step
  with the reason `config-drift`.
- **CEPH-126** Where `spec.config.singleHostDefaults` is `true`, Bootwright
  MUST NOT record the step `done` before the configuration database shows these
  options:

  | Option | Value |
  | --- | --- |
  | `global/osd_crush_chooseleaf_type` | `0` |
  | `global/osd_pool_default_size` | `2` |
  | `global/osd_pool_default_min_size` | `2` |
  | `mgr/mgr_standby_modules` | `false` |

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.unhealthy` | note | CEPH-78: a health check of the cluster names a pool or a file system. | Repair the pool or file system that the note names with the vendor's tools, then run `bootwright diff --observe`. |
| `ceph.unready` | note | CEPH-40, CEPH-78: a daemon, an OSD, a service or a health check keeps the cluster from ready. | Wait for what the note names, or repair it, then run `bootwright diff --observe`. |
| `ceph.disk-not-empty` | blocked | CEPH-39 | Check that the named disk holds nothing that is needed, then clear it the vendor's way or declare another disk, and run `bootwright apply`. |

## Kinds

- `StorageCluster`
- `StorageCluster/implementation.yaml`
