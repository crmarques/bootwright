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

## Rules

### Component interfaces

- **ARCHITECTURE-10** Admission MUST resolve domain identities, dependencies
  and delivery destinations once per blueprint. Planning, rendering and
  driver binding consume those decisions. Only a new admission may change
  the selection. Native identity and authority still require live proof.
- **ARCHITECTURE-11** The planner and the step executor MUST remain
  independent of the CLI, concrete providers, the context store and vendor
  tools. The step executor owns the
  [driver contract](../internal/engine/engine.go). Each driver
  observes or acts on the given step within the caller's deadline. Only
  typed, recognized refusals may select a specific diagnostic. Treat other
  observation errors as unknown.
- **ARCHITECTURE-12** Drivers MUST supply native evidence for sensitive
  effects. Gather the evidence in plan order before consent. The CLI
  presents the review and collects authorization. Presentation must
  preserve the evidence used to compute the acceptance ID.
- **ARCHITECTURE-15** Product knowledge in a shared file MUST only shrink.
  A test counts, per rule and per shared file, the add-on names, kind-prefixed
  object ids, GitOps engine names, IBM names, CPU architectures, tool artifact
  names, controller paths, concrete driver assertions, anonymous interface
  probes, kind-prefix tests, playbook prefix tests and imports of an add-on
  package or `internal/anaconda`. A count above the recorded maximum fails the
  test. A count below it passes and prompts the author to lower the maximum.
  A change raises a maximum only in its own commit, which names the reason and
  the trigger.

The shared files are every production Go file under `internal/engine`,
`internal/plan`, `internal/cli`, `internal/workspace` and `internal/delivery`,
and each file of `internal/providers` whose name does not start with a
product: `ceph_`, `openshift`, `kubevirt`, `libvirt`, `vsphere`, `physical`,
`fdf` or `install_agent`. The add-on name rule also covers `api/v1alpha1` and
the Go files at the top of `addons`. The playbook prefix rule also covers
`internal/runner`. The
[maximums](../internal/architecture/testdata/ratchet-baseline.txt) are one
table, and a file that is not in it has the maximum 0.

Keep policy at the boundary that can enforce it. A new vendor implements
the affected capability at the [binding point](../internal/providers/bind.go).
A new delivery rule belongs in admission. A new execution outcome belongs
in the step executor. Indexes of Git content belong to one pinned tree and may
be discarded after the operation.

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
  keyed by the playbook; a playbook with no row does not run. A playbook that
  needs private executable staging is named in a runner-owned list.
- **ARCHITECTURE-3** The runner MUST NOT start a step, use a target or use a
  version that the plan does not name.
- **ARCHITECTURE-4** If the runner returns no complete result for an act or
  an undo, Bootwright MUST record the step as `unknown`.

Every effect is the act or undo of a step, and built-in kinds and add-on runs
share one step model ([plan](lifecycle/plan.md)). A playbook reaches the
postcondition of its step or fails. Only the step executor derives the outcome.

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
  cleanly ([SAFETY-37](lifecycle/safety.md)), Bootwright MUST remove every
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
  starts.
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

Proves: ARCHITECTURE-11.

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
