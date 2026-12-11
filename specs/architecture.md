# Architecture

This file names the parts of Bootwright, the contract of each part, and where
each part runs: on the controller, on machines or in clusters. It also states
the rules that keep the design whole. Every part uses the one step model that
[plan](lifecycle/plan.md) owns.

- **Area:** `architecture` (rules `ARCHITECTURE-n`; this file defines no codes)
- **Owns:** the parts of the product and their contracts; what runs where;
  the rules that keep one step model, one runner and one keeper of secret
  values
- **Related:** [product](product.md), [glossary](glossary.md),
  [plan](lifecycle/plan.md), [controller](base/controller.md),
  [packages](gitops/packages.md), [engine](gitops/engine.md),
  [git](gitops/git.md), [secrets](trust/secrets.md), [trust](trust/trust.md)

## Scope

- The principles of the product: [product](product.md).
- The step model, the request, the record, the outcomes and the observation
  answers: [plan](lifecycle/plan.md).
- The order of `apply`, failures and interrupts: [apply](lifecycle/apply.md).
  Removal: [destroy](lifecycle/destroy.md).
- Ownership, consent, holds and power: [safety](lifecycle/safety.md).
- What a context holds and the `context` commands:
  [state](lifecycle/state.md).
- The vendor tool for each effect: the "Vendor tools" table of each file under
  `base/` and `gitops/`.
- What a playbook receives and what it must not do:
  [packages](gitops/packages.md).
- The bootstrap set and the hand-off: [engine](gitops/engine.md).
- Sources, TLS and the catalog: [trust](trust/trust.md).
- How the controller host is prepared: [controller](base/controller.md).
- How Bootwright reaches machines and clusters for sessions:
  [access](trust/access.md).

## Model

Bootwright is one program on the controller. The operator runs a command.
The command reads the desired state, plans steps, and drives vendor tools
that change native objects. Kubernetes content goes from Bootwright to Git,
and the engine on each cluster applies it from there.

```
foundation copy ─┐
GitOps copies ───┼─► planner ─► step engine ─► runner ─► vendor tools ─► native objects
keyring, catalog ┘       ▲            │
                         └─ records ◄─┘
GitOps copies ─► publish ─► Git server ─► engine on each cluster ─► Kubernetes resources
```

### The parts

| Part | Contract | It never | Owner of the detail |
| --- | --- | --- | --- |
| Command line | Reads flags, shows the plan, asks once, prints the result and the diagnostics. Turns one command into work of the other parts. | Decides what a step does; prints a secret value, except through `secret show`. | [cli](cli/cli.md), [output](cli/output.md), [commands](cli/commands.md) |
| Context store | Holds the context id, the records, the operations and their logs, the sources that each operation used, and the host-key trust of one context. | Holds a secret value; is written to Git. | [state](lifecycle/state.md) |
| Git copies | Holds `foundation` and each GitOps repository as Bootwright's own copy. Commits, publishes, syncs back and imports. Writes a file in Git only when the file is missing, and deletes an Application file only where [destroy](lifecycle/destroy.md) removes its add-on run or the active hub of a Fleet changes ([git](gitops/git.md)). Keeps the applied mark and the compatible mark. | Rewrites the history of a published repository or writes over a change that a person made, except under `git repo publish --force`. | [git](gitops/git.md), [compatibility](gitops/compatibility.md) |
| Planner | Pins the commits, reads and validates the input files, asks each built-in kind and each binding for its steps, orders the steps, observes the native object of each step, runs the compatibility check, and lists the sensitive effects with the acceptance id. | Changes a native object. | [input](lifecycle/input.md), [plan](lifecycle/plan.md) |
| Step engine | Holds the objects that the plan changes. Runs the steps in parallel wherever no dependency orders them: observe, act, observe again, record. Derives the outcome of each step. Undoes steps in reverse order. | Knows what a kind is: it sees only steps. | [apply](lifecycle/apply.md), [destroy](lifecycle/destroy.md), [safety](lifecycle/safety.md) |
| Built-in kinds | One part per kind, for example `Machine`, `OpenShiftCluster`, `CephCluster`, the services and the Ceph resources. Each turns its objects into steps, names its vendor tool and states its ownership proof. | Orders the steps of another kind. | The files under `base/` |
| Add-on packages | Bootwright reads `addon.yaml` of a package and turns each add-on run into steps: `k8s`, `ansible` and `placeSecrets`. | Adds logic to `addon.yaml`: it has no loops, conditions or templates. | [packages](gitops/packages.md), [bindings](gitops/bindings.md) |
| Runner | Carries out one act, observe or undo of one step with one vendor tool, and returns one result. | Chooses a step, a target or a version; retries on its own; decides between `failed` and `unknown`. | This file |
| Keyring | Stores the values of `Secret` objects and the produced values of one context, encrypted. | Gives a value to anything but a step that reads it, `secret show` and the encrypted backup. | [secrets](trust/secrets.md) |
| Catalog | Stores the packages and artifacts that the operator added and the default add-ons that `install` adds, with their SHA-256. Every context on the controller shares it. | Downloads content during an operation. | [trust](trust/trust.md), [packages](gitops/packages.md) |

Each kind of data has one part that writes it; the other parts only read it.
For example, only the step engine writes records, and only the Git copies
commit. The claims on physical machines belong to the controller, beside the
catalog ([safety](lifecycle/safety.md)).

### The runner

The runner drives a vendor tool in one of these ways:

| Way | Used for |
| --- | --- |
| An Ansible playbook, started on the controller | Every effect on a machine over SSH: the operating system, the services, `cephadm`. The calls to a provider or a BMC: Redfish, libvirt, vSphere, the KubeVirt API. Every `ansible` step of a package. |
| The vendor's Kubernetes client, with the administrator kubeconfig | The `k8s` steps that Bootwright applies itself, the Argo CD Applications, the root Applications, projects and placed Secrets, and the reads of the `ready` and `failed` checks. |
| Helm and kustomize, on the controller, offline | Building a step folder. |
| Git | Publish, sync back and import. |
| The vendor's installer | The OpenShift agent-based installer, which makes the install media on the controller. |

The same runner serves a built-in kind and a package. A built-in kind ships
its playbooks inside the Bootwright build. A package carries its playbooks in
its `ansible/` folder. Both get their request in the same form.

### What runs where

| Place | What runs there | How Bootwright reaches it |
| --- | --- | --- |
| Controller | Every part above. The Ansible environment and the timer of each context, which `install` prepares. Helm and kustomize, which ship with the build. The client tools of each product version ([controller](base/controller.md)). | The operator runs `bootwright` there. |
| Provider or BMC endpoint | Redfish, libvirt, vSphere, or the KubeVirt API on a host cluster. | From the controller, at the endpoint that the `InfraProvider` or the `Machine` declares. |
| Machine | The vendor installer during an install, then the installed system, the services, `cephadm`, the Ceph daemons and the playbooks of add-on runs. | Over SSH with the lifecycle login, with a host key that Bootwright supplied at the install or that `machine trust` recorded ([access](trust/access.md)). |
| Cluster | The cluster's own operators, the engine, the Git server (an add-on run on one cluster), and the content that the engine applies from Git. | Through the cluster's API, with the administrator kubeconfig from the keyring. |
| Git server | The published repositories. | Over HTTPS with the declared write token. The engines and the sync back use the read token. |

The engine and the Git server are vendor products that packages install.
Bootwright's own objects in a cluster are few: the engine that the engine
package installs, the root Applications, the projects, the engine's Git
credential and the placed Secrets ([engine](gitops/engine.md)).

### Two ways for Kubernetes content

Most Kubernetes content goes to Git, and the engine applies it. Bootwright
applies Kubernetes content itself only for the engine's own package, which it
keeps owning, and where the engine cannot yet act: the bootstrap set, which
must exist before the Git server can serve, and the release folders of a
`replay` ([versions](gitops/versions.md)). Bootwright then builds the step
folder on the controller the way the engine would. [engine](gitops/engine.md)
owns both ways.

### How the product grows

- A new capability on a cluster, a Ceph cluster or a machine is a package.
  Its author writes `addon.yaml`, Kubernetes templates and, when needed,
  playbooks. Bootwright itself does not change.
- A new provider type, or a new product that Bootwright builds itself, comes
  with a new Bootwright build. It uses the same step model and the same
  runner.
- A new version of a product needs no new rule in Bootwright. Versions come
  from the input files and from Git ([versions](gitops/versions.md)).

## Rules

### Vendor tools and steps

- **ARCHITECTURE-1** Bootwright MUST do every effect on a product through the
  documented tool, command or resource that the product's vendor offers for
  that effect.
- **ARCHITECTURE-2** Bootwright MUST drive a vendor tool for a built-in kind
  and for a package through the same runner.
- **ARCHITECTURE-3** The runner MUST NOT start a step, use a target or use a
  version that the plan does not name.
- **ARCHITECTURE-4** If the runner returns no complete result for an act or
  an undo, Bootwright MUST record the step as `unknown`.

Every effect is the act or undo of a step, and built-in kinds and add-on runs
share one step model ([plan](lifecycle/plan.md)). A playbook reaches the
postcondition of its step or fails. Only the step engine derives the outcome.

### Secret values

- **ARCHITECTURE-5** On the controller, Bootwright MUST keep a secret value at
  rest only in the keyring.
- **ARCHITECTURE-6** When a step ends, Bootwright MUST remove every temporary
  file with a secret value that the runner wrote for that step, on the
  controller and on each machine.

So the secret working files of a vendor tool live in the keyring between
steps, as produced values. A produced value is in the keyring before its step
is `done` ([secrets](trust/secrets.md)). So a lost controller loses nothing
that a backup, the Git server and the vendors cannot give back
([state](lifecycle/state.md)).

### One flow

- **ARCHITECTURE-7** Bootwright MUST realize an object only with the provider
  that its declaration names and MUST NOT fall back to another one.

One flow for all versions of a product is a principle of
[product](product.md). A difference between versions is data: in the input
files, in a package, or in Git.

### Nothing resident

- **ARCHITECTURE-8** While no command runs, Bootwright MUST NOT run a process
  on the controller other than the sync back that the timer of each context
  starts.
- **ARCHITECTURE-9** Bootwright MUST NOT install a service, an agent or a
  timer of its own on a machine or in a cluster.

Bootwright acts only when a person runs a command. The engine applies the
content of Git between commands.

## Scenarios

### ARCHITECTURE-S1 A built-in kind and an add-on run in one plan

Proves: ARCHITECTURE-2.

- Given the seven Machines of `ceph-stretch`, and the binding `ceph-tuning`
  of the add-on `tuned-profile` on the Machines with the label `role: ceph`
- When the operator runs `bootwright apply`
- Then the plan shows the install steps of each Machine, and the step
  `profile` of each add-on run after the install of its Machine
- And the runner starts the install playbooks and the playbook `profile` in
  the same way
- And each step has a record of the same form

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

- Given the step `tokens` of the add-on run of the binding `git-server` on
  `hub-east`, which reads `git-write-token`
- When the step runs
- Then the playbook gets the value as a private file
- And after the step ends, no file with the value remains on the controller
- And the record holds the version id of the value, never the value

### ARCHITECTURE-S4 Nothing runs between commands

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
