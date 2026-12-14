# Bootwright refactoring plan

The first release should provision a single component or a multi-site
platform and stop at the requested ownership boundary. A separate Git service
is needed only for publication and GitOps. The operator can later extend the
same blueprint, hand selected resources to Git and restore from independent
material.

Start with the [overview](README.md). The [specifications](specs/README.md)
define behavior. The [backlog](BACKLOG.md) lists outstanding work by impact.
The [decision log](specs/decisions.md) records design choices and proposals.
The [blueprint design](api/v1alpha1/design.md) explains machine
inventory, network attachments, client identity, registries and Ceph releases.
The [YAML layout](specs/api/yaml.md) keeps each list item's fields together.

Use the [production scenario review](PRODUCTION.md) to choose failure
drills, compare local evidence with live results and identify when
an operator must take over.

## Qualification and operating limits

The [generated lifecycle matrix](LIFECYCLE.md) lists each kind's supported
paths. [Release qualification](QUALIFICATION.md) records the compatibility
manifest and executable acceptance phases. Review the [reference graph
test](internal/plan/reference_test.go) and placement checks with every
change to the cloud example. Keep live evidence independent of the source
tree. For a failed successor, [maintenance recovery](specs/lifecycle/plan.md#member-replacement)
requires positive native evidence before releasing the hold.

[Metro-DR](examples/metro-dr/README.md) packages cover P28 configuration
with separate operator gates. P29 still needs a tested independent Git
and management recovery design. A backup schedule or a passive role
cannot establish availability.

## Planned workflows awaiting implementation

### P07 Independent publication approval

[Publication checks](specs/gitops/compatibility.md#before-publication)
already consume a protected record. The missing part is the independent
producer, integration with branch protection and coordination across
repositories. Use one verification contract across server adapters. Keep
a thin provider-specific job for events, required checks and ref protection.
A repository-local job alone could approve edits to itself. A human-only
check cannot reliably repeat the render and dependency checks.

| Stage | Responsible party | Evidence and stop condition |
| --- | --- | --- |
| Enroll | Platform administrator | Pin server and project IDs, permitted refs, reviewer identities, protected runner image, policy and tool digests outside proposed Git content. Prove direct pushes and bypasses are denied. Block an unsupported server policy. |
| Freeze | Read-only resolver | Record the actual prospective merge result, base or verified absence, blueprint, dependency commits, packages, target IDs and credential versions. Include every consumer of changed shared files. Invalidate the whole set on drift. |
| Check | Isolated verifier | Run admission and `git check` in a clean, offline sandbox on immutable inputs. Disable hooks, plugins and candidate code. Compare identities, destinations, bootstrap order and permissions. No publish key, cluster credential or private input belongs here. |
| Review | Independent administrator | Inspect the rendered diff and any changed source, access, root or dependency. Check negative reads against sibling projects and blueprint. Sign the exact set and expiry using a trusted service outside the sandbox. |
| Stage | Trusted publisher | Verify signer, audience, freshness and exact set before installing the protected per-project record. Stage immutable candidate refs with conditional writes. No root follows a staging ref. |
| Compare | Trusted engine observer | Use a sync-disabled validation Application at the staged revision. Verify the controller and engine digests independently, including repo-server identity and generation. Bind attestations to each intermediate set. No engine evidence means no activation. |
| Promote | Trusted publisher | Hold affected reconciliation before the first watched write. Check all expected tips and grants before each conditional push. Read back every result, then release only after the complete set and engine evidence match. |
| Recover | Operator | Persist old and new pins, evidence digests, holds and observed receipts outside the candidate. Resume unchanged work after observing each ref. On an unexpected tip, expired proof or uncertain hold, keep writers paused and request new review. Never force a rollback. |

For the initial push, bind the grant to a verified absent branch and a
specific initial commit. For subsequent changes, require the protected
merge result and expected base. If the server rewrites the result after
review, verify it again before activation. The installer verifies the
signed envelope outside Bootwright, then writes only the fields accepted
by [the current consumer](internal/providers/publication.go). Keep the
signature and evidence independently auditable. The publisher cannot
review its own proposals. Bind consent to one context and promotion.
A retry may finish that promotion only while the original checks hold.

Deliver in three increments. First produce a portable manifest and a
read-only decision using fixtures for all server types. Next connect one
protected merge and one initial publication to the independent installer.
Finally exercise a multi-repository promotion with power loss before and
after each push and release. A stale dependency, changed renderer, forged
review, unapproved child or overbroad reader must block without publishing
unchecked content. Confirm ordinary reviewed changes still work with the
Bootwright controller offline.

### P12 Reconciliation after hub failover

Prefer an independently hosted management hub where available. A pair of
co-located virtual hubs reduces infrastructure cost but loses the active
hub and one workload site together. Keep the [four-cluster rehearsal](examples/metro-dr/README.md)
opt-in. Treat application recovery and hub replacement as separate events.
Moving an application with a healthy hub needs no Fleet change.

1. **Prepare.** Inventory hub and member IDs, import owner, Git endpoints,
   trust, credentials, root and child UIDs, reviewed commits and backup age.
   Agree on recovery time and acceptable age for management state, Git and
   workload data separately. Exercise a restore without the original hub.
2. **Contain.** Freeze promotion and affected reconciliations. Establish
   whether the original writer can still act. Prove isolation independently
   of the failed site. If the only Git endpoint was lost, restore it and
   verify exact revisions and reader scope before resuming GitOps.
3. **Recover management if necessary.** The operator uses ACM's documented
   activation procedure. Suspend reconciliation of passive sync first.
   Verify exclusive import ownership, every member ID, trusted storage
   profiles and usable management state. Never infer takeover from a timeout.
4. **Recover workloads separately.** The operator uses the vendor's
   [site recovery](specs/gitops/fleet.md#site-recovery) procedure, including
   storage fencing, application failover or relocation, data checks and
   traffic routing. Hub activation alone authorizes no storage operation.
5. **Reconcile.** Record a protected transition keyed by both hub IDs,
   evidence expiry and immutable pins. Explicitly review named bindings
   such as the backup schedule, Git server and policies. Update role-bound
   targets with the Fleet declaration after the native transition. Keep
   the old schedule and passive sync stopped until their replacements
   have been reviewed. Move only Fleet content under FLEET-11 to FLEET-13.
   Stage paused, journal each conditional transfer, recheck fencing and
   release one verified owner.
   Resume only after observing both sides. Keep ambiguous transfers held.
6. **Readmit.** Keep a returning hub isolated until stale children are
   removed without cascading deletes, superseded grants revoked and old
   writes disproved. Rebuild passive sync from the new owner. Require
   separate authorization for failback and a fresh protection check.

The packages supply prerequisites. Automatic transfer of existing children
remains open. Rehearse a partition, lost hub, duplicate imports, unavailable
Git, stale backup, return of the former owner, interruption after every
write and one subsequent Git change. Require independent native evidence
for [B19](BACKLOG.md).

## What works today

The [Go API](api/v1alpha1/README.md) reads typed documents, retains the
sources of inherited values and writes [block YAML](specs/api/yaml.md).
The [offline suite](api/v1alpha1/orchestration_test.go) resolves requested
add-on runs and checks infrastructure, Ceph, package dependencies and
GitOps routes against supplied descriptors. The CLI checks directories
with `validate --from-dir` and prints resolved documents with `--effective`.
`schema` exports both editor and effective views. [Binding plans](api/v1alpha1/delivery.go)
identify the managed server's bootstrap dependencies, including capabilities
required by a virtual cluster's host.

[Validation tests](internal/cli/validation_test.go) compare the diagnostics
from `validate`, `apply --dry-run` and `diff` for package inputs, provider
references, incompatible Secrets and a cycle through a guest cluster.
They also check multiple errors per add-on run and the source of an
overridden input. [Source tests](api/v1alpha1/origins_test.go) check that
inherited fields point to the file, path and line of the Environment default.
Admission preserves the authored files while resolving [literal](internal/desiredstate/blueprint/defaults.go)
and [derived defaults](api/v1alpha1/derived.go), including node names,
release channels, service listeners, BMC settings, NIC attachments, libvirt
bridge addresses and Ceph volume layouts. [Native request tests](internal/providers/ceph_layout_test.go)
check that the default RBD pool preserves the single-pool request.
[Field-table tests](api/v1alpha1/field_tables_test.go) compare both schema
views and exercise deliberately changed enum and conditional constraints.
[Deadline tests](internal/engine/deadline_test.go) check bounded observations.
Text and JSON identify the target, check, last observation and next action.

The [inventory tests](api/v1alpha1/inventory_test.go) cover exclusive
physical claims, network attachments and disconnected registry routes.
`validate --effective` reports egress inheritance and ordered pull locations.
[Ceph upgrade inputs](api/v1alpha1/ceph_pins.go) accept verified identities
for both ends of a hop. The [release driver](internal/providers/release.go)
resolves manifests by digest and passes the recorded cluster and daemon
identities to the upgrade package. Live hop verification remains open. A managed registry serves
read-only pulls. [Admission](api/v1alpha1/infrastructure_secrets.go)
refuses reuse of its writer Secret by pull clients or add-ons. The isolated
writer still needs an execution path. Disconnected replay remains blocked
pending DEC-90.

## Runtime implementation

The refactoring branch has one input contract. [Admission](internal/desiredstate/blueprint)
passes typed objects and resolved dependencies to the [planner](internal/plan).
The [CLI tests](internal/cli/cli_test.go) use private Git copies, review
changes before committing and exercise scoped previews against the cloud
example. A context may hold a draft that fails validation.
Use `git clone --name blueprint --output-dir <dir>` to review its
history and edit a working copy. The same command accepts the name of
a preloaded layer. Unpublished copies have no remote. The command refuses
a populated destination.

For an already published blueprint, preview `git update --from-dir
<dir> --dry-run`. The controller fetches into a temporary copy, checks the
proposed revision and shows the server base and dependency commits. A
[protected review](specs/gitops/compatibility.md#before-publication) is
required to push. Only a verified server result advances the active copy.
Use `--local` for an offline edit, then `git publish --dry-run` to
review pending fast-forwards. A diverged copy requires a separate decision.

For a published repository, `git publish --force --dry-run` lists
the displaced commits. A [single-use grant](specs/gitops/compatibility.md#before-publication)
and fresh consent are required to replace them. A failed or interrupted
push keeps publication blocked until the administrator proves the grant
closed. The [HTTPS fixture](internal/workspace/publication_test.go)
checks the lease, a write-only credential and the persistent barrier.
For managed GitLab, Bootwright also checks project identity and branch
protection through the REST API before and after the push. The independent
exception and closure service is required for both server types. Qualify
it with the intended Git service before live use.

[History tests](internal/cli/publish_test.go) cover refusal without an
independent review, offline changes, import previews, and removal of an
undeclared local copy. Import requires a verified branch that descends
from the recorded publication. It retains displaced history for operation
pins. Local deletion requires retirement of active consumers and publication
first. The controller treats every remaining commit as at risk. The
[private marks](internal/workspace/marks.go) track full apply and layer
compatibility. A changed dependency invalidates the displayed evidence.

[Provider binding](internal/providers) associates steps with their drivers.
The [engine](internal/engine) records intent before acting and observes the
result before completion. A missing driver blocks execution before any
provider acts. An ordered preview alone cannot establish native readiness.

The [controller](internal/controller) checks the executable and installed
runtime, tracks shipped packages separately from operator additions and
serializes setup against operations. A successful publication schedules
fetch-only synchronization for its context and branch. The
[controller tests](internal/controller/setup_test.go) exercise repeat setup,
modified runtimes, removal refusals and reuse of the offline Ansible runtime.
The optional [machine port test](tests/test_machine_ports.py) checks seven
OpenShift operations per provider with the installed role argument validator.

The [scratch test](internal/runner/scratch_test.go) checks the execution
directory against the Ansible module used by RHEL installations. The runner
creates a private directory under `/var/lib/bootwright-staging/runs` for
roles requiring executable storage. Credential files use separate
memory-backed storage. Test cleanup after a controller crash on an isolated
host.

The [power commands](internal/cli/power.go) use recorded machines and check
the provider before each change. The [KubeVirt test](internal/cli/kubevirt_native_test.go)
checks the host and VM identifiers, empty media, a forced restart and
a graceful stop. The Redfish and vSphere paths still need live qualification.
Direct media ejection requires a recorded insertion identity.

The [boundary test](internal/architecture/boundaries_test.go) follows
production imports from the API, planner and engine. The [routing tests](internal/plan/routing_test.go)
cover Fleet destinations and failed pinning. [Driver evidence](internal/providers/review_test.go)
and [consent tests](internal/cli/consent_test.go) check what the operator
authorizes and whether a second review preserves it.

The [engine tests](internal/engine/engine_test.go) cover independent work,
shared prerequisites, lost replies and a replan that would change an
unresolved dependency. A [continuation](internal/cli/pending_test.go) retains the
original scope, commits and credential versions. Each context currently
tracks one unfinished operation. See [B29](BACKLOG.md) for concurrent
operations within a context. A new operation can select a renewed credential.
[Timeout tests](internal/engine/deadline_test.go) verify that an interrupted
write retains its identity and that independent steps can finish. The
controller uses a 30-minute step limit unless the package sets another
duration. A timeout alone cannot prove a remote worker has stopped.

| Area | Offline evidence | Remaining acceptance |
| --- | --- | --- |
| Machine identity | [Physical checks](internal/providers/physical_test.go) compare the complete MAC set, UUID, serial and controller with the accepted proof. [Claims](internal/workspace/claims_test.go) exclude another context. [SSH trust](internal/cli/machine_test.go) uses a loopback server and the OpenSSH client. | Prove physical identity and storage on real hardware. Exercise trust changes, remote placement and privilege boundaries on isolated hosts. |
| Virtual machines | The [blank VM test](internal/cli/kubevirt_native_test.go) runs the embedded host and guest playbooks against a local TLS API fixture. It verifies a stopped machine, a repeat apply, encrypted recovery and deletion with a UID precondition. A pod using the disk blocks removal even after approval. | Qualify the external KubeVirt namespace and CDI storage on a real host. Verify managed hosts, guest installation and cluster membership. The [vSphere test](internal/providers/vsphere_test.go) verifies blank VM creation and refuses replacement disks and vCenters. The installer passes the pinned VM, VMDK and staging datastore to the vSphere port for a single-disk OpenShift guest. Qualify the SDK and boot sequence on vCenter. Complete multi-disk root selection, cloning and guest OS installation. |
| Libvirt | The [driver test](internal/providers/libvirt_test.go) exercises the pool, a stopped guest, TPM and disk layout, the combined guest capacity check, interrupted creation, power changes and retirement. The [XML test](tests/test_libvirt.py) checks the rendered domain against the native observer and rejects an altered disk, extra media or a changed owner. | Verify package installation and disk custody on an isolated KVM host. Test local and SSH placement, an existing bridge and real power transitions. Rehearse the [managed networks](examples/libvirt-lab/README.md), confirm routing and isolation after a reboot, and verify guest installation. |
| Retirement | [Engine tests](internal/engine/retire_test.go) check lost replies and prevent automatic recreation after forget. [Service tests](internal/cli/service_test.go) check dependency refusal and removal after deleting the declaration. | Verify live dependents and interrupted cleanup. Complete disk policies, cluster retirement, transfer withdrawal and isolation checks. |
| Managed services | [Service bindings](internal/services) prepare requests for DNS, NTP, proxy, registry and artifact serving. The [NTP scenario](internal/cli/service_test.go) uses synthetic native answers to test creation, replay and an upstream change. | Verify installation, ownership, firewall rules, endpoint readiness, change and retirement on isolated hosts. Verify SSH placement against an installed host and complete egress and image resolution. |
| Automation | The [runner](internal/runner/ansible_test.go) exercises the embedded collection’s result channel and collects OpenShift port observations from two local aliases in declared order. [Script checks](tests/test_scripts.py) parse the shipped automation. | Exercise the native playbooks against supported systems and verify the resulting identities. |
| Packages | The [delivery test](internal/renderer/seed_test.go) builds Kubernetes step folders from the cloud example and renders them with Helm and Kustomize. [Isolation tests](internal/providers/engine_trust_test.go) check that only the controller-local engine step reads its bundle. [Git checks](internal/workspace/git_content_test.go) reject credential manifests and private keys. [Layer tests](internal/delivery/layer_test.go) cover new paths, operator edits and deleted folders. [Application tests](internal/delivery/application_test.go) compare every generated child against the cloud example and reject unauthorized routes. | Validate live resources, protected publication, credential placement and verified transfer. Preserve edits at the published revisions. |
| Catalog | [CLI tests](internal/cli/catalog_test.go) check artifact admission, conflicting content and package export. [Deletion tests](internal/workspace/remove_values_test.go) cover pinned secrets, operation recovery and package consumers in other contexts. | Qualify large media, downloads, mirror fills and deletion under concurrent load. |
| Recovery | The [blank controller test](internal/cli/recovery_test.go) exercises encrypted backup, a receipt for an earlier point, key rotation, restore approval and reobservation. [Workspace tests](internal/workspace/recovery_test.go) check history, layers, retained identity and archive authentication. | Prove isolation, verify independent copies, verify restoration of live records and recover the Git service and vendor data. |

[Record tests](internal/workspace/records_test.go) exercise stale writers
before initial publication and after a completed operation. [Retry tests](internal/engine/engine_test.go)
keep dependents blocked while a worker can still change a partial allocation.

The [standalone rehearsal](internal/cli/recovery_test.go) substitutes the NTP
host and runs the CLI without a remote Git server. The initial install and
each change write once, including a change after restoring a blank controller.
The [multi-site rehearsal](internal/workspace/rehearsal_test.go) compares
scoped bootstrap with full application and covers a subsequent Git edit.

[Removal tests](internal/cli/service_test.go) resume an interrupted stop
only after the host proves the original claim. [Filesystem tests](tests/test_service_removal.py)
interrupt directory removal and verify that a replacement directory and a
link target survive. Native service and firewall checks still need a host.

### OpenShift network handover

Validate [network delivery](specs/gitops/packages.md#physical-and-virtual-network-delivery)
on shared and dedicated uplinks. Check the installation route, port
failover, storage source addresses, OVN bridge mappings, namespace
selection and guest migration. Rehearse interrupting and rolling back
a canary change while storage remains available. Repeat after an upgrade.

### Managed libvirt networks

Each Network has a separate definition and native UUID. The provider
owns the firewall units, trunk and VLAN connections. The [request test](internal/providers/libvirt_network_test.go)
checks the Go layout against the native routing and NetworkManager code.
The [native fixture](tests/test_libvirt.py) refuses removal if the saved
definition changed or a guest still names the network. Changes to the
set of managed networks currently block on an existing provider. Qualify
live additions, isolation, host restarts and teardown in a disposable lab.

### Interrupted OpenShift installation

The [runner test](internal/runner/ansible_test.go) checks local aliases,
per-node results and the collection’s decision immediately before boot.
The supervisor inherits the apply lock. A retry requires the original
request, machine identities, image digest and installation identity.
A matching API permits waiting. With no API, continuation requires
running nodes to present only the original image. New boot attempts
still need disk approval. A changed decision requires a new review.

[Recovery tests](internal/providers/install_resume_test.go) cover
unstarted media, changed ownership, replacement files and cleanup after
a verified installation. Exercise interruptions on each supported port,
including a lost reply after ejection. Missing boot evidence, conflicting
custody, a damaged installer directory or loss of all running nodes after
a possible handoff still block. Verify the recovery procedure on hardware
before relying on it.

### Changes after creation

The [KubeVirt rehearsal](internal/cli/kubevirt_native_test.go) edits the
profile from a 16 GiB disk to 32 GiB after allocating the guest. It
verifies the existing disk across repeat apply, backup, recovery and
retirement. [Port checks](tests/test_kubevirt_port.py) reject a replaced
VM, root DataVolume or claim before boot. Each new Machine takes the current profile. The
[planner checks](internal/plan/plan_test.go) distinguish an OpenShift
installer setting from a changed node identity. The
[engine tests](internal/engine/engine_test.go) check the initial-field note
and refuse to resume an uncertain write with changed creation settings.
Live cluster changes, field coverage across all kinds and restoration
after loss of a guest still require qualification.

[vSphere tests](internal/providers/vsphere_test.go) exercise allocation,
template pins and root selection. A managed RHEL guest must retain its
allocation receipt through enrollment. Verify the BIOS UUID, VMDK WWN,
unique SSH identity and network configuration on real guests.

[Worker enrollment](specs/base/openshift.md#adding-a-worker) uses a separate
join record for each new physical worker. The operator delivers and
ejects the private image and independently verifies both CSR keys.
[Join tests](internal/providers/join_test.go) check additive membership,
replacement requests, lost approval replies, certificate identity and
placement conflicts. Rehearse a real join and
interruption before use. Guest and encrypted worker expansion remain blocked.

### Replacing members and disks after an upgrade

The [replacement command](internal/cli/replace.go) implements an attended
transition under [DEC-98](specs/decisions.md#accepted). Prepare the successor
separately. Review the final inventory, complete the supported native
procedure and verify the resulting membership. Bootwright records the
two approvals and observes the result. It issues no destructive vendor
commands. See [the procedure and proof format](specs/lifecycle/plan.md#member-replacement).

The first implementation handles one original bare-metal OpenShift member
or a verified later worker, one Ceph host including a stretch
tiebreaker, or one data device. Keep distinct machine names, one site per
role and stable ordering. Concurrent failures, in-place identity reuse,
incomplete join histories and unverified releases require separate
qualification. The [offline tests](internal/providers/day2_test.go)
exercise inventory and evidence checks. Live rehearsals remain open.

**Choose the release from the surviving cluster.** If installed at X and
upgraded to Y, repair at the verified completed Y. Keep X for reconstruction.
A pending Git target Z grants no upgrade permission. For OpenShift verify
cluster identity, completed payload and current pool configuration. For
Ceph verify the cluster generation, FSID, completed hops, current daemon
digest and compatible host packages. The [host layout](internal/providers/ceph_layout.go)
and [image selection](internal/providers/ceph_job.go) currently read the
installation release. Resolve the repair inputs independently. Suspend
conflicting upgrades. An interrupted upgrade requires a vendor recovery
assessment before resuming either operation.

**Review and resume.** Keep the final membership in the blueprint. Use
a dedicated replacement operation that compares the last verified inventory
with the desired revision. Pin the cluster, old and new identities, role,
hardware, version evidence, dependencies and authorized effects. A missing
declaration, a changed serial number or a reused name grants no permission.
Keep temporary overlap in the operation record. Ordinary `apply` and broad
undeclared cleanup cannot initiate a swap. Preserve [removal safeguards](specs/lifecycle/destroy.md#a-member-leaving)
and require separate authorization for erasure.

| Case | Vendor procedure and completion evidence |
| --- | --- |
| Physical worker or infra node, including a failed boot disk | Check local volumes, virtual machines, disruption budgets and available capacity. Drain or prove isolation. Use the running cluster's [node-image flow](specs/base/openshift.md#adding-a-worker) for supported joins. Verify the new hardware, CSR keys, Node UID, pool convergence, placement and workloads. Retire the old membership explicitly. |
| Control-plane server or system disk | Keep DEC-77's fixed membership guard. Route a single loss with quorum to the [matching etcd procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index). Require independent verification of the new member. Quorum loss enters disaster recovery. |
| Ceph data disk, DB or WAL | Map every affected OSD to its host, persistent device IDs and service specification. Review automatic disk selection, capacity, encryption and shared-device impact. Use the supported [drive replacement](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=osds-replacing-osd-drive) and verify safety before irreversible removal. Check recovery, placement and client I/O. |
| Ceph server or OS disk | Distinguish [surviving disks from new media](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=operations-handling-node-failure). Preserve surviving OSDs and keys. Move monitor, manager, gateway and administrative roles as needed. Loss of the original bootstrap host never authorizes another bootstrap. |
| Provided tiebreaker moving to managed RHEL | Prepare a separate `Machine` with `spec.os.install` at an eligible third site. Transfer the monitor role as described below. Preserve the provided OS and its disks. |
| Several failures or a returning server | Recalculate quorum, failure-domain budgets, capacity and fencing after each change. Quarantine returning identities. Stop for vendor recovery if another change could lose data or quorum. |

**Stretch tiebreaker.** Retain one designated monitor-only tiebreaker in
each stable topology and keep both data sites fixed. Preview the change to
`spec.topology.hosts`, `spec.topology.stretch.tiebreakerMachineRef` and
affected placements together. Preserve the old identity even when the
desired revision omits it. Validate the new OS, network, credentials,
location and package compatibility before changing monitor placement.

For a [failed tiebreaker](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=mode-replacing-tiebreaker-new-monitor),
follow the installed vendor release's monitor procedure. Verify the new
monitor in quorum before changing the designation, then verify the
monitor map before retiring the former monitor. For a healthy OS migration,
require a supported planned handoff for that release. Otherwise let the
operator perform vendor-assisted maintenance and verify the result before
accepting it. Never simulate failure to enable forced removal. Reconcile
intended monitor placement and check stretch health, client endpoints,
external storage access and affected GitOps resources.

**Acceptance before release.** Exercise X → Y with Z pending, same-name
hardware reuse, shared DB loss, unavailable disk keys, a second site
failure and a healthy or failed arbiter. Interrupt each native change,
including immediately after designation. Resume from observed identities
without repeating effects. Prove a second `apply` is idle, no upgrade hop
repeats and the next verified recovery point restores the new inventory.
Extend [B2, B7, B14, B17, B19 and B21](BACKLOG.md) with this rehearsal.
Keep unsupported platform and release combinations blocked.

### Retirement

Select a recorded add-on run by binding and target. A
[retention check](internal/cli/disposition.go) verifies the original
blueprint, package digest, prerequisites and any layer revision.
`--disposition retain` preserves those references and the active owner.
[Direct retirement](internal/providers/retirement.go) verifies resource
identities and restricts direct deletion to exclusive ConfigMaps and
opaque Secrets. [Withdrawal](internal/providers/withdrawal.go) checks the
reviewed deletion commit, branch lease, root convergence, child identity
and live inventory. A separate approval gates the [Ceph export inverse](internal/providers/export_retirement.go).
A missing inverse, outstanding hold or ambiguous inventory blocks removal.
Rehearse each disposition through interruption and rebuild, including
the interaction between operator removal and credential revocation.

### Git server selection

The [examples](examples/git-servers/README.md) use a stable repository
reference across managed packages. [Planner tests](internal/plan/plan_test.go)
exercise bootstrap before management enrollment, transfer and refusal of
a substituted adapter package. [API tests](api/v1alpha1/orchestration_test.go)
exercise existing GitHub and GitLab endpoints with separate credentials.
The [Gitea fixture](addons/gitea/driver/integration_test.go) exercises
two private repositories, protected publication, reader isolation and
rotation with a local vendor binary. Qualify both packages on OpenShift
and each external service with independent project reviews.

### Controller tools

DEC-81 pins [controller tools](specs/base/controller.md#client-tools)
per operation. Qualify each supported family against real vendor artifacts,
host API versions and the deployed engine before production use. Exercise
revocation during a retry and a mismatch in the independent render review.

### Release selection

The [release tests](internal/cli/versions_test.go) edit a pinned release
folder and exercise the choice between direct installation and replay
before any write. A mismatched new installation needs a
[review of the build and route](specs/gitops/versions.md#rebuild-evidence).
The [updater fixture](internal/providers/replay_test.go) covers a lost
reply, a withdrawn recommendation and the handoff of the native
`ClusterVersion`. Live acceptance still requires a vendor-supported
route, independent verification and a Git-only change on a running cluster.

The [catalog tests](internal/providers/olm_test.go) render the cloud
example's approval targets, including the engine Subscription requested
through ACM. [InstallPlan tests](internal/providers/resources_test.go)
reject a different CSV source or a later plan. B15 still needs live
evidence from the operator and OLM.

[Registry tests](internal/cli/secure_services_test.go) reject a consumer
that reuses the managed mirror's writer Secret through another registry.
B16 still needs the isolated writer for mirror fills and a disconnected
rehearsal with release signatures. DEC-90 remains a proposal.

### Operator access and inspection

The [session tests](internal/cli/machine_test.go) exercise a loopback SSH
server, including the first trust decision, a changed endpoint, a command
with empty arguments, the remote status and an independent login check.
The [transfer tests](internal/runner/copy_test.go) use a local SFTP server.
The [cluster client tests](internal/runner/session_test.go) check stream
ownership, temporary credentials, isolation and cleanup. Verify all three
paths with the installed controller and supported guest images.

An administrator can preview and replace the [local session policy](specs/trust/access.md).
The [policy tests](internal/cli/policy_test.go) cover target expansion and
preservation of an active policy after refusal. The [delegated entry](internal/cli/delegate.go)
requires verified sudo parentage and a named context.
[Admission tests](internal/cli/delegate_test.go) and [loopback SSH tests](internal/cli/machine_test.go)
cover B9. They verify a permitted command and deny mixed batches, unapplied
label grants and reused context names before lending credentials. An expanded
cluster needs a completed join and a matching Node UID for every addition.
DEC-95 binds policy to the immutable context ID. Qualify the installed sudo rule, account
directory and audit log on an isolated controller before enabling it.

[Disk discovery](internal/providers/discover.go) uses Redfish or an
independently supplied [RAM-only inventory](scripts/inspect-root.py).
Installation requires a fresh proof of a blank root disk. The operator
boots the trusted inspection image and authenticates the result. [Media release](internal/providers/insert.go) requires
the interrupted OpenShift attempt and a completed insertion receipt. The
adapter checks the private address digest or native volume identity at
release. Missing evidence blocks ejection from an occupied slot.

[Reader repair](internal/providers/repair.go) requires independent
authorization for every recorded project. It verifies fetch access in
disposable copies before changing the controller's reader selection.
For managed GitLab, [the recovery test](internal/providers/managed_repair_test.go)
simulates failed revocation, retries without a second token and refuses a
different project or grant. Run `git sync` before continuing.
[Grant rotation](internal/providers/rotation.go) prepares replacement
writer and reader grants and verifies every recorded publication.
Retiring the old grants requires an independent copy and review.
[GitLab API tests](internal/providers/gitlab_api_test.go) check that a
conflicting token history blocks revocation and that a retry preserves
the replacement grants.
[Trust tests](internal/providers/authority_test.go) exercise dual CA
distribution and recovery during overlap. Qualify repair, rotation and
revocation on a live installation with a temporarily offline consumer.

### Staging and handoff

The [planner](internal/plan/plan.go) orders one protected stage per layer
before its child Applications. A [conditional push](internal/workspace/publication.go)
creates the staging ref without moving the watched branch. The independent
[review](specs/gitops/compatibility.md#before-publication) names that ref.
Before promotion the [publication driver](internal/providers/staging.go)
checks all selected pairs sharing the branch. A changed base stops the push.
The [transfer tests](internal/providers/transfer_test.go) exercise the
revision transition and reject a replacement child or changed render.

[Operator tests](internal/providers/gitops_defaults_test.go) cover a fresh
namespace and the UIDs of operator-created objects. The [placement tests](internal/providers/resources_test.go)
cover interrupted creation, a missing Secret and refusal of a changed
identity. The [engine reader tests](internal/providers/engine_reader_test.go)
exercise Git over local HTTPS and check the repo-server ownership chain
with synthetic Kubernetes responses. Qualify the installed operator's
manager names, resource ownership and repo-server image. Rehearse a live
addition, interruption during activation, revision tracking and a Git-only
change with the controller offline.

### Ceph capacity changes

[Worker tests](tests/test_ceph_capacity.py) exercise RBD expansion, a lost
reply and a CephFS quota change. [Receipt tests](internal/providers/ceph_objects_test.go)
separate mutable capacity from the native ID, filesystem path and placement.
Verify the byte sizes, quota enforcement and dependent client access on
a supported cluster. Pool changes, group quotas and storage retirement
still need work.

### Offline lifecycle rehearsal

Run `./scripts/go test -count=1 -v ./internal/workspace -run '^TestPlatformRehearsal$'`
to exercise one service, the libvirt lab, fleets of 3 and 64 guests and
the multi-site cloud. The [rehearsal](internal/workspace/rehearsal_test.go)
uses real input resolution, local Git commits, scheduling and saved state.
A simulated provider loses a reply. The test restores the operation,
checks every dependency and rejects duplicate effects. The cloud case
also checks that scoped bootstrap commits the local folders before adoption
and that a Git-only edit changes the planned content for both consumers.

[CLI previews](internal/cli/bootstrap_test.go) check fresh installation
without Git publication. Live acceptance below still requires vendor
systems and evidence of reconciliation.

### Release blockers

[TestLifecycle](internal/cli/cli_test.go) binds all 236 steps of the
cloud example and rejects any attempt to contact a live system. Run
`./scripts/go test -count=1 -v ./internal/cli -run '^TestLifecycle$'`
to check coverage after changing the graph. A bound driver may still
refuse an unsupported configuration or missing evidence.

| Path | Executable coverage | Acceptance still required |
| --- | --- | --- |
| Machines and clusters | Physical claims, managed KubeVirt, RHEL and OpenShift installation, fleet declarations | Validate hardware and install media, verify host enrollment, test lost replies and qualify the supported installer versions. |
| Ceph | [Native request checks](internal/providers/ceph_layout_test.go) exercise seven hosts, one cluster, three service groups, eight pools, a filesystem and a gateway. Additional fixtures validate placement, erasure coding, RBD images, subvolumes, clients, S3 users and buckets, NFS exports, SMB resources, manager settings, RBD mirroring and NVMe/TCP requests. [RGW worker tests](tests/test_ceph_objects.py) cover private key delivery, interrupted writes, display names, policy changes and signed HTTPS requests over local sockets. | Exercise native install, stretch failure, gateway recovery, release transitions and storage retirement. Verify the native IDs of pools, filesystems, images and subvolumes. Qualify initial object keys with exclusive RGW administration and verify S3 operations at the live endpoint. Complete key rotation, object retirement and other storage changes. Verify multi-pool mirroring, interruptions and peer synchronization. |
| Delivery | Package playbooks, Kubernetes resources, credential placement, manual approvals, GitLab provisioning, child adoption and route activation | Prove effective grants, isolation, revision tracking, handoff and a Git-only change against real engines. |
| Git | [Seed tests](internal/workspace/stage_test.go) check reproducible commits. [HTTPS tests](internal/workspace/publication_test.go) exercise a lost push reply, fetch, replay and divergence. | Verify project protection and credentials on GitLab. Verify timer scheduling and stopping. Qualify protected history replacement on managed GitLab. Rehearse writer rotation and recovery. Verify the independent checker and successful online edits with real branch policy. |

Before a rehearsal provision independent [inventory evidence](specs/base/machines.md),
[package verification keys](specs/trust/trust.md) and
[repository approvals](specs/gitops/compatibility.md). These inputs live
outside the blueprint. Binding coverage excludes other provider combinations,
controller installation, upgrades, teardown and disaster recovery.

Unsupported steps block the operation before the first write.
Inspect `result.plan.objects` in a JSON preview. Each step includes its
decision and any blocking reason. External networks are declarations.
Their records establish which settings the planner admitted, without
claiming connectivity or changing a switch. An immutable change blocks
both the offline comparison and execution.

[Backup checks](internal/providers/backup.go) use the last completed
selection and recorded reader access to check published heads and
application revisions. If the local point is incomplete or the remote
observations fail, keep the archive as evidence and retain the last
complete independent copy for recovery.

A local archive is limited to 32 MiB. It carries the local Git histories,
operation state, SSH host pins, encrypted keyring and referenced packages. The passphrase
must be stored independently. A copy receipt currently uses the same
passphrase to open the earlier archive. Restore onto a blank controller or use `recovery restore --replace`
for the same context identity. Inspect `status`. Before even previewing
remote recovery, have an independent administrator verify fencing or
rehearsal isolation and install the short-lived [controller review](specs/lifecycle/state.md#controller-review)
for this activation. A new restore needs a new review. The [replacement tests](internal/cli/recovery_test.go)
preserve an edited draft while reobserving the chosen point. The implementation
keeps newer credential versions and refuses conflicting operation or
retirement evidence. Context deletion checks native ownership, claims
and local history before accepting the exact reviewed loss.
For an unpublished service the recovery plan can restore missing resources.
A managed machine, cluster or published repository requires in-place
verification of the entire surviving graph. The selected commits must match
a completed apply. Later drafts retain their own branch heads. Supply external backup references for each managed
Git server, OpenShift cluster and Ceph cluster. Reinstall independent
approvals on the replacement controller. Bootwright verifies each recorded
identity, credential version and native receipt before reclaiming any
machine. A missing service or changed revision blocks this path.

For simultaneous loss, first fence old writers, hold reconciliation and
restore vendor data and repository identities independently. Restoring
missing managed history requires separate [publication and loss evidence](specs/lifecycle/state.md#disaster-recovery). The
[history recovery step](internal/providers/history_restore.go) recreates
only missing managed branches using the approved copy. Repeat recovery
to verify the surviving graph. Exercise stale reviews, a lost push reply
and branch divergence in isolation before relying on recovery.

With Git alone, the attended [reconstruction path](specs/lifecycle/state.md#a-controller-without-a-backup)
can recover private branch histories under the independently retained
context ID. The [HTTPS fixture](internal/workspace/reconstruct_test.go)
checks refusal without proof, partial availability, cancellation and
duplicate owner IDs. DEC-85 remains a proposal. A fenced controller and a
reviewed repository list are prerequisites. Re-establishing ownership and
credentials for the running platform is separate work.

The [placement tests](internal/providers/placement_test.go) check SSH
placement on an installed Machine and one image resolution per tag.
Offline comparison and retirement reuse recorded digests. Verify live
container replacement, firewall ownership and image access via the
selected proxy before approving service changes.

The [media fixture](internal/providers/media_test.go) verifies HTTPS with
a declared CA, detects a changed image between approval and admission and
reuses a local copy by digest. The [Ceph routing tests](internal/providers/ceph_layout_test.go)
check direct destinations and selected CONNECT endpoints. The
[package acquisition fixture](tests/test_ceph_proxy.py) exercises a verified
HTTPS proxy with a private CA and Basic authentication. It checks that the
repository receives no proxy credential and refuses either incorrect CA.
Qualify package downloads on a managed host. Registry pulls and Call Home
still require a direct route or an unauthenticated HTTP CONNECT endpoint.

Remaining work follows the dependency graph.

1. Verify controller installation, account selection, claims and the local
   service on an isolated host. Qualify delegated access and complete RAM-only discovery,
   machine provisioning, managed services and provider observations.
2. Exercise Ceph and OpenShift installation and upgrade on the pinned graph.
   Verify retained disk identity and authorize live changes by field class.
3. Verify package actions, private outputs and protected publication with
   managed GitLab. Exercise adoption, outage handling and recovery.
4. Verify the documented commands and complete retirement, backup and restore. Run the
   acceptance cases below before using the build on a live platform.

## Provisioning acceptance

Run these cases before the full platform rehearsal. Use the same planner,
preview, consent, records and recovery path for each.

1. Start with the [standalone service](examples/standalone/README.md). Prove
   one verified install, a repeat with zero writes, one scoped live change
   and recovery on an isolated controller. No remote Git request, engine,
   root, publication or sync timer is needed.
2. Provision a [blank VM](examples/blank-vm/README.md) and an installed VM. Lose the creation reply and
   repeat the request. Correlate the recorded creation with the disk before
   installation. An unrelated volume must stay untouched. Discover unknown
   physical identities separately before approving any write.
3. Start a standalone cluster. Follow the [direct delivery and transfer](examples/delivery/README.md)
   example with a verified external Git service. Interrupt
   before and after adoption. Verify the same native objects, no competing
   writer and a Git-only update while Bootwright is offline.
4. Select one cluster of the multi-site example. Compare the prerequisite
   plan against the expanded `--with-bindings` plan. Require adequate
   capacity and verify required spread. Refuse a repeated IP or a pool on
   an unreachable network before any host changes.

## End-to-end rehearsal

Use one small installation to test the whole operator journey. Keep a
known data sample and record the selected commits, owners and observed
results so that the same checks can run after a change or a restore.

- **Start without a Git server.** Review the local `blueprint` and
  packages. The preview should identify targets, sources, initial values,
  owners and effects. Confirm that missing dependencies and invalid
  upgrade routes block the affected work. Provision the hosting
  infrastructure and verify DNS, TLS, publication and engine access.
  Repeating the operation creates no duplicate resources. Run twice in
  separate contexts, first with empty generic folders ready for a merge,
  then with reviewed initial layer content and verified workloads. Record
  which services the add-ons created, which inputs came from outside and how to recover each one.
- **Transfer control.** Use one storage integration and one application.
  Interrupt the export and the hand-off. Merge a concurrent change and
  verify it cannot activate an unprepared child. Resume on the approved
  commits. Verify a Git-only change while Bootwright is offline.
- **Change a running platform.** Add a binding under a live root, rotate
  a credential, migrate a package and upgrade one target. Preserve edited
  overlays and completed upgrades. Exercise retain, detach and remove
  separately and verify each outcome on rebuild.
- **Recover from loss.** Distinguish a partition from confirmed Git loss.
  Rehearse Git loss with a surviving controller. Restore onto a blank
  controller after controller loss alone and after losing both services.
  Compare intended and observed versions, owners, credentials, service
  health and data. Measure elapsed time, the last recovered change and
  any loss. Approve the return to branch tracking and verify a new merge.

Use the [full example](examples/cloud-platform/README.md) to exercise both
hosting clusters, both hubs, shared storage and placement. For site loss
and return, qualify [Metro-DR](specs/gitops/fleet.md#site-recovery) separately.
Review vendor custom resources through GitOps. Rehearse hub restore and
verify one active writer, one hub per member and access to the correct data
and Git endpoint. The operator controls member import
and failover through the [fleet procedures](specs/gitops/fleet.md).

## Review criteria

- Complete the [permanent handover rehearsal](HANDOVER.md) with no
  controller access. Verify independent administration, a Git change and
  reversal, grant renewal, native maintenance, failover and restore.
  Record the vendor-supported interfaces and release combinations.
  Treat each unqualified dependency as a release blocker.

- Trace changes to an owning rule, failure result and scenario. Resolve
  any [proposal](specs/decisions.md#proposed) before relying on it in a
  live deployment. Exercise engine upgrades through the pinned package.
- Verify the [GitLab installation and credential flow](addons/gitlab/README.md)
  on a supported release. The [bootstrap test](internal/plan/plan_test.go)
  separates service readiness from Owner enrollment. The [HTTPS tests](internal/providers/gitlab_api_test.go)
  cover group and project creation, protection, grant separation and
  revocation. Rehearse the namespaced OpenShift manifest and REST flow
  on the intended cluster, including recovery after interrupted issuance.
- Before publication, [check the candidate](specs/gitops/compatibility.md#before-publication)
  with every affected target and matching dependency commit. Include shared
  templates. Preserve the approved set.
- Before destructive work, identify the owned targets, downstream consumers,
  data at risk and latest usable recovery point. Recheck [identity and
  consent](specs/lifecycle/safety.md) immediately before acting.
- Set recovery time and data loss limits per service. Identify who supplies
  the independent copies, keys and vendor procedures. Keep pending changes
  separate from the [selected recovery point](specs/lifecycle/state.md#disaster-recovery).
  Repeat the rehearsal when recovery inputs or procedures change.

## Offline verification

Run `make check` with the [development prerequisites](README.md#work-on-bootwright).
The API tests compare every field table with the structural schema, check
both schema views and exercise standalone and multi-site inputs.
The [fixture suite](tests/test_contracts.py) checks Applications, delegated
access, prerequisites, playbook entry points, Ceph inputs and the OpenShift
upgrade route. These tests use local files. Execution, vendor support,
recovery times and data integrity require live evidence.
