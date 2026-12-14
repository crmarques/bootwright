# Product

Bootwright provisions infrastructure when the operator asks. The goal can
be a single component, a multi-site cloud or a verified transfer of selected
Kubernetes content to GitOps. The operator controls when to change, rebuild
or restore infrastructure. The engine reconciles transferred resources.

- **Area:** `product` (rules `PRODUCT-n`)
- **Owns:** product boundaries, principles and the operator journey
- **Related:** [architecture](architecture.md), [glossary](glossary.md),
  [decisions](decisions.md), [refactoring plan](../PLAN.md)

## Ownership

| Responsibility | Authority | How changes reach the platform |
| --- | --- | --- |
| Machines, operating systems, services, clusters and infrastructure bindings | The selected `blueprint` commit | The operator reviews the plan and invokes Bootwright. |
| Direct Kubernetes content | The pinned package, binding and explicit access policy | Bootwright verifies it on demand until an approved transfer. |
| Initial GitOps content | The package and its binding until the first write | Bootwright seeds the repository and prepares the hand-off. |
| Layer values, manifests and child Applications | The selected GitOps layer commits | Argo CD reconciles eligible changes. |
| Installer actions, upgrades, placement and failover | Native tools and controllers | The operator or an authorized controller uses the vendor interface. |
| Recovery | The operator selects a verified recovery point | Bootwright restores the infrastructure and any configured GitOps routes. Data owners restore or reconnect persistent data. |

During management, Bootwright retains control of root Applications,
projects and engine access to Git. The [engine contract](gitops/engine.md) identifies retained objects
and follows [DEC-97](decisions.md) for the engine package itself.
[Secrets](trust/secrets.md) defines how credentials reach their consumers.
[The fleet contract](gitops/fleet.md) leaves active failover to the operator
and native systems.

## Operator journey

For [one service](../examples/standalone/README.md), stop after provisioning
and verify the service itself. For one cluster in a larger blueprint,
[select its dependencies](lifecycle/plan.md#scope) and add optional bindings
only on request. For the whole platform, follow the steps below.

1. Prepare the [controller](base/controller.md), initialize a context,
   supply credentials and [validate](lifecycle/input.md) the blueprint.
2. Preview and approve the selected [plan](lifecycle/plan.md). Bootwright
   drives native installers and verifies the selected infrastructure.
3. For GitOps, [verify external Git or provision and enroll a managed
   service](gitops/git.md). Publish the selected layers and verify
   [hand-off](gitops/engine.md) for each destination.
4. Change infrastructure through the blueprint and an explicit operation.
   Change transferred content through reviewed merges.
5. Keep an independent [recovery point](lifecycle/state.md) current.
   Rehearse recovery and verify that the intended writers can resume.

The [platform example](../examples/cloud-platform/README.md) shows the
commands and dependencies for one topology.

## Rules

- **PRODUCT-1** Bootwright MUST read desired state from the selected
  commits, the catalog and the keyring. A command-line choice applies only
  to its operation. [Planning](lifecycle/plan.md) defines what is pinned.
- **PRODUCT-2** Bootwright MUST use a vendor's documented interface for
  each native action and prefer the declarative resource when both
  interfaces provide the required behavior.
- **PRODUCT-3** Bootwright MUST use the delivery owner of each
  [binding](gitops/bindings.md). It runs authorized direct steps and the
  engine package itself. For Git-owned steps only prerequisites of the
  [managed Git service](gitops/engine.md) and explicit
  [release replay](gitops/versions.md) can require direct execution.
- **PRODUCT-4** After seeding a value, Bootwright MUST read that value
  from the selected Git content on every subsequent operation, including
  a rebuild. Hand-off requires evidence of reconciliation and readiness.
- **PRODUCT-5** Bootwright MUST distinguish a rebuild from current intent
  from restoration of a selected recovery point. It MUST identify unavailable
  dependencies and pending changes before starting the affected work.
- **PRODUCT-6** Before changing or removing an existing resource, Bootwright
  MUST prove ownership and obtain the [required authorization](lifecycle/safety.md).
  An unanswered observation never proves absence.
- **PRODUCT-7** Bootwright MUST record the identity of [trusted content](trust/trust.md)
  automatically. Operators need not supply checksums.
- **PRODUCT-8** Bootwright MUST express differences between supported releases
  as data behind a common interface. During development only the current
  Bootwright contract is supported.
- **PRODUCT-9** Bootwright MUST schedule independent work concurrently
  where capacity permits. A dependency or an exclusive claim serializes
  only the affected steps.
- **PRODUCT-10** Bootwright MUST use the same package format and checks for
  default and operator-supplied add-ons.
- **PRODUCT-11** Bootwright MUST complete an infrastructure-only plan when
  its selected effects and prerequisites are verified. Require no remote
  Git service, engine or transfer unless the plan depends on one. Preserve
  local history, identity and recovery evidence after exit.
- **PRODUCT-12** A deployment MUST report which goals were verified,
  which dependencies were supplied externally and which writer controls
  each result. An empty GitOps path proves no workload was delivered.
- **PRODUCT-13** A completed deployment MUST support permanent operation
  without the Bootwright executable, workspace, keyring or scheduled jobs.
  Installed services may depend on each other. They MUST NOT call back to
  Bootwright or require its code for restart, reconciliation, renewal,
  expansion, upgrade or restore. Reject Bootwright API objects and their
  CRDs in rendered cluster content. Passive ownership marks are allowed.
  Provisioning evidence alone does not prove operational independence.
- **PRODUCT-14** Before retiring Bootwright, the operator MUST establish
  independent administration, renewal and recovery for every retained
  service, including those on the controller host. Freeze Bootwright
  writes before assuming management of retained objects. Reconcile any
  subsequent native changes before authorizing another Bootwright write.
  See the [handover checks](../HANDOVER.md).

- **PRODUCT-15** The [reference manifest](../qualification.json) MUST
  distinguish implemented paths, offline-tested combinations, live-qualified
  releases and explicit exclusions. A change to an installation or Git
  target requires a fresh comparison. A live qualification requires
  independent evidence for that exact deployment and release.
- **PRODUCT-16** [Acceptance exercises](../QUALIFICATION.md) MUST default
  to reads and previews. Require an explicit phase and disposable context
  identity for writes, separate consent for destructive tests and the
  command's own approval. Collect only redacted outcomes. Never treat a
  preview, a partial transition or a deliberate interruption as proof of
  a completed deployment.

## Scenarios

### PRODUCT-S1 A first installation

Proves: PRODUCT-1, PRODUCT-2, PRODUCT-3, PRODUCT-9, PRODUCT-10.

Given the example inputs and required external services, an approved
`apply` starts independent installs together. It prepares the hosting
clusters and the Git server before enabling consumers of Git. Each selected
application has a verified owner.

### PRODUCT-S2 A change after hand-off

Proves: PRODUCT-4.

With Bootwright offline, a merge changes the MetalLB pool on one cluster.
Argo CD applies it. A later `apply` preserves the edited pool and reports
where the value is managed.

### PRODUCT-S3 Loss and recovery

Proves: PRODUCT-5, PRODUCT-6, PRODUCT-7.

During a partition the old server remains of unknown state. After confirmed
loss the operator restores independent material on a new controller. A
pending infrastructure upgrade stays pending. Surviving resources are
identified before any writes and engines regain access to the recovered Git
service. Missing data backups remain visible as a recovery gap.

### PRODUCT-S4 One service

Proves: PRODUCT-1, PRODUCT-11, PRODUCT-12.

Given the standalone time service and an assigned address, an approved
apply verifies a response and records the unit. Repeating the operation
performs no write. No remote Git service is contacted.

### PRODUCT-S5 Infrastructure first

Proves: PRODUCT-3, PRODUCT-4, PRODUCT-11, PRODUCT-12.

Given a running cluster and an eligible direct package, provision it and
verify its native resources without Git. Later transfer it to a declared
layer. A merge changes the running content with Bootwright offline. If Git
becomes unavailable, Bootwright leaves the transferred content alone.

### PRODUCT-S6 Permanent handover

Proves: PRODUCT-2, PRODUCT-13, PRODUCT-14.

After verified transfer, remove controller access in a rehearsal. Using
independent accounts, apply and revert a reviewed layer change, renew a
repository credential, restart a manager and exercise native maintenance.
Recover a service in isolation from its own backups. A missing key, a
required controller job or a dependency on a Bootwright executable fails
the rehearsal. The operator can keep Bootwright recovery material offline.

### PRODUCT-S7 Two supported releases

Proves: PRODUCT-2, PRODUCT-8, PRODUCT-10.

Plan two clusters at different supported releases using the same package
contract. Each plan selects the declared tool and release data. Removing
one required tool blocks its consumer without substituting another release.

### PRODUCT-S8 Rehearse the reference deployment

Proves: PRODUCT-15, PRODUCT-16.

Select both workload clusters, their virtual hubs and the stretched
storage cluster. Verify the [required dependency paths](../internal/plan/reference_test.go).
Change one installer version without updating the manifest and confirm the
comparison fails. In an isolated rehearsal verify a repeat with no writes.
A missing child revision or a retirement approved for a different context
must stop its phase without issuing a removal.
