# Glossary

- **Area:** none
- **Owns:** The words of the specs, messages and output
- **Related:** [kinds](api/kinds.md), [commands](cli/commands.md)

The last column of each table lists words that you do not write for this
meaning. The word in brackets links the file that owns the term.

## Core and extensions

| Word | Meaning | Do not write |
| --- | --- | --- |
| administrative repository | The engine repository, and each layer whose binding has `access.admin`: who changes it administers clusters. [compatibility] | none |
| core | The Bootwright program without `extensions/`. It knows types of infrastructure, no product. [architecture] | framework |
| extension | A versioned package that teaches Bootwright one product: one implementation per interface that it fulfils. An object names it in `extension`. [extensions] | plugin, module |
| active version | The one version of an extension that a controller uses. [extensions] | default version |
| `config` | The part of an object that only the product of its extension has. [definitions] | none |
| managed, external | Bootwright makes or runs a managed thing. An external one has `managed: false`: others run it. [objects] | internal |
| interface | A contract of the core: operations with typed inputs and outputs that a product must fulfil. [interfaces] | driver, API |
| implementation | What one extension has for one interface. [interfaces] | driver, adapter, backend |
| interface operation | One call that an interface defines, for example `observe` or `boot`. Written "operation" alone only in the files of the interfaces and the protocol. It is never the operation that `apply` executes. [interfaces] | method, action |
| call | One process that runs one interface operation for one step. [protocol] | invocation, job |
| right | What a call may do beside computing: `network`, `machine`, `members`, `host` or `root`. The descriptor states it, the operator accepts it, the runner enforces it. [protocol] | permission, privilege, capability |
| flow | The interface operations of one step, in an order that the core fixes. The field `flow` of an add-on lists steps; always write it as code. [interfaces] | pipeline, workflow |
| fact | A public value that another object, a playbook or `get` can read from an object. Never a secret value. [definitions] | attribute |
| output | A typed value that an interface operation or an add-on step gives to later work. [interfaces] | result (a result says how a call ended) |
| gate | A check with product knowledge on an add-on step. It answers `pass`, `wait` or `stop`, and can approve one exact effect. [packages] | approval, hook |
| kind | One type of object. The core defines all of them, in generic words. [kinds] | native kind, resource type |
| native field | A field outside of `config`. It means the same for every product. [definitions] | common field |
| definition | The file that describes a kind, an implementation or an extension as data. [definitions] | CRD, schema (the schema is a part of it) |
| bundled | Shipped with the build and put into the catalog by `controller install`. Used like any other package. [extensions] | built-in, default |
| product word | A name of a product, vendor or vendor tool. `words` of an `extension.yaml` or `addon.yaml` lists them, and a core file holds none. [architecture] | none |

## Words an operator meets

| Word | Meaning | Do not write |
| --- | --- | --- |
| acceptance id | Twelve hex digits that a plan with changes shows. They name its effects and pinned commits in one context. `--accept <id>` accepts the plan with that id. [safety] | token |
| add-on | An `Addon` object and its content: what is delivered to a target. [packages] | component, plugin |
| add-on run | One add-on on one target from one binding. Always both words. [bindings] | instance, "run" alone |
| artifact | A file in the catalog that is not a package: OS media, an installer, a client. [trust] | none |
| attended | Said of a command where the operator answers its question in person. [cli] | none |
| binding | An `AddonBinding`: this add-on, in this version, on these objects, with these inputs. [bindings] | none |
| `blueprint` | The Git repository of input files of a context. [state] | input repository |
| capability | A named thing that an add-on delivers on a target and that others require. [packages] | feature (an implementation has features) |
| catalog | The controller's store of what the operator added: packages and artifacts. [trust] | registry (it holds images) |
| change class | What a change of a field does after its object exists: `live`, `immutable` or `initial`. [objects] | mutability |
| context | One separate working set for one environment: repository copies, keyring, records and marks. It separates data, not privilege (TRUST-43). [state] | project, isolated |
| controller | The host where Bootwright runs. [controller] | bastion, control node |
| copy | Bootwright's own clone of a repository. [git] | mirror, cache |
| declared source | An endpoint in desired state that content comes from. [trust] | none |
| desired state | What the pinned commits of `blueprint` and the GitOps repositories declare. | none |
| direct delivery | Bootwright, not Git, keeps control of an eligible package. [bindings] | none |
| direct rebuild | A rebuild that installs the version that Git names now. [versions] | none |
| engine | The GitOps engine on a cluster, kind `GitOpsEngine`. [engine] | GitOps server, controller |
| engine file | The file in the engine repository that makes the engine apply one step folder. [engine] | none |
| engine repository | The repository that holds the engine files of all layers and nothing else. Only administrators change it. [engine] | none |
| environment | The platform that one context declares and builds. [environment] | estate |
| fleet | A set of clusters with their hubs. [fleet] | none |
| GitOps repository | A repository that an engine reads: a layer, or the engine repository. [git] | config repo |
| hand-off | The verified transfer of prepared content to an engine. [engine] | none |
| hardware controller | The management device of a physical machine. The field is `bmc`. [machines] | none |
| hop | One upgrade from one version to the next. [versions] | none |
| hub | A cluster that manages other clusters. [fleet] | none |
| import | Take the server's history as the copy. [git] | none |
| input file | A YAML file in `blueprint` with one object or a group of Secrets. [input] | manifest, descriptor |
| keyring | The encrypted store of Secret values of a context. [secrets] | vault, secret store |
| layer | The purpose of one GitOps repository, for example `infra` or `apps`. `blueprint` and the engine repository are not layers. [git] | tier |
| lost | The recorded state of a Git server that is gone. A completed recovery activation or the `destroy` of its run ends it. [git] | down, unreachable |
| Machine | A declared machine, physical or virtual. A `BareMetalHost` is the inventory entry of a physical one. [machines] | node, host (allowed in "controller host", "physical host") |
| member | A machine in a cluster. A member cluster is a cluster that a hub manages. [clusters] | none |
| object | One declared API object: a kind and a name. [objects] | resource (only for Kubernetes) |
| operation | One execution of a pinned plan: `apply`, `destroy`, `forget` and each other command that gets an operation id. A retry links back to the operation that pinned the plan. Compare "interface operation". [state] | job, transaction |
| operator | The person who runs Bootwright. | user, admin |
| package | A `tar.gz` archive with one descriptor: an add-on or an extension. [extensions] | bundle, chart |
| page | One Markdown file of a runbook: how to make or change one object. [runbook] | none |
| part | One named value of a Secret, for example `password`. [secrets] | key (it is cryptographic) |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. [secrets] | none |
| plan | The ordered steps of one operation, with what each one does. [plan] | none |
| provider | Where machines come from, kind `MachineProvider`. [providers] | substrate |
| publish | Push a copy to the Git server. [git] | none |
| rebuild | Create again a thing whose step was `done` and that is proved absent. [apply] | recreate |
| recovery point | A named snapshot of requests, Git history, artifacts, credentials and data references. [recovery] | none |
| replay | A rebuild that installs the input release and follows the declared route to the Git target. [versions] | none |
| root, child | On an engine, the root of a cluster and repository applies the engine files. A child applies one step folder. [engine] | app of apps |
| runbook | The pages in `runbook/` of `blueprint` that say how people make the same real state as `apply`. A lab case has a `runbook.md` of its own. [runbook] | playbook (only for Ansible) |
| Secret | A declared object: a type, its parts and how a value is made. It never holds a value. [secrets] | none |
| sensitive effect | An effect of class `data-loss` or `trust`. Only the acceptance id accepts it, never `--yes`. [safety] | dangerous action |
| site | A location, for example a data centre. [environment] | none |
| step | The smallest unit of work in a plan, with a durable result. [plan] | task, action, phase |
| step folder | The folder in a GitOps repository with the Kubernetes content of one step. [git] | none |
| sync back | Fetch a published repository into its copy, fast-forward only. [git] | pull |
| target | An object that a binding selects. [bindings] | none |
| variable | The name of a value in the pages of a runbook. Only the start page gives it the value. [runbook] | placeholder |
| vendor tool | A tool, command or resource that a vendor documents for an effect. [trust] | native tool |

## Words of the design

| Word | Meaning | Do not write |
| --- | --- | --- |
| admitted stop | Bootwright proved, or the operator confirmed, that nothing of an attempt still works. Never enough alone for a retry. [evidence] | stop proof |
| applied mark | The newest commit that an unscoped `apply` finished with every object done. [state] | none |
| bootstrap set | The add-on runs that Bootwright applies itself, because a managed Git server, or a cluster, needs them before that server can serve. [engine] | direct set |
| claim | The controller-wide note that one context drives one physical machine. [safety] | none |
| compatible mark | The newest commit that passed the check at a sync back. [compatibility] | none |
| confirmation | A fact that Bootwright cannot see and that the operator states in the plan, for one exact subject. [consent] | attestation, evidence |
| context id | A random id (`ctx-` and 32 hex digits) from `context init`. [state] | none |
| controller administrator | The person with root on the controller who writes its fencing files, approval files and `tools.json`. [evidence] | admin |
| fencing file | A root-owned file in which the controller administrator says that a former writer is cut off. [evidence] | evidence file, review |
| freeze | A suspension of a context that only its named command releases, for maintenance or recovery. [maintenance] | hold, lock |
| hold | What a command keeps on each object while it works on it. It ends with the command or its last process. [safety] | lock, freeze |
| instruction | One thing that a person does, in a runbook: commands and files in order, or work by hand. [runbook] | step (it is a part of a plan) |
| native object | A thing that Bootwright creates outside itself: a virtual machine, a system, a cluster. [safety] | live object |
| observation | A read-only look at a native object. It answers `present`, `absent`, `partial`, `foreign` or `unknown`. [plan] | probe, refresh |
| owner mark | The mark on a native object that Bootwright created: the context id and the id of the operation that created it. [safety] | label, tag |
| ownership proof | The evidence that a native object is this context's, usually the owner mark and the recorded native id. [safety] | none |
| produced value | A credential that a vendor tool creates, kept in the keyring under its object, or in the Secret that `into` names. [secrets] | none |
| receipt | Verified evidence of an effect in a record: kind, name and native id. [plan] | none |
| record | What Bootwright keeps about one step: request, outcome, receipts and native ids. "Recorded" means written there. [plan] | state file |
| request | The inputs that decide whether a done step must act again. [plan] | fingerprint, hash |
| seed | The first content that Bootwright writes into a GitOps repository for a new step. People own it afterwards. [git] | none |
| step executor | The part of the core that previews, runs and records steps. [architecture] | engine |
| store | `/var/lib/bootwright`: what Bootwright must remember. [storage] | database |
| take back | Record again a native object that has this context's owner mark but no record. A `trust` effect. [safety] | claim |
| transfer | Move control of content to an engine (the hand-off), or of a thing to an external owner. [handover] | none |
| unfinished step | A step whose record is `failed` or `unknown`. The next `apply` or `destroy` goes on with it. [apply] | none |

## Words that are never used

- "reconcile" for what Bootwright does. Bootwright applies; the engine
  reconciles.
- "drift". Write "a difference".
- "revision" for a Git commit. Only a field or value of the engine has one.
- "ignition" for Bootwright's own process. Write "bootstrap".
- "run" as a noun, except in "add-on run". Write "operation" or "command".
  The verb is fine.

## Banned words

These words never appear in the specs outside code spans. Only this table is
checked; the last columns above are guidance.

| Word | Use instead |
| --- | --- |
| ClusterAddon, ClusterAddonProfile, ClusterAddonBinding | `Addon`, `AddonBinding` |
| cutover | hand-off |
| takeover | hand-off, take back |
| workspace | context, context store |
| adopt | take back, transfer |
| adoption | transfer, hand-off |
| plan id | operation id, acceptance id |

[apply]: lifecycle/apply.md
[architecture]: core/architecture.md
[bindings]: gitops/bindings.md
[cli]: cli/cli.md
[clusters]: infra/clusters.md
[compatibility]: gitops/compatibility.md
[consent]: lifecycle/consent.md
[controller]: infra/controller.md
[definitions]: api/definitions.md
[engine]: gitops/engine.md
[environment]: api/environment.md
[evidence]: lifecycle/evidence.md
[extensions]: core/extensions.md
[fleet]: gitops/fleet.md
[git]: gitops/git.md
[handover]: lifecycle/handover.md
[input]: lifecycle/input.md
[interfaces]: core/interfaces.md
[kinds]: api/kinds.md
[machines]: infra/machines.md
[maintenance]: lifecycle/maintenance.md
[objects]: api/objects.md
[packages]: gitops/packages.md
[plan]: lifecycle/plan.md
[protocol]: core/protocol.md
[providers]: infra/providers.md
[recovery]: lifecycle/recovery.md
[runbook]: lifecycle/runbook.md
[safety]: lifecycle/safety.md
[secrets]: trust/secrets.md
[state]: lifecycle/state.md
[storage]: lifecycle/storage.md
[trust]: trust/trust.md
[versions]: gitops/versions.md
