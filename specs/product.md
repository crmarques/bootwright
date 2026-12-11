# Product

This file says what Bootwright is, who uses it and what it is not. It states
the ten principles that every other file follows, as the rules `PRODUCT-1` to
`PRODUCT-10`. It shows how the example platform goes from an empty controller
to the hand-off.

- **Area:** `product` (rules `PRODUCT-n`)
- **Owns:** what Bootwright is and is not; who uses it; the ten principles;
  the journey from an empty controller to the hand-off; the non-goals
- **Related:** [glossary](glossary.md), [architecture](architecture.md),
  [decisions](decisions.md), [README](README.md)

## Scope

Out of this file:

- the words and their meaning: [glossary](glossary.md);
- the parts of the product and what runs where: [architecture](architecture.md);
- the kinds and their fields: [kinds](api/kinds.md), [objects](api/objects.md);
- how `apply` and `destroy` work: [plan](lifecycle/plan.md),
  [apply](lifecycle/apply.md), [destroy](lifecycle/destroy.md);
- ownership, consent and the acceptance id: [safety](lifecycle/safety.md);
- sources and the catalog: [trust](trust/trust.md);
- the GitOps flow: [packages](gitops/packages.md), [git](gitops/git.md),
  [engine](gitops/engine.md);
- the commands: [commands](cli/commands.md).

## Model

### What Bootwright is

Bootwright builds a complete private cloud platform from declared files. The
operator declares objects in the Kubernetes object format, as input files in
`foundation`. Bootwright turns them into real things. For each effect it
drives the vendor's own documented tool: Redfish, the RHEL installer, the
OpenShift agent-based installer, cephadm, and the cluster's own OLM operators.

Bootwright does two kinds of work:

| Work | What | Who owns it afterwards |
| --- | --- | --- |
| The low level | Machines, operating systems, basic services, OpenShift clusters, Ceph clusters and their resources. | Bootwright, through `foundation` and `apply`. |
| Everything that Kubernetes resources can express | Add-ons on clusters: storage, networks, virtualization, the Git server, cluster management, policies, applications. | Git, after the hand-off. The engine applies it. |

For the second kind, Bootwright writes the first content of each GitOps
repository, builds the Git server and the engine, starts the loop and hands
it over. After the hand-off, people change the platform by changing Git.

When the platform, or a part of it, is lost, the same `apply` builds it again
from the same repositories, the way they were when it was lost.

### Who uses it

| Person | What they do |
| --- | --- |
| The operator | Writes the input files, adds artifacts and packages to the catalog, sets Secret values, runs `apply` and `destroy`. |
| A package author | Writes a package: `addon.yaml`, Kubernetes templates and, when needed, Ansible playbooks. See [packages](gitops/packages.md). |
| A person with write access to a GitOps repository | Changes the content of a layer after the hand-off. The engine applies the change. |
| The controller host's administrator | Runs `bootwright install` and decides who may open sessions, with `SessionAccessPolicy`. See [access](trust/access.md). |

### What Bootwright is not

These are the non-goals:

- Not a GitOps engine. It installs one (Argo CD) and hands the content to it.
- Not a continuous reconciler. It acts only when a person runs a command.
  The engine reconciles; Bootwright applies.
- Not a configuration manager for day-2 changes inside a cluster. Those go
  through Git.
- Not a replacement for any vendor tool. It orchestrates them.
- Not a general secret distributor. It places a Secret in a cluster only for
  a package step that needs it, and for the engine's Git credential. See
  [secrets](trust/secrets.md).
- Not a fleet manager. It starts no failover and moves no member cluster from
  one hub to another. See [fleet](gitops/fleet.md).

### The journey of the example platform

The example platform `cloud-platform` has a stretched Ceph cluster
`ceph-stretch`, two bare-metal OpenShift clusters `ocp-east` and `ocp-west`,
and two hubs `hub-east` and `hub-west` on KubeVirt machines of those two
clusters. GitLab runs on `hub-east`. From an empty controller to the hand-off:

1. The controller host's administrator runs `bootwright install`. It prepares
   the host and adds the default add-ons to the catalog.
2. The operator adds the RHEL install media with `bootwright catalog artifact
   add`, and a package of their own, if any, with `bootwright catalog addon
   add`.
3. The operator runs
   `bootwright context init --name cloud-platform --from-dir input-files`.
   This makes the context id, the keyring and the first commit of
   `foundation`.
4. The operator runs `bootwright secret generate` for the values that the
   input declares as generated. The operator runs `bootwright secret set` for
   values that only the operator has, for example a pull secret.
5. The operator runs `bootwright validate`. It checks the input offline and
   prints what each binding selects.
6. The operator runs `bootwright apply --dry-run`. It shows the plan, the
   sensitive effects (for example the disks that an install overwrites) and
   the acceptance id.
7. The operator runs `bootwright apply` and accepts the acceptance id.
   Bootwright builds, in parallel where nothing orders the steps: networks,
   providers and services; the seven Ceph machines, `ceph-stretch` and its
   resources; `ocp-east` and `ocp-west`; the engine and the bootstrap set on
   those two clusters; the twelve KubeVirt machines and the two hubs; on
   `hub-east`, the add-on runs that the Git server needs, then GitLab.
8. Bootwright publishes `foundation` and the five layers to GitLab.
9. The engine applies every add-on run that waited for Git. When every step
   of one cluster and one repository is done, Bootwright creates the root
   Application of that pair. This is the hand-off.
10. The operator runs `bootwright context backup`. From then on, people
    change the content of the clusters in Git. They change the low level in
    `foundation`, followed by `bootwright apply`.

## Rules

### What goes in

- **PRODUCT-1** Bootwright MUST take every declared value that a command uses
  only from `foundation`, the GitOps repositories, the keyring or the catalog.

A flag only overrides a value for one command. It never declares desired
state. An operation pins its commits by `PLAN-1` in [plan](lifecycle/plan.md).

### Vendor tools

- **PRODUCT-2** Where a vendor offers both a declarative resource and an
  imperative command for one effect, Bootwright MUST use the resource.

Every effect goes through the vendor's documented tool, command or resource
(`ARCHITECTURE-1` in [architecture](architecture.md)). Bootwright does not
build its own version of what a vendor tool does.

### Kubernetes content and Git

- **PRODUCT-3** Bootwright MUST deliver the Kubernetes resources of a step
  folder to a cluster through the engine, except for the engine's own
  package, the bootstrap set, and a release folder during a replay.

These exceptions must be in place before the engine can read Git, or before
the cluster's add-ons. See [engine](gitops/engine.md) and
[versions](gitops/versions.md).

- **PRODUCT-4** When Bootwright has written a value to a GitOps repository,
  Bootwright MUST take that value from Git from then on, also in a rebuild.

A value that Bootwright writes to Git is a first value. Git owns it after
that (`GIT-1` in [git](gitops/git.md), `ENGINE-1` in
[engine](gitops/engine.md)).

### Rebuild

- **PRODUCT-5** When a native object that the desired state declares is
  `absent`, `apply` MUST build it again from the repositories, the keyring and
  the catalog.

A rebuild needs no flag, with one exception: the rebuild way of an OpenShift
cluster whose version in Git differs from its input file. See
[versions](gitops/versions.md). A controller comes back from a backup. See
[state](lifecycle/state.md).

### Safety

- **PRODUCT-6** Bootwright MUST change or remove a native object only when
  its ownership proof holds, an observation of it gave an answer, and the
  operator accepted every data loss of that change.

The detail is in [safety](lifecycle/safety.md): the ownership proof
(`SAFETY-1`, `SAFETY-2`), an observation without an answer (`SAFETY-3`), and
the acceptance id (`SAFETY-4`).

### Trust

- **PRODUCT-7** Bootwright MUST accept content from a declared source or from
  the catalog without asking the operator for a digest, a checksum or a
  signature.

Vendor sources are trusted, and so is what the operator adds to the catalog.
See [trust](trust/trust.md) (`TRUST-1`, `TRUST-2`).

### One way

- **PRODUCT-8** Bootwright MUST NOT have a rule that is keyed to a version of
  a product.

A difference between versions is declared data, never a branch in the
product. In the same way there is one command for one job and one owner for
one fact. Before version 1.0 there is no backward compatibility: no converter
and no reader of an older form.

### Parallel work

- **PRODUCT-9** Bootwright MUST run two steps at the same time unless a
  dependency orders them.

A dependency is a reference, an add-on requirement or the GitOps wiring. Two
steps that use one BMC, disk or media slot do not run at the same time, but
neither orders the other. No lock makes independent work wait, and clusters
install in parallel. See [plan](lifecycle/plan.md).

### Extension

- **PRODUCT-10** Bootwright MUST deliver each default add-on from a package
  in the catalog, in the same format that any package author uses.

A new capability is a package: a descriptor, Kubernetes templates and, when
needed, Ansible playbooks. Any package may carry playbooks. See
[packages](gitops/packages.md).

## Scenarios

### PRODUCT-S1 The first build of the example platform

Proves: PRODUCT-3, PRODUCT-9.

- Given a new context `cloud-platform` with its input files and Secret values
- When the operator runs `bootwright apply` and accepts the acceptance id
- Then Bootwright builds the Ceph machines and `ocp-east` at the same time
- And it applies the bootstrap set of `hub-east` itself, before GitLab serves
- And the engine applies `cluster-management` on the hubs from Git
- And each cluster and repository that a `GitOpsBinding` wires ends with a
  root Application

### PRODUCT-S2 Uncommitted input is not desired state

Proves: PRODUCT-1.

- Given the operator changed an input file in a local folder
- And did not commit the change to `foundation`
- When the operator runs `bootwright apply --dry-run`
- Then the plan shows no change for that object

### PRODUCT-S3 A change in Git after the hand-off

Proves: PRODUCT-4.

- Given the hand-off of `ocp-east` and `infra-basic` is done
- And a person changed the MetalLB address pool of `ocp-east` in Git
- When the operator runs `bootwright apply`
- Then Bootwright does not write the value of the binding back to Git
- And `bootwright diff` shows that the value in Git differs from the binding ([plan](lifecycle/plan.md))

### PRODUCT-S4 A lost hub is built again

Proves: PRODUCT-4, PRODUCT-5.

- Given `hub-west` and its KubeVirt machines are `absent`
- And people changed content in Git after the hand-off
- When the operator runs `bootwright apply`
- Then Bootwright builds the machines and `hub-west` again
- And the engine applies the content that is in Git now, not the first values

### PRODUCT-S5 A cluster that does not answer

Proves: PRODUCT-6.

- Given the API of `ocp-west` does not answer
- When the operator runs `bootwright apply`
- Then Bootwright reports the state of `ocp-west` as `unknown` and does not
  act on it
- And the work on `ocp-east` and `ceph-stretch` continues

### PRODUCT-S6 A default add-on and a package of the operator

Proves: PRODUCT-7, PRODUCT-10.

- Given the operator added a package with `bootwright catalog addon add`
- When a binding names it beside the default add-on `metallb`
- Then Bootwright plans both add-on runs the same way
- And it asks for no digest of either package
