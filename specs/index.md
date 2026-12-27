# Index

- **Area:** none
- **Owns:** Which file to read for a task, and how to read and change a rule
- **Related:** [README](README.md), [harness](harness.md)

Read the one row of your task. Follow a link from there only when you must decide
something that the file does not answer.

| Your task is about | Read |
| --- | --- |
| **Core** | |
| Parts of the core, which package may import which, where work runs | [architecture](core/architecture.md) |
| Interfaces, flows, how one operation runs and answers | [calls](core/calls.md), then the one file of `apis/core/interfaces/` |
| What an extension holds, adding a product | [extensions](core/extensions.md) |
| Where a change goes, the checks | [harness](harness.md) |
| **Input format** | |
| Envelope, names, labels, selectors, the extension of an object | [objects](api/objects.md) |
| All kinds, a layout for the files | [kinds](api/kinds.md) |
| The schema language, references between objects | [definitions](api/definitions.md) |
| DNS domains, sites, how defaults are filled in | [environment](api/environment.md) |
| Layout of YAML that Bootwright writes | [yaml](api/yaml.md) |
| **Life of a platform** | |
| Reading and checking input files, `validate` | [input](lifecycle/input.md) |
| Units, order, the lock, failing and starting again, `plan` and `apply` | [build](lifecycle/build.md) |
| Contexts, records, states, logs, `export` and `import` | [context](lifecycle/context.md) |
| Ownership, identity, disks, power, consent | [safety](lifecycle/safety.md) |
| The transfer to Git, what must work without Bootwright | [handover](lifecycle/handover.md) |
| Reading real values back | [capture](lifecycle/capture.md) |
| Copies of the repositories, building again after a disaster | [copies](lifecycle/copies.md) |
| Removing and forgetting | [destroy](lifecycle/destroy.md) |
| Pages for a person instead of `apply` | [runbook](lifecycle/runbook.md) |
| **Infrastructure** | |
| The host of Bootwright and its setup | [controller](infra/controller.md) |
| Tools of vendors: download and proof | [downloads](infra/downloads.md) |
| Physical and virtual machines | [machines](infra/machines.md), [providers](infra/providers.md) |
| Disks | [disks](infra/disks.md) |
| Addresses, interfaces, proxies | [networks](infra/networks.md) |
| Operating systems | [os](infra/os.md) |
| The artifact server, services of others | [services](infra/services.md) |
| Storage and Kubernetes clusters | [clusters](infra/clusters.md) |
| **Content and Git** | |
| What an add-on is, its steps and checks | [addons](gitops/addons.md) |
| Which add-on goes where, with which inputs | [bindings](gitops/bindings.md) |
| Clusters that stand in for each other, what only one of them runs | [groups](gitops/groups.md) |
| Git servers and repositories | [git](gitops/git.md) |
| The engine on a cluster, applications and limits | [engine](gitops/engine.md) |
| **Secrets and trust** | |
| Secret types, the keyring, generated values | [secrets](trust/secrets.md) |
| TLS, host keys, what proves the other side | [trust](trust/trust.md) |
| **The rest** | |
| Commands, flags, output, exit codes | [cli](cli/cli.md) |
| One product, or one add-on of the build | [extensions](extensions/README.md), [add-ons](addons/README.md), then only that one |

The [glossary](glossary.md) fixes the words. The specs hold only what Bootwright must
do. Why it is so (the decisions, `DEC-n`), how products behave and what went wrong
before is in the [knowledge base](../knowledge_base/README.md). What comes later is in
the [plan](../PLAN.md).

## How to read a rule

- A numbered rule binds, with every sentence and table in it. MUST, MUST NOT and MAY
  have the meaning of RFC 2119. The `CORE` rules do without these words. Text outside a
  rule explains.
- An ID such as `BUILD-6` never changes and is never used again. Numbers can be
  missing.
- `[hardware]` marks a rule that only a real machine can prove.

## How to change a rule

Change the rule first, then write the failing test, then the code
([harness](harness.md)). A new rule holds one obligation and takes the next number that
its area never had.
