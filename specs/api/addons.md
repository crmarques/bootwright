# Cluster add-ons, profiles, and bindings

This page owns `ClusterAddon`, `ClusterAddonProfile`, and
`ClusterAddonBinding`. An authored add-on, a `ClusterAddon`, is one reusable
`olm` or `manifestSet` declaration ([shared definition](../add-ons.md)); a
[built-in package](#built-in-packages) is an add-on compiled into the executable
and selected by name. Profiles compose
authored add-ons and other profiles. Bindings attach the expanded set and any
built-in packages to one `OpenShiftCluster`, supplying typed configuration to
packages.

Each of these kinds names its objects under the [one name rule](../api.md#object-names).

[The add-on boundary](../add-ons.md) owns what these declarations may never
grant, the [add-on lifecycle](../add-ons.md#built-in-packages-and-selection)
owns built-in packages, and the [add-ons design](../deferred/add-ons-design.md)
records what a custom-package lifecycle would add. Schema
acceptance implies no execution support; all declarations obey
[the compiler boundary](../api.md#compiler-boundary).

References are plain scalar names in fixed namespaces: `clusterRef` names a
`OpenShiftCluster`, `profileRefs` name `ClusterAddonProfile` objects,
`addonRefs` name `ClusterAddon` objects, and a step's `secretRefs` name
`Secret` objects, effect material that no step reads, so they are admitted and
[inert](#steps). [Environment kind defaults](environment.md#kind-defaults)
may supply only the fields permitted by that closed contract; this page owns
their kind-specific validation and built-in defaults.

## Kinds

| Kind | Declares |
| --- | --- |
| `ClusterAddon` | One authored add-on definition. An `olm` arm of the [executable shape](#executable-olm-add-ons) installs when a binding selects it; every other shape validates and is refused at planning. |
| `ClusterAddonProfile` | One reusable selection of add-on configuration bound to clusters. |
| `ClusterAddonBinding` | The add-ons of one cluster: its built-in packages and authored add-on bindings. |

## ClusterAddon

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `spec.provides` | array of strings | no | `[]` | Set of add-on capability tokens. |
| `spec.requires` | array of strings | no | `[]` | Set of add-on capability tokens. |
| `spec.olm` | object | conditional | — | Exactly one of `olm` and `manifestSet` is present. |
| `spec.manifestSet` | object | conditional | — | Exactly one of `olm` and `manifestSet` is present. |
| `spec.readiness` | object | no | — | Timeout and readiness checks. |
| `spec.steps` | array of objects | no | `[]` | Ordered step declarations, admitted but [unrealized](#steps). |

The arm selects the add-on. Missing, multiple, or
unknown arms are invalid; the selected arm must satisfy its required fields.
`spec.type` and `spec.accepts` are unknown fields, not compatibility aliases.

Add-on capability tokens match `^[A-Za-z0-9][A-Za-z0-9._-]*$` and are unique
in each list. They name what an add-on or package provides to a cluster, not a
lifecycle capability. `provides` and `requires` are not
closed enums. The tokens of `DefinedCapabilityTokens` in `api/v1alpha1` have
defined downstream meanings, which the [package sections](#built-in-packages)
define, but all valid tokens participate in dependency ordering. A built-in package
provides `metallb` when it answers `LoadBalancer` Service addresses
([package metallb](#package-metallb)); a package or add-on that needs such an
address requires it. An add-on with any `provides` value requires at least one
effective readiness check after the readiness defaults below apply.

### OLM arm

`spec.olm` contains:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `namespace.name` | string | yes | — | Kubernetes namespace. |
| `namespace.management` | string | no | `managed` | `managed` requests namespace creation; `external` selects an existing externally managed namespace. |
| `namespace.labels` | map of string to string | no | `{}` | Kubernetes label keys and values. |
| `operatorGroup` | object | no | — | Optional OperatorGroup. |
| `operatorGroup.name` | string | no | `namespace.name` | Applies only when the OperatorGroup block is present. |
| `operatorGroup.targetNamespaces` | array of strings | no | `[namespace.name]` | Ordered namespace names, each non-empty; an authored list replaces this default. |
| `catalogSource` | object | no | — | Optional shipped CatalogSource. |
| `catalogSource.name` | string | conditional | — | Required when the block is present; as the package [`catalogSource.name`](#subscription). |
| `catalogSource.image` | string | conditional | — | Required when the block is present. |
| `catalogSource.priority` | integer | conditional | — | Required when the block is present; an authored value is below `-100` and within a 32-bit signed integer, which the package [`catalogSource.priority`](#subscription) does not bound. |
| `catalogSource.pollInterval` | string | no | — | Go duration of at least `1m`. |
| `catalogSource.securityContextConfig` | string | no | `restricted` | `legacy` or `restricted`. |
| `subscription.name` | string | no | `subscription.package` | Kubernetes Subscription name. |
| `subscription.package` | string | yes | — | OLM package. |
| `subscription.channel` | string | yes | — | OLM channel. |
| `subscription.startingCSV` | string | yes | — | As the package [`startingCSV`](#subscription). |
| `subscription.source` | string | yes after normalization | `catalogSource.name` when shipped | CatalogSource name. |
| `subscription.sourceNamespace` | string | yes after normalization | `openshift-marketplace` | As the package [`sourceNamespace`](#subscription). |
| `customResources` | array of objects | no | `[]` | Ordered `{gate, resource}` entries. |
| `customResources[].gate` | array of checks | yes | — | Non-empty; each check is one of the [readiness arms](#readiness) and must hold before the resource is created. |
| `customResources[].resource` | object | yes | — | One raw Kubernetes resource preserved as a structured map. |

An authored `subscription` and `catalogSource` follow the package
[Subscription](#subscription) rules, with the stricter `priority` and
`pollInterval` bounds of [Executable OLM add-ons](#executable-olm-add-ons):
Bootwright subscribes `Manual` and approves only `startingCSV`.
A `customResources` entry is `{gate, resource}`.

Omitting `operatorGroup` requests no group. `operatorGroup: {}` requests the
namespace-named group targeting that namespace. An explicit `targetNamespaces`
list remains as authored, including an empty list. Empty authored names are
invalid, not a request for a default. `namespace.create` is unknown.

### Executable OLM add-ons

An `olm` arm of the executable shape installs when a binding selects it, as one
[instance](../add-ons.md#instances-and-blocks) of the add-on instance
capability under the same [trust boundary](../add-ons.md#trust-boundary) as a
built-in package. The shape has a managed namespace, an OperatorGroup targeting
that namespace or every namespace, a required `startingCSV`, an optional owned
catalog that then states an explicit `priority`, custom resources of its own
namespace each behind a gate, and no Secret placement, manifest set or step.
An explicit empty `targetNamespaces` requests an AllNamespaces OperatorGroup,
rendered with no `spec`; a one-entry list equal to `namespace.name` requests
OwnNamespace; any other list is refused at `plan` ([refusal
table](../add-ons.md#refusal-table)). Every other shape validates and is
refused at `plan`. The table below lists the shape rules admission refuses,
not every refusal of the page.

| Fault | Code | Field |
| --- | --- | --- |
| `namespace.name` is `default`, `openshift` or begins `openshift-` or `kube-` | `api.invariant` | `spec.olm.namespace.name` |
| `namespace.labels` holds a key whose prefix, the part before `/`, is `bootwright.io`, `openshift.io`, `kubernetes.io` or `k8s.io`, or a subdomain of one of them | `api.invariant` | `spec.olm.namespace.labels` |
| `catalogSource.priority` is not below `-100`, the priority of `redhat-operators`, because the catalog serves dependency resolution for every Subscription on the cluster, or does not fit a 32-bit signed integer | `api.value` | `spec.olm.catalogSource.priority` |
| `catalogSource.pollInterval` is shorter than `1m` | `api.value` | `spec.olm.catalogSource.pollInterval` |
| With a shipped `catalogSource`, `subscription.source` differs from its name | `api.invariant` | `spec.olm.subscription.source` |
| With a shipped `catalogSource`, `subscription.sourceNamespace` is not `openshift-marketplace`, where Bootwright creates the CatalogSource | `api.invariant` | `spec.olm.subscription.sourceNamespace` |
| A custom resource's `metadata` holds a member other than `name`, `namespace`, `labels` and `annotations` | `api.invariant` | `spec.olm.customResources[i].resource.metadata.<member>` |
| A custom resource's `labels` or `annotations` holds a key under `bootwright.io/` | `api.invariant` | `spec.olm.customResources[i].resource.metadata.labels` or `.annotations` |
| A custom resource lacks `metadata.namespace` | `api.required` | `spec.olm.customResources[i].resource.metadata.namespace` |
| A custom resource sets a `metadata.namespace` other than `namespace.name` | `api.invariant` | `spec.olm.customResources[i].resource.metadata.namespace` |
| A custom resource's API group is empty, has no dot, or is, or is a subdomain of, `k8s.io`, `kubernetes.io`, `openshift.io`, `coreos.com`, `bootwright.io`, `open-cluster-management.io`, `cert-manager.io` or `argoproj.io`, compared in lower case | `api.invariant` | `spec.olm.customResources[i].resource.apiVersion` |
| A custom resource is a `Secret`, whatever its letter case: an authored add-on places no Secret | `api.invariant` | `spec.olm.customResources[i].resource.kind` |
| A custom resource fails the content-safety rules of the [cluster object program](../add-ons.md#the-cluster-object-program): a `status`, `managedFields` or owner-mark member, or a template delimiter | `api.invariant` | `spec.olm.customResources[i].resource` |
| A custom resource's gate has no `resourceExists` check of `apiextensions.k8s.io/v1` `CustomResourceDefinition` named `<plural>.<group>`, because Bootwright cannot derive the plural from the kind, or has several, so that no definition is bound to the resource's kind: the gate names exactly one, the definition of the resource's own kind | `api.invariant` | `spec.olm.customResources[i].gate` |
| The executable shape's name is longer than `addons.MaxPackageNameBytes`, because an add-on selected as an instance is named like a package | `api.invariant` | `$.metadata.name` |

The table names no message. `TestExecutableOLMShapeAdmitsAndRefusesEachRule`
holds each row but the name bound, which
`TestAuthoredNameOverTheLimitIsRefusedAtAdmission` holds.

Selection compiles an executable add-on into an instance named after the
add-on, with the digest of its normalized spec as its descriptor. Its
`provides` and `requires` order it by capability beside packages, its readiness
checks other than `csvSucceeded` become program checks (the program already
holds the one `csvSucceeded` check that `startingCSV` pins), and each custom
resource becomes one program phase behind its gate. Selection reports an
add-on that shares a name, namespace, OLM package or CatalogSource with another
instance as an [admission diagnostic](#admission-diagnostics).

The instance's request freezes the descriptor, so an edited definition changes
the request and another build continues an operation only when it freezes the
same one ([instances and blocks](../add-ons.md#instances-and-blocks)). Selection
appends to each custom resource's gate, for its one `resourceExists` check of a
`CustomResourceDefinition` of the resource's API group, a `statusPhase` check of
that definition's `spec.scope` for `Namespaced` and one of its
`status.acceptedNames.kind` for the resource's own kind, so the gate proves the
resource's own kind is namespaced: a cluster-scoped kind, or a kind that
another definition of the group serves, never passes its gate, nothing is
created, and the attempt fails at its deadline naming the check ([trust boundary](../add-ons.md#trust-boundary)). An add-on of
the executable shape whose `namespace.name` is a namespace KubeVirt hosts for
its cluster, a failing synthesis and a program over the bounds are refused at
planning under the [refusal table](../add-ons.md#refusal-table).

### Manifest-set arm

`spec.manifestSet.manifests` is a required non-empty ordered array of
`{path: <string>}`. A path is non-empty, has no leading or trailing
whitespace, is relative to the declaring add-on, remains below that directory,
has a `manifests` path segment, and has a case-insensitive `.yaml` or `.yml`
suffix.

Validation checks paths lexically. Materialization follows the add-on
contract's package, native-schema and content-safety gates.

### Readiness

`readiness.timeout` is a positive Go duration of at most `5h50m` that is a
whole number of seconds, and normalizes to `30m`; another value is refused at
`$.spec.readiness.timeout` with `api.value`.
`readiness.checks` is an ordered array. If it is still omitted on an OLM add-on
after Environment defaults, built-in normalization supplies one `csvSucceeded`
check with `namespace` equal to `olm.namespace.name` and `subscription` equal
to the effective `olm.subscription.name`. This applies when `readiness` is omitted too.
Manifest-set add-ons default to no checks.

An authored check list replaces the default completely, and no check is
appended to it. An executable add-on's installation holds the one `csvSucceeded`
check that its `startingCSV` pins before every authored check, so an authored
`csvSucceeded` check of `readiness.checks` adds nothing to an executable
add-on's program. An explicit `[]` selects no checks and therefore fails when
`provides` is non-empty. These defaults apply only to top-level
`readiness.checks`, not to a step's `requires` list. Every authored check must
supply its arm's required fields; no missing identity is inferred inside it.
Each check sets exactly one arm:

| Arm | Exact fields |
| --- | --- |
| `csvSucceeded` | required `namespace` and `subscription` |
| `condition` | required `apiVersion`, `kind`, `name`, and `condition: {type, status}` with `status` one of `True`, `False` and `Unknown`; optional `namespace` |
| `resourceExists` | required `apiVersion`, `kind`, and `name`; optional `namespace` |

No check of a gate, of `readiness.checks` or of a step's `requires` names a
`v1` `Secret`, whatever the letter case of its kind: Bootwright reads none for an authored add-on. A `csvSucceeded`
check of an OLM add-on names its own `namespace.name` and effective
`subscription.name`. Each fault is refused at the check's indexed field with
`api.invariant`.

### Steps

`spec.steps` is admitted but [unrealized](../api.md#admitted-but-unrealized): planning refuses a selected add-on that declares it. Admission validates each step's closed
shape and its references: an ordered array keyed by unique `name`, a playbook or manifest
declaration, a contained content path, a Bootwright-owned target selection,
and no `source.git`, reserved connection variable or controller target. No
lifecycle, renderer or command reads a step, so `gates`, `follows`, `outputs`,
`reclaimRendered` and manifest template tokens have no defined meaning and
their consumer defaults never materialize; the
[add-ons design](../deferred/add-ons-design.md#steps) records the intended
meaning. A step grants no execution
authority under the [add-on boundary](../add-ons.md#trust-boundary).

The exact step shape is:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Unique provisioning token. |
| `gates` | string | conditional | — | Exactly one of `gates` and `follows`; only `apply`. |
| `follows` | string | conditional | — | `operatorReady` or `ready`; `operatorReady` is OLM-only. |
| `requires` | readiness-check array | no | `[]` | Same three-arm union as add-on readiness. |
| `source` | object | no | — | Shared playbook source shape below. |
| `playbook` | string | conditional | — | Relative entrypoint with a case-insensitive `.yaml` or `.yml` suffix; co-located content has a `playbooks` path segment. |
| `rolesPath` | string | no | — | Contained relative roles directory. |
| `collectionsPath` | string | no | — | Contained relative collections directory. |
| `target` | object | conditional | — | Required with a playbook; union below. |
| `extraVars` | object | no | `{}` | Arbitrary non-connection extra-variable values. |
| `secretRefs` | array of strings | no | `[]` | Set of `Secret` refs, effect material. |
| `timeout` | string | no | — (consumer default `10m`, not materialized) | Positive Go duration. |
| `outputs` | array of objects | no | `[]` | Requires a playbook. |
| `manifests` | array of objects | no | `[]` | Ordered manifest templates. |

A step declares `playbook`, `manifests`, or both; `run` and `onFailure` are
unknown fields. Reject reserved connection, inventory and privilege names in
`extraVars`. Co-located playbooks, roles and collections use their corresponding
reserved path segment. External content is relative to its source root without
that segment requirement; all paths remain contained.

The shared `source` union is:

- `path`: one absolute external content directory outside the input tree; or
- `git: {url, ref, subdir?, secretRef?}`.

A present source requires exactly one arm; empty blocks are invalid. Add-on
steps reject `source.git` because content belongs to the package. Validation
checks source and contained path spelling only.

A playbook target sets exactly one selection arm and an optional limit:

| Field | Shape | Rule |
| --- | --- | --- |
| `boundCluster` | `{}` | Machines of the binding's `OpenShiftCluster`. |
| `static` | `{clusters?: [names], machines?: [names]}` | At least one list is non-empty. Cluster names resolve to `OpenShiftCluster` or `CephCluster`; machine names resolve to SSH-accessible `Machine` objects. |
| `limit` | string | The consumer default `firstReachable`, not materialized, or `all`. |

The target is forbidden on a manifest-only step. No target selects the
controller or an ambient inventory group.

Each output is:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Unique provisioning token. |
| `file` | string | yes | — | Clean contained relative path. |
| `secret` | boolean | no | — (consumer default `false`, not materialized) | Marks sensitive output for a private consumer. |
| `format` | string | no | — (consumer default `text`, not materialized) | `text`, `json`, or `sha256`; `sha256` cannot be secret. |

Each step manifest is `{path, reclaimRendered?}`. Its `path` follows the
manifest-set path rules; `reclaimRendered` has the consumer default false, not materialized. Validation checks
only authored declaration relationships, without inspecting template tokens.

## ClusterAddonProfile

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `spec.profileRefs` | array of strings | no | `[]` | Ordered `ClusterAddonProfile` refs, expanded first. |
| `spec.addonRefs` | array of strings | no | `[]` | Ordered `ClusterAddon` refs, appended after nested profiles. |

At least one list is non-empty. References resolve in their fixed namespaces
and profile cycles are rejected. Expansion is depth-first in authored order;
an add-on reached more than once is retained at its first occurrence and later
occurrences are dropped.

## ClusterAddonBinding

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `spec.clusterRef` | string | yes | — | One `OpenShiftCluster`. |
| `spec.profileRefs` | array of strings | no | `[]` | Ordered profiles expanded first. |
| `spec.addonRefs` | array of strings | no | `[]` | Ordered direct add-ons appended afterward. |
| `spec.packages` | object | no | `{}` | Closed record whose optional members are [built-in package](#built-in-packages) names; a present member selects that package and holds its configuration. |
| `spec.afterRefs` | array of strings | no | `[]` | Set of other `ClusterAddonBinding` refs of the same cluster; everything this binding selects runs after everything they select. |

At least one profile, direct add-on or package is selected.

Only one binding may apply a given add-on to a given cluster after profile
expansion. A selected add-on's required capability tokens must be provided by
another selected add-on; the resulting `requires`/`provides` graph must be
acyclic.

A package is bound to one cluster at most once across that cluster's
bindings, and packages take part in the capability graph with the add-ons
the cluster's bindings select.

`spec.afterRefs` authors ordering the capability graph does not derive: every
package and add-on the binding selects runs after every one each named binding
selects, and planning adds each such edge beside the derived ones, so an
instance requires the instances of the bindings it names. A named binding
binds the same cluster. The authored edges, the capability edges and a
[last package](../add-ons.md#built-in-packages-and-selection)'s edges together
form one acyclic order: naming the binding that selects a last package is a
cycle, because the last package already runs after everything else.

## Admission diagnostics

Add-on and package diagnostics follow the style of every other kind: a
lowercase message with no final period that names what it concerns, an
indexed field, and a remedy. Each fault is reported once, as its own
diagnostic, so several faults of one binding never merge. Indexes are the
authored positions in the document, as
[the refusal rule](../api.md#yaml-streams-and-decoding) states for every list.

| Fault | Code | Field | Message | Remedy |
| --- | --- | --- | --- | --- |
| A profile reaches a missing add-on or profile | `api.reference` | `$.spec.profileRefs[<i>]` | `profile <profile> expands to <Kind>/<name>, which is not in the selected input` | `declare <Kind>/<name>, add its file to the selection, or remove it from ClusterAddonProfile/<owner>` |
| A required capability has no provider | `api.reference` | the selecting entry: `$.spec.addonRefs[<k>]`, `$.spec.profileRefs[<i>]` through which the binding reaches the add-on, or `$.spec.packages.<package>` | `<subject> requires capability <capability>, which nothing else selected for OpenShiftCluster/<cluster> provides` (`<subject>` is `ClusterAddon/<addon>` or `package <package>`) | `select a package or add-on that provides <capability> for OpenShiftCluster/<cluster>, or remove <subject> from the selection` |
| Capability requirements form a cycle | `api.invariant` | the selecting entry of the cycle's first member in canonical order | `capability requirements of the packages and add-ons selected for OpenShiftCluster/<cluster> form a cycle through <member list>` | `remove one requires entry among <member list> to break the cycle` |
| An add-on is bound twice to one cluster | `api.duplicate` | the selecting entry in the later binding in canonical order | `ClusterAddon/<addon> is already bound to OpenShiftCluster/<cluster> by ClusterAddonBinding/<binding>` | `bind <addon> to <cluster> through one ClusterAddonBinding only` |
| A package is bound twice to one cluster | `api.duplicate` | `$.spec.packages.<package>` of the later binding in canonical order | `package <package> is already bound to OpenShiftCluster/<cluster> by ClusterAddonBinding/<binding>` | `select package <package> for <cluster> in one ClusterAddonBinding only` |
| Two last packages on one cluster | `api.invariant` | `$.spec.packages.<package>` of the later binding in canonical order | `packages <first> and <second> both run last on OpenShiftCluster/<cluster>` | `select one of <first> and <second> for <cluster>` |
| An authored add-on has a built-in package's name | `api.invariant` | the selecting entry: `$.spec.addonRefs[<k>]` or `$.spec.profileRefs[<i>]` through which the binding reaches the add-on | `ClusterAddon/<addon> has the name of built-in package <addon>` | `rename ClusterAddon/<addon>; bootwright catalog add-ons list names the built-in packages` |
| An authored add-on shares a namespace with another instance | `api.invariant` | the selecting entry of the later add-on in canonical order | `ClusterAddon/<addon> uses namespace <namespace>, which <subject> also uses on OpenShiftCluster/<cluster>` (`<subject>` is `ClusterAddon/<other>` or `package <package>`; a package's namespace is its OLM namespace or one of its Secret placement namespaces) | `set olm.namespace.name of ClusterAddon/<addon> to a namespace that no other package or add-on selected for the cluster uses` |
| An authored add-on shares an OLM package with another instance | `api.invariant` | the selecting entry of the later add-on in canonical order | `ClusterAddon/<addon> uses OLM package <package>, which <subject> also uses on OpenShiftCluster/<cluster>` | `select one of ClusterAddon/<addon> and <subject> for the cluster, because OLM package <package> installs once` |
| An authored add-on shares a CatalogSource with another instance | `api.invariant` | the selecting entry of the later add-on in canonical order | `ClusterAddon/<addon> uses CatalogSource <catalog>, which <subject> also uses on OpenShiftCluster/<cluster>` (either instance owns the catalog and the other owns or subscribes to it) | `set olm.catalogSource.name of ClusterAddon/<addon> to a CatalogSource name that no other package or add-on selected for the cluster uses` (an add-on that only subscribes: `set olm.subscription.source of ClusterAddon/<addon> to a catalog that no other add-on selected for the cluster owns`) |
| A binding selects nothing | `api.invariant` | `$.spec` | `the binding selects no profile, add-on or package` | `add a package to spec.packages, a profile to spec.profileRefs or an add-on to spec.addonRefs` |
| Profile expansion returns to a profile | `api.invariant` | `$.spec.profileRefs[<i>]` | `profile expansion returns to ClusterAddonProfile/<profile>` | `remove the reference to <profile> from this list or from a profile it expands` |
| An ordering names a binding of another cluster | `api.invariant` | `$.spec.afterRefs[<i>]` | `spec.afterRefs names ClusterAddonBinding/<other>, which binds OpenShiftCluster/<other cluster>, not OpenShiftCluster/<cluster>` | `name a binding of OpenShiftCluster/<cluster>, or remove <other> from spec.afterRefs` |
| Bindings order each other in a cycle | `api.invariant` | `$.spec.afterRefs[<i>]` of the cycle's first binding in canonical order, at its first entry on the cycle | `spec.afterRefs of the bindings of OpenShiftCluster/<cluster> form a cycle through <binding list>` | `remove one spec.afterRefs entry among <binding list> to break the cycle` |
| Authored ordering closes a cycle with capability or last-package edges | `api.invariant` | `$.spec.afterRefs[<i>]` of the first cycle member in canonical order with an authored edge on the cycle | `ordering of the packages and add-ons selected for OpenShiftCluster/<cluster> forms a cycle through <member list> once spec.afterRefs applies` | `remove one spec.afterRefs or requires entry among <member list> to break the cycle` |

The four rows above apply to an add-on of the executable shape only, because
only that shape becomes an instance. An add-on is reported against the instances
selected before it, never against a later add-on, so each identity two
instances share yields one diagnostic, on the later of the two. A catalog is
shared when either instance owns a `catalogSource` named like the other's
`catalogSource` or `subscription.source`, whichever instance is later; an add-on
that only subscribes is reported with the remedy `set olm.subscription.source of
ClusterAddon/<addon> to a catalog that no other add-on selected for the cluster
owns`.

A `spec.afterRefs` entry naming no binding is reported by the reference rule
at its own indexed field. A binding cycle is reported instead of, never beside,
the member cycle it would also cause. A missing capability and a cycle are reported once for the cluster, on the
binding that selects the requiring member, never repeated on the cluster's
other bindings. A direct `addonRefs` or `profileRefs` entry naming a missing
object is reported by the reference rule at its own indexed field, with no
second copy. Each step-content refusal carries a remedy.

## Built-in packages

Each member of `spec.packages` is named after one
[built-in package](../add-ons.md#built-in-packages-and-selection) of the
executable; an unknown member is an unknown field. Its value is that
package's closed configuration, and diagnostics name fields under
`$.spec.packages.<name>`. Every package accepts `timeout`, a positive Go
duration of at most `5h50m` that is a whole number of seconds and defaults to
the package's readiness timeout; a fraction of a second is refused at
`$.spec.packages.<name>.timeout` with `api.value`. A package's own rules check
its configuration against the bound `OpenShiftCluster` and the effective
catalog, never a live system. A package field that names a `Secret` is effect
material: the package places that Secret in the cluster as an
[owned Secret](../add-ons.md#owned-secrets).

Registry construction proves that every provided capability token has a reader or is
in `DefinedCapabilityTokens`, so adding a token without a reader is an API edit. `NewRegistryWithExamples` accepts explicit
configuration examples to prove conditional `RequiresFor` readers;
`NewRegistry` supplies none. These examples establish registry conformance,
while instance selection evaluates `RequiresFor` against each binding's
actual normalized configuration.

### Subscription

A package that installs an OLM operator has a required `subscription`
member:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `channel` | string | yes | — | The OLM channel the operator selects; no default exists. |
| `startingCSV` | string | yes | — | The exact CSV installed first, and the only CSV Bootwright approves; a later CSV the owner approves reads complete only through the [replacement chain](../add-ons.md#observation-and-continuation). |
| `source` | string | no | the package's documented catalog, or `catalogSource.name` when present | CatalogSource name; equals `catalogSource.name` when that block is present. |
| `sourceNamespace` | string | no | `openshift-marketplace` | CatalogSource namespace; `openshift-marketplace` when `catalogSource` is present. |
| `catalogSource` | object | no | — | A CatalogSource Bootwright creates in `openshift-marketplace`. |
| `catalogSource.name` | string | yes, in the block | — | DNS label other than `redhat-operators`, `certified-operators`, `community-operators` and `redhat-marketplace`. |
| `catalogSource.image` | string | yes, in the block | — | Index image reference, by tag or digest as the operator chooses. |
| `catalogSource.priority` | integer | yes, in the block | — | Stated explicitly, because a catalog without one outranks `redhat-operators`; a catalog with a priority of `-100` or above can supply dependencies to every Subscription on the cluster. Package admission sets no bound on it. |
| `catalogSource.pollInterval` | string | no | — | Positive Go duration. |
| `catalogSource.securityContextConfig` | string | no | `restricted` | `legacy` or `restricted`. |

Not yet met: a package's `catalogSource.priority` refuses a value of `-100`
or above, as an authored add-on's does; tracked as
[B1775](../milestones/m4.md#b1775).

### Package nmstate

The Kubernetes NMState Operator, providing `nmstate`
([coverage](../add-on-coverage.md#nmstate)). Its configuration
is `subscription` (`source` defaults to `redhat-operators`) and `timeout`
(default `30m`); it has no other field.

### Package kubevirt

Red Hat OpenShift Virtualization, providing `kubevirt`
([coverage](../add-on-coverage.md#kubevirt)). Its configuration is
`subscription` (`source` defaults to `redhat-operators`) and `timeout`
(default `45m`); it has no other field, and the `HyperConverged` object it
creates carries no configuration. The namespaces, ServiceAccounts and roles
it owns for the KubeVirt providers its cluster hosts derive from those
providers and the cluster's secondary networks, never from this
configuration ([coverage](../add-on-coverage.md#kubevirt)). A hosted
provider's root class must offer `ReadWriteMany` in its StorageProfile's first
claim property set, which
the provider proof reads
([KubeVirt machine realization](../substrates.md#kubevirt-machine-realization)).

### Package metallb

The MetalLB Operator, providing `metallb`
([coverage](../add-on-coverage.md#metallb)), answers the addresses of
`LoadBalancer` Services from the layer 2 pools its configuration declares.
MetalLB never serves `api`, `api-int` or the default ingress. Its
configuration is `subscription` (`source` defaults to `redhat-operators`),
`timeout` (default `30m`) and `pools`:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `pools` | array | no | `[]` | At most 16 pools, keyed by `name`. An empty list installs the operator with no pool. |
| `pools[].name` | string | yes | — | DNS label, unique in the list; names the pool's `IPAddressPool` and its `L2Advertisement`. |
| `pools[].addresses` | array of strings | yes | — | 1 to 16 entries, each a CIDR with no host bits set or a `<first>-<last>` range, in canonical IP text. |
| `pools[].autoAssign` | boolean | no | `true` | `false` serves only Services that request the pool by name. |
| `pools[].l2.interface` | string | no | — | One node interface name. Omitted, the pool lies on a machine network and is announced on every interface. |
| `pools[].serviceAllocation` | object | no | — | The Services the pool serves automatically, below. At least one of its three lists is non-empty. |
| `pools[].serviceAllocation.namespaces` | array of strings | no | `[]` | At most 16 unique namespace names, each a DNS label. |
| `pools[].serviceAllocation.namespaceSelectors` | array | no | `[]` | At most 16 entries, each `{matchLabels}`: a non-empty map of Kubernetes labels a Service's namespace carries. |
| `pools[].serviceAllocation.serviceSelectors` | array | no | `[]` | At most 16 entries, each `{matchLabels}`: a non-empty map of Kubernetes labels the Service carries. |

Each pool lies in exactly one [Network](networks.md#cross-kind-checks) serving
the nodes' sites: a [machine network](openshift-clusters.md#networking), or,
with `l2.interface`, the subnet of the static address every node carries on
that interface, which on every node reaches the pool's Network through its
stack. Without `l2.interface` every node announces the pool, so each addressed
node has an address in its Network.

The named interface is never a node's default-route interface or `br-ex`,
because OVN-Kubernetes builds `br-ex` from the install interface. It is never
a secondary network's bridge interface, and names its bridge only when its
[`bridgeMapping.hostAddresses`](openshift-clusters.md#secondary-networks) is
`bridge`: the bridge then carries the addresses the nodes declare on the
bridge interface, so the pool's subnet is theirs, and the pool shares its VLAN with the
network's workloads, whose routing caveat toward a pool on their own subnet is
in [knowledge](../../.agents/knowledge/metallb-on-openshift.md).

A cluster whose pool names an interface declares
`ovnKubernetesConfig.gatewayConfig.routingViaHost: true`, the host routing
MetalLB needs there, which Bootwright never changes after installation. The
interface also forwards: on every node interface under the cluster's
`ipForwarding: Global`; otherwise, for an IPv4 pool, on that interface alone,
which the [cluster network block](../openshift-clusters.md#post-installation-network-configuration)
enables through `nmstate`. An IPv6 pool needs `Global`, because
NetworkManager enables IPv6 forwarding on no single interface. A node still
forwards between every interface that forwards, so keeping two networks apart
on a node is configuration the estate's GitOps owns, not this package
([product scope](../project.md#product-scope)).

A pool includes none of these addresses:
- an endpoint address;
- a node address;
- the next hop of a node's route;
- an address another declared object holds, which the
  [endpoint claims](openshift-clusters.md#endpoints) list, a CephCluster
  ingress, NFS or management-gateway service's `virtual_ip` (with or without a
  prefix), an SMB public address and another Machine's or NetworkConfig's
  route next hop included;
- the IPv4 network or broadcast address of its subnet.

A pool also overlaps no other pool, no cluster or service network, and no
secondary network's subnets outside its `excludeSubnets`. Pools change only when the cluster is applied
again after a destroy.

#### Service allocation

A pool with `serviceAllocation` serves automatically only the Services it
selects: a Service in a listed or selected namespace, when either namespace
list is non-empty, that matches one service selector, when that list is
non-empty. Such a pool never serves another Service automatically, and with
`autoAssign: false` it serves only a Service that names it, as MetalLB's
allocator does. So pools on different networks can serve different Services
without the Services naming them: an IngressController publishing through a
`LoadBalancer` Service cannot name a pool, and its router Service carries
`ingresscontroller.operator.openshift.io/owning-ingresscontroller: <name>`,
which a service selector matches. The pool's `IPAddressPool` carries the
lists as `spec.serviceAllocation`, each selector as `{matchLabels}`.

The pool faults are [MetalLB pool admission](#metallb-pool-admission).

### Package fdf

IBM Fusion Data Foundation in external mode against a Ceph cluster the
context manages ([coverage](../add-on-coverage.md#fdf)). It installs the
operator package `odf-operator` from the catalog that `subscription.source`
names, an owned `catalogSource` or a default catalog, `redhat-operators` among
them, and provides `dataFoundation`. Whether `redhat-operators` serves
`odf-operator` is verified by [B761](../milestones/m4.md#b761).

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `subscription` | object | yes | — | The [shared block](#subscription); `source` is required, with no default, and names the owned `catalogSource` or a default catalog. |
| `cephConsumerRef` | string | yes | — | A managed `CephConsumer` this package instance consumes; no other instance names it. |
| `defaultStorageClass` | boolean | no | `false` | Makes the RBD storage class the cluster's default. |
| `multiCloudGateway` | boolean | no | `true` | Whether FDF manages NooBaa. False renders `spec.multiCloudGateway.reconcileStrategy: ignore`; readiness then requires no NooBaa object or storage class. External Ceph RGW remains available when the consumer selects a gateway. |
| `timeout` | string | no | `1h` | As every package's `timeout`. |

Rules, each at its field under `$.spec.packages.fdf`:

| Fault | Code | Field | Message | Remedy |
| --- | --- | --- | --- | --- |
| The catalog is neither owned nor a default catalog | `api.invariant` | `subscription.source` | `package fdf subscribes from catalog <source>, which no cluster Bootwright installs serves` | `declare subscription.catalogSource named <source> with the IBM catalog image and an explicit priority, or name redhat-operators` |
| An IBM catalog without a `cp.icr.io` login | `api.invariant` | `subscription.catalogSource.image` | `package fdf installs from IBM catalog <image>, whose operand images need a cp.icr.io login that OpenShiftCluster/<cluster> does not declare` | `add {registry: cp.icr.io, credentialsRef: <a usernamePassword Secret of user cp and the IBM entitlement key>} to spec.install.registries.credentials of <cluster>` |
| The consumer is consumed twice | `api.duplicate` | `cephConsumerRef` of the later binding in canonical order | `CephConsumer/<consumer> is already consumed by package fdf of ClusterAddonBinding/<binding>` | `give each consuming cluster its own CephConsumer` |
| A TLS object gateway reaches no cluster trust | `api.invariant` | `cephConsumerRef` | `CephConsumer/<consumer> attaches an object gateway over TLS, and OpenShiftCluster/<cluster> adds no trust bundle to its cluster-wide trusted CA` | `add the gateway certificate's issuing CA to spec.install.additionalTrustBundleRefs of <cluster> under additionalTrustBundlePolicy Always` |

The default catalogs are `redhat-operators`, `certified-operators`,
`community-operators` and `redhat-marketplace`. The login refusal applies to an
owned `catalogSource` whose `image` registry host is `icr.io`, in any case and
with or without its default port `443`; a default catalog
and any other registry need none. Why: the operator images come from public
`icr.io/cpopen`, while the operand images need a login on `cp.icr.io` that the
install pull secret joins at installation and never later
([D294](../milestones/backlog.md#d294), [registry policy](openshift-clusters.md#registry-policy)).
The trust refusal applies
whenever the cluster selects no additional trust bundle under the effective
policy `Always`, which [B195](../milestones/delivered.md#b195) defines,
including for a gateway whose certificate already chains to a CA in cluster
trust, because admission cannot see that trust. Why: the rule is a conservative choice; the
[NooBaa certificate lessons](../../.agents/knowledge/data-foundation-external-mode.md#noobaa-and-the-rgw-certificate)
hold the observation, and [B761](../milestones/m4.md#b761) verifies the trust
source.


### Package acm

Red Hat Advanced Cluster Management for Kubernetes
([coverage](../add-on-coverage.md#acm)). Its configuration:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `subscription` | object | yes | — | The [Subscription](#subscription) of the hub operator; `source` defaults to `redhat-operators`. |
| `mce` | object | yes | — | The multicluster engine Subscription the hub operator creates. |
| `mce.channel` | string | yes | — | The engine's OLM channel; no default exists. |
| `mce.startingCSV` | string | yes | — | The exact engine CSV installed first, and the only one Bootwright approves; a later CSV reads complete only through the [replacement chain](../add-ons.md#observation-and-continuation). |
| `mce.source` | string | no | `subscription.source` | CatalogSource name. |
| `mce.sourceNamespace` | string | no | `subscription.sourceNamespace` | CatalogSource namespace. |
| `hub` | object | no | `{}` | Fields of the `MultiClusterHub`. |
| `hub.availabilityConfig` | string | no | — | `Basic` or `High`; absent leaves the hub's own default. |
| `hub.disableHubSelfManagement` | boolean | no | `false` | `true` stops the hub managing itself as a managed cluster. |
| `hub.nodeSelector` | map of string to string | no | — | Label keys and values for the hub's components. |
| `hub.tolerations` | list | no | — | Entries of `key`, `operator` (`Exists` or `Equal`), `value`, `effect` (`NoSchedule`, `PreferNoSchedule` or `NoExecute`) and `tolerationSeconds`; a list replaces the hub's default infrastructure-node toleration. |
| `timeout` | string | no | `45m` | As every package's `timeout`. |

The package writes no annotation on the `MultiClusterHub` except the engine subscription annotation, and never writes `installer.open-cluster-management.io/pause` or `installer.open-cluster-management.io/ignore-ocp-version`, nor sets `DISABLE_OCP_MIN_VERSION` (`TestHubPackageRenderGoldens`).

| Fault | Code | Field | Message | Remedy |
| --- | --- | --- | --- | --- |
| A single-node cluster without the basic hub | `api.invariant` | `$.spec.packages.acm.hub.availabilityConfig` | `package acm on single-node OpenShiftCluster/<cluster> needs hub availabilityConfig Basic` | `set hub.availabilityConfig to Basic` |

### Package gitops

Red Hat OpenShift GitOps with its default Argo CD instance, a
[last package](../add-ons.md#built-in-packages-and-selection)
([coverage](../add-on-coverage.md#gitops)). Its configuration:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `subscription` | object | yes | — | The [Subscription](#subscription) of the GitOps operator; `source` defaults to `redhat-operators`. |
| `bootstrap` | object | no | — | The [bootstrap object](../add-ons.md#the-gitops-bootstrap-object). |
| `bootstrap.repoURL` | string | yes, in the block | — | An `https` URL with a host and no user information, query or fragment. |
| `bootstrap.targetRevision` | string | yes, in the block | — | Branch, tag or commit; non-empty, no whitespace. |
| `bootstrap.path` | string | yes, in the block | — | Relative path in the repository, `.` for its root; no leading `/` and no `..` segment. |
| `bootstrap.destinationNamespace` | string | yes, in the block | — | DNS label; the namespace for manifests that name none. Naming `openshift-gitops` lets the repository's unscoped manifests write Argo CD's own namespace, including the placed repository Secret. |
| `bootstrap.credentialsRef` | string | no | — | Name of a Secret of type `usernamePassword` read by Argo CD for the repository. Effect material. |
| `bootstrap.access.clusterRole` | string | no | — | Name of a ClusterRole granted to the default instance's application controller. |
| `bootstrap.sync.automated` | boolean | no | `true` | Argo CD synchronizes automatically. |
| `bootstrap.sync.prune` | boolean | no | `false` | Automated sync deletes what leaves the repository. |
| `bootstrap.sync.selfHeal` | boolean | no | `false` | Automated sync reverts live changes. |
| `timeout` | string | no | `20m` | As every package's `timeout`. |

The package renders no Subscription configuration, so it never sets `DISABLE_DEFAULT_ARGOCD_INSTANCE`, `DISABLE_DEFAULT_ARGOCD_CONSOLELINK`, `ARGOCD_CLUSTER_CONFIG_NAMESPACES`, `CONTROLLER_CLUSTER_ROLE` or `SERVER_CLUSTER_ROLE`, and the default instance keeps the operator's own configuration (`TestHubPackageRenderGoldens`).

| Fault | Code | Field | Message | Remedy |
| --- | --- | --- | --- | --- |
| The repository URL is not usable | `api.value` | `$.spec.packages.gitops.bootstrap.repoURL` | `bootstrap repoURL of package gitops is not an https URL with a host and no query or fragment` | `set the https URL of the repository` |
| The repository URL carries credentials | `api.value` | `$.spec.packages.gitops.bootstrap.repoURL` | `bootstrap repoURL of package gitops carries user information` | `remove the user information and name a usernamePassword Secret in bootstrap.credentialsRef` |
| The path leaves the repository | `api.value` | `$.spec.packages.gitops.bootstrap.path` | `bootstrap path <path> of package gitops leaves the repository` | `set a relative path without .. segments` |
| Prune or self-heal without automation | `api.invariant` | `$.spec.packages.gitops.bootstrap.sync` | `bootstrap sync prune and selfHeal of package gitops need sync.automated` | `set sync.automated to true, or remove prune and selfHeal` |

Diagnostics never echo a repository URL, which could hold credentials.

### Package certmgr

The cert-manager Operator for Red Hat OpenShift, providing `certManager`
([coverage](../add-on-coverage.md#certmgr)). Its configuration is
`subscription` and `timeout` (default `20m`); it has no other field.

Not yet met: the `certmgr` package does not exist; tracked as
[B767](../milestones/m4.md#b767).

### Package gitlab

GitLab through the GitLab Operator, requiring `certManager`
([coverage](../add-on-coverage.md#gitlab)). GitLab's host names are
`gitlab.`, `registry.` and `kas.` under the bound cluster's applications
domain, `apps.<cluster>.<zone>`, which the cluster's wildcard record already
resolves; no field changes the domain. Bootwright never parses, validates or
repeats the contents of a referenced Secret.

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `subscription` | object | yes | — | The [shared block](#subscription); `source` is required, with no default. |
| `timeout` | string | no | `1h` | As every package's `timeout`. |
| `chartVersion` | string | yes | — | Semantic version `<major>.<minor>.<patch>` of the GitLab chart the `GitLab` resource names; the operator chooses one the installed operator release lists. |
| `rootPasswordRef` | string | yes | — | `token` Secret holding the initial root password; GitLab reads it only when it first initializes its database. Effect material. |
| `tlsCertificateRef` | string | yes | — | `tlsCertificate` Secret whose certificate covers the three host names, for example a wildcard for the applications domain. Effect material. |
| `licenseRef` | string | no | — | `opaque` Secret holding an Enterprise Edition license. Effect material. |
| `database.host` | string | yes | — | DNS name or IP address of a PostgreSQL server reachable from the cluster. |
| `database.port` | integer | no | `5432` | `1..65535`. |
| `database.name` | string | no | `gitlabhq_production` | Non-empty name of an existing empty database. |
| `database.username` | string | yes | — | Non-empty user name with full access to the database. |
| `database.passwordRef` | string | yes | — | `token` Secret holding that user's password. Effect material. |
| `redis.host` | string | yes | — | DNS name or IP address of a standalone Redis or Valkey server reachable from the cluster. |
| `redis.port` | integer | no | `6379` | `1..65535`. |
| `redis.passwordRef` | string | no | — | `token` Secret; when absent, GitLab connects without authentication. Effect material. |
| `objectStorage.connectionRef` | string | yes | — | `opaque` Secret whose value is the chart's consolidated object-storage connection document. Effect material. |
| `objectStorage.registryRef` | string | yes | — | `opaque` Secret whose value is the registry's storage driver document. Effect material. |
| `objectStorage.registryBucket` | string | no | `gitlab-registry-storage` | The bucket the registry document names. |
| `gitaly.storageClass` | string | yes | — | DNS subdomain naming the StorageClass of Gitaly's ReadWriteOnce volume. |
| `gitaly.size` | string | no | `50Gi` | Kubernetes quantity in `Gi` or `Ti`, at least `1Gi`. |

Admission refuses, at `$.spec.packages.gitlab`, a cluster whose applications
domain would make `registry.`, `gitlab.` or `kas.` before it longer than 253
bytes. Nothing relates the chart version, the CSV and the cluster release to
each other. The package requires `certManager`, and also `dataFoundation`
when `gitaly.storageClass` begins with `ocs-external-storagecluster-`, so
Gitaly's volume is claimed only after the cluster's `fdf` instance is ready;
with no instance providing it, the binding is refused as for any unprovided
requirement.

Not yet met: the `gitlab` package does not exist; tracked as
[B93](../milestones/m4.md#b93).

## MetalLB pool admission

The faults [package metallb](#package-metallb) admission reports, each at
its own indexed field:

| Fault | Code | Field | Message | Remedy |
| --- | --- | --- | --- | --- |
| Non-canonical, reversed or mixed entry | `api.value` | `$.spec.packages.metallb.pools[<i>].addresses[<j>]` | `address <entry> of pool <pool> is not a canonical CIDR or <first>-<last> range`, or `range <entry> of pool <pool> ends before it starts or mixes address families` | `write it as <canonical>`, or `write the range as <first>-<last> of one family, first not after last` |
| In no or several Networks | `api.invariant` | as above | `address <entry> of pool <pool> lies in no declared Network of OpenShiftCluster/<cluster>`, or `lies in Network/<a> and Network/<b>` | `use addresses inside one Network that serves the nodes' sites: <networks>`, or `narrow the pool to one of those Networks` |
| Wrong family | `api.invariant` | as above | `address <entry> of pool <pool> is not of the <family> family of OpenShiftCluster/<cluster>` | `use <family> addresses for the pools of <cluster>` |
| Outside the machine networks or interface subnet | `api.invariant` | as above | `address <entry> of pool <pool> lies outside every machine network of OpenShiftCluster/<cluster>`, or `outside <subnet>, the subnet of <interface>` | `use addresses inside <cidrs>, or name the interface whose subnet holds them under l2.interface`, or `use addresses inside <subnet>` |
| Announcer off the network | `api.invariant` | as above | `node <machine> of OpenShiftCluster/<cluster> has no address in <network>, the network of pool <pool>, so it cannot answer for the pool on layer 2` | `assign Machine/<machine> an address in <network>, or name the interface whose subnet holds the pool under l2.interface` |
| Pool spans networks | `api.invariant` | `$.spec.packages.metallb.pools[<i>].addresses` | `pool <pool> spans <network> and <network>` | `split the pool so that each pool lies inside one network` |
| Interface missing, unaddressed or split | `api.invariant` | `$.spec.packages.metallb.pools[<i>].l2.interface` | `interface <interface> of pool <pool>`, then `is not declared on node <machine> of OpenShiftCluster/<cluster>`, `carries no <family> address on node <machine>` or `is on <subnet> on node <machine> and on <subnet> on node <machine>` | `declare <interface> on every node of <cluster>, or omit l2.interface`; `assign <declared> an address in the pool's subnet on every node through network.addresses`, `<declared>` the interface or the bridge interface of a bridge carrying its addresses; or `assign every node's <interface> address in one subnet` |
| Default-route interface | `api.invariant` | as above | `interface <interface> of pool <pool> is the default-route interface of node <machine> or br-ex` | `omit l2.interface to announce a pool on the machine network` |
| Secondary-network bridge interface | `api.invariant` | as above | `interface <interface> of pool <pool> is the bridge interface of secondary network <network>`, then `, which carries no host address` or `, whose bridge <bridge> carries its node addresses` | `name an interface that carries a node address, or omit l2.interface`, or `set l2.interface to <bridge>` |
| No host routing | `api.invariant` | as above | `pool <pool> announces on <interface>, which needs gatewayConfig.routingViaHost: true on OpenShiftCluster/<cluster>` | `set spec.networking.ovnKubernetesConfig.gatewayConfig.routingViaHost: true on <cluster>, or omit l2.interface` |
| IPv6 forwarding | `api.invariant` | as above | `pool <pool> announces IPv6 addresses on <interface>, which needs gatewayConfig.ipForwarding: Global on OpenShiftCluster/<cluster>, because IPv6 forwarding cannot be enabled on one interface` | `set spec.networking.ovnKubernetesConfig.gatewayConfig.ipForwarding: Global on <cluster>, or omit l2.interface` |
| Interface off the pool's Network | `api.invariant` | as above | `interface <interface> of pool <pool> does not reach Network/<network>, which holds the pool, on node <machine>` | `name an interface that reaches Network/<network> on every node` |
| Ethernet interface | `api.unverified` | as above | `interface <interface> of pool <pool> is ethernet on node <machine>, which keeps its kernel name after the agent installation` | `use the kernel name node <machine> reports, or a bond, VLAN or bridge its NetworkConfig creates` |
| Held, network or broadcast address | `api.invariant` | `$.spec.packages.metallb.pools[<i>].addresses[<j>]` | `address <entry> of pool <pool> includes <address>`, then `, held by <holder>` or `, the network or broadcast address of <subnet>` | `exclude <address> from the pool` |
| Overlapping network | `api.invariant` | as above | `address <entry> of pool <pool> overlaps <cidr>, the <network kind> of OpenShiftCluster/<cluster>` | `use addresses outside <cidr>`; for a secondary network, `add <entry> to ipam.excludeSubnets of secondary network <n>, or move the pool to another Network` |
| Overlapping pools | `api.duplicate` | as above, of the later pool | `pool <pool> overlaps pool <other> at <address>` | `make the addresses of <pool> and <other> disjoint` |
| Empty allocation | `api.invariant` | `$.spec.packages.metallb.pools[<i>].serviceAllocation` | `serviceAllocation of pool <pool> selects no Service` | `list namespaces, namespaceSelectors or serviceSelectors, or remove serviceAllocation` |
| Allocation list too long | `api.value` | `$.spec.packages.metallb.pools[<i>].serviceAllocation.<list>` | `serviceAllocation of pool <pool> lists more than 16 <list>` | `list at most 16 <list>` |
| Empty or invalid selector | `api.value` | `$.spec.packages.metallb.pools[<i>].serviceAllocation.<list>[<j>].matchLabels` | `<list>[<j>] of pool <pool> matches on no label`, or `has an invalid label key or value` | `supply at least one label`, or `use valid Kubernetes label keys and values` |

## Normalization and canonical state

Environment kind defaults never select a package: a binding that declares no
`spec.packages` member selects none through them, as the
[Kind defaults](environment.md#kind-defaults) rule for members that select
decides. After them, normalization materializes readiness timeout, omitted OLM readiness checks, namespace management, present
OperatorGroup name and target namespaces, and subscription name, source,
source namespace, and the OLM `catalogSource.securityContextConfig`. These
built-in defaults never create an OperatorGroup still omitted after Environment defaults or append to
a supplied readiness-check list. For a selected package, normalization
materializes `timeout`, `subscription.source` (except for `fdf` and `gitlab`,
which require it), `subscription.sourceNamespace` and
`subscription.catalogSource.securityContextConfig`; for `metallb`, each
pool's `autoAssign`; for `fdf`, `defaultStorageClass` and `multiCloudGateway`; for `acm`,
`mce.source`, `mce.sourceNamespace` and `hub.disableHubSelfManagement`; for
`gitops` with a `bootstrap`, the three `sync` members; and for `gitlab`, `database.port`, `database.name`, `redis.port`,
`objectStorage.registryBucket` and `gitaly.size`.

Explicit false remains false.
Ordered arrays retain order; set-valued arrays and map keys canonicalize under
the common API rules.
