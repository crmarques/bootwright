# GitOps engine: scenarios

Rules: [engine](engine.md).

### ENGINE-S1 First hand-off of a workload cluster

Proves: ENGINE-22, ENGINE-24, ENGINE-26, ENGINE-30, ENGINE-31, ENGINE-32,
ENGINE-33, ENGINE-52.

- Given `east` with its engine, and `infra` published on `git`
- And the add-on run of `ingress` on `east` is due
- When the operator runs `bootwright apply`
- Then the plan lists the read login of the engine on `east` as a `trust`
  effect
- And Bootwright creates the root limits and the layer limits, and places that
  login
- And it creates the child of `ingress`, pinned to the commit that holds its
  step folder, and waits until the step is `done`
- And when every step of `east` and `infra` is `done`, it creates the root,
  verifies the transfer and records the commit of each healthy child

### ENGINE-S2 The Git server's add-on runs on `hub`

Proves: ENGINE-12, ENGINE-14, ENGINE-15, ENGINE-20, ENGINE-29.

- Given `hub` installed with its engine, and no Git server yet
- When the operator runs `bootwright apply`
- Then Bootwright builds the step folders of `storage` and `git-service` from
  its copies and applies them to `hub` without the engine
- And the engine files of these add-on runs have `selfHeal: false`
- And at the hand-off the engine tracks those resources with no other change

### ENGINE-S3 A `k8s` step that no GitOpsBinding covers

Proves: ENGINE-8.

- Given the destination of the `GitOpsBinding` `infra` selects only
  `role: workload`
- And the binding `storage` still selects `east`, `west` and `hub`
- When the operator runs `bootwright validate`
- Then it is refused with `engine.not-bound`, which names `storage`, `hub` and
  `infra`

### ENGINE-S4 A new binding after the hand-off

Proves: ENGINE-30, ENGINE-33, ENGINE-34, ENGINE-35.

- Given a live root on `east`, and a new run of `storage` there that exports a
  login from `store`, places it as a Secret, and then applies a Git step
- When the operator interrupts the operation after the export
- Then no child is active before the Secret is placed
- And the continued operation verifies the export, places the Secret and runs
  the pinned child
- And if the publication succeeded before another interruption, the continued
  operation verifies the live children and records the transfer without a new
  export

### ENGINE-S5 A person changes a step folder

Proves: ENGINE-1, ENGINE-36.

- Given `east` and `infra` handed off
- When a person changes the address range of `ingress` on `east` in Git, and the
  operator runs `bootwright apply`
- Then the engine applies the change
- And Bootwright plans no step of that folder again and changes none of its
  resources

### ENGINE-S6 One pair fails

Proves: ENGINE-31.

- Given a first installation without existing roots
- And the add-on run of `ingress`, from `infra`, failed on `west`
- When the operation ends
- Then the root of `infra` does not exist on `west`
- And the root of `apps` on `west` and the root of `infra` on `east` are created

### ENGINE-S7 Transfer after a standalone installation

Proves: ENGINE-39, ENGINE-40, ENGINE-41, ENGINE-51.

- Given a healthy add-on that was installed directly, without a Git server
- When a reviewed change of the binding requests transfer to a prepared layer
- Then Bootwright blocks a rendering that replaces a resource
- And after a matching candidate syncs, a retry verifies the child and the
  existing UIDs before it records Git as owner
- And removing the binding does not delete its resources

### ENGINE-S8 One engine cannot read another repository

Proves: ENGINE-24, ENGINE-26, ENGINE-47.

- Given two engines with different repositories, and `blueprint` in the same
  namespace of the Git server
- When the server gives one engine access to both repositories
- Then that pair stays inactive until the grant is narrowed and proved
- And neither engine can read `blueprint`
- And a cluster that newly matches the selector is shown as a `trust` effect
  before its activation

### ENGINE-S9 Controlled engine upgrade

Proves: ENGINE-2, ENGINE-6, ENGINE-10, ENGINE-11, ENGINE-21, ENGINE-44.

- Given an engine with healthy children on `east`
- When a second engine selects `east`
- Then validation refuses the overlap
- When the operator instead changes the package version of the existing engine
- Then Bootwright does not approve an upgrade that a gate answers with `stop`
- And after an approved upgrade it checks the profile of the running engine, the
  grants and the health of the children before it resumes transfers
- And a renamed copy of the engine package gets the same install checks

### ENGINE-S10 A repository routed through a Fleet

Proves: ENGINE-6, ENGINE-8, ENGINE-9, ENGINE-42, ARCHITECTURE-10.

- Given a `GitOpsBinding` whose destination is a Fleet with the active hub `hub`
- When the operator plans, renders and applies
- Then all three use the same binding and the same permissions on `hub`
- And a second route for the same repository directly on `hub` is refused
- And a hub outside the Fleet gets no grant

### ENGINE-S11 Cluster administration for an engine

Proves: ENGINE-3, ENGINE-26.

- Given an engine binding that selects `hub` and `east` with the permissions of
  the vendor
- When the operator requests cluster administration in that binding and runs
  `bootwright apply --dry-run`
- Then the plan shows one `trust` effect for each of `hub` and `east`, and an
  acceptance id
- When the operator runs `bootwright apply --yes` without that id
- Then the request is refused, and the permissions of the engine do not change
- When a new cluster later matches the binding
- Then its request is a new `trust` effect that names that cluster

### ENGINE-S12 Delegated resource scope

Proves: ENGINE-23, ENGINE-46.

- Given a `GitOpsBinding` without `admin` that allows a StorageClass or a Role
- When the operator validates the blueprint
- Then validation refuses it with `engine.invalid`
- And an allowed ConfigMap still needs the proof on the target that its kind is
  namespaced

### ENGINE-S13 A contributor cannot change what an engine applies

Proves: ENGINE-22, ENGINE-56, ENGINE-57.

- Given the layer `apps`, limited to the namespace `shop`, whose contributors
  may merge, and the engine repository `engines`, which only administrators
  change
- When a contributor merges a child for the layer `infra` into any folder of
  `apps`
- Then no root reads it, no engine applies it, and the next sync back reports it
- And the login of the engine for `apps` cannot read `engines`
- When the operator lets an `AddonBinding` or a `GitOpsBinding` name `engines`
- Then `bootwright validate` refuses it with `engine.invalid`

### ENGINE-S14 The second site does not wait for the Git server

Proves: ENGINE-14, ENGINE-58.

- Given the managed Git server on `hub`, whose virtual machines run on `west`
- And a cluster `hub-2`, whose virtual machines run on `south`. Nothing of `hub`
  needs `south`
- And nothing is installed yet
- When the operator runs `bootwright apply`
- Then Bootwright applies the steps of `virtualization` on `south` itself, and
  builds `hub-2` while `hub` is still being built
- And at the hand-off the engine on `south` takes over the same content
- When the operator later adds `hub-3`, whose machines run on the new `north`
- Then the steps of `virtualization` on `north` go through Git

### ENGINE-S15 Git starts to work while a direct step is unfinished

Proves: ENGINE-14, ENGINE-59.

- Given the platform of ENGINE-S14, and a first `apply` in which the step
  `virtualization/operator` on `south` failed half applied
- And the managed Git server got its first publication in that operation
- When the operator corrects the cause and runs `bootwright apply` again
- Then Bootwright finishes that step itself, and the engine takes it over after
  its verified transfer
- And a step on `south` that had not begun goes through Git
