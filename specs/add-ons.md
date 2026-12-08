# Add-ons

An add-on is one reusable `olm` or `manifestSet` declaration, a
`ClusterAddon`; a built-in package is a registry entry compiled into the
executable. A `ClusterAddonBinding` attaches either to an `OpenShiftCluster`
that the context builds. [The add-on API](api/addons.md) owns admission of
`ClusterAddon`, `ClusterAddonProfile` and `ClusterAddonBinding`; this page owns
the boundary those declarations cross and the lifecycle of the built-in
packages a binding selects. [Add-on coverage](add-on-coverage.md) lists each
built-in package with its objects, configuration, readiness and acceptance.

## Trust boundary

An authored add-on is declarative data, or the executable OLM shape, under the
[custom-code rule](security.md#custom-code), which owns what that shape grants. A built-in package's hooks are
pure Go reviewed with the executable, and its only remote effects are the
[cluster object adapter](#the-cluster-object-adapter)'s. Authors cannot
select [drivers](deferred/add-ons-design.md), inventory, retry policy or
lifecycle order, and cannot select executable code except as that shape. A step
that names a playbook, roles or collections is admitted as inert data and
makes its package lifecycle-ineligible regardless of origin. The
[compiler boundary](api.md#compiler-boundary) applies to declarations.

An authored OLM add-on's catalog image and ClusterServiceVersion are code the
author chooses, and the operator they install runs with the privileges that
code requests. The admission rules on its custom resources, namespace and
catalog priority are [defense in depth](api/addons.md#executable-olm-add-ons),
not a containment boundary. One of them is a guard at execution: each custom
resource's gate names exactly one `CustomResourceDefinition` of the resource's
API group and also holds a check that the definition's `spec.scope` is
`Namespaced` and a check that its `status.acceptedNames.kind` is the
resource's own kind. The gate therefore proves the resource's own kind is
namespaced, and a cluster-scoped kind, or a kind another definition of the
group serves, never passes its gate and nothing is created. `spec.scope` is a
path only a `statusPhase` check of a `CustomResourceDefinition` may read.

Nothing is discovered ambiently. Working directories, `PATH`, environment
variables, user configuration, Ansible paths, network registries and global
plugin locations contribute no package, and desired state and package fields
cannot select a hidden catalog.

Add-ons consume the published capabilities of Container cluster, Storage,
Machine and Secrets; they cannot bypass those invariants or invoke another
add-on as a workflow. `CustomPlaybook` is a separate
[reserved, non-executable surface](api/custom-playbooks.md).

## Built-in packages and selection

A built-in package is reviewed Go code released in the executable: a name of
at most nine bytes, the capability tokens it provides and requires (some
required only by a configuration, through a pure function), a default
readiness timeout, its OLM operator when it installs one, a closed
configuration schema, admission rules over that configuration and the bound
cluster's admitted facts, and a pure renderer that contributes operands,
Secret placements and readiness checks to a
[cluster object program](#the-cluster-object-program). The executable is its
only copy: no catalog file, registration or download exists, and a package
never names or carries code the adapter runs. No package registers a default
channel, CSV or catalog image, a version pairing or a compatibility
statement; the operator selects them (D163). A package's default catalog
source is the documented OLM catalog name only, never an image, tag or
channel, and its operator gate re-verifies the name; `fdf` and `gitlab` have
none and require `subscription.source`. Release differences in
mechanics are
[version specializations](architecture.md#implementations-and-version-variation).
A package provides a capability only when a rule in the tree reads it or the
[add-on API](api/addons.md#clusteraddon) defines its meaning.

The bound cluster's admitted facts are derived purely from the whole
effective catalog, one derivation per owning domain, so a package's rules can
check its configuration against addresses, exports and trust that other
declarations hold, never against a live system.

A binding selects a built-in package by naming it under
[`spec.packages`](api/addons.md#built-in-packages); the member's value is the
package's configuration. An authored add-on a binding selects never has a
built-in package's name, because both name an instance; selection refuses the
add-on at its selecting entry, and nothing resolves one name through the other.
A package is bound to one cluster at most once across that cluster's bindings. The capability graph spans the packages and authored
add-ons that every binding of the cluster selects. Selection checks OLM
package, namespace and owned catalog identities across those instances.
[Admission diagnostics](api/addons.md#admission-diagnostics) describes the
catalog ownership and subscription rules.

A package may be a last package: its instance runs after every other block of
the `add-ons` stage that requires its cluster's installation block, the
cluster's other instances and its cluster network block, provides no
capability, and is selected at most once per cluster. The GitOps package is
one, so Argo CD starts only after the objects of those blocks are complete. A
block of another stage that reaches the cluster's API is not among them and is
not waited for.

A package's configuration may name a `CephConsumer` it consumes, declared
by its descriptor's `Consumes`. The consumer, its storage cluster and their chain join the consuming cluster's
[selection closure](api/environment.md#cluster-selection), the
instance requires the consumer's block, and one consumer is consumed by at
most one package instance across the input. The consumer's external-cluster
details reach the cluster only as an [owned Secret](#owned-secrets) placed
from the consumer block's produced material.

An authored `ClusterAddon` of the executable shape, a managed namespace and an
OperatorGroup of its own namespace or all, is selected as an instance named
after the add-on ([instances and blocks](#instances-and-blocks)). A binding that
selects one of any other shape, directly or through a profile, is refused at
`apply --dry-run` and `apply` under the [refusal table](#refusal-table), and
[B90](milestones/m4.md#b90) tracks the rest. `ClusterAddon` and
`ClusterAddonProfile` are definitions that perform nothing by themselves; a
binding's selection is what has effects.

The [cluster network block](openshift-clusters.md#post-installation-network-configuration)
requires the instance that provides `nmstate`
([B735](milestones/m4.md#b735)), and the MetalLB package carries its own
address pools and advertisements as its configuration
([B727](milestones/m4.md#b727)), never the cluster's.


### Package qualification

Every built-in package passes, before it is offered: registry conformance
(name, namespace and OLM package unique; a provided token implies a readiness
check; its schema and its Go configuration type agree); purity and
determinism of its hooks; content safety of its rendered program at its
largest admitted configuration (no `Secret` object, reserved key, `status`,
managed fields or template delimiter, every Secret part used once, within the
bounds); an admission test per rule, among them
`TestPackageTimeoutAdmission`; a schema-maximal configuration, every member of
its `spec.packages` schema present, that compiles, decodes into its Go
configuration type and plans (`TestSchemaMaximalPackagesCompileDecodePlanAndCoverEveryMember`);
a schema `timeout` default equal to its `Budget`
(`TestPackageTimeoutDefaultsEqualTheirBudgets`); render, request and plan
goldens (`TestBuiltinPackageRequestGoldens`); a
fake-cluster journey (fresh apply, continuation `unchanged`, unknown resolved
by observation, a foreign object refused, a plan of another CSV never approved,
retirement contacting nothing); and parity with its coverage row
(`TestBuiltinPackageCoverageRowsMatchTheRegistry`). Its
submilestone's operator gate qualifies it on a real cluster.

## The package listing

`bootwright catalog add-ons list` reports each built-in package of the executable:
its name, provided and required capabilities, OLM package, default catalog
source and configuration members. It reads no context, file or network. No
command registers, replaces or deletes a package.

`bootwright catalog add-ons info --name <package>` describes one package the same way:
its one-line purpose (a required `Summary` of at most 120 bytes that the
registry refuses to hold empty or with a control character), the capabilities
it provides and requires, with the meaning of "requires"
([built-in packages](#built-in-packages-and-selection)), its OLM package and
default catalog source, every leaf field path of its
[`spec.packages` member](api/addons.md#built-in-packages) with whether it is
required and its default, derived from the schema, the namespaces it may place
Secrets in, the PackageManifest lookup in `openshift-marketplace` that answers
a channel and CSV, and a binding skeleton whose required leaves are `<field>`
placeholders and which validates once they are replaced. An unknown name is the
`access.target` refusal that names `catalog add-ons list`. Text and JSON carry the same
facts ([output](cli/output.md)).

## Instances and blocks

Each package a binding selects, and each authored add-on of the executable
shape, is one instance, and each instance is one block in the `add-ons` stage;
an authored instance is named after its add-on, in place of `<package>` below:

| Member | Value |
| --- | --- |
| Identity | `addon-<package>-<cluster>`, [hashing an identity over 63 bytes](state-reconciliation.md#durable-identities-and-private-paths) |
| Kind and object | `ClusterAddonBinding`, `<cluster>.<package>` |
| Implementation | `addon-instance-v1`, for every package and authored add-on |
| Requirements | the cluster's blocks; every instance on the same cluster that provides a capability the package requires; every instance that a binding named by its binding's [`spec.afterRefs`](api/addons.md#clusteraddonbinding) selects; the installation block's `kubeconfig` as a [produced input](state-reconciliation.md#produced-material-custody); the objects the package's configuration references that another block realizes, with their produced material when a Secret placement takes it; and, for a [last package](#built-in-packages-and-selection), the blocks that section names |
| Apply description and impact | `install add-on <package> on <cluster>`; `install-addon <package> <cluster>` |
| Removal description and impact | `retire add-on <package> with <cluster>`, saying its objects leave with the cluster's disks or stay on a cluster that keeps running; no impact |

Dependency edges, derived and [authored](api/addons.md#clusteraddonbinding), order instances, and an apply can [stop after one instance](state-reconciliation.md#stopping-after-an-add-on-instance); the order of the instance function
(dependency order, then binding name, then package name) only breaks ties. The
request, version `requestVersion` in `internal/addons/instance/catalog.go`,
freezes the cluster, binding and
package, the `descriptor`, the controller placement, the `oc` of the cluster's exact release, one
readiness budget in seconds, the rendered program, the names of the Secrets it
places, the sorted unique `placementNamespaces` its package declares for those
placements, which every reader of the request takes from it and never from the
package name, and its produced inputs by producer kind, object and output,
never their bytes. A request's namespaces come from this build's registry, and
a request another build froze is refused by the content digest below before
any capability call.
The `descriptor` is empty for a built-in package and, for an authored add-on,
the 64 lowercase hexadecimal digits of the SHA-256 of its normalized
definition, so an edited definition changes the request. An authored request
has no `placementNamespaces` and no Secret, and it is never looked up as a
registry package: apply and observation refuse it with
`addon.frozen-other-build`, naming the package, when its frozen program
creates anything outside the add-on's own namespace other than that Namespace
and the CatalogSource in `openshift-marketplace`, before any adapter call,
while retiring it still works.
The content digest covers the implementation, request, evidence
and program versions, the ownership and approval rule tags, and the registry
digest: every built-in package's declared fields and its pinned render
goldens (`TestTheRegistryDigestMatchesEveryPackageAndItsRenders`). A change to
what a package declares or renders in its goldens moves the digest; a render
change no golden shows is not covered, so every package keeps at least one
golden (`TestEveryBuiltinPackageHasARenderGolden`). Another build
continues or removes an add-on operation only as
[dependency safety during recovery](state-reconciliation.md#dependency-safety-during-recovery)
proves.

An attempt runs under one absolute deadline, its start plus the budget, which
mutation consumes; the run deadline is the budget plus ten minutes, and
admission bounds a budget at `5h50m`. An instance is never removed from a
completed apply; an input that only adds what an
[additive apply](state-reconciliation.md#additive-apply) admits is installed by
one, and repeating `apply`
over a completed apply under its unchanged input contacts no cluster. An
addition that would make an existing instance wait, as a last package installed
on that cluster does, refuses
([lifecycle unit](state-reconciliation.md#lifecycle-unit),
[D153](milestones/backlog.md#d153)).

## The cluster object program

A program is ordered steps from a closed vocabulary: create an owned object,
place an [owned Secret](#owned-secrets), wait for an owned CatalogSource to
report `READY`, subscribe with an [approval policy](#olm-installation),
approve a dependent Subscription's first plan, and wait for
[checks](#readiness); readiness checks follow the last step. A step starts
only after the previous one proved its postcondition. A phase's gate checks
hold before any of its Secrets or objects is created, and a gate or check may
name an object the program never creates, such as a CustomResourceDefinition
or an operator's own resource; while waiting, such an object's absence is not
yet a result. An object entry holds its `apiVersion`, `kind`, namespace and
name, whether its kind is namespaced, and its canonical body. A program holds
at most 64 owned objects, 32 checks and 96 steps, and its request fits
the [request bound](contexts.md#storage-locking-and-publication)
(`reconciliation.MaxRequestBytes`); planning refuses a program past a bound,
naming it.
Bodies are canonical JSON and never hold a `Secret` object, Secret bytes,
`status`, managed fields, the owner annotation or a template delimiter.

The program is the one Kubernetes object port. A block that is not an add-on
instance, such as the
[cluster network block](openshift-clusters.md#post-installation-network-configuration),
freezes the same program section, version `clusterobjects.Version`, in its own
request and runs it through the same adapter. The section carries every
approval policy and Secret placement source the built-in packages use, so a
later package moves no program version.

The native client reads each `oc` answer within 16 MiB of standard output and
error together and 30 seconds, killing the call at the first limit, and reads
an answer past either, or one that is not UTF-8, as a failed call.

## Ownership receipts

Bootwright creates an object only when it is absent and never patches,
applies over, adopts or deletes an existing one; the exceptions are the
[approvals](#olm-installation) of InstallPlans and the uid-preconditioned
delete of an [online removal](#retirement), which deletes only an object its
own receipt names. Each created object carries
the owner annotation, its mark: the SHA-256 of the domain
`bootwright.cluster-objects.owner-v1`, NUL, the identity of the apply whose
plan holds the block, NUL, the block's identity, NUL and the object's group,
kind, namespace and name, so the mark read from one object never matches
another. Creation names
the field manager `bootwright-` followed by the first 32 hexadecimal digits of
the per-block value, the same SHA-256 without the object's identity. Both are
unique to the operation and stable across continuation, resolution and
context rename.

The frozen request names every object and its desired digest, the SHA-256 of
its canonical body, before any attempt runs. Completion evidence holds one
receipt per owned object: its identity, the `uid` its creating response
returned, its desired digest, whether it was created or found unchanged, and
the basis of its ownership: `created`, `uid-matched` or `mark-recovered`. A
present object is this block's own when its `uid` equals a receipt of the
block, or, when the block holds no receipt for it, its owner annotation equals
that object's mark and its server-set `metadata.creationTimestamp` is not
earlier than the operation's registration, less the clock-skew allowance,
`clusterobjects.ClockSkew` (5 seconds); any other present object is foreign and
refuses, naming its kind, namespace and name. Only a recorded `uid` proves ownership
outright; the mark is a recovery rule for an object whose receipt was lost with
an interrupted or failed attempt, not a proof, because every value it hashes is
readable from the cluster. A `mark-recovered` receipt records the `uid` the
read returned and keeps that basis when a later read finds the same `uid`, so
a mark never becomes a proof by being observed again; the completion evidence
carries each basis.

## The cluster object adapter

The adapter runs on the controller with the `oc` the controller stage
installed for the cluster's exact release and the kubeconfig
[custody](state-reconciliation.md#produced-material-custody) lends as a
material file, and bounds every request at 30 seconds. Two Bootwright modules
start only that `oc`, by argument list: a read module that only reads and a
write module that only creates objects, approves an InstallPlan and deletes
an object a receipt names by its uid. Every read names the resource by kind, version and group, never by a bare
kind, plural or short name. A create uses `--filename=-` with the explicit
`apiVersion` and `kind` in its input body. For each owned object in program order it:

1. reads it by name; only the API's not-found answer is absence, and every
   other failed read is unknown, retried until the deadline before any
   mutation;
2. creates an absent object, carrying the owner annotation and the field
   manager, and keeps the response's `uid` as its receipt; a failed create is
   read again: own is its receipt, foreign refuses, and absent fails the
   attempt naming the object, except that a refusal the API classified, by its
   status reason and never its message, as `InternalError` or
   `ServiceUnavailable`, as when an admission webhook is not yet serving, is
   retried at the next poll until the deadline;
3. compares an own present object with its body: every declared field must be
   present with an equal value; a list must have the declared length and equal
   elements in order; a map may hold members the API or an operator added,
   except that an owned Secret's data key set and an RBAC object's `subjects`
   and `rules` must equal the declared ones exactly, and a Subscription's
   whole `spec` must equal the rendered spec, with no undeclared member, before
   any plan of it is approved; Bootwright names those top-level members on each
   program object as its `exact` list, and the adapter compares exactly only
   the members it names; equal is `unchanged`, and a difference fails the attempt
   naming the object and the first differing field.

Every read and create projects only the fields the evaluators need: identity,
`uid`, `creationTimestamp`, the owner annotation, the declared fields and the
status members a check names. A Secret is created with output that carries
only its name and read through a projection of metadata, type and data key
names; the value comparison of a continuation runs inside the write module's
place action under `no_log` against the lent material and returns only
`equal` or the differing key, so no module result ever holds a Secret `data`
value. An InstallPlan is read through a projection of its `spec`, owner
references and `status.bundleLookups`, never `status.plan`.

Results name objects by kind, namespace and name only; no request body, API
response or material reaches evidence, logs or output. The adapter's one
delete form serves the [online removal](#retirement): it deletes only an object a receipt with
basis `created` or `uid-matched` names, refusing before any delete when a
receipt is `mark-recovered`; it reads the object's plural from the served
discovery document, sends `oc delete --raw <path> -f -` whose body is a
`DeleteOptions` with `preconditions.uid` set to the receipt's uid and
`propagationPolicy: Foreground`, reads `NotFound` as absent, a transient
status as a retry, and a type whose receipt version the API no longer serves
through another version its group still serves, read from the group's
discovery document; only a type no version of its group serves, its definition
gone, reads absent. It reads a `Conflict` by reading
the object again: absent is removed, the receipt's uid waits for its absence
(a `Terminating` namespace answers `Conflict` while its finalizers run), and
any other uid refuses. A program may freeze a revert for a created object:
a `spec` member path, the value nmstate or another operator documents as
that object's removal, and the targets that report it enacted (a condition
check, a `status` path whose integer must reach the generation the revert
produced, a subject such as `node <name>`, and optionally a condition of the
reverted object that reports no target matching it), the native members it
releases without restoring them, which the plan names retained, and
optionally a retrigger: another `spec` member and two distinct values that
make the target's tool apply an unchanged revert again. A created
nmstate `NodeNetworkConfigurationPolicy` must freeze exactly one revert with a
retrigger and an unmatched condition on each target, or
the program does not validate and its delete form refuses before any write.
The delete form then first
reads the object (absent ends its removal, another uid refuses), sets that
member with a JSON patch `add` whose first operation tests
`/metadata/uid` against the receipt's uid, reads `NotFound` as absent, and
waits until every target reports the condition at that generation. When the
patch left the generation it read and a target reports a failure condition
at it, the delete form sets the retrigger member, once, to the value it does
not hold, records the object as `retriggered` in its evidence, and waits for
the new generation. A target still reporting a failure condition, named by
its type and reason, refuses
in `clusterobjects.revert-unenacted` naming the subject and the enactment;
an absent target while the object reports its unmatched condition refuses at
once in `clusterobjects.revert-unmatched`; and the budget ending first refuses
naming the subject; none deletes anything. It then proves absence by not-found, naming a
`Terminating` namespace's true conditions when its budget ends, and publishes
what it removed before a refusal. It deletes
the kinds a package declares in its removal order first, group by group (ACM's
`MultiClusterObservability`, then `DiscoveryConfig` and `AgentServiceConfig`,
then `MultiClusterHub`; GitOps's bootstrap `Application`, then
`GitopsService`), then the rest in reverse program order; the order is program
data, so it moves the frozen request. Its removal read reads each receipted
object once: not-found or another uid is removed, a present object with the
receipt's uid remains, and an unread one is unknown.

When execution refuses after partial progress, its receipts and observations
are published on the private result channel before the attempt fails. The
retained task output reports the bounded refusal (each native string is
[bounded to 256 bytes](#readiness)), which names the object by kind, namespace
and name and the failed proof and holds no request body, response or material;
censoring request and evidence values must not hide that reason.
If publication itself fails without an execution refusal, the task reports the
fixed message `cluster object result could not be published`
(`test_failed_publication_keeps_receipts_before_reporting_the_reason`). A
failure remains a failure in either case.

## OLM installation

A package or authored add-on that installs an operator creates its owned namespace, its
OperatorGroup, its owned CatalogSource in `openshift-marketplace` when the
configuration declares one (with the configuration's explicit priority, then a
wait for `READY`), and one Subscription with `installPlanApproval: Manual` and
the `channel` and `startingCSV` the configuration declares. Default
CatalogSources and `OperatorHub` are never changed.

The subscription step waits for the Subscription's InstallPlan and approves it
only when its owner references name the Subscription's `uid`, it asks for
manual approval, its CSV list is exactly the `startingCSV`, and every
`status.bundleLookups[].catalogSourceRef` names the Subscription's `source`
and `sourceNamespace`; the approval is
one JSON patch that first tests the plan's `uid`, CSV list and approval mode,
so the plan checked is the plan approved. A plan already approved that passes
the same tests is accepted on continuation. Before the pinned CSV is installed,
any other plan fails the attempt naming its CSVs. Once the pinned CSV is
installed, later plans are left untouched; a pending upgrade does not make a
healthy pinned installation unknown or require removal. Bootwright never
approves an upgrade plan. A Subscription reporting `ResolutionFailed` fails
the attempt at once, naming its message, unless its pinned CSV is already
installed and reports `Succeeded`; a newer upgrade's resolution failure does
not invalidate that healthy pinned installation. A failure is transient when
its message is OLM's catalog-read failure (`error using catalogsource
<namespace>/<name>: …`) or the same Subscription also reports
`CatalogSourcesUnhealthy`: OLM resolves a namespace against every catalog, so
one catalog it cannot read fails the resolution of Subscriptions that do not
use it. The attempt then waits within its deadline and fails at the deadline
naming the message
(`test_resolution_failed_waits_while_a_catalog_source_is_unhealthy`). That
any other resolution failure is permanent is an assumption, re-verified by
[B1125](milestones/m4.md#b1125).

The operator is installed when the Subscription's installed CSV is the
`startingCSV` and that CSV reports `Succeeded`; the current CSV is reported,
never compared, and a pending upgrade waits for the operator. An observation
also reads as installed a later CSV the Subscription's own
[replacement chain](#observation-and-continuation) reached. The evidence
records the approved plan, the installed CSV and its version, any such chain,
the catalog image and the bundle image the plan that installed the CSV
resolved, and any maximum OpenShift
version the CSV declares through the `olm.maxOpenShiftVersion` property in
its JSON `olm.properties` annotation, as evidence and never as a rule. An
operator-managed package also records the catalog of each later plan it
approves, from the plan's `bundleLookups`. Every native string recorded or
diagnosed follows the bound of [Readiness](#readiness).

A package whose operator approves the Manual InstallPlans of its own
namespace states the operator-managed approval policy and its reason in
its descriptor's `OperatorManagedReason`, which the registry requires for
that policy and which its [coverage row](add-on-coverage.md#built-in-packages)
repeats. Until the
Subscription's installed CSV is the `startingCSV`, Bootwright approves
only the plan the Subscription owns whose CSV list is exactly the
`startingCSV`, by the same tests, and fails a plan of its Subscription that
lists any other CSV beside it. Once that CSV is installed, Bootwright
approves nothing and fails on no plan: every later plan, including those of
the Subscriptions the operator creates, is the operator's. The package's
own checks then prove its operands. The evidence lists each InstallPlan
and CSV of the namespace, as evidence and never as a rule. An attempt
refuses a foreign CSV or a retention gap immediately and reports both CSVs
and the cause. When the approved chain reaches a replacement, the attempt
waits while that CSV is installing and refuses once it reads `Succeeded`,
naming the installed and pinned CSVs.

Some operators create another operator's Subscription themselves. A
package whose configuration fixes that Subscription's spec (the ACM hub's
multicluster engine) names it as a dependent: the adapter waits for it and
requires its `spec.name`, `channel`, `source`, `sourceNamespace` and
`startingCSV` to equal the values the configuration renders for it, with
`installPlanApproval: Manual`, and its server-set `creationTimestamp` to be
no earlier than that of the owned object whose operator creates it;
otherwise it fails, naming the Subscription and field. It approves the
dependent's first plan by the same tested patch, only when the plan belongs
to that Subscription, lists exactly that CSV and resolved its bundle from
that `source` and `sourceNamespace`. A
dependent Subscription is neither owned nor foreign; its installed CSV is
checked like the package's own, and its absence after a completed apply is
a partial realization. These approvals are the only writes to objects
Bootwright did not create.


## Readiness

| Check | Holds when |
| --- | --- |
| `csvSucceeded` | the Subscription's installed CSV is the expected one (the declared `startingCSV`, or the CSV the check names for a dependent Subscription), or in an observation a CSV the Subscription's [replacement chain](#observation-and-continuation) reached from it, and reports `Succeeded` |
| `condition` | the object's condition of that type has that status and, when the condition or the object reports an observed generation, it is the object's current generation; a declared failure condition fails the check at once, naming the object, condition and reason |
| `resourceExists` | the object is present; it need not be owned |
| `statusPhase` | a named status field holds one of the declared values; any other value, an unknown one included, is not ready |

All waits and checks of an attempt share its one absolute deadline. Checks
are read every ten seconds; a failed read while waiting is not yet a result,
and in an observation it is unknown. A condition whose
`lastTransitionTime` is older than the newest `lastTransitionTime` among its
object's conditions is recorded as `stale` in the evidence; staleness never
changes whether the check holds
(`test_a_condition_older_than_the_newest_of_its_object_is_stale_and_still_decides`,
`TestObservationTable`). At the
deadline the attempt fails, naming each unmet check and its last observation,
and the next invocation retries. A check whose read the API server did not
answer is observed as `unknown`, followed by the server's status reason when
`oc` named one, such as `unknown (ServiceUnavailable)`
(`test_an_unanswered_check_names_the_server_reason_until_the_deadline`). The authored `ClusterAddon` readiness API
keeps its three arms; `statusPhase` and failure conditions are program checks.

Every native string that reaches evidence or a diagnostic (a condition reason
or message, a last observation, an OLM resolution message, an image
reference, a CSV or plan name, a maximum OpenShift version) is bounded to 256
bytes, stripped of control characters, and recorded only after validation of
its grammar: an image reference by the reference grammar, a CSV or plan name
as a DNS subdomain, `olm.maxOpenShiftVersion` as `<major>.<minor>`. An invalid
value is recorded as `invalid` and never decides.

## Owned Secrets

A package places a Secret in its cluster only through a Secret placement: the
target namespace, name and Kubernetes type, and the mapping of the bound
Secret's parts to data keys, with optional labels and non-secret keys. The
apply binds the Secret, the attempt lends exactly the mapped parts, and the
adapter builds the object in memory and creates it as any owned object. A
placed part's bytes are copied exactly, multi-line documents included, and
never trimmed, re-encoded or parsed; a `tlsCertificate` Secret's certificate
and private key become a `kubernetes.io/tls` Secret's `tls.crt` and `tls.key`.
Its desired digest covers its metadata, type, key names and the values of its
non-secret keys, which are part of the canonical body, and never a lent value;
an apply continuation compares the lent values in memory and the non-secret
values, and reports only `unchanged` or the differing key, and an observation
compares type, key names and non-secret values, never a lent value. A
placement's namespace is one the program owns or one of the
`placementNamespaces` its package declares (for `gitops`, the default Argo CD
instance's namespace `openshift-gitops`), and its type is `Opaque` or `kubernetes.io/tls`; planning refuses any other
namespace or type naming the placement.
[Material placed in a cluster](secrets.md#material-placed-in-a-cluster)
states what remains after retirement. A global pull-secret merge is refused.

A placement may instead take a whole produced material entry that another
block proves, named by that block's kind, object and output, as one data
key. The instance names it as a
[produced input](state-reconciliation.md#produced-material-custody), the
attempt is lent the entry, and the digest, comparison and observation
rules above apply unchanged; an unproved entry is never placed. A produced
placement source is one of a closed set the program version names: a
`CephConsumer`'s `external-details`. Planning refuses any other
producer kind or output, in particular every `kubeconfig` and `dashboard`
output, naming the placement.

An authored add-on places no Secret.

## Observation and continuation

An observation is read-only and reads every program object, the OLM state and
every check once: every object own and equal with every check holding is
completion; every object absent is no effect; some own objects with the rest
absent, not ready or not equal to its declared body is a partial realization.
A foreign object is unknown, and its remedy is to destroy and apply again,
except for an instance an
[additive apply](state-reconciliation.md#additive-apply) added: its remedy is
to remove or correct the object and repeat `apply`, which observes it again,
because a `destroy` takes the whole lineage and its cluster back. When no object
is foreign and no retention gap is named, a read that failed, of an object or
a check, is unknown, and its remedy is to let the cluster's API answer and
repeat the command that observes it again ([resolution outcomes](state-reconciliation.md#resolution-outcomes));
`instance.Capability.Unresolved` gives it and
`TestAFailedReadIsObservedAgainNotDestroyed` holds it. An installed
CSV other than the expected one that no replacement chain reached is unknown
with the reason and remedy of the chain rule below. An own
object that differs from its declared body, as when Argo CD or an operator changes a
declared field, is that partial realization: the observation records which
object differs and repairs nothing, and the first differing field is named
only by the apply attempt that finds it. A continuation never re-renders: it
runs the frozen program, whose comparisons report what is done `unchanged`.
The evidence records each object's ownership as it was read and carries a
failed read as its top-level `unknown` field, which reads unknown even when no
object was observed; Bootwright alone judges the realization from it, and the
adapter publishes no classification of its own.
`bootwright diff --observe` reads the same observation and reports the block's
realization, never repairs it and shows no field values for an instance.

After the owner approves an operator upgrade outside Bootwright, an
observation reads the installed CSV as the expected one when the
Subscription's own replacement chain reached it from that CSV. The rule holds for a package's
Subscription under either approval policy, an authored add-on's, and a
dependent Subscription against the CSV the configuration pins for it. Each
link is proved from objects that survive, never assumed:

- The Subscription is owned and equal to its declared body, or a dependent
  meeting the dependent rules of [OLM installation](#olm-installation).
- The expected CSV's plan passes that section's approval tests and is
  approved.
- For every later CSV of the chain exactly one InstallPlan carries the
  Subscription's `uid` in its owner references, asks for manual approval, is
  approved, lists the CSV, resolved every bundle lookup from the
  Subscription's `source` and `sourceNamespace`, and names the previous CSV as
  the `replaces` of the lookup whose `identifier` is the CSV.
- The plans' `spec.generation` increases along the chain, the installed CSV's
  `spec.replaces` names the previous CSV, and the installed CSV reports
  `Succeeded`.

OLM writes the replaced installed CSV as `replaces` whether the catalog reached
the next CSV by `replaces`, `skips` or `olm.skipRange`, owns each plan by every
Subscription of its namespace, deletes a replaced CSV once its successor
succeeds and keeps five InstallPlans per namespace
([knowledge](../.agents/knowledge/olm-v0-exact-install.md#reading-an-upgrade-chain)).
A plan's approval names no approver, so on the operator-managed path the
chain also covers the later plans the operator approves itself, including a
plan that lists the package's CSV beside a dependent CSV, once the pinned CSV
has been installed. Before the pinned CSV is ever installed no chain exists:
the attempt's rules still refuse and an observation reads unknown.
A chain that is not proved link by link, or whose installed CSV is not
`Succeeded`, therefore stays unknown, and an upgrade the owner approves reads complete only while OLM
retains every InstallPlan of its chain; the observation stays read-only and
the state unknown, never complete ([D153](milestones/backlog.md#d153)). Only a
chain OLM's retention broke, with the installed CSV `Succeeded`, has a reason
and remedy of its own, and its evidence names the cause, one of a closed set:

- `planCollected`: no InstallPlan lists a CSV older than a proved link, or
  the pinned CSV once every later link was proved, while the namespace holds
  at least five InstallPlans, none of a generation below the oldest proved
  link, as OLM's collection leaves them; it names that CSV.
- `duplicatePlans`: several plans that pass the link tests install one CSV;
  it names the CSV and the plans.
- `chainTooLong`: more than sixteen CSVs lie between the pinned and the
  installed CSV.

Its reason names the Subscription, the installed and the pinned CSV and the
cause, and its remedy is not a `destroy`: no Bootwright command changes it,
the apply's records prove the pinned CSV's installation and the installed CSV
reports `Succeeded`, and the upgrade is the owner's, the GitOps source's, to
verify. Every other unproved chain, such as
an Automatic or unapproved plan, another Subscription's or catalog source's
plan, a plan that lists the CSV but fails a test, a missing plan OLM's
collection would have kept, the installed CSV's own plan missing or not
`Succeeded`, a `replaces` or generation mismatch, a foreign or unreadable CSV or a
channel change, and a malformed cause, stays an unknown reading with the
remedy of the [observation rule](#observation-and-continuation). A retention gap beside another unknown cause names that cause
first, with its remedy. A channel change is not an upgrade of the pinned
installation. The evidence records the installed CSV, its version and the
chain, each CSV from the expected one with the plan that installed it, or the
retention cause. The
rule approves nothing and changes no object; an attempt keeps the rules of
OLM installation, and a pending later upgrade is reported as there.

## Retirement

An instance is retired with its cluster. Its kept mode is `with-cluster`: a
staged destroy that keeps the cluster's nodes running while it takes back an
instance refuses, naming the holder, and the instance's kept-host answer
refuses with "online removal of an add-on instance stays parked until its
review" ([B2429](milestones/backlog.md#b2429)). Retired with its cluster, the
instance's removal runs nothing and contacts no cluster: its removal
completes, and its removal check is answered, from its frozen request.

The online removal below is implemented and parked: no plan reaches it until
[B2429](milestones/backlog.md#b2429) re-enables the `online` mode. Removed
online (kept contract `instance.OnlineRemovalImplementation`), the removal
borrows the cluster's produced kubeconfig and the controller's `oc`
and runs the adapter's [delete form](#the-cluster-object-adapter) over the
receipts of the apply that created the instance. It refuses before any delete,
naming the object, when a receipt is `mark-recovered` or has no uid ("no
recorded uid proves ownership of ..."), and while the apply's step is unknown
or running. Its plan names each object it may delete; a receipted Namespace
reads "delete namespace <n> and everything in it", which includes objects the
operator or the cluster's users created there, and consumes the `data-loss`
authorization. Placed Secrets are deleted by uid like any other object. The
footprint OLM installed and Bootwright never created, the
ClusterServiceVersion, InstallPlans, CustomResourceDefinitions and cluster
roles of each Subscription and each dependent Subscription, is reported
retained with reason `unproved-owner` and never deleted; its namespaced part
leaves with a receipted Namespace, the cluster-scoped part stays. Its removal
completes only when every receipt reads not-found or another uid, so a lost
reply resolves by that read. A webhook or finalizer that holds an object
(ACM's hub refuses while operands exist) ends the attempt unknown at the
budget, naming the object; remove what holds it outside Bootwright, then
repeat the destroy. The next apply creates the instance again through the
create-only adapter; a retained CustomResourceDefinition is no owned object,
and a leftover object at an owned name refuses as foreign, naming it. A virtual cluster's objects leave with
its nodes' disks; a physical cluster's nodes are released powered off with
their installed disks, which keep its add-on objects and placed Secrets,
unmanaged, as the removal's description states and its impacts omit. A
cluster that consumes a `CephConsumer` and survives the removal is named by
that consumer's removal, which refuses while the cluster survives
([retirement condition](ceph-resources.md#cephconsumer)), not by this one; a
bare-metal cluster the same destroy releases leaves with its nodes (D293). An
effect outside the cluster is never an add-on effect but a block of the domain
that owns it, with its own inverse.

## GitOps handoff evidence

An instance's completion evidence names its package, cluster and provided
capabilities, every owned object by kind, namespace, name and `uid`, the
installed CSV and each readiness result; it names no Secret value and no
vendor payload. Handoff transfers no ownership: a GitOps source must exclude
what the evidence lists. Run `bootwright status --context <context> --output json`
and read `result.addonObjects` for each held instance's proved identities
and owning step, including the API group and object UID. The list comes from
apply completion records and requires no cluster access. The listed objects stay as applied: a change to one
goes through the change route
([lifecycle unit](state-reconciliation.md#lifecycle-unit),
[D153](milestones/backlog.md#d153)), and approving an upgrade of
an owned Subscription stays the owner's, and the
[replacement chain rule](#observation-and-continuation) bounds when an upgrade
the owner approves reads complete.
[Project](project.md#lifecycle-and-handoff) defines the downstream day-2
resources a GitOps source may control. The GitOps package may create one
[bootstrap object](#the-gitops-bootstrap-object).
[State reconciliation](state-reconciliation.md#bootstrap-completion-and-gitops-readiness)
owns the complete-environment predicate.

## The GitOps bootstrap object

The GitOps package's optional bootstrap creates, once, one Argo CD
`Application` named `bootwright-bootstrap` in the default instance's
namespace `openshift-gitops`, pointing at the repository, revision and path
the operator declares, with the cluster itself as its only destination, the
`default` project, the sync policy the configuration states and no
finalizer, so deleting it never deletes what it synchronized. A private
repository's credential reaches the cluster only as an
[owned Secret](#owned-secrets) carrying Argo CD's repository label; the
URL never carries credentials. When the configuration names a ClusterRole,
one owned ClusterRoleBinding grants it to the default instance's
application controller; otherwise Argo CD keeps the instance's built-in
permissions, which the upstream usage guide documents as not cluster
administration (the product CSV is re-verified by
[B766](milestones/m4.md#b766)). Granting a ClusterRole
gives every writer of the repository that role on the cluster; the
operator's declaration is that trust decision.

Bootwright never reads the repository, waits for or reports a sync result,
writes to a repository, enables Applications outside the instance's
namespace, or patches, adopts or deletes an Argo CD object it did not
create. Argo CD applies every manifest in its path, even one another tool
created: the operator's source must exclude every object the
[handoff evidence](#gitops-handoff-evidence) lists, the bootstrap object
included. A declared field Argo CD changes makes the next observation a partial
realization, which `bootwright diff --observe` reports and never repairs
([observation](#observation-and-continuation)). Because the GitOps package
is a last package, the object is created only after the other blocks it waits
for are complete ([last package](#built-in-packages-and-selection)); Argo CD
may then act on that cluster
before the [handoff predicate](state-reconciliation.md#bootstrap-completion-and-gitops-readiness)
holds for the whole environment, and still owns nothing
Bootwright created. The object is retired with its cluster and keeps working on a
physical cluster that outlives its context. Bootwright publishes no
application or fleet GitOps content: it creates one pointer to content the
operator owns.

## Refusals

### Refusal table

Each row is one refusal of the add-on instance capability, and a refusal-table
test of that capability's package, `TestAddOnRefusalTableMatchesUnsupported`,
holds its `Unsupported` to it. Its reason and remedy are the diagnostic's
message and remediation, in which `<addon>` is the refused ClusterAddon,
`<binding>` the binding, `<package>` the package, `<cluster>` the bound
cluster, `<bound>` the bound passed, `<namespace>` the hosted namespace and
`<error>` the renderer's own error. Planning wraps any render error that reaches it the same way, so none reaches
the operator bare.

| Refusal | Path | Reason | Remedy |
| --- | --- | --- | --- |
| An authored manifest set | a `ClusterAddon` a binding selects, directly or through a profile, that declares `spec.manifestSet` | `<addon> declares a manifest set, which this executable does not install` | `remove spec.manifestSet from <addon> and declare an olm arm, or remove <addon> from the selection of <binding>` |
| An authored add-on with steps | a selected `ClusterAddon` that declares `spec.steps` | `<addon> declares steps, which this executable does not run` | `remove spec.steps from <addon>, or remove <addon> from the selection of <binding>` |
| An authored external namespace | a selected `ClusterAddon` whose `spec.olm.namespace.management` is `external` | `<addon> declares an external namespace, which this executable does not install into` | `set spec.olm.namespace.management of <addon> to managed, or remove <addon> from the selection of <binding>` |
| An authored add-on with no OperatorGroup | a selected `ClusterAddon` with no `spec.olm.operatorGroup` | `<addon> declares no OperatorGroup, which this executable needs to install its operator` | `declare spec.olm.operatorGroup of <addon>, or remove <addon> from the selection of <binding>` |
| An authored OperatorGroup targeting other namespaces | a selected `ClusterAddon` whose OperatorGroup targets neither its own namespace nor all | `<addon> targets namespaces other than its own or all, which this executable does not install` | `set spec.olm.operatorGroup.targetNamespaces of <addon> to its own namespace or an empty list, or remove <addon> from the selection of <binding>` |
| An oversized instance | a package whose rendered program for `<cluster>` passes a bound | `the program of package <package> for <cluster> passes its <bound>` | `reduce the configuration of package <package> in <binding>` |
| A package that cannot be rendered | a package whose rendering or request canonicalization fails for `<cluster>` for any other reason | `package <package> cannot be rendered for <cluster>: <error>` | `correct the configuration of package <package> in <binding>` |
| An oversized authored add-on | an executable authored add-on whose rendered program for `<cluster>` passes a bound | `the program of <addon> for <cluster> passes its <bound>` | `reduce the custom resources or readiness checks of <addon>` |
| An authored add-on that cannot be rendered | a selected `ClusterAddon` of the executable shape whose synthesis, rendering or request canonicalization fails for `<cluster>` for any other reason | `<addon> cannot be rendered for <cluster>: <error>` | `correct <addon>` |
| An authored hosted namespace | an executable authored add-on whose `spec.olm.namespace.name` is a namespace KubeVirt hosts for `<cluster>` | `<addon> uses namespace <namespace>, which KubeVirt hosts for <cluster>` | `set spec.olm.namespace.name of <addon> to a namespace that is not hosted for <cluster>` |

## Design

Authored manifest sets, custom catalogs, a versioned host interface for
drivers outside the executable, and step semantics remain in the
[add-ons design](deferred/add-ons-design.md), which
[B90](milestones/m4.md#b90) revives.
