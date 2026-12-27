# Glossary

- **Area:** none
- **Owns:** The words of the specs, the messages and the output
- **Related:** [kinds](api/kinds.md), [commands](cli/cli.md)

One word for one thing. The last column has the words that you do not write for it.

## What an operator meets

| Word | Meaning | Do not write |
| --- | --- | --- |
| add-on | Content for a cluster, or work on a machine, that is installed on a target that works. [add-ons](gitops/addons.md) | component, plugin |
| binding | An `AddonBinding`: this add-on, on these objects, with these inputs. [bindings](gitops/bindings.md) | none |
| capture | Read real values and write them into the input files. [capture](lifecycle/capture.md) | import, sync back |
| cluster | A `KubernetesCluster` or a `StorageCluster`. [clusters](infra/clusters.md) | none |
| cluster group | Clusters that can stand in for each other, kind `ClusterGroup`. Its **primary** gets what the group has only once. [groups](gitops/groups.md) | zone, fleet, pair |
| content of the operator | A folder in a platform repository that people wrote. Only the engine applies it. [git](gitops/git.md) | none |
| context | One environment on one controller: an input repository with its records and secrets. [context](lifecycle/context.md) | workspace, project |
| controller | The host where Bootwright runs. [controller](infra/controller.md) | bastion, control node |
| engine | The program on a cluster that applies the content of a Git repository, kind `GitOpsEngine`. [engine](gitops/engine.md) | GitOps server |
| extension | The part of Bootwright that knows one product. An object names it in `extension`. [extensions](core/extensions.md) | driver, plugin |
| hand-over | The one moment at which Git and its engine take the content of the clusters from Bootwright. [handover](lifecycle/handover.md) | hand-off, cutover, transfer |
| hardware controller | The management device of a physical machine. The field is `bmc`. [machines](infra/machines.md) | none |
| input files | The YAML files below `input-files/`. [input](lifecycle/input.md) | manifests, blueprint |
| input repository | The Git repository of the operator with the input files, the platform repositories and own add-ons. [context](lifecycle/context.md) | none |
| install medium | The image from which a machine starts an installer. Short: medium. [calls](core/calls.md) | none |
| keyring | The encrypted store of the secret values of a context. [secrets](trust/secrets.md) | vault |
| Machine | A declared machine, physical or virtual. A `BareMetalHost` is the inventory of a physical one. [machines](infra/machines.md) | server, node |
| member | One Machine in a cluster. The field is `nodes`. [clusters](infra/clusters.md) | none |
| object | One declared thing: a kind, a name and a `spec`. [objects](api/objects.md) | resource (only for Kubernetes) |
| operator | The person who runs Bootwright. For the software of a cluster, write "the operator of the product". | user, admin |
| part | One named value of a Secret, for example `password`. [secrets](trust/secrets.md) | key (it is cryptographic) |
| platform repository | A `GitRepository`: content for clusters that an engine reads. [git](gitops/git.md) | GitOps repository, layer |
| provider | Where machines come from, kind `MachineProvider`. [providers](infra/providers.md) | none |
| record | What Bootwright keeps about one unit. [context](lifecycle/context.md#a-record) | state file |
| runbook | Pages with which a person builds the same by hand. [runbook](lifecycle/runbook.md) | playbook |
| Secret | A declared object: a type, its parts, and how a value is made. It never holds a value. [secrets](trust/secrets.md) | none |
| site | A location, for example a data center. [environment](api/environment.md) | zone |
| state | One commit of the input repository, with what it proves: `draft`, `incomplete`, `applied` or `captured`. A unit has one too: `working`, `failed` or `done`. [context](lifecycle/context.md#states) | version |
| target | An object on which a binding installs an add-on. [bindings](gitops/bindings.md) | none |
| unit | What one record is about: an object that Bootwright builds, one add-on on one target, or one engine on one cluster. [build](lifecycle/build.md#what-gets-built) | step, task |
| workload | An add-on whose target is a cluster group. It runs on one member at a time. [groups](gitops/groups.md) | none |

## Words of the design

| Word | Meaning | Do not write |
| --- | --- | --- |
| built object | An object whose kind has `built`. Every other object only describes something. [kinds](api/kinds.md) | managed object |
| call | One process that runs one operation of a module, or one program of an add-on. [calls](core/calls.md) | job |
| capability | A name for something that an add-on delivers on a target and that others require. [add-ons](gitops/addons.md) | feature |
| `config` | The part of an object that only one product has. [definitions](api/definitions.md) | none |
| core | Bootwright without its extensions and add-ons. It names no product. [architecture](core/architecture.md) | framework |
| definition | The file that describes a kind, an interface, an extension or an add-on as data. [definitions](api/definitions.md) | CRD |
| descriptor | `extension.yaml` or `addon.yaml`. | manifest |
| effective object | An object with every default filled in. [environment](api/environment.md) | none |
| fact | A value that another object or an add-on can read from an object beside its fields. Never secret. [definitions](api/definitions.md) | attribute |
| flow | The operations that build one unit, in an order that the core fixes. [calls](core/calls.md#flows) | pipeline |
| implementation | What one extension has for one interface. [extensions](core/extensions.md) | driver, adapter, backend |
| interface | What the core can ask of one type: operations with inputs and outputs. [calls](core/calls.md) | API |
| lock | A finished unit takes no other input. [build](lifecycle/build.md#the-lock) | freeze |
| module | The Python file `main.py` of an implementation. [calls](core/calls.md) | none |
| need | One unit that another one waits for. [build](lifecycle/build.md#order) | none |
| operation | One function of an interface, for example `read` or `create`. [calls](core/calls.md) | method, action |
| output | A named value that an operation or a program gives. [calls](core/calls.md) | none |
| owner mark | What a thing carries to show which context made it. [safety](lifecycle/safety.md#the-mark) | label, tag |
| run | One add-on on one target. [add-ons](gitops/addons.md) | instance |
| step | One part of the flow of an add-on. Nothing else is called so. [add-ons](gitops/addons.md) | task, phase |
| try | One time that Bootwright worked on a unit. [build](lifecycle/build.md) | attempt |

## Words that are never used

- "reconcile" for what Bootwright does. Bootwright builds; the engine reconciles.
- "drift". Write "a difference".
- "adopt". Bootwright never takes over a thing that it did not build.
