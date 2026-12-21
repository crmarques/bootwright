# Product

Bootwright is a platform bootstrap tool and a lifecycle orchestrator. The
operator declares desired state at a high level through Bootwright's API
kinds. Bootwright plans the ordered steps, drives each vendor's own tool
for every effect, verifies the result and records the evidence. GitOps is
a first-class delivery route: Bootwright transfers selected Kubernetes
content to an engine, which reconciles it without Bootwright. Bootwright
runs only when the operator asks and can be retired after a verified
handover.

- **Area:** `product` (rules `PRODUCT-n`)
- **Owns:** product identity, responsibilities and their limits, ownership,
  the extension contract, principles and the operator journey
- **Related:** [architecture](architecture.md), [glossary](glossary.md),
  [decisions](decisions.md), [refactoring plan](../PLAN.md)

## What Bootwright is

| Property | Meaning | Contract |
| --- | --- | --- |
| Bootstrap from desired state | An approved `apply` builds what the plan selects, from one service to a whole platform, starting from machines, a controller and a `blueprint`. It needs no management cluster and no Git service that already exists. | PRODUCT-1, PRODUCT-11, [DEC-25](decisions.md) |
| A high-level API | The operator writes [kinds](api/kinds.md) that state intent: what must exist, where, and what it depends on. A setting that Bootwright has no need to read stays in the vendor's own format. | PRODUCT-17, [DEC-8](decisions.md) |
| A planned flow of steps | Bootwright derives the steps and their order from the declared objects and from what each add-on requires and delivers. No install order is fixed in advance. | [plan](lifecycle/plan.md), [DEC-9](decisions.md) |
| Vendor tools for every effect | Bootwright calls the tool, command or resource that the vendor documents. It never implements what a vendor tool does. | PRODUCT-2, [ARCHITECTURE-1](architecture.md), [DEC-1](decisions.md) |
| GitOps as a first-class route | A binding delivers the Kubernetes content of an add-on through Git and an engine, or keeps it direct until an approved transfer. Bootwright seeds the repositories, installs the engine and proves each hand-off. A plan that selects no GitOps route needs none. | PRODUCT-3, PRODUCT-4, PRODUCT-11, [DEC-2](decisions.md) |
| A lifecycle orchestrator | After the first build, the same flow of plan, consent, apply and verify serves change, upgrade, member replacement, credential rotation, rebuild, recovery and removal. Each one is an explicit operation. | PRODUCT-5, PRODUCT-6, [lifecycle support](../LIFECYCLE.md) |
| Standard extensions | A package adds support for a component. A driver adds support for another vendor of a built-in function. | PRODUCT-10, PRODUCT-18, PRODUCT-19 |
| Nothing resident | Bootwright is a command on the controller. It installs no agent or service of its own and can be retired. | [ARCHITECTURE-8 and ARCHITECTURE-9](architecture.md), PRODUCT-13 |

## Responsibilities

Bootwright coordinates. The vendor's product does the work, and the
operator decides.

### What Bootwright does

| Responsibility | What it covers | Owner |
| --- | --- | --- |
| Admit desired state | Decode the input strictly, resolve references and refuse an invalid `blueprint` before any change. | [input](lifecycle/input.md), [objects](api/objects.md) |
| Plan | Select the scope, order the steps by dependency and capability, and show every effect before it happens. | [plan](lifecycle/plan.md) |
| Obtain consent | Bind the operator's approval to the exact plan. Demand ownership proof before a change or a removal. | [safety](lifecycle/safety.md) |
| Drive vendor tools | Compose each tool's input from desired state, run the tool and wait for its documented result. | [architecture](architecture.md) |
| Verify and record | Mark a step done only when an observation proves the result and its ownership. Keep the evidence and resume interrupted work from it. | [PLAN-13](lifecycle/plan.md), [state](lifecycle/state.md) |
| Hold credentials | Generate, encrypt, place and rotate the Secret values that its steps need, for as long as Bootwright is in use. | [secrets](trust/secrets.md) |
| Establish GitOps | Provision or verify the Git service, seed and publish the layers, install the engine and prove each hand-off. | [git](gitops/git.md), [engine](gitops/engine.md) |
| Orchestrate the lifecycle | Run each change, upgrade request, replacement review, rotation and removal as an explicit operation with the same checks. | [apply](lifecycle/apply.md), [versions](gitops/versions.md), [maintenance](lifecycle/maintenance.md), [destroy](lifecycle/destroy.md) |
| Recover what it built | Back up and restore its own context. Rebuild infrastructure from current intent or from a selected recovery point. | PRODUCT-5, [state](lifecycle/state.md) |
| Report | State which goals were verified, what was supplied from outside and which writer controls each result. | PRODUCT-12 |

### What Bootwright does not do

| Not Bootwright's | Who is responsible | Contract |
| --- | --- | --- |
| The work of a product: installing, upgrading, scheduling, replicating or healing | The vendor's installer, updater and controllers. Bootwright requests and verifies. | [ARCHITECTURE-1](architecture.md), [VERSIONS-10 and VERSIONS-11](gitops/versions.md) |
| Continuous reconciliation and watching between commands | The GitOps engine and the vendor controllers | [ARCHITECTURE-8](architecture.md), [DEC-2](decisions.md) |
| Content after its hand-off | The reviewers of the GitOps layer and the engine | PRODUCT-4, [DEC-3](decisions.md) |
| Infrastructure change on a merge or a timer | The operator, who starts each operation | [DEC-17](decisions.md) |
| Failover, failback, fencing and hub activation | The operator and the vendor controllers | [FLEET-4 and FLEET-16](gitops/fleet.md) |
| Importing member clusters into a hub | The import owner that the Fleet names | [FLEET-14](gitops/fleet.md) |
| Destructive vendor commands of a member or disk replacement | The operator, who follows the vendor procedure. Bootwright reviews and verifies. | [maintenance](lifecycle/maintenance.md) |
| Backup and restore of persistent data and of hubs | The data owners and the vendor's backup procedure | [FLEET-17](gitops/fleet.md), [state](lifecycle/state.md) |
| Anything it cannot prove it owns | Whoever created it. Bootwright reports it as `foreign`. | [SAFETY-2](lifecycle/safety.md) |
| What a provider only names: physical machines, existing bridges, vCenter objects, templates, storage classes, host clusters | The provider's administrator | [PROVIDERS-4](base/providers.md) |
| External services and external Git: provisioning, administration and removal | Their operators. Bootwright reads the declaration and verifies what its plan needs. | [SERVICES-2](base/services.md), [GIT-57](gitops/git.md) |
| Physical networks, cabling, switches and addresses assigned outside the `blueprint` | The network's administrator | [networks](base/networks.md) |
| Obtaining vendor support, licences and subscriptions | The operator, with each vendor | [CEPH-43](base/ceph.md), [qualification](../QUALIFICATION.md) |
| Approval policy, separation of duties and the people behind each approval | The operator's organization | [safety](lifecycle/safety.md#protected-evidence-files) |
| An independent copy of recovery material and the schedule of backups and renewals | The operator | [state](lifecycle/state.md), [handover](../HANDOVER.md) |
| Operation after a permanent handover | The operator, with the vendor tools and the engine | PRODUCT-13, PRODUCT-14 |

### What this build supports

The contract is generic. The current build ships these implementations.
The [reference manifest](../qualification.json) states which combinations
have evidence (PRODUCT-15).

| Function | Shipped implementation | Owner |
| --- | --- | --- |
| Controller | An x86_64 host of the Fedora or RHEL family | [controller](base/controller.md) |
| Machine providers | Bare metal, libvirt, vSphere and KubeVirt | [providers](base/providers.md) |
| Operating system | RHEL | [os](base/os.md) |
| Kubernetes cluster | OpenShift through the agent-based installer | [openshift](base/openshift.md) |
| Storage cluster | IBM Storage Ceph through cephadm | [ceph](base/ceph.md) |
| Git service | Managed GitLab or Gitea, or existing GitHub or GitLab repositories over HTTPS | [git](gitops/git.md) |
| GitOps engine | Argo CD through the Red Hat OpenShift GitOps OLM operator | [engine](gitops/engine.md) |
| Basic services | DNS, time, proxy, artifact server and registry, built by Bootwright or supplied from outside | [services](base/services.md) |
| Components | The [default add-ons](gitops/packages.md#the-default-add-ons) and any package that the operator adds | [packages](gitops/packages.md) |

## Stages

A deployment moves through three stages. Hand-off is decided per binding.
Permanent handover is decided for the whole context.

| Stage | Begins | Bootwright writes | Others write |
| --- | --- | --- | --- |
| Provisioning | An approved `apply` | Everything that the plan selects | Nothing in the plan's scope |
| Management | The verified result of each step, and the verified hand-off of each transferred binding | Infrastructure, on an explicit operation. Retained GitOps objects: root Applications, projects, engine access to Git and the engine package. | The engine applies merged layer changes. Vendor controllers run their products. The operator uses vendor tools for what the table above leaves outside. |
| After permanent handover | The operator completes the [handover checks](../HANDOVER.md) and stops Bootwright writes | Nothing | The operator, with the vendor tools and the engine |

No command records a permanent handover yet ([B162](../BACKLOG.md)).
Stopping Bootwright writes is the operator's procedure (PRODUCT-14).

## Ownership

Each row answers five questions for one class of thing: where its desired
state lives, who changes it, how a change arrives, how it is recovered and
what remains without Bootwright.

| Responsibility | Authority | How changes reach the platform | Recovery | Without Bootwright |
| --- | --- | --- | --- | --- |
| Machines, operating systems, services, clusters and infrastructure bindings | The selected `blueprint` commit | The operator reviews the plan and invokes Bootwright. | Bootwright rebuilds from current intent or restores a recovery point. | It keeps running. The operator changes it with the vendor tools. |
| Direct Kubernetes content | The pinned package, binding and explicit access policy | Bootwright verifies it on demand until an approved transfer. | Bootwright applies the pinned package again. | It keeps running and nothing reapplies it. |
| Initial GitOps content | The package and its binding until the first write | Bootwright seeds the repository and prepares the hand-off. | From Git. Bootwright never writes a seeded value again (PRODUCT-4). | It is layer content, as the next row states. |
| Layer values, manifests and child Applications | The selected GitOps layer commits | Argo CD reconciles eligible changes. | From the Git history. The engine applies the selected commits again. | Unchanged |
| Root Applications, projects, engine access to Git and the engine package | The selected `blueprint` commit and the engine package | The operator invokes Bootwright. | Bootwright restores the configured GitOps routes. | The operator administers them after the [handover checks](../HANDOVER.md). |
| Installer actions, upgrades, placement and failover | Vendor tools and controllers | The operator or an authorized controller uses the vendor interface. | The vendor procedure | Unchanged |
| Persistent data | The data owners | The vendor's own interface | The data owners restore or reconnect it. | Unchanged |
| Recovery | The operator selects a verified recovery point | Bootwright restores the infrastructure and any configured GitOps routes. | From an independent copy of the backup, which the operator keeps | Each service is recovered from its own backups ([handover](../HANDOVER.md)). |

During management, Bootwright retains control of root Applications,
projects and engine access to Git. The [engine contract](gitops/engine.md) identifies retained objects
and follows [DEC-97](decisions.md) for the engine package itself.
[Secrets](trust/secrets.md) defines how credentials reach their consumers.
[The fleet contract](gitops/fleet.md) leaves active failover to the operator
and vendor systems.

## Extension

Support for something new arrives through one of two standard contracts.
What other tools call a plug-in is an add-on here.

| What is new | Contract | What the author supplies | Needs a Bootwright build |
| --- | --- | --- | --- |
| A component on a cluster, a fleet, a storage cluster or a machine | An [add-on package](gitops/packages.md) | A descriptor with inputs, required and delivered capabilities, steps, checks and removal. Helm or Kustomize content and playbooks that call the vendor's tool. | No (PRODUCT-18) |
| Another vendor of a built-in function: a machine provider, an operating system, a cluster distribution, a storage cluster, a Git server or a GitOps engine | A [driver](architecture.md#extension-boundaries) behind that function's contract | The driver and its conformance evidence | Yes in the current build. PRODUCT-19 states the target. |

Admission reserves the `gitOpsEngine` capability and the shipped package
roles to packages of the build ([TRUST-46](trust/trust.md)). A package that
the build does not ship needs the operator's consent at its first run in
each context ([TRUST-44](trust/trust.md)). Package code runs with the
controller's privilege until an isolated runner exists
([TRUST-43](trust/trust.md), [DEC-102](decisions.md)).

## Operator journey

For [one service](../examples/standalone/README.md), stop after provisioning
and verify the service itself. For one cluster in a larger blueprint,
[select its dependencies](lifecycle/plan.md#scope) and add optional bindings
only on request. For the whole platform, follow the steps below.

1. Prepare the [controller](base/controller.md), initialize a context,
   supply credentials and [validate](lifecycle/input.md) the blueprint.
2. Preview and approve the selected [plan](lifecycle/plan.md). Bootwright
   drives the vendor installers and verifies the selected infrastructure.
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
  without the Bootwright executable, context, keyring or scheduled jobs.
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

- **PRODUCT-17** An operator-written kind MUST declare intent and MUST NOT
  copy a vendor's configuration surface. Bootwright MUST give a kind a field
  only when it needs the value to admit, order, compose a required vendor
  input, verify, protect or prove ownership of an effect. Any other product
  setting travels unchanged in the vendor's own document where a kind
  accepts one, travels as an add-on input, or stays with the vendor tool.
- **PRODUCT-18** Bootwright MUST accept support for a new component as a
  package alone. A package that names one
  [target kind](gitops/packages.md#target-kinds) and passes the package
  checks MUST run without a Bootwright build and without a change to an API
  kind. [TRUST-46](trust/trust.md) names the capability and the roles that
  stay with the build.
- **PRODUCT-19** Support for another vendor of a built-in function MUST
  arrive as one driver behind that function's published contract, proved by
  the contract's conformance suite. It MUST NOT require a change to
  admission, the planner or the step executor, or a Bootwright build.
  Rests on DEC-156.
- **PRODUCT-20** Bootwright MUST NOT take on a responsibility that the
  table of `What Bootwright does not do` gives to someone else. A change of
  that boundary changes the table and the [decision log](decisions.md)
  first.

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

### PRODUCT-S9 A setting that only the product reads

Proves: PRODUCT-2, PRODUCT-17, NETWORKS-20.

A machine's interface configuration carries an NMState key that no
Bootwright rule names. The composed NMState reaches NMState with that key
unchanged, and no Bootwright field was added for it. A proposed field that
holds an optional tuning value of one product, and that no step reads to
admit, order, verify or protect an effect, is refused in review. The
review names the vendor document or the add-on input that carries the
value.

### PRODUCT-S10 A component the build does not ship

Proves: PRODUCT-10, PRODUCT-18, TRUST-44.

The operator packs a descriptor, a Helm chart and one playbook for a
component that Bootwright has never seen, and adds the package with
`catalog addon add`. A binding selects one cluster. The plan places the
add-on run after the add-on that delivers its required capability and asks
for consent to the package's first run in this context. After `apply` the
component's own check passes. No Bootwright build and no change to a kind
was needed.

### PRODUCT-S11 A second Git server vendor

Proves: PRODUCT-19, ARCHITECTURE-16.

A driver for a Git server product that the build does not ship passes the
Git server conformance suite. A binding selects it for the managed Git
service. Admission, the planner and the step executor are unchanged, and
the plan orders its steps as for a shipped server. A failing conformance
case refuses the driver before any plan can select it.

### PRODUCT-S12 Asked to fail over

Proves: PRODUCT-20, FLEET-4, FLEET-16.

A site is lost while a binding targets a Fleet. Bootwright starts no
failover, activates no hub and issues no fencing command. The table of
`What Bootwright does not do` names the operator and the vendor
controllers. After a person fails over, the operator declares the new
active hub, and the declaration only records the fact.
