# Bootwright

Bootwright builds real infrastructure from a description of what should exist (desired state).
You write files that say which machines, networks, services, clusters and
content you want. Bootwright compares them with what is really there, makes a
plan, orders its steps, runs them and proves the result. It is an
orchestrator: the work itself is done by the tools of each vendor.

When the platform stands, Bootwright can hand its control over to a GitOps
process. From then on the platform lives, changes and recovers without
Bootwright and without the host where it ran.

## What it is for

The same files, commands and rules serve every size:

| Size | Example |
| --- | --- |
| One service | A time server or a load balancer on a host that you already have |
| Some machines | Two virtual machines from a template, with their network |
| One cluster | A storage or Kubernetes cluster on physical hosts, with its DNS and image registry |
| A platform | Several clusters with storage, a Git server and content that Git owns |
| Several data centers | Sites with stretched storage, active and passive hubs, and a tested way to recover |

It is no monitoring, no scheduler and no agent. It works only while a command
runs. The one exception is a timer that copies changes back from your Git
server, when you publish your files there.

A small first example is [one existing host with two
services](../apis/examples/existing-host/README.md).

## How it works

```
 your files (Git) ─┐
 catalog ──────────┼─► validate ─► plan ─► accept ─► run ─► prove ─► hand off
 secrets ──────────┘                 ▲                 │                  │
                                     └── records ◄─────┘                  ▼
                                                               GitOps or people
```

1. **Describe.** Objects of generic kinds, in Git. Each names the **extension**
   that does it, in its field `extension`. A **context** keeps one
   environment: its files, its records and its secrets. Secret values are never
   in Git, but encrypted in the **keyring**. The **catalog** holds the packages
   and media that the administrator of the controller admitted.
2. **Plan.** `bootwright apply` takes the newest commits and keeps to them. It
   observes the real state and works out the steps and what each one needs.
   Independent steps run at the same time, up to the limit that you give.
3. **Accept.** The plan shows every effect. Losing data or trusting something
   new needs your consent to exactly this plan.
4. **Run and prove.** Before and after each step Bootwright looks at the real
   thing. Each result is recorded.
5. **Go on.** After a failure, run `apply` again. Finished steps stay done, and
   the rest goes on, also with corrected files.
6. **Hand off.** Verified content of clusters moves to Git and its engine, which
   own it from then on. Machines, services and the clusters themselves run
   without Bootwright. You change them through your files and `apply`, or with
   the vendor's tools.

`bootwright destroy` works the same way, in the opposite order.

Instead of running the steps, Bootwright can write them down for people: a
complete [runbook](lifecycle/runbook.md) in Markdown that leads to the same real
state. It lives in Git beside your files and changes with them.

## Parts

| Part | Does | Knows products? |
| --- | --- | --- |
| [Core](core/architecture.md) | Reads, plans, orders, runs, records, asks | No. Only types: machine, operating system, network, service, cluster, Git server, GitOps engine, site |
| [Interfaces](core/interfaces.md) | Say what the core asks of each type | No |
| [Extensions](core/extensions.md) | Do it for one product, with the vendor's tools | Yes, one each |
| [Add-ons](gitops/packages.md) | Are content for a cluster or a machine | Yes, one each |
| [Context](lifecycle/state.md) | Keeps the files, records, secrets and logs of one environment | No |

### Extension or add-on?

| | Extension | Add-on |
| --- | --- | --- |
| Teaches or uses? | Teaches Bootwright **how to handle** a product | **Is something to install** on a target that stands |
| Holds | Code behind an interface, and the product's own fields | Charts, manifests, playbooks and checks |
| You choose it with | `extension: <name>` in the object that it makes | An `AddonBinding` to its targets |
| You look at it with | `bootwright extension list` and `show` | `bootwright addon list` and `show` |
| Can move to Git? | No, it runs on the controller | Yes, its Kubernetes content |
| Example | A hypervisor, an installer, a DNS server | An ingress controller, a storage class, a host setting |

Ask: must the core call it to make a machine, a cluster or a service? Then it
is an extension. Does it go onto a target that already works? Then it is an
add-on. Some products need both: the add-on installs it, and the extension lets
the core use it, for example a GitOps engine.

## Rules

These rules bind every change. The [index](index.md) names the one file to read
next.

### Generic core

- **CORE-1** The core names no product, tests for none and has no special case
  for one ([architecture](core/architecture.md)).
- **CORE-2** Support for a product is an extension: implementations of core
  interfaces. Content for a target is an add-on. Neither needs a new build
  ([interfaces](core/interfaces.md), [packages](gitops/packages.md)).
- **CORE-3** An extension is one folder that can become its own repository.
  Shipped or not, it uses the same format, loader and checks
  ([extensions](core/extensions.md)).
- **CORE-4** Only the core connects implementations. An implementation never
  chooses scope, order, ownership, retry or outcome
  ([protocol](core/protocol.md)).
- **CORE-5** Every kind is generic. The extension that an object names makes or
  runs the thing. With `managed: false` others run it, and the object describes
  it ([kinds](api/kinds.md)).
- **CORE-9** A difference between products or releases is data behind an
  interface, never a branch in the core.
- **CORE-17** The build ships extensions for virtual machines, emulated
  physical hosts and every product of the example platform. The core needs
  none of them ([products](extensions/README.md)).

### Desired state and plan

- **CORE-6** Desired state comes only from pinned commits of the operator's
  repositories, the catalog and the keyring. An option selects scope or gives
  consent ([input](lifecycle/input.md)).
- **CORE-7** Every effect is a step of a plan that the operator can see first.
  The same input gives the same plan ([plan](lifecycle/plan.md)).
- **CORE-8** Independent steps run in parallel. Only a dependency or a shared
  resource orders two steps.
- **CORE-18** Every input of a step has one declared source, and every missing
  value one defined answer ([dataflow](lifecycle/dataflow.md)).
- **CORE-19** The same command, run again, goes on from where it stopped. It
  uses the newest input and repeats nothing that is done
  ([apply](lifecycle/apply.md), [destroy](lifecycle/destroy.md)).
- **CORE-21** The same plan can run, or become a runbook that people follow to
  the same real state. Git says which of them provisions
  ([runbook](lifecycle/runbook.md)).

### Safety

- **CORE-10** Observe before and after each effect, and record intent before
  it. No answer never means "absent" ([safety](lifecycle/safety.md)).
- **CORE-11** Change or remove only what this context proves that it owns. A
  name is no proof.
- **CORE-12** Data loss and new trust need the operator's acceptance of that
  exact plan. One acceptance is enough: more is asked only for what Bootwright
  can neither see nor undo ([consent](lifecycle/consent.md)). Code from outside
  the build runs only after a person accepted it, with the rights that they saw
  ([trust](trust/trust.md)).
- **CORE-13** A secret value stays in the keyring and in private files of one
  attempt ([secrets](trust/secrets.md)).

### Independence

- **CORE-14** Use the documented tool or API of the vendor, a declarative one
  first. Every extension lists them ([extensions](core/extensions.md)).
- **CORE-15** After a verified transfer, the content belongs to its new owner,
  such as Git with its engine ([handover](lifecycle/handover.md)).
- **CORE-16** The result runs, restarts, renews and upgrades without
  Bootwright. Nothing of it stays active on a machine or in a cluster, and
  `status` lists what still needs the controller.
- **CORE-20** Everything that Bootwright keeps has one known place
  ([storage](lifecycle/storage.md)), and everything that it does is in a log
  that a person can follow ([operations](lifecycle/operations.md)).
