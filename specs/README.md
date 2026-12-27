# Bootwright

Bootwright builds real infrastructure from files that say what should exist: machines,
networks, storage and Kubernetes clusters, and what is installed on them. It puts the
work in order, does it with the tools of each vendor, and proves every result.

When the platform stands, Bootwright gives the content of the clusters to Git once.
From then on the platform lives and changes without Bootwright and without the host on
which it ran. What changed later can be read back into the files, so that they stay a
true description from which the platform can be built again.

## What it is for

| Size | Example |
| --- | --- |
| Some machines | Two physical hosts with an operating system |
| One cluster | A storage cluster or a Kubernetes cluster on physical hosts |
| A platform | Clusters on physical hosts, virtual clusters on top of them, storage for both, a Git server, and content that Git owns |
| Two data centers | The same with storage that spans both |

The same files, commands and rules serve every size. The example
[cloud-platform](../examples/cloud-platform/README.md) is the largest.

Bootwright is no monitoring, no scheduler and no agent. It works only while a command
runs, and one timer on the controller copies the repositories. It builds things and
removes them, and it never changes a thing that it finished: that is the work of Git and
of the vendor's tools.

## How it works

```
 input files ─► validate ─► plan ─► apply ─► hand-over ─► Git and its engine
 (Git)                               │  ▲                        │
   ▲                                 ▼  │ again after a fault    │
   │                               records                       │
   └───────────────────────── capture ◄──────────────────────────┘
```

1. **Describe.** You write objects of generic kinds as YAML files in a Git repository.
   An object names its product in the field `extension`. A **context** joins this
   repository with what Bootwright knows about one environment: records and secrets.
2. **Check.** `bootwright validate` checks the files without any network. `bootwright
   plan` also looks at the platform, and shows what will be built and what will be lost.
3. **Build.** `bootwright apply` asks once and then builds. The order follows from the
   references between the objects. What does not depend on each other runs at the same
   time.
4. **Go on.** When something fails, correct the cause or the files and run `apply`
   again. What is finished stays. What is not finished starts again from its beginning.
5. **Hand over.** When all content stands, Bootwright pushes it to Git, and the engine
   of each cluster takes it over.
6. **Keep the files true.** `bootwright capture` reads the real values and writes them
   into the files. Each state of the files has a mark that says whether it was built or
   only read.

`bootwright destroy` removes what the context built, in the opposite order. `bootwright
runbook` writes pages with which a person builds the same by hand.

## Parts

| Part | Does | Knows products? |
| --- | --- | --- |
| [Core](core/architecture.md) | Reads, checks, orders, asks, runs, records | No. It knows only types, such as machine or cluster |
| [Interfaces](core/calls.md) | Say what the core can ask of each type | No |
| [Extensions](core/extensions.md) | Do it for one product | Yes, one each |
| [Add-ons](gitops/addons.md) | Are installed on a finished cluster or machine | Yes, one each |
| [Context](lifecycle/context.md) | Keeps records, secrets, logs and states of one environment | No |

### Extension or add-on?

| | Extension | Add-on |
| --- | --- | --- |
| It | Teaches Bootwright **how to handle** a product | **Is something to install** on a target that works |
| It holds | Python modules behind an interface, and the product's own fields | Manifests, charts, programs and checks |
| You choose it with | `extension: <name>` in the object that it makes | An `AddonBinding`, which names the add-on and its targets |
| Who can write one | It is a part of the build | It is a part of the build, or you put it into `addons/` beside your input files |
| After the hand-over | It is not used any more, except to read or destroy | Git owns its Kubernetes content |
| Example | An installer, a hardware controller, a Git server | An operator, a load balancer inside a cluster, a kernel setting |

## Rules

These rules bind every change. The linked file has the details. The [index](index.md)
names the one file to read next.

### A generic core

- **CORE-1** The core names no product, tests for none and has no special case for one
  ([architecture](core/architecture.md)).
- **CORE-2** Support for a product is an extension. Content for a target is an add-on.
  Neither needs a change of the core ([extensions](core/extensions.md)).
- **CORE-4** Only the core connects extensions with each other. A module does one
  operation. It never chooses scope, order, ownership or a new try
  ([calls](core/calls.md)).
- **CORE-5** Every kind is generic. What only one product has is in its `config`
  ([kinds](api/kinds.md)).
- **CORE-9** A difference between products or releases is data or code of an extension,
  never a branch in the core.

### From files to a platform

- **CORE-6** What should exist comes only from one commit of the input repository, and
  secret values only from the keyring. An option chooses which part, or gives consent
  ([build](lifecycle/build.md)).
- **CORE-7** The operator sees every effect before it happens.
- **CORE-8** Work that does not depend on each other runs in parallel. Only a reference
  or a shared resource orders two units.
- **CORE-19** The same command, run again, goes on after a failure. It takes the newest
  commit and repeats nothing that is done.
- **CORE-22** A finished object is locked. `apply` never changes it, and refuses input
  that says otherwise.
- **CORE-23** Each state of the input says whether the platform was built from it or
  only read into it ([context](lifecycle/context.md#states)).

### Safety

- **CORE-10** Bootwright reads before and after each effect, and records before it what
  it is about to do. No answer never means "absent" ([safety](lifecycle/safety.md)).
- **CORE-11** Bootwright changes or removes only what this context proves that it owns.
  A name is no proof.
- **CORE-24** Before data is lost, the operator sees what is lost and confirms it with
  the name of the context.
- **CORE-13** A secret value is only in the keyring, in private files of one call, and
  in the product that needs it ([secrets](trust/secrets.md)).

### Independence

- **CORE-14** Each effect uses the documented tool or API of the vendor, a declarative
  one first.
- **CORE-15** After the hand-over, the content belongs to Git and its engine
  ([hand-over](lifecycle/handover.md)).
- **CORE-16** The platform runs, restarts, renews and upgrades without Bootwright.
  Nothing of it stays active on a machine or in a cluster.
