# Glossary

This file fixes the words of the Bootwright specs. Each word has one meaning
and one spelling. The last column of each table lists the words that a spec
never writes for that meaning. The first table holds the words an operator
meets; the second holds the words of the design.

- **Area:** none
- **Owns:** the meaning of every fixed word, the words never written for it,
  and the words that are never used
- **Related:** [product](product.md), [architecture](architecture.md),
  [objects](api/objects.md), [kinds](api/kinds.md), [decisions](decisions.md)

## Scope

- The fields and the rules of each kind: [kinds](api/kinds.md) and the files
  that it names.
- The names of commands and flags: [commands](cli/commands.md).
- The diagnostic classes and exit codes: [output](cli/output.md).
- The state of a decision: [decisions](decisions.md).

## Words an operator meets

| Word | Meaning | Do not write |
| --- | --- | --- |
| acceptance id | Twelve hex digits that name the exact sensitive effects of one plan in one context. Owner: [safety](lifecycle/safety.md). | token, plan id |
| add-on | What a package defines: the `Addon` object and its content. Owner: [packages](gitops/packages.md). | cluster add-on, component, plugin |
| add-on run | One add-on on one target from one binding. Always written with both words. Owner: [bindings](gitops/bindings.md). | instance, installation, "run" alone |
| Application file | A file under `argocd/clusters/<cluster>/` of a GitOps repository. It declares one Argo CD Application for one step folder. Owner: [engine](gitops/engine.md). | none |
| artifact | A file in the catalog that is not a package: OS media, an installer, a client tool. Owner: [trust](trust/trust.md). | none |
| attended | Said of a command where the operator answers its question in person. For a sensitive effect, the operator types the acceptance id at the question. Owner: [cli](cli/cli.md). | none |
| binding | An `AddonBinding`: this add-on, in this version, on these objects, with these inputs. Owner: [bindings](gitops/bindings.md). | none |
| Bootwright | The product. | none |
| capability | A named thing that an add-on delivers on a target and that other add-ons require, for example `dataFoundation`. Owner: [packages](gitops/packages.md). | feature |
| catalog | The controller's store of what the operator added: packages and artifacts. Owner: [trust](trust/trust.md). | registry (a registry holds images) |
| change class | What a change of a field does after its object exists: `live`, `immutable` or `initial`. Owner: [objects](api/objects.md). | mutability |
| context | One isolated working set on the controller for one environment: its repository copies, keyring, records and marks. Owner: [state](lifecycle/state.md). | workspace, project |
| controller | The host where Bootwright is installed and runs. Owner: [controller](base/controller.md). | bastion, control node |
| copy | Bootwright's own clone of a repository on the controller. Owner: [git](gitops/git.md). | mirror, cache |
| declared source | An endpoint named in desired state that content comes from: the vendor's default, a mirror, a Satellite, a registry. Owner: [trust](trust/trust.md). | none |
| desired state | What the pinned commits of `foundation` and of the GitOps repositories declare. | none |
| direct | Rebuild by installing the version that Git names now. Owner: [versions](gitops/versions.md). | none |
| engine | The GitOps engine on a cluster. Kind `GitOpsEngine`. Owner: [engine](gitops/engine.md). | GitOps server, controller |
| environment | The platform that one context declares and builds. Owner: [environment](api/environment.md). | estate, site (a site is a location) |
| fleet | A named set of clusters with their hubs. Kind `Fleet`. Owner: [fleet](gitops/fleet.md). | none |
| `foundation` | The context's Git repository of input files. Owner: [state](lifecycle/state.md). | input repository, state repo |
| GitOps repository | A Git repository whose content an engine applies. Each one is a layer. Owner: [git](gitops/git.md). | config repo |
| hand-off | Verified transfer of prepared content to a GitOps engine. The parent and intended children have reconciled and the service is ready. Owner: [engine](gitops/engine.md). | cutover, takeover |
| hop | One upgrade from one version to the next, declared by one binding. Owner: [versions](gitops/versions.md). | none |
| hub | An OpenShift cluster that manages other clusters. Owner: [fleet](gitops/fleet.md). | none |
| import | Take the server's history as the copy. Owner: [git](gitops/git.md). | none |
| input file | A YAML file in `foundation` declaring one object or a group of Secrets. Owner: [input](lifecycle/input.md). | manifest, descriptor |
| keyring | The context's encrypted store of Secret values. Owner: [secrets](trust/secrets.md). | vault, secret store |
| layer | The purpose of one GitOps repository: `cluster-base`, `infra-basic`, `management`, `platform`, `governance`. `foundation` is not a layer. Owner: [git](gitops/git.md). | tier |
| Machine | A declared machine, physical or virtual. Owner: [machines](base/machines.md). | node (a node is a member of a cluster), host (allowed only in "controller host", "Ceph host", "host cluster") |
| object | One declared API object: a kind and a name. Owner: [objects](api/objects.md). | resource (keep "resource" for Kubernetes resources) |
| OLM operator | A Kubernetes operator installed through the Operator Lifecycle Manager. | "operator" alone |
| operation | One invocation of apply, destroy or forget. A retry links back to the operation that pinned the plan. Owner: [state](lifecycle/state.md). | job, transaction, "run" |
| operator | The person who runs Bootwright. | user, admin |
| package | A `tar.gz` file with one `addon.yaml`, Kubernetes templates and playbooks. Owner: [packages](gitops/packages.md). | bundle, chart |
| part | One named value of a Secret, for example `password`. Owner: [secrets](trust/secrets.md). | key (a key is cryptographic) |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. Owner: [secrets](trust/secrets.md). | none |
| plan | The ordered steps of one operation, with what each one does. Owner: [plan](lifecycle/plan.md). | none |
| provider | Where machines come from: bare metal, libvirt, vSphere, KubeVirt. Kind `InfraProvider`. Owner: [providers](base/providers.md). | substrate |
| publish | Push a copy to the Git server. Owner: [git](gitops/git.md). | none |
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

## Words of the design

| Word | Meaning | Do not write |
| --- | --- | --- |
| applied mark | The newest commit of a repository that an unscoped `apply` finished with every object done. Owner: [state](lifecycle/state.md). | none |
| bootstrap set | The add-on runs that Bootwright applies itself, because something that Bootwright builds needs them before the Git server can serve. The engine's own package is not part of it: Bootwright always applies that one. Owner: [engine](gitops/engine.md). | direct set |
| claim | The controller-wide note that one context drives one physical machine. A second context is blocked on that machine. Used only for physical machines. Owner: [safety](lifecycle/safety.md). | none |
| compatible mark | The newest commit of a repository that passed the compatibility check. Owner: [compatibility](gitops/compatibility.md). | none |
| context id | A random id (`ctx-` and 32 hex digits) made by `context init`. It proves which context created a native object. Owner: [state](lifecycle/state.md). | none |
| hold | What a command puts on each object that it changes, for as long as it works on it. A second command reports a held object as busy. Owner: [safety](lifecycle/safety.md). | lock |
| native object | A thing that Bootwright creates outside itself with a vendor tool: a virtual machine, an installed system, a cluster, a pool. Owner: [safety](lifecycle/safety.md). | live object, real resource |
| observation | A read-only look at a native object. Its answer is `present`, `absent`, `partial`, `foreign` or `unknown`. Owner: [plan](lifecycle/plan.md). | probe, refresh |
| owner mark | The mark with the context id that Bootwright puts on a native object it creates. Owner: [safety](lifecycle/safety.md). | ownership label, tag |
| ownership proof | What proves that a native object is this context's: its owner mark, together with the native id that Bootwright recorded at creation where a record exists. For a thing that cannot carry a mark, the recorded native id alone. Owner: [safety](lifecycle/safety.md). | none |
| produced value | A credential that a vendor tool creates and that nobody can declare before, for example an administrator kubeconfig. Bootwright keeps it in the keyring under its object. Owner: [secrets](trust/secrets.md). | none |
| record | What Bootwright keeps about one step: its request, its outcome and the native ids it created. Owner: [plan](lifecycle/plan.md). | state file, receipt |
| request | The inputs that decide whether a done step must act again. Owner: [plan](lifecycle/plan.md). | fingerprint, hash |
| take back | To record again a native object that carries this context's owner mark and has no record. It is a `trust` effect. Owner: [safety](lifecycle/safety.md). | adopt, claim |

## Words that are never used

- "reconcile" for what Bootwright does. Bootwright applies; the engine
  reconciles.
- "drift". Write "a difference".
- "revision" for a Git commit. Reserve revision for a field or value reported by the GitOps engine.
- "ignition" for Bootwright's own process. Write "bootstrap".
- "run" as a noun. Write "operation" for one execution of `apply`, `destroy`
  or `forget`, "command" for any other execution, and "add-on run" for an
  add-on on a target.

The verb "run" is fine, and so is the flag `--dry-run`.
