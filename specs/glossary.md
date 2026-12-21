# Glossary

- **Area:** none
- **Owns:** Operator and design terminology
- **Related:** [kinds](api/kinds.md), [commands](cli/commands.md),
  [output](cli/output.md), [decisions](decisions.md)

## Words an operator meets

| Word | Meaning | Do not write |
| --- | --- | --- |
| acceptance id | Twelve hex digits that every plan that changes something shows. They name its effects, its pinned `blueprint` commit and the pinned commit of each GitOps repository it uses, in one context. `--accept <id>` accepts any plan whose id matches; `--yes` never accepts a sensitive effect. Owner: [safety](lifecycle/safety.md). | token, plan id |
| add-on | What a package defines: the `Addon` object and its content. Owner: [packages](gitops/packages.md). | cluster add-on, component, plugin |
| add-on run | One add-on on one target from one binding. Always written with both words. Owner: [bindings](gitops/bindings.md). | instance, installation, "run" alone |
| Application file | A file under `argocd/clusters/<cluster>/` of a GitOps repository. It declares one Argo CD Application for one step folder. Owner: [engine](gitops/engine.md). | none |
| artifact | A file in the catalog that is not a package: OS media, an installer, a client tool. Owner: [trust](trust/trust.md). | none |
| attended | Said of a command where the operator answers its question in person. For a sensitive effect, the operator types the acceptance id at the question. Owner: [cli](cli/cli.md). | none |
| BareMetalHost | The inventory entry of one physical machine: its BMC, hardware identity and disks. A Machine claims it. Kind `BareMetalHost`. Owner: [machines](base/machines.md). | none |
| binding | An `AddonBinding`: this add-on, in this version, on these objects, with these inputs. Owner: [bindings](gitops/bindings.md). | none |
| Bootwright | The product. | none |
| capability | A named thing that an add-on delivers on a target and that other add-ons require, for example `dataFoundation`. Owner: [packages](gitops/packages.md). | feature |
| catalog | The controller's store of what the operator added: packages and artifacts. Owner: [trust](trust/trust.md). | registry (a registry holds images) |
| change class | What a change of a field does after its object exists: `live`, `immutable` or `initial`. Owner: [objects](api/objects.md). | mutability |
| context | One separate working set on the controller for one environment: its repository copies, keyring, records and marks. It separates data, not privilege: package code on the controller can read every context ([TRUST-43](trust/trust.md)). Owner: [state](lifecycle/state.md). | workspace, project, isolated |
| controller | The host where Bootwright is installed and runs. Owner: [controller](base/controller.md). | bastion, control node |
| copy | Bootwright's own clone of a repository on the controller. Owner: [git](gitops/git.md). | mirror, cache |
| declared source | An endpoint named in desired state that content comes from: the vendor's default, a mirror, a Satellite, a registry. Owner: [trust](trust/trust.md). | none |
| delivery owner | Who applies the Kubernetes content of a binding: Bootwright for direct delivery, the engine for Git delivery. Owner: [bindings](gitops/bindings.md). | none |
| desired state | What the pinned commits of `blueprint` and of the GitOps repositories declare. | none |
| direct delivery | The binding keeps an eligible package under on-demand Bootwright control. Owner: [bindings](gitops/bindings.md). | none |
| direct rebuild | Rebuild by installing the version that Git names now. Owner: [versions](gitops/versions.md). | none |
| engine | The GitOps engine on a cluster. Kind `GitOpsEngine`. Never Bootwright's own step executor. Owner: [engine](gitops/engine.md). | GitOps server, controller, step engine |
| environment | The platform that one context declares and builds. Owner: [environment](api/environment.md). | estate, site (a site is a location) |
| fleet | A named set of clusters with their hubs. Kind `Fleet`. Owner: [fleet](gitops/fleet.md). | none |
| `blueprint` | The context's Git repository of input files. Owner: [state](lifecycle/state.md). | input repository, state repo |
| GitOps repository | A Git repository whose content an engine applies. Each one is a layer. Owner: [git](gitops/git.md). | config repo |
| hand-off | The verified transfer of prepared content to a GitOps engine. The parent and intended children have reconciled and the service is ready. Owner: [engine](gitops/engine.md). | cutover, takeover, adoption |
| hop | One upgrade from one version to the next, declared by one binding. Owner: [versions](gitops/versions.md). | none |
| hub | An OpenShift cluster that manages other clusters. Owner: [fleet](gitops/fleet.md). | none |
| import | Take the server's history as the copy. Owner: [git](gitops/git.md). | none |
| input file | A YAML file in `blueprint` declaring one object or a group of Secrets. Owner: [input](lifecycle/input.md). | manifest, descriptor |
| keyring | The context's encrypted store of Secret values. Owner: [secrets](trust/secrets.md). | vault, secret store |
| layer | The purpose of one GitOps repository, for example `cluster-base`, `infra-basic`, `management`, `platform`, `governance`. `blueprint` is not a layer. Owner: [git](gitops/git.md). | tier |
| lost | The recorded state of a Git server that is gone. Only a completed recovery activation ends it. Owner: [git](gitops/git.md). | down, unreachable |
| Machine | A declared machine, physical or virtual. Owner: [machines](base/machines.md). | node (a node is a member of a cluster), host (allowed only in "controller host", "Ceph host", "host cluster" and the kind `BareMetalHost`) |
| object | One declared API object: a kind and a name. Owner: [objects](api/objects.md). | resource (keep "resource" for Kubernetes resources) |
| OLM operator | A Kubernetes operator installed through the Operator Lifecycle Manager. | "operator" alone |
| operation | One execution of a pinned plan: `apply`, `destroy`, `forget` and each other command that [state](lifecycle/state.md) gives an operation id. A retry links back to the operation that pinned the plan. Owner: [state](lifecycle/state.md). | job, transaction, "run" |
| operation id | The id of one operation. `continuedFrom` and `replannedFrom` hold operation ids. Owner: [state](lifecycle/state.md). | plan id |
| operator | The person who runs Bootwright. | user, admin |
| package | A `tar.gz` file with one `addon.yaml`, Kubernetes templates and playbooks. Owner: [packages](gitops/packages.md). | bundle, chart |
| part | One named value of a Secret, for example `password`. Owner: [secrets](trust/secrets.md). | key (a key is cryptographic) |
| permanent handover | The verified end of Bootwright's management of a context. The operator proves independent administration, renewal and recovery, and Bootwright writes stop ([PRODUCT-14](product.md)). It is not a hand-off, which transfers content to an engine. Owner: [product](product.md#stages). | hand-off, retirement of a resource |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. Owner: [secrets](trust/secrets.md). | none |
| plan | The ordered steps of one operation, with what each one does. Owner: [plan](lifecycle/plan.md). | none |
| provider | Where machines come from: bare metal, libvirt, vSphere, KubeVirt. Kind `MachineProvider`. Owner: [providers](base/providers.md). | substrate |
| publish | Push a copy to the Git server. Owner: [git](gitops/git.md). | none |
| rebuild | Create again a thing whose step was `done` and that is now proved absent ([PLAN-31](lifecycle/plan.md), [APPLY-16](lifecycle/apply.md)). A release rebuild chooses between direct rebuild and replay. | recreate |
| recovery point | A named snapshot of effective requests, Git history, artifacts, credentials and data references. Its evidence states what is verified. Owner: [state](lifecycle/state.md). | none |
| replay | Install the input release and follow the selected [ReleasePath](gitops/versions.md) to the Git target. | none |
| root Application | The one Argo CD Application per cluster and repository that Bootwright creates. It applies the Application files. Owner: [engine](gitops/engine.md). | app of apps |
| Secret | A declared object of kind `Secret`: a type, its parts and, optionally, how Bootwright generates the value. It never holds a value. Owner: [secrets](trust/secrets.md). | none |
| sensitive effect | An effect of class `data-loss` or `trust`. Only the acceptance id accepts it. Owner: [safety](lifecycle/safety.md). | dangerous action |
| site | A location, for example a data centre. Declared in `Environment.spec.sites`. Owner: [environment](api/environment.md). | none |
| step | The smallest unit of work in a plan. A built-in kind and an add-on's `flow` both produce steps. Owner: [plan](lifecycle/plan.md). | task, action, phase |
| step folder | The folder in a GitOps repository with the Kubernetes content of one step, for one target or under `common/`. Owner: [git](gitops/git.md). | none |
| sync back | Fetch a published repository into its copy, fast-forward only. Owner: [git](gitops/git.md). | pull, mirror |
| target | An object that a binding selects. Owner: [bindings](gitops/bindings.md). | none |
| vendor tool | A tool, command or resource that a vendor documents for an effect. | native tool |
| writer | Whatever is allowed to change a thing: Bootwright in an explicit operation, an engine from a GitOps layer, a vendor controller, or a person with a vendor tool. For an input file, the party that authors it ([kinds](api/kinds.md)). Owner: [product](product.md#ownership). | owner (an owner mark proves who created a native object) |

## Words of the design

| Word | Meaning | Do not write |
| --- | --- | --- |
| applied mark | The newest commit of a repository that an unscoped `apply` finished with every object done. Owner: [state](lifecycle/state.md). | none |
| bootstrap set | The add-on runs that Bootwright applies itself, because something that Bootwright builds needs them before the Git server can serve. The engine package is handled separately under [DEC-97](decisions.md). Owner: [engine](gitops/engine.md). | direct set |
| claim | The controller-wide note that one context drives one physical machine. A second context is blocked on that machine. Used only for physical machines. Owner: [safety](lifecycle/safety.md). | none |
| compatible mark | The newest commit of a repository that passed the compatibility check. Owner: [compatibility](gitops/compatibility.md). | none |
| context id | A random id (`ctx-` and 32 hex digits) made by `context init`. An owner mark carries this id as one part of the ownership check. Owner: [state](lifecycle/state.md). | none |
| driver | The part of Bootwright that observes and acts on one step through a vendor tool, behind the [driver contract](architecture.md#driver-contract). Another vendor of a built-in function arrives as a driver; a component arrives as an add-on. Owner: [architecture](architecture.md). | plugin, provider (a provider is where machines come from) |
| controller administrator | The person with root on the controller who writes its protected evidence files and `/etc/bootwright/tools.json`. Bootwright cannot check that this person differs from the operator. Owner: [safety](lifecycle/safety.md#protected-evidence-files). | admin |
| freeze | A durable suspension of a context that only its named command releases: the maintenance freeze ([maintenance](lifecycle/maintenance.md)) and the recovery freeze ([state](lifecycle/state.md)). A freeze never releases itself. | hold, lock |
| hold | What a command puts on each object that it changes, for as long as it works on it. A second command reports a held object as busy. A hold ends when its command releases it or when the last process of that command ends; no other command breaks it. Owner: [safety](lifecycle/safety.md). | lock, freeze |
| native object | A thing that Bootwright creates outside itself with a vendor tool: a virtual machine, an installed system, a cluster, a pool. Owner: [safety](lifecycle/safety.md). | live object, real resource |
| observation | A read-only look at a native object. Its answer is `present`, `absent`, `partial`, `foreign` or `unknown`. Owner: [plan](lifecycle/plan.md). | probe, refresh |
| owner mark | The mark with the context id that Bootwright puts on a native object it creates. Owner: [safety](lifecycle/safety.md). | ownership label, tag |
| ownership proof | The evidence required for that resource, usually a matching owner mark and recorded native id. Without a record, a mark requires separate identity and provenance checks before take-back. Owner: [safety](lifecycle/safety.md). | none |
| produced value | A credential that a vendor tool creates and that nobody can declare before, for example an administrator kubeconfig. Bootwright keeps it in the keyring under its object. Owner: [secrets](trust/secrets.md). | none |
| protected evidence file | A root-owned JSON file under `/etc/bootwright` that attests a fact Bootwright cannot observe itself. It is admitted once, before the effect it allows. Owner: [safety](lifecycle/safety.md#protected-evidence-files). | receipt, token |
| receipt | One piece of verified evidence of an effect, kept in a record: the kind, name and native id of what a step produced or observed, for example the UUID of a BareMetalHost or the fingerprint of a host key, bound to the identity it was observed under. Owner: [plan](lifecycle/plan.md). | none |
| record | What Bootwright keeps about one step: its request, its outcome, its receipts and the native ids it created. Owner: [plan](lifecycle/plan.md). | state file |
| recorded | Said of a fact that Bootwright wrote to a record of the context, for example a recorded native id. A recorded state, such as a Git server recorded as lost, stays until a command changes it. Owner: [state](lifecycle/state.md). | none |
| records publication | How concurrent operations of one context publish their records: by compare-and-swap on the digest of the predecessor. They never wait on each other. Owner: [state](lifecycle/state.md). | write lock, records lock, operation lock |
| request | The inputs that decide whether a done step must act again. Owner: [plan](lifecycle/plan.md). | fingerprint, hash |
| seed | The first content that Bootwright writes into a GitOps repository for a step proved new: its step folder, first values and Application file. People own seeded content afterwards ([GIT-2](gitops/git.md), [GIT-33](gitops/git.md)). Only non-secret values are seeded. Owner: [git](gitops/git.md). | none |
| step executor | The component of Bootwright that previews, runs and records the steps of a plan. Owner: [architecture](architecture.md). | engine, step engine, execution engine |
| stage | One of the three periods of a deployment: provisioning, management and after permanent handover. Owner: [product](product.md#stages). | mode |
| stop proof | The protected evidence file that shows an unfinished attempt's process is gone. It is needed before a retry of an attempt that did not end cleanly and is never enough alone. Owner: [safety](lifecycle/safety.md). | none |
| take back | To record again a native object that carries this context's owner mark and has no record. It is a `trust` effect. Owner: [safety](lifecycle/safety.md). | adopt, claim |
| transfer | Moving control of content from Bootwright to a GitOps engine (the hand-off), or of a thing to an external owner during detach. Owner: [engine](gitops/engine.md). | adoption |

## Words that are never used

- "reconcile" for what Bootwright does. Bootwright applies; the engine
  reconciles.
- "drift". Write "a difference".
- "revision" for a Git commit. Reserve revision for a field or value reported by the GitOps engine.
- "ignition" for Bootwright's own process. Write "bootstrap".
- "run" as a noun. Write "operation" for one execution of a pinned plan,
  "command" for any other execution, and "add-on run" for an add-on on a
  target.

The verb "run" is fine, and so is the flag `--dry-run`.

## Banned words

These words never appear in the specifications outside code spans. The
"Do not write" columns above remain guidance for homonyms; only this table is
checked.

| Word | Use instead |
| --- | --- |
| ClusterAddon, ClusterAddonProfile, ClusterAddonBinding | `Addon`, `AddonBinding` |
| cutover | hand-off |
| takeover | hand-off, take back |
| workspace | context, context store |
| adopt | take back, transfer |
| adoption | transfer, hand-off |
| plan id | operation id, acceptance id |
