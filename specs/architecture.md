# Architecture

Bootwright runs on the controller. It plans explicit operations and
drives the vendor tools. GitOps engines run on the clusters and keep
reconciling when the controller is offline.

- **Area:** `architecture` (rules `ARCHITECTURE-n`)
- **Owns:** component boundaries, execution locations and shared interfaces
- **Related:** [product](product.md), [plan](lifecycle/plan.md),
  [controller](base/controller.md), [packages](gitops/packages.md),
  [engine](gitops/engine.md), [trust](trust/trust.md)

## Model

```
blueprint + catalog ─► admission ─► planner ◄─ pinned GitOps copies
                                      │
                                      ▼
               records ◄────► step executor ◄────► drivers ─► native tools and APIs

approved publication ─► Git server ─► GitOps engine ─► Kubernetes
verified recovery point ─► restore context ─► plan ─► verify survivors
```

### Responsibilities

| Component | Authority | Boundary |
| --- | --- | --- |
| [CLI](cli/cli.md) | Parse the request, present the plan, collect consent and report outcomes. | Leave step decisions to the step executor. |
| [Context store](lifecycle/state.md) | Persist context identity, operations, evidence, marks and host trust. | Keep secret values in the encrypted [keyring](trust/secrets.md). |
| [Catalog](trust/trust.md) | Share identified packages and artifacts across contexts. | Admit content before an operation uses it. |
| Admission | Resolve identities, dependencies, capabilities and delivery routes. | Reject ambiguous or conflicting owners. |
| [Planner](lifecycle/plan.md) | Pin inputs and order admitted steps and prerequisites. | Planning leaves native state unchanged. |
| Built-in kinds and [add-ons](gitops/packages.md) | Describe steps, vendor actions, evidence and dependencies. | Each owns its own effects. The planner orders work across owners. |
| [Step executor](lifecycle/apply.md) | Preview effects with drivers, prove authority, record intent, invoke actions and verify results. | Only the step executor assigns step outcomes and updates step records. |
| Runner | Execute one planned observation, action or undo through a supported interface. | Return evidence to the step executor. Never choose targets, versions or retries independently. |
| [Git copies](gitops/git.md) | Maintain history, seed content and publish approved changes. | Preserve operator edits and protected history. |
| [GitOps engine](gitops/engine.md) | Reconcile transferred content on the cluster. | Use only the granted repositories and destinations. |

### Execution locations

The controller runs the CLI, planner, step executor and runner. [Controller
setup](base/controller.md) supplies the execution environment. The
[safety contract](lifecycle/safety.md) governs physical claims shared
across contexts.

- **Infrastructure.** Resolve provider endpoints from
  [MachineProvider](base/providers.md) and physical controllers from
  [BareMetalHost](base/machines.md). Vendor installers and playbooks use
  the authorized [machine or cluster identity](trust/access.md).
  Each domain lists its supported tools and ownership evidence.
- **Kubernetes.** The controller builds step folders offline. The [renderer](../internal/renderer/render.go)
  invokes Helm or Kustomize within the approved grant. The controller drives
  the API for direct delivery, engine installation, the
  [bootstrap set](gitops/engine.md) and [release replay](gitops/versions.md).
  Transfer requires equivalent rendering and verified reconciliation.
- **Git.** The [server adapter](../addons/gitserver/contract.go) handles
  managed namespaces, repositories, protection and grants. The controller
  retains approvals, encryption, Git transport, publication and recovery.
  [External Git](gitops/git.md#the-server) remains operator-administered.

### Extension boundaries

Two contracts extend Bootwright, as [product](product.md#extension) states.
A package adds a component and needs no build
([PRODUCT-18](product.md)). A driver adds another vendor of a built-in
function behind the [driver contract](#driver-contract) and the seam of
that function in [Extension points](#extension-points). Admission, the
planner and the step executor select by kind, capability and driver
contract, and product knowledge outside a driver or a package only shrinks
(ARCHITECTURE-15, ARCHITECTURE-16). In the current build every driver is
compiled in. [PRODUCT-19](product.md) states the target and rests on the
proposal DEC-156.

A [package](gitops/packages.md) supplies a descriptor, templates and
optional playbooks. Adding one uses the existing step model. A new
machine backend or a trusted management adapter requires a controller
build under the current design. Each machine backend supplies a machine
port: a pin of its controller identity read from the record, and a
login lent by purpose. Power and installation read the same port and
keep their own checks. Only a matching shipped package can
select a managed Git adapter. Admission checks the shipped digest and
capability. The [adapter table](../addons/gitserver/registry/registry.go)
binds each shipped server package name to one factory at execution, so a
version bump needs no edit there. Adding a server requires a matching
package and a factory that passes the
[conformance suite](../addons/gitserver/gitservertest/suite.go). An imported
package cannot register one. The `gitOpsEngine` capability, not the package
name, selects the engine's install checks ([ENGINE-44](gitops/engine.md)).
See [DEC-5 and DEC-117](decisions.md) and the
[server contract](gitops/git.md#the-server).

#### Extension points

Each row is one table, registry or seam. The key is what a new entry is
looked up by. The guard is the test that fails when an entry is missing or
moves a recorded value, and `TestExtensionGuardsExist` fails for a guard that
names no test. Names in the key column are the code's own.

| Seam | Owner | Key | Guard |
| --- | --- | --- | --- |
| Machine backend union | [`MachineProviderSpec.Backend()`](../api/v1alpha1/provider_backend.go) and one `provider_<arm>.go` per arm: [baremetal](../api/v1alpha1/provider_baremetal.go), [libvirt](../api/v1alpha1/provider_libvirt.go), [vsphere](../api/v1alpha1/provider_vsphere.go), [kubevirt](../api/v1alpha1/provider_kubevirt.go) | `ProviderBackend.Name`; capability columns and the unexported `providerArm` method set | `TestSubstratesCoverEveryBackend`, `TestFixturesCoverEveryArm`, `TestPlanIdentityGolden` |
| Immutable provider identity | `ProviderBackend.Immutable()` | the arm name, each attachment name and the arm's `fixed()` values | `TestImmutableIdentityMatchesFieldTables` |
| Substrates table | [`substrates`](../internal/providers/substrates.go) | `Backend().Name` to `substrate{mac, tools}` | `TestSubstratesCoverEveryBackend` |
| Guest host | `runtime.machineHost` and the `machineHost` interface in [`substrates.go`](../internal/providers/substrates.go) | `substrateOf` name; `guest` and `hostNetwork` return a driver per step | `TestBindGolden` |
| Machine port | [`machinePort`](../internal/providers/machine_port.go) on `*physical`, `*domain`, `*sphereVM`, `*virtMachine` | `pin(record)` and `credentials(ctx, purpose, write)`; `portPurpose` selects the login | `TestMachinePortGolden`, `TestLibvirtMachinePort` |
| Runner playbook policy | [`books`](../internal/runner/books.go) | embedded playbook path to `Book{Path, Timeout, Inventory}`; `BookFor` refuses a path with no row | `TestUnknownBookIsRefused`, `TestBooksMatchTheOldPrefixRules` |
| Runner scratch list | [`scratchBooks`](../internal/runner/scratch.go) | exact playbook path | `TestLifecycleScratch`, `Playbooks.test_scratch_list_names_playbooks` in [`tests/test_cross_language.py`](../tests/test_cross_language.py) |
| Adapter result protocol | `phases`, `Decode` and `Run` in [`internal/adapterprotocol`](../internal/adapterprotocol/record.go) (ARCHITECTURE-17) | phase name to its exact members and the runners that admit it; the line and record limits are constants of `record.go` | `TestDecodeHoldsEachPhaseToItsExactFields`, `TestDecodeAdmitsEachRunnersPhasesOnly`, `TestTheDecoderAdmitsWhatTheSharedParityCasesSay` |
| Managed-service kinds | [`kinds`](../internal/services/kinds.go) | `api.Kind` to the row of image, play, slug, unit, variable prefix, listener, answer and compare facts | `TestManagedGolden` |
| Service membership | `api.ServiceMember` and `defaultPorts` in [`services.go`](../api/v1alpha1/services.go) | `ManagedBinding()` on a spec; `DefaultPort(kind)` | `TestServiceMemberGuard` |
| Ceph membership | `api.CephMember`, `IsCephKind`, `IsCephObject` in [`ceph_member.go`](../api/v1alpha1/ceph_member.go) | `CephClusterRef()` on a spec | `TestEveryCephKindIsClassified`, `TestCephKindsAreInTheLifecycleAndBuildArms` |
| Member machines | `MemberMachiner` in [`object.go`](../api/v1alpha1/object.go) | `MemberMachines()` on `OpenShiftClusterSpec` and `CephClusterSpec` | `TestOnlyClusterKindsHaveMemberMachines` |
| Git server contract | [`gitserver.Server`, `Repository`, `Factory`](../addons/gitserver/contract.go) | `Config`; optional `OwnerIssuer` | `TestGitServerConformance` and `TestFake`, which call `gitservertest.Run` |
| Typed grants | [`ControllerGrant`, `ReaderGrant`](../addons/gitserver/grant.go) | keyring parts; unknown keys survive `Decode` and `Encode` | `TestControllerGrantRoundTrip`, `TestReaderGrantRoundTrip` |
| Git server registry | [`serverAdapters`](../addons/gitserver/registry/registry.go) and `Lookup`; the shipped digest gate is `Package.Trusted` in [`servers.go`](../addons/servers.go) | shipped package name | `TestServerCatalog`, `TestTrustedGrantsOnlyShippedDigests` |
| Git server conformance | [`gitservertest`](../addons/gitserver/gitservertest/suite.go) with the in-memory `Fake` | `Run(t, Backend)` | each driver's `conformance_test.go`, `TestFake` |
| Git addresses | [`GitProjectURL`, `GitProjectKey`, `GitServerSpec.BaseURL`, `EngineRoot`, `EngineFilePath`](../api/v1alpha1/git_url.go) | server URL and project path | `TestGitProjectURLRules`, `TestGitURLGolden` |
| Lifecycle contract | [`plan.Contract`](../internal/plan/lifecycle.go): typed `Update`, `Replace`, `Remove`, `RecoveryEvidence`, `DataLoss`, `Pinned`, `Settable` | `api.Kind`; a zero enum prints as `invalid` | `TestContractGolden`, `TestLifecycleContracts`, `TestLifecycleEnumZeroIsInvalid`, `TestPinnedPartsAreSettable` |
| Kind registry | `documents` in [`object.go`](../api/v1alpha1/object.go) | `Kind` to location and spec type | `TestEveryKindIsPlannedOrDeclarationOnly` |
| Admission rank | `admissionOrder` in [`resolve.go`](../internal/desiredstate/blueprint/resolve.go) | each `Input` kind once | `TestAdmissionOrderRanksEveryInputKind`, `TestUnrankedKindIsRefused` |
| Cluster kinds | [`ClusterKinds`, `KubernetesKinds`, `Kind.IsCluster`, `Run.ClusterIdentity`](../api/v1alpha1/cluster_kinds.go) | `Kind` | `TestClusterKinds` |
| Package roles | [`RoleOf`](../api/v1alpha1/package_roles.go) | shipped package name | `TestPackageRolesNameShippedPackages` |
| Trust gate (TRUST-46) | `Package.Trusted(capability)` in [`servers.go`](../addons/servers.go) and admission in [`resolve.go`](../internal/desiredstate/blueprint/resolve.go) | capability or role, and the digest of the embedded catalog | `TestAdmissionRefusesUnshippedEngineAndRolePackages`, `TestTrustedGrantsOnlyShippedDigests` |
| OpenShift release grammar | [`openshift_release.go`](../api/v1alpha1/openshift_release.go) | version and channel text | `TestReleaseGrammar*` in `openshift_release_test.go` |
| OpenShift tools | [`openshift_tools.go`](../internal/providers/openshift_tools.go): `installerName`, `openshiftArtifacts`, `sameMinor` | tool artifact names | `TestRequiredToolKeysPinInstallerAndClientNames`, `TestInstallerAndArtifactNamesAreStable` |
| Install checkpoints | [`install_checkpoints.go`](../internal/providers/install_checkpoints.go): `bootIntent`, `installProof` | producer keys, output versions and part names of live records | `TestInstallCheckpointGolden`, `TestInstallCheckpointReaders` |
| Agent install | [`install_agent.go`](../internal/providers/install_agent.go) | the agent-based install work of one cluster | `TestRatchets` keeps it out of shared files |
| Ceph distribution | [`ceph_distribution.go`](../internal/providers/ceph_distribution.go): `cephDistribution`, `currentCephDistribution` | the one distribution value | `TestCephDistributionGolden` |
| Data Foundation catalog | [`fdf.go`](../internal/providers/fdf.go): `fdfCatalogImage`, `fdfRegistryImage` | image prefix | `TestRatchets` |
| Client tools | [`clientTools`](../internal/workspace/clienttools.go) | catalog artifact name; the `consumer` equals a `Backend().Name` for a substrate | `TestClientToolResolutionIsPinned`, `TestHelmMemberMatchesTheAnsibleProjection` |
| Disk identities | [`internal/diskid`](../internal/diskid/diskid.go) | serial, WWN and size validators; `MetadataClearWindow` | `TestIdentities`, `TestMetadataClearRegions` |
| Command policy | [`commandPolicy`](../internal/cli/command_policy.go) | command path to `commandRule{entry, maintenance, audit, delegate, localWhen}` | `TestCommandPolicyCoversEveryLeaf` |
| Open intents | `State.OpenIntents()` in [`engine.go`](../internal/engine/engine.go) | `Replacement`, `Rotation`; a gate asks `Intents.Any()` | `TestOpenIntentGates`, `TestOpenIntents` |
| Protected evidence files | `protected.Kind` in [`protected.go`](../internal/protected/protected.go): `Admit`, `Recheck`, `Load`, `Input` | directory under `/etc/bootwright` to sub-folder, lifetime and expiry | `TestEveryKindAdmitsOnlyItsContract`, `TestEveryEvidenceKindLoads` |
| Evidence windows | `reviewWindow` and `inspectionWindow` in [`freshness.go`](../internal/providers/freshness.go) | `freshWithin(checked, expires, now, window)` | `TestEvidenceWindowEdges` for the owner checks that remain after admission |
| Git execution | [`gitexec.Hardened`](../internal/workspace/gitexec/gitexec.go) | every Git subprocess takes its base | `TestGitExecsUseTheHardenedBase`, `TestHardenedBase` |
| Ratchets | [`internal/architecture`](../internal/architecture/ratchets_test.go) with the [baseline](../internal/architecture/testdata/ratchet-baseline.txt) | rule of [Ratchets](#ratchets) and shared file | `TestRatchets`, `TestRatchetScopeIsSpecified` |
| Package map | [Package map](#package-map) | production package path to its row | `TestPackageMap` |
| Driver contract | the interfaces of [Driver contract](#driver-contract) in [`internal/engine`](../internal/engine/engine.go) | interface name | `TestDriverContractIsSpecified` |
| Cross-language agreement | [`tests/test_cross_language.py`](../tests/test_cross_language.py) | playbook paths, service ids, Ceph roots and warning codes that Go and the collection both spell | `Playbooks.test_every_composed_playbook_exists`, `ServiceIds.test_no_file_spells_an_unknown_service_id`, `CephRoots.test_selected_roots_match_prerequisite_rows`, `WarningCodes.test_go_and_python_register_the_same_codes` |

A seam that no row names has one implementation and no table. Cut it when a
second implementation is planned, in that domain's change.

#### Recipes

Each step lists the files to touch and the check that fails until the step is
done. Run `./scripts/go test -count=1` on the named packages while editing, and
`make check` before delivery. A step that changes a hashed or persisted value
moves a golden. Regenerate it with `-update` only for a change you intend,
and name the moved value in the commit body.

**A machine substrate**

1. Add a pointer field and its schema to
   [`MachineProviderSpec`](../api/v1alpha1/providers.go), a case in
   `Backend()`, and a `provider_<arm>.go` file with `backend()` and the
   `providerArm` methods. `TestFixturesCoverEveryArm` fails until the arm
   has a plan fixture, and `TestImmutableIdentityMatchesFieldTables` until its
   immutable fields match the table in [providers](base/providers.md).
2. Add a `substrates` row in
   [`substrates.go`](../internal/providers/substrates.go) and a case in
   `runtime.machineHost` when the provider hosts guests.
   `TestSubstratesCoverEveryBackend` fails until the row exists.
3. Write the driver. Implement `machinePort` on each machine type and
   `machineHost` on the host. Add its power and install cases to
   `TestMachinePortGolden` (with its
   [golden](../internal/providers/testdata/machine-port.golden)) and its steps
   to `TestBindGolden`.
4. Add the playbooks `substrate/<arm>_*.yml` and one `books` row each in
   [`books.go`](../internal/runner/books.go). `TestUnknownBookIsRefused` and
   `Playbooks.test_every_playbook_has_a_caller_or_a_pending_reason` fail
   for a playbook with no row or caller. Add a client tool when the arm needs
   one (see the client-tool recipe).
5. Check `TestRatchets`: a driver file named for the product (`<arm>.go`) is
   outside the shared list, so a count in a shared file means the product
   knowledge belongs in that file.

**A Git server adapter**

1. Ship the package under `addons/<name>/` with a `gitServer` run and a
   `trustBundle` output (see the add-on recipe).
2. Write `addons/<name>/driver` implementing `gitserver.Server` and
   `Repository`, with `Config` for its connection. Keep grants typed through
   `ControllerGrant` and `ReaderGrant`.
3. Add one row to `serverAdapters` in
   [`registry.go`](../addons/gitserver/registry/registry.go). The shipped
   digest gate needs no edit. `TestServerCatalog` fails until each shipped
   `gitServer` package has a factory.
4. Call `gitservertest.Run` from the driver's `conformance_test.go` against a
   fake of the vendor API. The suite names each missing behavior.
5. Add an adapter section to [git](gitops/git.md) with its rules and a row to
   the [package table](gitops/packages.md). A shared spec names no adapter as
   the only one.

**A managed-service daemon**

1. For a new daemon of an existing kind, add the `kinds` facts it changes and
   its role variables under `ansible/`; an `ansible/` edit moves the bundle
   digest. For a new kind, add a row to `kinds` in
   [`kinds.go`](../internal/services/kinds.go), implement `api.ServiceMember`
   on its spec, add its `defaultPorts` entry and its `books` rows.
   `TestServiceMemberGuard` fails until the spec and the port agree.
2. Regenerate `internal/services/testdata/managed` with `-update`. A change
   to a row's image, play or prefix moves the request digest of live services,
   and the commit body names it.
3. Describe the kind in [services](base/services.md).

**A package role**

1. Add the role constant and one `packageRoles` row in
   [`package_roles.go`](../api/v1alpha1/package_roles.go).
   `TestPackageRolesNameShippedPackages` fails until a shipped package carries
   the name.
2. Ship the package. The embedded catalog digest grants the role through
   `Package.Trusted`, so no list holds a digest.
   `TestAdmissionRefusesUnshippedEngineAndRolePackages` fails for a copy
   that the build does not ship (TRUST-46).
3. Read the role with `RoleOf` at the one consumer. A name never grants a
   role anywhere else.

**A client tool**

1. Add a `clientTools` row in
   [`clienttools.go`](../internal/workspace/clienttools.go): consumer,
   members, format and, for a pinned default, version and SHA-256. A
   substrate's `consumer` equals its `Backend().Name`.
2. `TestClientToolResolutionIsPinned` fails until the pin resolves, and
   `TestHelmMemberMatchesTheAnsibleProjection` until the member names agree
   with the Ansible projection.
3. List the artifact in the substrate's tools when a substrate owns it
   (`substrate.tools` in `substrates.go`).

**A new kind**

1. Register the kind and its spec type in `documents`
   ([`object.go`](../api/v1alpha1/object.go)). Implement `CephMember`,
   `ServiceMember` or `MemberMachiner` when it belongs to one of those
   families. Add the kind to [kinds](api/kinds.md) and its field table.
2. Add the kind once to `admissionOrder`.
   `TestAdmissionOrderRanksEveryInputKind` fails otherwise.
3. Add its row to `plan.Contract`. `TestLifecycleContracts` and
   `TestContractGolden` fail until the row and the golden exist.
4. Classify it in `kindPlanning` and add the plan case that builds its steps.
   `TestEveryKindIsPlannedOrDeclarationOnly` fails until both exist.
5. Add the Bind case in
   [`bind.go`](../internal/providers/bind.go) that gives each of its steps a
   driver. `TestBindGolden` fails for a step with no driver.
6. Add the kind to `ClusterKinds` or `KubernetesKinds` when it is a cluster.

**A new add-on**

1. Create `addons/<name>/` with `addon.yaml`, `README.md` and the
   `ansible/` and `k8s/` trees it needs. The embed in
   [`catalog.go`](../addons/catalog.go) picks it up. Follow the
   [YAML rules](api/yaml.md) in each file.
2. Declare `requires` and `delivers` by capability. Add a row to the
   [package table](gitops/packages.md#the-default-add-ons) that names the add-on,
   its target, capabilities and purpose.
3. Add an `AddonBinding` example and run `python3 -I tests/test_contracts.py`.
   Pair each external effect with an observer, as the
   [add-on skill](../.agents/skills/addon-development/SKILL.md) describes.
4. A playbook of the package runs through `Package`, so it needs no `books`
   row. Run `make docs-check`: it fails on a table or link that does not match.

## Rules

### Component interfaces

- **ARCHITECTURE-10** Admission MUST resolve domain identities, dependencies
  and delivery destinations for each `blueprint` commit that a command reads.
  Planning, rendering and driver binding MUST use that result and MUST NOT
  derive a selection of their own. Outside the CLI, code MUST admit only a
  `blueprint` commit that a record, a completed operation or a recovery point
  names, the point that a backup is writing included. Native identity and
  authority still require live proof.
- **ARCHITECTURE-11** A production Go package MUST import, from this module,
  only packages in its own row of `Package map` or in a row above it.
- **ARCHITECTURE-18** A production Go package above the `Host libraries` row
  of `Package map` MUST NOT import `os/exec`, `net/http` or a package below
  `net/http`.
- **ARCHITECTURE-16** The step executor MUST reach a driver only through the
  interfaces of `Driver contract`, found by name and never through a concrete
  driver type or an anonymous method set.
- **ARCHITECTURE-19** A driver MUST observe or act only on the given step,
  within the caller's deadline.
- **ARCHITECTURE-20** Only a typed, recognized refusal may select a specific
  diagnostic. Bootwright MUST decide any other observation error as
  `unknown`.
- **ARCHITECTURE-12** Drivers MUST supply native evidence for sensitive
  effects. Gather the evidence in plan order before consent. The CLI
  presents the review and collects authorization. Presentation must
  preserve the evidence used to compute the acceptance ID.
- **ARCHITECTURE-15** Product knowledge in a shared file MUST only shrink.
  A test counts each pattern of `Ratchets` per shared file, and a count above
  the recorded maximum fails it.

#### Package map

Each production Go package of the module is in exactly one row. Dependencies
point up: a row never imports a row below it. Test files and the build tools
under `scripts/tools` are outside the map. `<name>` stands for one path
element, and an entry that ends in `/...` covers that package and the
packages below it.

| Row | Packages | Holds |
| --- | --- | --- |
| Pure libraries | `internal/canonicaljson`, `internal/diagnostics`, `internal/diskid`, `internal/parallel`, `internal/yamlformat` | Helpers that open no file, start no process and call no network. |
| Contract | `api/v1alpha1`, `specs` | The kinds with their defaults and validation, and the embedded command and diagnostic tables. |
| Admission | `addons`, `internal/delivery`, `internal/desiredstate`, `internal/desiredstate/blueprint`, `internal/desiredstate/yamlstream` | Decoding, the embedded catalog, admission and delivery routes. A new delivery rule belongs here. |
| Planner | `internal/plan` | Steps, requests, order and the lifecycle contract of each kind. |
| Step executor | `internal/engine` | Decisions, records and the driver contract. A new execution outcome belongs here. |
| Host libraries | `internal/nativeexec`, `internal/nativefs`, `internal/nativegate` | Files and processes of the controller host. |
| Context store | `addons/gitserver`, `addons/gitserver/gitservertest`, `internal/protected`, `internal/toolpolicy`, `internal/toolpolicy/signertest`, `internal/trust`, `internal/workspace`, `internal/workspace/gitexec` | Contexts, records, the keyring, Git copies, trust, evidence files, tool policy and the Git server contract. |
| Runner | `ansible`, `internal/adapterprotocol`, `internal/controller/runtimelock`, `internal/renderer`, `internal/runner` | Playbook, tool and render execution, and the result protocol. |
| Drivers | `addons/<name>/driver/...`, `addons/acm`, `addons/gitserver/registry`, `internal/anaconda`, `internal/providers`, `internal/services` | One driver per step, bound in [`bind.go`](../internal/providers/bind.go). A new vendor implements its capability here. |
| Controller setup | `internal/controller`, `internal/controller/ambientroute`, `internal/controller/privilege` | Installation, privilege and the proxy route of the controller host. |
| CLI | `cmd/bootwright`, `internal/cli`, `internal/desiredstate/inputfs`, `internal/workspace/invokerfs` | Commands, presentation, consent and the paths that an operator names. |

#### Driver contract

The names are those of [`internal/engine`](../internal/engine/engine.go), and
the table lists every interface that the package declares. A driver implements
`Driver` and any of `Keeper`, `exclusive`, `Remover`, `Detacher`, `Withdrawer`,
`Undoer` and `RemoteObserved`. `ActionCause`, `Remedy` and `AwaitingInput` describe errors
that it returns.

| Name | Methods | Purpose | A driver without it |
| --- | --- | --- | --- |
| `Driver` | `Observe`, `Act` | Observe the step read-only; create or change its thing. | Is no driver. |
| `Keeper` | `Keep` | Take an entry outside the context's records, such as a claim, right before a verified result is recorded and never in a preview. | Keeps nothing outside the records. |
| `exclusive` | `ExclusiveResource` | Name a native resource that two steps of one operation must not use at the same time. | Shares no such resource. |
| `Remover` | `Remove` | Remove what the record names, after proving native ownership. | Cannot be removed: the removal is refused before any effect. |
| `Detacher` | `Detach` | Release the driver's part of a thing that is detached. | Has nothing to release. |
| `Withdrawer` | `Withdrawal` | Name the reviewed commit that withdraws a binding, recorded before the removal acts. | Publishes no withdrawal. |
| `Undoer` | `Undo` | Name the package playbook that a removal runs ([PACKAGES-25](gitops/packages.md)). | Runs no playbook on removal. |
| `RemoteObserved` | `ObservesRemoteWork` | Declare that `Observe` shows whether remote work of an interrupted attempt still runs, so a stopped controller-local worker admits the stop ([SAFETY-61](lifecycle/safety.md)). | Needs a stop proof file after an interrupted attempt (SAFETY-56). |
| `ActionCause` | `ActionCause` | An error that `Act` returns gives the bounded, printable cause of the failed effect, with no secret value. | Its failure shows no cause. |
| `Remedy` | None: an error type | An error that `Observe` or `Act` returns wraps in it the instruction that resolves it, which may hold `<context>`; it replaces the generic next of the blocked or stalled check. | Its failure shows the generic next of its check. |
| `AwaitingInput` | None: an error value | `Observe` returns it when an input of a planned predecessor is not there yet. A step with needs that has not acted, or a `done` step that waits for a staged ref or for refreshed outputs, is then decided `prepare`. | Answers such a step as `unknown`. |

#### Ratchets

A shared file is a production Go file under `internal/engine`,
`internal/plan`, `internal/cli`, `internal/workspace` or `internal/delivery`,
or a file of `internal/providers` whose name does not start with a product:
`ceph_`, `openshift`, `kubevirt`, `libvirt`, `vsphere`, `physical`, `fdf` or
`install_agent`. Each rule counts one pattern per file.

| Rule | Counts | Also covers |
| --- | --- | --- |
| `addon-name` | A literal that is the name of a shipped add-on, or that an add-on name is compared with. | `api/v1alpha1` and the Go files at the top of `addons` |
| `cluster-kind-literal` | A literal that holds `OpenShiftCluster/`. | |
| `gitops-engine-name` | A literal that holds `argoproj` or `argocd`, in any case. | |
| `ibm-name` | A literal that holds `ibm`, in any case. | |
| `cpu-arch` | A literal that holds `x86_64` or `amd64`, or a use of `GOARCH`. | |
| `tool-artifact` | A literal with a path element that names a client tool artifact. | |
| `etc-bootwright` | A literal that holds `/etc/bootwright`. | |
| `driver-assertion` | A type assertion or type-switch case on a concrete driver type. | |
| `interface-probe` | A type assertion or type-switch case on an anonymous interface. | |
| `kind-prefix-test` | A prefix call with a literal kind prefix such as `Machine/`. | |
| `playbook-prefix` | A prefix call on a playbook path with a literal folder prefix. | `internal/runner` |
| `addons-import` | An import of `addons` or of a package below it. | |
| `anaconda-import` | An import of `internal/anaconda`. | |
| `admission-call` | A use of `blueprint.Resolve` (ARCHITECTURE-10). | every production package outside the `CLI` row of [Package map](#package-map) |

The [maximums](../internal/architecture/testdata/ratchet-baseline.txt) are one
table, and a file that is not in it has the maximum 0. A count below its
maximum passes and prompts the author to lower it. Raise a maximum only in
its own commit, which names the reason and the trigger.

### Vendor tools and steps

- **ARCHITECTURE-1** Bootwright MUST do every effect on a product through the
  documented tool, command or resource that the product's vendor offers for
  that effect. Use published APIs for management. A vendor shell or
  toolbox does not make private models, internal services or direct
  database writes a supported interface. Record the supported release,
  required permissions and recovery procedure before qualification.
- **ARCHITECTURE-2** Bootwright MUST drive a vendor tool for a built-in kind
  and for a package through the same runner. The runner's policy for each
  embedded playbook, its timeout and inventory layout, is one compiled table
  keyed by the playbook; an embedded playbook with no row does not run. A
  package playbook runs under the limits that its package declares
  ([packages](gitops/packages.md)). A playbook that needs private executable
  staging is named in a runner-owned list.
- **ARCHITECTURE-3** The runner MUST NOT start a step, use a target or use a
  version that the plan does not name.
- **ARCHITECTURE-4** If the runner returns no complete result for an act or
  an undo, Bootwright MUST record the step as `unknown`. The result of an
  embedded playbook is complete only when the runner decoded its final
  record, `completed` or `refused` (ARCHITECTURE-17), and every process that
  the playbook started has ended.
- **ARCHITECTURE-17** An embedded playbook MUST report to the runner only
  through the adapter result protocol: one canonical JSON record per line on
  its own result channel, apart from the playbook's output, with exactly the
  members that `phases` gives its phase and within the line and record limits
  of [`record.go`](../internal/adapterprotocol/record.go).
- **ARCHITECTURE-21** The runner MUST treat a record that breaks the adapter
  result protocol as no result, and MUST NOT take a result from the
  playbook's output or from its exit status alone.

Every effect of an operation is the act or undo of a step, and built-in kinds
and add-on runs share one step model ([plan](lifecycle/plan.md)). A playbook
reaches the postcondition of its step or fails. Only the step executor derives
the outcome.

### Secret values

- **ARCHITECTURE-5** On the controller, Bootwright MUST keep a secret value at
  rest only in the keyring or an encrypted backup. There are two exceptions,
  each for one attempt of one step: a temporary file with a secret value
  that the runner writes for that step
  ([SECRETS-3](trust/secrets.md), [PACKAGES-15](gitops/packages.md)), and
  private content that an ArtifactServer serves under a random path
  ([SERVICES-40](base/services.md)).
- **ARCHITECTURE-6** When a step ends, Bootwright MUST remove every temporary
  file with a secret value that the runner wrote for that step, on the
  controller and on each machine. Private content is removed when the work
  that needed it ends ([SERVICES-40](base/services.md)).
- **ARCHITECTURE-13** Before Bootwright writes a location that an exception
  of ARCHITECTURE-5 allows, on the controller, an ArtifactServer or a
  machine, it MUST record that location with the attempt in the operation
  record. The record holds the location, never the value.
- **ARCHITECTURE-14** When a command meets an attempt that did not end
  cleanly ([PLAN-16](lifecycle/plan.md)), Bootwright MUST remove every
  location that the attempt recorded under ARCHITECTURE-13, and record each
  removal, before any other step of that command acts. If a location cannot
  be reached or removed, Bootwright MUST keep the steps of that attempt
  blocked (`safety.unknown-state`), and the message names the location.

So the secret working files of a vendor tool live in the keyring between
steps, as produced values. A produced value is in the keyring before its step
is `done` ([secrets](trust/secrets.md)). Recovery depends on the last independently verified copy of the
[keyring and records](lifecycle/state.md).

### One flow

- **ARCHITECTURE-7** Bootwright MUST realize an object only with the provider
  that its declaration names and MUST NOT fall back to another one.

[PRODUCT-8](product.md) governs release differences. Changes to a release
or provider require a new plan.

### Nothing resident

- **ARCHITECTURE-8** While no command runs, Bootwright MUST NOT run a process
  on the controller other than the sync back that the timer of each context
  starts. A worker that a killed command left behind may run until it ends;
  its hold follows [SAFETY-37](lifecycle/safety.md).
- **ARCHITECTURE-9** Bootwright MUST NOT install a service, an agent or a
  timer of its own on a machine or in a cluster. This includes executable
  helpers invoked indirectly by native services. Generated configuration
  and passive ownership metadata may remain. Verify independent operation
  under [PRODUCT-13 and PRODUCT-14](product.md).

Between commands the timer refreshes published copies when any exist. Only the GitOps engine
converges Kubernetes resources from Git.

## Scenarios

### ARCHITECTURE-S1 A built-in kind and an add-on run in one plan

Proves: ARCHITECTURE-2, ARCHITECTURE-3.

- Given the seven Machines of `ceph-stretch`, and the binding `ceph-tuning`
  of the add-on `tuned-profile` on the Machines with the label `role: ceph`
- When the operator runs `bootwright apply`
- Then the plan installs the six data Machines and checks the provided arbiter
- And the `profile` step waits for its Machine to be ready
- And the runner starts the install playbooks and the playbook `profile` in
  the same way
- And each step has a record of the same form
- And a request for a target outside the plan is rejected before execution

### ARCHITECTURE-S2 The result of a playbook is lost

Proves: ARCHITECTURE-4.

- Given an operation in which the step `upgrade` of the add-on run of
  `ceph-upgrade-01` on `ceph-stretch` has started `ceph orch upgrade`
- When the Bootwright process on the controller is killed before the playbook
  returns its result
- Then the step is `unknown`, and nothing that needs it starts
- And the next `bootwright apply` observes the step before it acts

### ARCHITECTURE-S3 A playbook reads a secret value

Proves: ARCHITECTURE-5, ARCHITECTURE-6.

- Given a playbook step with a declared database password input
- When the step runs
- Then the playbook gets the value as a private file
- And after the step ends, no file with the value remains on the controller
- And the record holds the version id of the value, never the value

### ARCHITECTURE-S4 Only scheduled sync runs between commands

Proves: ARCHITECTURE-8, ARCHITECTURE-9.

- Given an operation of `apply` that ended with every object done
- When a person pushes a commit to `infra-basic` on the Git server
- Then only the sync back that the timer of the context starts fetches the
  commit into the copy
- And the engine on each cluster applies the change; Bootwright changes
  nothing on the clusters
- And no service, agent or timer of Bootwright exists on any Machine or in
  any cluster

### ARCHITECTURE-S5 Removal through the vendor's tool

Proves: ARCHITECTURE-1.

- Given the environment that this context built
- When the operator runs `bootwright destroy --all` and types the acceptance
  id at the question
- Then Bootwright removes `ceph-stretch` with `cephadm rm-cluster` on every
  Ceph host
- And it deletes no Ceph file and no Ceph daemon in any other way

### ARCHITECTURE-S6 A provider does not answer

Proves: ARCHITECTURE-7.

- Given the KubeVirt API of `ocp-east`, the host cluster of
  `kubevirt-ocp-east`, does not answer
- When the operator runs `bootwright apply`
- Then the Machines of `hub-east`, which `kubevirt-ocp-east` provides, are
  blocked as `unknown`, and so is `hub-east`
- And Bootwright creates none of them through `kubevirt-ocp-west` or any other
  provider
- And `hub-west` and its Machines continue

### ARCHITECTURE-S7 Driver refusal

Proves: ARCHITECTURE-20.

A driver wraps a typed refusal with local context. The step executor preserves
the approved diagnostic code. An ordinary vendor error containing the
same text yields `safety.unknown-state`. Neither result permits a write.

### ARCHITECTURE-S8 A reviewed source changes

Proves: ARCHITECTURE-12, SAFETY-19, SAFETY-20.

Review a service update with a new image digest. The effect includes
the old and proposed digests. Formatting the review twice leaves its
acceptance ID unchanged. A different proposed digest changes the ID.

### ARCHITECTURE-S9 The controller is killed during an install

Proves: ARCHITECTURE-13, ARCHITECTURE-14.

- Given `bootwright apply` installs `ceph-dc1-01`, and the operation record
  names the private path on the ArtifactServer `artifact-server` and the runner's
  temporary file that hold its LUKS passphrase
- When the Bootwright process on the controller is killed before the install
  ends
- Then the next `bootwright apply` removes both recorded locations, and
  records the removals, before any other step acts
- And if `artifact-server` does not answer, the step of `ceph-dc1-01` stays
  blocked with `safety.unknown-state`, and the message names the private path

### ARCHITECTURE-S10 A package imports a lower row

Proves: ARCHITECTURE-11, ARCHITECTURE-18.

- Given a change that makes `internal/plan` import `internal/workspace`
- When the architecture tests run
- Then `TestPackageMap` fails and names both packages with their rows
- And a new package that no row lists fails the same test until a row names it
- And `internal/engine` fails it when it imports `os/exec`

### ARCHITECTURE-S11 A playbook exits without its final record

Proves: ARCHITECTURE-4, ARCHITECTURE-21.

- Given an embedded playbook of an install step that exits with status 0 and
  wrote no `completed` record
- When the playbook ends
- Then the runner has no result, and the step stays `unknown`
- And a record with a member that its phase does not define gives the same
  answer

### ARCHITECTURE-S12 Sync back admits the recorded commit

Proves: ARCHITECTURE-10.

- Given a `done` publication of `infra-basic` recorded at blueprint commit A,
  and a later blueprint commit B that changes the route of `infra-basic`
- When the sync timer reads the recorded publication
- Then it admits commit A and uses the route of A, never the route of B
