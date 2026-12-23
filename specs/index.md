# Index

- **Area:** none
- **Owns:** Which file to read for a task, and how to read and change a rule
- **Related:** [README](README.md), [harness](harness.md)

Read the one row of your task. Follow a link from there only when you must
decide something that the file does not answer. For one rule, code, word, kind
or field, run `lookup` instead ([harness](harness.md#what-to-load)).

| Your task is about | Read |
| --- | --- |
| Layers, what may import what, where code goes | [architecture](core/architecture.md) |
| Adding, packing, storing, trusting or moving product support | [extensions](core/extensions.md) |
| What the core asks of a provider, operating system, cluster, service, Git server or engine | [interfaces](core/interfaces.md), then the one file of `apis/core/interfaces/` |
| How a call runs, what its code may do, how it answers | [protocol](core/protocol.md) |
| Where a change goes, and the checks that keep this design | [harness](harness.md) |
| Object envelope, names, references, defaults, change classes | [objects](api/objects.md) |
| Defining a kind and its fields | [definitions](api/definitions.md), [kinds](api/kinds.md) |
| Domains, sites, defaults | [environment](api/environment.md) |
| Layout of YAML that Bootwright writes | [yaml](api/yaml.md) |
| Reading and checking input files | [input](lifecycle/input.md) |
| Steps, records, decisions, order | [plan](lifecycle/plan.md) |
| What a step gets and gives, a missing value, a call that ends early | [dataflow](lifecycle/dataflow.md) |
| What a plan and `diff` show | [preview](lifecycle/preview.md) |
| Scope, running, failing, continuing, rebuilding | [apply](lifecycle/apply.md) |
| Pages for people instead of an `apply`, and their life in Git | [runbook](lifecycle/runbook.md) |
| Removing and forgetting | [destroy](lifecycle/destroy.md), [retirement](lifecycle/retirement.md) |
| Ownership, claims, holds, power | [safety](lifecycle/safety.md) |
| Sensitive effects, acceptance, confirmations, a second approver | [consent](lifecycle/consent.md) |
| An attempt that was cut, proof that a former writer is gone | [evidence](lifecycle/evidence.md) |
| Contexts, commits, records, status | [state](lifecycle/state.md) |
| Operations, logs, output of vendor tools | [operations](lifecycle/operations.md) |
| Folders and files on the controller and on machines | [storage](lifecycle/storage.md) |
| Backup, restore, loss of the controller | [recovery](lifecycle/recovery.md), [reconstruction](lifecycle/reconstruction.md) |
| Replacing a member or a disk | [maintenance](lifecycle/maintenance.md) |
| Who owns what after Bootwright, what still needs the controller | [handover](lifecycle/handover.md); the steps for people are in [the handover guide](../knowledge_base/operations/handover.md) |
| Lab cases and qualification | [rehearsal](lifecycle/rehearsal.md) |
| Controller host, its uninstall, client tools and their signers | [controller](infra/controller.md), [controller-uninstall](infra/controller-uninstall.md), [downloads](infra/downloads.md) |
| Providers, machines, disks, networks | [providers](infra/providers.md), [machines](infra/machines.md), [disks](infra/disks.md), [networks](infra/networks.md) |
| Operating system installs | [os](infra/os.md), [os-interrupted](infra/os-interrupted.md) |
| Services and clusters | [services](infra/services.md), [clusters](infra/clusters.md) |
| Add-on packages, their playbooks, bindings | [packages](gitops/packages.md), [playbooks](gitops/playbooks.md), [bindings](gitops/bindings.md) |
| Git repositories, Git servers, the engine, transfer | [git](gitops/git.md), [git-servers](gitops/git-servers.md), [engine](gitops/engine.md) |
| Release changes, checks before publication, fleets | [versions](gitops/versions.md), [compatibility](gitops/compatibility.md), [fleet](gitops/fleet.md) |
| Content trust, secrets, sessions | [trust](trust/trust.md), [secrets](trust/secrets.md), [rotation](trust/rotation.md), [access](trust/access.md) |
| Command line and output | [cli](cli/cli.md), [commands](cli/commands.md), [output](cli/output.md) |
| One product, one add-on | [extensions](extensions/README.md), [add-ons](addons/README.md), then only that one |

The [glossary](glossary.md) fixes the words. These files hold only what Bootwright
must do. Why it is so (the decisions, `DEC-n`), how products behave and what went
wrong before is in the [knowledge base](../knowledge_base/README.md).

## How to read a rule

- A numbered rule binds, with every sentence and table in it, also one without
  MUST, like the `CORE` rules. MUST, MUST NOT, SHOULD and MAY have the meaning
  of RFC 2119. Text outside a rule explains.
- An ID such as `PLAN-6` never changes, also when its rule moves to another
  file. Search the ID to find the rule.
- `<name>.scenarios.md` holds the scenarios of `<name>.md`. Read it only to
  write or change a test. A scenario is an example of the rule. It is no proof
  that a test exists.
- `[hardware]` marks a rule that only a physical machine can prove.
- † in the decisions marks a form that the owner has not confirmed yet.

## How to change a rule

Change the rule first, then the failing test, then the code
([harness](harness.md)). A new rule holds one obligation and takes the next
free number of its area. A split keeps the old ID for its first part. A test
names what it proves: `// Proves: PLAN-6`.
