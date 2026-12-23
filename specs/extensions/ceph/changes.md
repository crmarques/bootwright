# Changes of a Ceph cluster

- **Extension:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Implements:** the operations `leave`, `undo`, `replaceMember` and
  `replaceDisk` of `StorageCluster`
- **Add-ons:** `ceph-upgrade`
- **Owns:** What changes on a built Ceph cluster: its request, its release, a
  Ceph host that leaves, a replacement, and the removal
- **Related:** [cluster](cluster.md), [access](access.md),
  `infra/clusters.md`,
  `lifecycle/maintenance.md`,
  `gitops/versions.md`
- **Background:** `knowledge_base/ceph/removal.md`,
  `knowledge_base/ceph/dashboard-sign-on.md`

## Model

| Change | Way |
| --- | --- |
| Add a sign-on, suspend or resume it | `apply` (CEPH-95, and CEPH-97 in [access](access.md)) |
| A new version of a login | `apply` (CEPH-49 in [access](access.md), CEPH-168 in [build](build.md)) |
| A new Ceph release | One binding of the add-on `ceph-upgrade` for each hop |
| A service, a Ceph host or an OSD that is no longer declared | `destroy --undeclared` |
| One member or one disk swapped for another | `maintenance replace` |
| Any other field | No change in place: the cluster is blocked (CEPH-52, CEPH-96) |

### Release hops

| Add-on | Target | Role | Undo | Purpose |
| --- | --- | --- | --- | --- |
| `ceph-upgrade` | StorageCluster (ceph), repeatable | `releaseHop` | none | One Ceph release transition |

The cluster installs at the **install pair** of `spec.config.release`: a
daemon image and a host package version. Each hop leads from one pair to the
next.
`gitops/versions.md` owns the chain, the observation, the
wait of dependents and the retirement of completed hops. A completed hop
never runs again, also not to refresh its outputs (PACKAGES-55).

A failed disk has two paths:

| Path | When |
| --- | --- |
| `destroy --undeclared`, then `apply` | The declaration moves the `osd` service from the old device to another declared disk of the Machine. The first command removes the old OSD, the second creates the new one. |
| `maintenance replace disk` | One attended procedure changes the serial number of one disk, and keeps its persistent device mapping, the root device and every other device. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Check the cluster identity before an upgrade | `ceph fsid` | [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/) |
| Upgrade the packages of each host | `cephadm-preflight.yml` of `cephadm-ansible` with its upgrade setting; DNF | [cephadm-ansible](https://github.com/ceph/cephadm-ansible) |
| Upgrade the daemons | `ceph orch upgrade start --image` | [Upgrading Ceph](https://docs.ceph.com/en/latest/cephadm/upgrade/) |
| Observe the upgrade | `ceph orch upgrade status`; `ceph orch ps --refresh --format json` | [Upgrading Ceph](https://docs.ceph.com/en/latest/cephadm/upgrade/) |

## Rules

### Changed requests

- **CEPH-52** When the request of a built cluster changes in a way that no
  rule of this extension applies in place and that CEPH-96 does not hold, such
  as a change or removal of the applied sign-on, `apply` MUST block the
  cluster before any remote effect (`ceph.change-unsupported`).
- **CEPH-150** Bootwright MUST record, with the sign-on, a digest of the
  declared `spec.config.dashboard.oidc` without `suspended`. It MUST compare
  the declaration with that digest and name `spec.config.dashboard.oidc` when
  it differs. A change of `suspended` is not a change of the sign-on (CEPH-97,
  CEPH-98).
- **CEPH-96** The immutable digest of the cluster step MUST hold the identity
  of the cluster and every field that its definition marks `immutable` and
  that cephadm cannot change in place. A change of one of them blocks the
  cluster (`apply.immutable-field-changed`) before any remote effect, and the
  plan names each changed path (PLAN-71).

  | Moves the digest | Does not move the digest |
  | --- | --- |
  | Sources, auxiliary images, egress profile, SSH access, `grafanaRef`, service secrets | The order of hosts, labels, services and service secrets |
  | A new or removed Ceph host, a changed cephadm label | The `hostname` of a host, which CEPH-84 governs |
  | A changed service document | The `enable_auth` of the `mgmt-gateway` document, which only a sign-on addition changes (CEPH-95) |

- **CEPH-95** When `spec.config.dashboard.oidc` is added to a built cluster,
  and nothing else of its request changed but the `enable_auth` of the
  `mgmt-gateway` document, the next `apply` MUST plan an update of the
  cluster. The update MUST apply the `mgmt-gateway` service again, then deploy
  the sign-on under CEPH-50, CEPH-51, CEPH-170 and CEPH-173. It MUST NOT change
  another service, another part of a Ceph host or a dependent object.
- **CEPH-151** Bootwright MUST record an added sign-on only after its
  readiness proof. It MUST resume an interrupted addition by applying the same
  sign-on again.
- **CEPH-152** In each request that carries the cluster, a declared sign-on
  MUST list `oauth2-proxy` as a delegated service on every Ceph host. Without
  a sign-on the request lists nothing for it. A request of the other services
  or of a dependent object that was frozen before the addition, and that
  differs only by that listing, MUST read as current, without an effect.
- **CEPH-55** When the declaration no longer names a service that Bootwright
  applied, a Ceph host or an OSD device, `apply` MUST report it
  (`apply.undeclared-owned`) and MUST NOT remove it.

### Release hops with `ceph-upgrade`

- **CEPH-153** Each `ceph-upgrade` binding MUST declare one transition: `from`
  and `to` each pair a relative `daemonImage` with its `hostPackageVersion`.
  The chain starts at the install pair (VERSIONS-19). A registry route is no
  part of the release identity and cannot authorize a new transition.
- **CEPH-154** `validate` of the cluster MUST name both releases of each
  `ceph-upgrade` binding with the reference of the `daemonImage`, and the
  playbook takes both images only from `bw.releases` (`gitops/playbooks.md`):
  `image` for the selected pull, and `references` for observation, with the
  recorded canonical image and only the declared locations verified for that
  FSID, repository and digest. An input of `blueprint` MUST NOT supply this
  evidence.
- **PACKAGES-14** Before each Ceph hop Bootwright MUST derive
  `bw.target.allDaemons` and `bw.target.imageDaemons` from the same inventory,
  verified against the expected cluster identity and the declared transition.
  The first holds every daemon, the second every daemon that uses the Ceph
  image. It MUST check both sets again before it accepts an observation,
  starts a transition or records completion.
- **CEPH-155** An inventory that is empty, incomplete, inconsistent, stale or
  unreadable, a missing expected host and an unknown daemon type MUST block
  the hop (`safety.unknown-state`) before a package changes or a daemon
  upgrade starts. Bootwright compares the recorded membership and placement
  with the current vendor inventory. The block lasts until the operator
  resolves the difference. An unexpected daemon needs a fresh inventory and
  review.
- **VERSIONS-21** The add-on MUST verify the FSID before it changes a package,
  run the vendor's preflight procedure on every host, and update the daemons
  through cephadm. It MUST wait for a matching active upgrade without starting
  a second one, and only when the durable attempt matches the FSID, source and
  target. A paused, foreign or unproved transition stops for inspection. The
  observer never starts or reverses a native operation.
- **CEPH-156** A hop is complete only when the intended cluster runs the
  target packages and daemon image. Bootwright MUST check each completed hop
  against its recorded request, package and FSID, and the last release against
  the current daemon inventory. The verified daemon image digest and package
  version stay with the cluster when its completed bindings are retired.
- **CEPH-157** The descriptor of `ceph-upgrade` MUST state
  `spec.role: releaseHop` (PACKAGES-71). Its first use in a context names the
  administration of the cluster (TRUST-46).
- **CEPH-158** For a Ceph cluster, `hosts[].memberLabel` of an add-on step
  (PACKAGES-18) MUST match the cephadm label, for example `_admin`. A host
  selection never grants an admin keyring.

### Owned parts that the declaration no longer names

- **CEPH-56** `destroy --undeclared --kind StorageCluster --name <cluster>`
  (DESTROY-5) MUST remove with `ceph orch rm` each service that Bootwright
  applied and that `spec.config.services` no longer names, except an
  `osd` service. Services and OSDs are `parts` of the cluster. It
  MUST block the removal while any dependent still uses the service. The
  removal of a gateway accounts for its recorded ingress and RGW services
  first.
- **CEPH-57** That command MUST also select each Ceph host that
  `spec.nodes` no longer names, and each OSD on a remaining Ceph host
  whose device no `osd` service names. The Machine of such a host stays
  (DESTROY-5).
- **CEPH-58** Bootwright MUST remove such an OSD with
  `ceph orch osd rm --replace`, only after `ceph osd safe-to-destroy` passes
  for it.

### A Ceph host that leaves

- **CEPH-59** The vendor check of DESTROY-10 for a reachable Ceph host MUST be
  `ceph orch host ok-to-stop`. If it does not pass, `destroy` refuses before
  any change, also before the drain (`destroy.leave-unsafe`).
- **CEPH-60** `destroy` MUST refuse a leave that would remove the tiebreaker
  or leave the cluster with fewer than three Ceph hosts
  (`destroy.leave-unsafe`).
- **CEPH-62** After the drain (`ceph orch host drain`), Bootwright MUST run
  `ceph orch host rm` only after `ceph osd safe-to-destroy` passes for each
  OSD of the host. If it does not pass within the time of the leave step,
  Bootwright MUST fail the step (`apply.step-failed`), and MUST NOT remove the
  host or its Machine.
- **CEPH-64** Bootwright MUST use `ceph orch host rm --offline --force` only
  for a host for which every condition of DESTROY-12 holds, with an accepted
  `data-loss` effect. Otherwise it refuses
  the offline leave (`destroy.leave-unsafe`). A timeout or a failed drain MUST
  NOT authorize it.

### Removal of the cluster

- **CEPH-65** Bootwright MUST list the removal of a Ceph cluster as one
  `data-loss` effect that names the cluster, its FSID, its Ceph hosts and each
  OSD disk by Machine and serial number or WWN.
- **CEPH-66** While the cluster answers, Bootwright MUST disable the cephadm
  module (`ceph mgr module disable cephadm`) before it removes anything on a
  Ceph host.
- **CEPH-67** Bootwright MUST remove the cluster on every Ceph host with
  `cephadm rm-cluster --force --zap-osds --fsid <fsid>`, with the recorded
  FSID. This is the only removal path. It clears every OSD disk of the
  cluster, whatever the `onRemoval` of that disk (CLUSTERS-23).
- **CEPH-159** Before the purge, Bootwright MUST match the FSID, daemon names,
  OSD ids, disk serial numbers, sizes and declared WWNs on each host. The
  hosts MUST belong to this cluster alone, and each LVM OSD MUST use one whole
  disk. Partial or conflicting evidence stops the removal.
- **CEPH-160** Bootwright MUST record its intent before it disables the
  module, and confirm the state of the module before it purges. When the
  cluster does not answer, for example without quorum, it MUST instead stop
  `ceph-<fsid>.target` on every Ceph host and read it inactive there, before
  the first purge (DESTROY-18). It MUST continue an interrupted removal only
  against the same approved inventory. It skips a host that is verified absent
  only after the module is confirmed disabled, or its units inactive.
- **CEPH-176** Bootwright MUST delete the registry login of CEPH-168 on each
  Ceph host that got it: at the removal of the cluster, also when the build
  stopped before the bootstrap, and when a Ceph host that answers has left. A
  host counts as absent (CEPH-160, CEPH-161) only when the login is read absent
  too. cephadm deletes it only with the last cluster of a host, and never on one
  that leaves.
- **CEPH-161** Bootwright MUST remove the bootstrap host last. It MUST retire
  the records of the child objects with the cluster, only after every host
  proves absence.
- **CEPH-108** `destroy` MUST remove a cluster whose Ceph hosts are virtual
  Machines in the same way (CEPH-65 to CEPH-67), while the virtual machines
  run and before it removes any of those Machines. The removal of each Machine
  then deletes its virtual machine with every OSD disk
  (`infra/machines.md`).
- **CEPH-162** When the bootstrap stopped after the first monitor, `destroy`
  with the admitted stop of that attempt MUST prove the recorded FSID on each
  recorded Ceph host and remove what the attempt made. That the cluster is
  incomplete or reports no health is no reason to refuse (DESTROY-56).

`--force` is cephadm's own confirmation of the loss that the operator already
accepted. A silent host leaves the removal `unknown` (CLUSTERS-22). The
Machines stay. The Ceph resources of the cluster and the add-on runs that
target it go with it. An add-on run that binds the cluster as an input is a
dependent. A replication is withdrawn before
([CEPH-RESOURCES-55](resource-changes.md)), and external consumers are fenced
separately (DESTROY-18).

### Replacement of a member or a disk

The operator does the vendor's procedure. The implementation gives the checks
of each phase and observes the result. It runs no destructive command.

```console
bootwright maintenance replace member --kind StorageCluster --name storage --from witness --to new-witness --dry-run
bootwright maintenance replace disk --kind StorageCluster --name storage --machine data --from old-serial --to new-serial --dry-run
```

- **CEPH-163** The implementation MUST declare only these replacement cases
  (MAINTENANCE-18):

  | Case | Vendor procedure | Completion evidence |
  | --- | --- | --- |
  | Data disk, DB or WAL | Map every affected OSD to its host, persistent device ids and service specification. Review automatic disk selection, capacity, encryption and shared devices. Use the supported [drive replacement](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=osds-replacing-osd-drive). | Safety before the irreversible removal, recovery, placement and client I/O. |
  | Server or OS disk | Tell [surviving disks from new media](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=operations-handling-node-failure). Move monitor, manager, gateway and administrative roles as needed. | Surviving OSDs and keys are preserved. |
  | Provided tiebreaker that moves to an installed Machine | Prepare a separate `Machine` with `spec.os.install` at an eligible third site and move the monitor role (MAINTENANCE-20). | The provided operating system and its disks are preserved. |

- **CEPH-164** For the release of a replacement (MAINTENANCE-4), the
  implementation MUST verify the cluster generation, the FSID, the completed
  hops, the current daemon digest and compatible host packages.
- **CEPH-165** The verification of a replacement MUST reject a daemon that
  still runs on a retired Ceph host (MAINTENANCE-11).
- **MAINTENANCE-20** Bootwright MUST keep one designated monitor-only
  tiebreaker in each stable topology, and both data sites fixed. It MUST show
  the changes to `spec.nodes`,
  `spec.stretch.arbiterMachineRef` and the affected placements
  together, and keep the old identity also when the wanted commit omits it. It
  MUST validate the operating system, network, credentials, location and
  package compatibility of the new host before a monitor placement changes.
- **MAINTENANCE-21** Before it records a new tiebreaker designation,
  Bootwright MUST observe the new monitor in quorum. Before it records the
  former monitor as retired, it MUST observe the monitor map. Then it checks
  stretch health, client endpoints, external storage access and the affected
  GitOps resources. It MUST NOT simulate a failure to enable a forced removal.

For a [failed
tiebreaker](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=mode-replacing-tiebreaker-new-monitor),
the operator follows the monitor procedure of the installed release. The move of
a healthy tiebreaker to another operating system needs a planned hand-off that
this release supports, or maintenance with the vendor's help whose result
Bootwright verifies.

### Sensitive effects

- **CEPH-69** Bootwright MUST list each effect of this table as a sensitive
  effect of its class, and name the identities of the last column
  (SAFETY-25).

  | Effect | Class | Names |
  | --- | --- | --- |
  | Creating an OSD on a disk that holds no OSD of this cluster | `data-loss` | The Machine and the disk's serial number or WWN. |
  | Removing an OSD with `ceph orch osd rm --replace` | `data-loss` | The Ceph host, the OSD id and the disk's serial number or WWN. |
  | Removing a Ceph host as offline | `data-loss` | The Ceph host and its OSDs. |
  | Removing the cluster | `data-loss` | What CEPH-65 names. |
  | Taking back a marked cluster that has no record | `trust` | The cluster and its FSID. |

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `ceph.change-unsupported` | blocked | CEPH-52: the request of a built cluster changed in a way that this version cannot apply in place and that its immutable digest does not hold, such as a change or removal of the applied sign-on. The note names `spec.config.dashboard.oidc` for the sign-on. | Put the declaration back to what the cluster was built with and run `bootwright apply`. Or build the cluster again, which loses its data: `bootwright destroy --kind StorageCluster --name <cluster>`, then `bootwright apply`. |

## Kinds

- `StorageCluster`
- `StorageCluster/implementation.yaml`
