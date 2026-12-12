# Product

Bootwright builds a private cloud from declared infrastructure, starts GitOps
and helps the operator recover the platform as it evolves. Operators invoke
Bootwright for infrastructure changes. Argo CD continues to reconcile
Kubernetes content when the Bootwright controller is offline.

- **Area:** `product` (rules `PRODUCT-n`)
- **Owns:** product boundaries, principles and the operator journey
- **Related:** [architecture](architecture.md), [glossary](glossary.md),
  [decisions](decisions.md), [refactoring plan](../PLAN.md)

## Ownership

| Responsibility | Authority | How changes reach the platform |
| --- | --- | --- |
| Machines, operating systems, services, clusters and infrastructure bindings | The selected `blueprint` commit | The operator reviews the plan and invokes Bootwright. |
| Initial Kubernetes content | The package and its binding until the first write | Bootwright seeds the repository and prepares the hand-off. |
| Layer values, manifests and child Applications | The managed Git repositories | Argo CD reconciles eligible changes. |
| Installer actions, upgrades, placement and failover | Native tools and controllers | The operator or an authorized controller uses the vendor interface. |
| Recovery | The operator selects a verified recovery point | Bootwright rebuilds the infrastructure and restores GitOps. Data owners restore or reconnect persistent data. |

Bootwright retains the root Applications, projects and engine access to
Git. The [engine contract](gitops/engine.md) identifies retained objects
and follows [DEC-97](decisions.md) for the engine package itself.
[Secrets](trust/secrets.md) defines how credentials reach their consumers.
[The fleet contract](gitops/fleet.md) leaves active failover to the operator
and native systems.

## Operator journey

1. Prepare the controller with `bootwright install`. Register installation
   media and any additional [packages](gitops/packages.md).
2. From [the example directory](../examples/cloud-platform/README.md), run
   `bootwright context init --name cloud-platform --from-dir input-files`.
   Set or generate the required Secrets and run `bootwright validate`.
3. Review `bootwright apply --dry-run`. Confirm the actual targets,
   dependencies and sensitive effects before approving `bootwright apply`.
4. Bootwright drives the native installers and prepares the Git server.
   In the example the hosts of the virtual hubs need virtualization before
   GitLab can run. Bootwright publishes the repositories and starts the
   ordered hand-off once each engine can read them.
5. Verify the child Applications and services. Change a workload through
   a reviewed Git merge. Use a separate `blueprint` change and `apply` for
   infrastructure work.
6. Store an encrypted context backup outside the platform. Refresh the
   [recovery point](lifecycle/state.md) as repositories, credentials and
   data change. Rehearse a restore and test a new Git change afterwards.

## Rules

- **PRODUCT-1** Bootwright MUST read desired state from the selected
  commits, the catalog and the keyring. A command-line choice applies only
  to its operation. [Planning](lifecycle/plan.md) defines what is pinned.
- **PRODUCT-2** Bootwright MUST use a vendor's documented interface for
  each native action and prefer the declarative resource when both
  interfaces provide the required behavior.
- **PRODUCT-3** Bootwright MUST deliver Kubernetes step folders through
  the engine except for the engine itself, prerequisites of the
  [managed Git service](gitops/engine.md) and explicit
  [release replay](gitops/versions.md).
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
