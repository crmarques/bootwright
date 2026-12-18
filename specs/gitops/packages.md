# Add-on packages

- **Area:** `packages` (rules `PACKAGES-n`, codes `packages.*`)
- **Owns:** `Addon` format, inputs, capabilities, steps, readiness, default packages and
  `catalog addon` commands
- **Related:** [bindings](bindings.md), [engine](engine.md), [versions](versions.md),
  [trust](../trust/trust.md)

## Model

An add-on's `flow` is its ordered steps, and each add-on run executes the
whole flow on its target. A binding fills the inputs; Bootwright gives the
target facts. A capability is what the add-on delivers, with its checks and outputs.

```
<name>-<version>.tar.gz
  <name>/
    addon.yaml     the Addon object: the only file that Bootwright interprets
    README.md      what it installs, its inputs and outputs, what a removal leaves, its limits
    k8s/<step>/    one kustomize folder or one Helm chart per k8s step from the package
    ansible/       playbooks, with their roles and collections
```

[The MetalLB descriptor](../../addons/metallb/addon.yaml) shows a flow
without loops, conditions or inline templates. A list input goes to a Helm
chart. The package declares the checks that gate each step.

Adding a package to the catalog admits executable code. The binding selects
its targets. Restrict inputs, host groups and privilege to the declared work
([trust](../trust/trust.md)). Each rendered resource must also fit the
destination's [access policy](engine.md), including during direct delivery.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Build a step folder | kustomize or Helm, on the controller, offline |
| Apply the content of a `k8s` step | An Argo CD Application for Git delivery. The cluster API for direct delivery, the bootstrap set and engine installation. ([engine](engine.md)) |
| Run a playbook | `ansible-playbook` from the Ansible that ships with Bootwright |
| Approve the first install plan | The OLM `InstallPlan`: `spec.approved: true` |
| Read a check, place a Secret | The Kubernetes API of the target cluster |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Kubernetes resource of a step folder | The step and resource identities in the [hand-off record](engine.md). | Before transfer, check for an interrupted step. After transfer, only the engine reconciles it. |
| A placed Secret | The owner mark ([secrets](../trust/secrets.md)). | Bootwright places it again. |
| A thing that a playbook creates outside the cluster, for example the Ceph users of `fdf-external-ceph` | The mark that the playbook sets from `bw.addonRun.id`. The `undo` playbook removes only approved, unshared objects with that mark. | The read-only observer proves absence on the original target. |
| A Kubernetes resource of a step that an `ansible` step reverts (PACKAGES-56), for example a `NodeNetworkConfigurationPolicy` of `node-networks` | The annotation `bootwright.io/owner` that the reverting playbook sets from `bw.addonRun.id`, and the `uid` that the step's outputs record. | No object with the recorded `uid` exists. An object of the same name with another `uid` is not the package's. |

## Rules

### Package format

- **PACKAGES-1** Bootwright MUST take package content only from the catalog,
  and MUST NOT download package content during an operation.
- **PACKAGES-2** When the operator adds a package, Bootwright MUST refuse it
  with `packages.invalid` if one of these holds, and MUST put the reason key
  of the table below in `details.reason`:
  - `addon.yaml` does not hold exactly one `Addon` that follows the
    [field table](#addon), or `README.md` is missing;
  - `metadata.name` differs from the top folder, or `spec.version` from the
    version in the file name;
  - a `k8s` step with `source: package` has no `path` that is a folder under
    `k8s/` with exactly one of `kustomization.yaml` or `Chart.yaml`;
  - a `k8s` step with `source: repository` has a `path`, `values`, `secrets`
    or `target.facts`, or two steps have `source: repository`;
  - a playbook, required observer or declared `undo` file is missing, the
    retry policy is missing or invalid, or a playbook uses
    `delegate_to`, `local_action` or `add_host`;
  - two steps share a name, a reference points at nothing, or a `fromStep`
    names a step that does not come earlier;
  - a kustomize step lists a value of type `list`, `object`, `addressRanges`
    or `addressPools`, or a Kubernetes template requests a Secret input outside
    the controller-only trust rule (PACKAGES-6);
  - a step type, a check or `approve` is not allowed for the target kind;
  - an output of `delivers` names an input that goes to Git;
  - `applyBy: bootwright` appears in an add-on that does not deliver
    `gitOpsEngine`, or a `k8s` step of an add-on that delivers it lacks it;
  - `supportsDirect: true` appears without package-sourced Kubernetes
    steps, on a target other than `OpenShiftCluster`, with a repository
    source, or on the engine or Git service package;
  - an export is ambiguous, an output or requirement is ill-typed, or a
    required service has no supported check;
  - an add-on delivers `gitServer` without its required `host` string and `trustBundle` CA input and output, or delivers
    `gitOpsEngine` without the output `namespace`;
  - a file is a Python bytecode cache: a path has a `__pycache__` folder or
    ends in `.pyc`. The package identity is its exact bytes, so Bootwright
    refuses a cache instead of dropping it, for `--from-dir` and
    `--from-file` alike.

| Reason key | Condition of PACKAGES-2 |
| --- | --- |
| `descriptor` | `addon.yaml` does not hold exactly one valid `Addon`, or `README.md` is missing. |
| `identity` | The name or the version differs from the folder or the file name. |
| `package-path` | A `source: package` step has no valid `k8s/` folder. |
| `repository-step` | A `source: repository` step has package content, or there are two. |
| `playbook` | A playbook, observer, `undo` file or retry policy is missing or invalid, or a playbook uses a refused keyword. |
| `reference` | Duplicate step names, a dangling reference or a `fromStep` that is not earlier. |
| `kustomize-input` | A kustomize value of a refused type, or a Secret input outside PACKAGES-6. |
| `target-kind` | A step type, check or `approve` that the target kind does not allow. |
| `git-input` | A `delivers` output names an input that goes to Git. |
| `apply-by` | `applyBy: bootwright` outside the engine add-on, or missing in it. |
| `supports-direct` | `supportsDirect: true` where it is not allowed. |
| `export` | An ambiguous export, an ill-typed output or requirement, or a service without a supported check. |
| `built-in-capability` | A `gitServer` or `gitOpsEngine` add-on lacks a required input or output. |
| `bytecode` | A file is under a `__pycache__` folder or ends in `.pyc`. |

### Target kinds

| `spec.target.kind` | Steps allowed | Content in Git | `approve`, `ready`, `failed` |
| --- | --- | --- | --- |
| `OpenShiftCluster` | `k8s`, `ansible`, `placeSecrets` | yes | yes |
| `Fleet` | `k8s` | yes, through the engine of the active hub | yes, on the active hub |
| `CephCluster` | `ansible` | no | no |
| `Machine` | `ansible` | no | no |

- **PACKAGES-3** Bootwright MUST accept an add-on only when it names exactly
  one target kind of the table above.
- **PACKAGES-4** Where an add-on names the target kind `Fleet`, Bootwright
  MUST read its checks from the API of the fleet's active hub ([fleet](fleet.md)).
  See DEC-82.

### Inputs

Inputs come in three groups: `values`, `objects` and `secrets`. A value of
type `addressRanges` is a list of IP ranges, each a CIDR (`192.0.2.96/28`)
or `first-last` (`192.0.2.100-192.0.2.109`). A value of type `addressPools`
is a list of layer-2 address pools (PACKAGES-53).

- **PACKAGES-5** Bootwright MUST seed only non-secret values and target
  facts. A Git-deliverable `k8s` step cannot consume Secret inputs, even
  before handover or under direct delivery. Use `placeSecrets` for the
  exact cluster, namespace and name. Workloads reference that Secret.
  Rendered Secret and SealedSecret objects are refused under
  [SECRETS-61](../trust/secrets.md), regardless of project access.
- **PACKAGES-6** Only a `gitOpsEngine` step with `applyBy: bootwright`
  may list `k8s.secrets`. Bootwright MUST restrict these inputs to
  `caBundle` and supply only `ca.crt` to the local renderer for engine
  trust. The rendered trust configuration stays outside Git. Apply the
  [keyring and placement rules](../trust/secrets.md) to all other uses.
- **PACKAGES-7** When `validate` reads a binding value of type
  `addressRanges`, Bootwright MUST refuse it with `bindings.invalid`
  ([bindings](bindings.md)) if a range is malformed, lies in no declared
  `Network`, or holds a Machine address, a virtual IP of a cluster, a range
  given to another run, or a pod or service network of a cluster.
  Check each effective range [after overrides](../lifecycle/input.md)
  across targets of the same binding. Verify reachability on the target
  network for the selected advertisement method. Compare addresses within the same
  routing domain. Repeat the checks on rendered content before publication.

- **PACKAGES-53** A value of type `addressPools` is 1 to 16 pools. A pool has
  a `name` (a DNS label, unique in the list), 1 to 16 `addresses` in the
  form of `addressRanges`, an optional boolean `autoAssign`, an optional
  `networkRef` (a `Network`), optional `interfaces` (1 to 16 distinct node
  interface names) and optional `serviceAllocation`. `serviceAllocation` has
  `namespaces` (DNS labels), `namespaceSelectors` and `serviceSelectors` (each
  entry `{matchLabels}`, a nonempty map of label keys and values), each at
  most 16 entries, and at least one entry in total. Bootwright MUST refuse
  the binding with `bindings.invalid` when a pool breaks this shape or
  names another field. It MUST check the `addresses` of every pool under
  PACKAGES-7 inside the `networkRef` Network, or without `networkRef`
  inside a machine network of the cluster, and MUST refuse a `networkRef`
  that is not available at the site of every node. A pool inside a Network
  that is no machine network of the cluster MUST list `interfaces`, and each
  node of the cluster MUST declare an address in that Network. A pool
  that lists `interfaces` limits its layer-2 advertisement to them. Bootwright
  MUST refuse `br-ex`, an interface that carries a node's default route or
  install address, and any listed interface when the cluster does not declare
  `ovnKubernetesConfig.gatewayConfig.routingViaHost: true`, or, for an IPv6
  pool, `ipForwarding: Global`. Bootwright reads no interface name from a
  node and sets no forwarding on an interface: node policy owns both
  ([node-networks](../../addons/node-networks/README.md)).

- **PACKAGES-45** During validation, Bootwright MUST check resolved string
  inputs against any explicit top-level property `enum` in the packaged
  Helm chart's `values.schema.json`. Report the binding, target and input
  name on mismatch. Helm remains responsible for the full schema check
  when rendering the selected content.

### External requirements

- **PACKAGES-41** A package with an external requirement MUST declare a
  unique name, a required string input and a supported read-only check.
  Resolve the input from its [binding](bindings.md#direct-delivery).
  Include a producer's dependencies in the graph before planning.
  A required service cannot depend on the Git endpoint it enables.
- **PACKAGES-42** During execution Bootwright MUST verify access from the
  consumer's network with the selected credentials before relying on a
  service. Use the [service contract](git.md#the-server) for DNS and TLS,
  authenticated database and cache access, and required bucket access.
  Check the approved route again at activation. Never probe during
  offline validation. Missing live proof blocks dependent work
  (`apply.step-failed`) and identifies the responsible operator or producer.
  Report missing recovery material separately.

### Steps

- **PACKAGES-8** Bootwright MUST record a `k8s` step `done` only after its
  content is applied and every `ready` check holds. An engine step requires
  a successful sync at the exact pinned commit. A direct step requires
  observation of the rendered request. Transfer to branch tracking has
  separate [hand-off checks](engine.md).

The `sync` block seeds a Git-delivered step's Application file. Direct
delivery uses only the apply method from that block. A step with
`applyBy: bootwright` stays outside Git ([engine](engine.md)). A `k8s`
step has no `undo` of its own: a package whose Kubernetes changes need a
revert ships it as the `undo` of an `ansible` step that names the `k8s`
step in `reverts` (PACKAGES-56, DEC-133). A `placeSecrets` step observes each Secret,
owner mark and version. [Retirement](../lifecycle/destroy.md) governs
withdrawal, retention and deletion.

### Checks and approve

| Check | Fields | Holds when |
| --- | --- | --- |
| `condition` | `apiVersion`, `kind`, `namespace` (optional), `name`, `type`, `status`, `reason` (optional) | The resource has the condition `type` with that `status`, and with that `reason` when one is given, and the condition is current: the condition's `observedGeneration`, or else `status.observedGeneration`, when present, equals `metadata.generation`. |
| `field` | `apiVersion`, `kind`, `namespace` (optional), `name`, `path`, and `values[]` or `valueFrom` | The field at `path` equals one of `values`, or the value named by `valueFrom` in the selected commit of this step folder. |
| `exists` | `apiVersion`, `kind`, `namespace` (optional), `name` | The resource exists. |

In place of `name`, a check may give `selector.matchLabels`. It then covers
every resource of the kind with those labels: a `ready` check holds when at
least one exists and each one passes, a `failed` check when any one passes.
A `path` names fields with dots and one entry of a list with `[n]`:
`status.history[0].version`. `valueFrom` names a value of the step for
that cluster: a key of the ConfigMap `inputs` in a kustomize folder, a member
of the chart's values in a Helm folder ([git](git.md)).

`approve` names a Subscription by `namespace` and `subscription`, including
one created by an operator. `expect` maps `startingCSV`, optional `channel`
and exactly one catalog field to string inputs of the same step.

- `catalogSource` names an existing catalog. The Subscription supplies
  its namespace.
- `catalogImage` gives the full image reference pinned by SHA-256 digest.
  Check literal values at binding admission and effective values after
  rendering. The same step must render the selected gRPC CatalogSource
  with that image.

- **PACKAGES-9** Bootwright MUST read every `ready`, `failed` and `approve`
  check from the live API of the target cluster. Engine health alone cannot
  satisfy these checks.
  A `condition` check MUST NOT count a condition that a controller wrote for
  an older generation of the object.
- **PACKAGES-10** When a `failed` check has held for its `for` duration,
  Bootwright MUST record the step `failed` (`apply.step-failed`) without
  waiting for the timeout.
- **PACKAGES-11** When the first install plan of a named Subscription matches
  every `expect` value of the pinned step folder (for `applyBy: bootwright`,
  of the binding) and the [OLM checks](versions.md) pass, Bootwright MUST
  approve that exact plan and MUST NOT approve a later
  one, except as [engine](engine.md) says for the engine's own add-on run.
- **PACKAGES-12** Bootwright MUST require `installPlanApproval: Manual`,
  match the live Subscription to the rendered catalog name and namespace,
  and check any pinned image against the live CatalogSource. The first
  InstallPlan must identify the same catalog for the expected CSV. Missing
  evidence or a mismatch MUST block approval with `packages.approve-mismatch`.
  An installed CSV other than the expected one passes only under
  [VERSIONS-25](versions.md).

### Playbooks

A playbook gets one variable, `bw`:

| Path | Holds |
| --- | --- |
| `bw.addonRun.id` | A fixed id of the add-on run: unique per context, add-on and target, and binding when the add-on is `repeatable`. |
| `bw.target.name` | The name of the target. Always given. |
| `bw.target.kubeconfig`, `bw.target.oc` | With `target.access`: the path of a kubeconfig and of the cluster's client. |
| `bw.target.<fact>` | Each fact that `target.facts` lists. |
| `bw.inputs.<name>` | Each listed value input. For Ceph hops both image inputs carry [resolved immutable references](versions.md). |
| `bw.objects.<input>.<fact>` | The public facts of each object input listed in `objects` or `hosts`. A host selection never grants an admin keyring. |
| `bw.secrets.<input>.<part>` | The path of a private file per part of each listed Secret input. |
| `bw.recordedOutputs.<name>` | Private read-only file for a declared output of this step and target. Omit when no output was recorded. |
| `bw.outputs` | A private folder. Each declared output has its own file. The observer writes `observation` here. |
| `bw.vendorScript` | Only for a step with `vendorScript`. Private local path to the verified script from the admitted operator release. |

The facts of a target or of a bound object:

| Kind | Facts |
| --- | --- |
| `OpenShiftCluster` | `name`, `appsDomain`, `apiUrl`, `releaseChannel`, `releaseVersion` (from the input file) |
| `CephCluster` | `name`, `fsid`, `allDaemons` (complete sorted native roster), `imageDaemons` (nonempty subset sharing the Ceph release image, such as `mon.a`), `packagesRepository` (the declared `spec.sources.packageRepository.url`, or empty), `cephxKeyType` (the declared `spec.security.cephx.keyType`, or empty) |
| `CephPool` | `name`, `nativeName`, `cluster` |
| `CephFilesystem` | `name`, `cluster` |
| `CephObjectBucket` | `name`, `cluster` |
| `CephObjectGateway` | `name`, `cluster`, `endpoint` (the endpoint name of the gateway), `port` (the port of the service that terminates it: the single ingress of its `rgw` service, else the service itself), `tls` (whether that service ends TLS), `realm`, `zoneGroup`, `zone` |
| `LDAPServer` | `name`, `urls` and optional `realm` |
| `OIDCProvider` | `name` and `issuerURL` |
| `Machine` | `name`, `address` (where Bootwright reaches it) |
| `Fleet` | `name` and, for Helm steps only, `members` (sorted managed cluster names, [FLEET-9](fleet.md)) |

- **PACKAGES-13** Bootwright MUST give values to a playbook only as data that
  Ansible never templates. Supply only listed facts, inputs and necessary
  credentials for the declared targets. A host selector alone grants no
  access to private material.
- **PACKAGES-51** With `target.access`, Bootwright MUST give the playbook
  the kubeconfig and client that the cluster's access check resolved and
  verified for that step, so the play and the check reach the same cluster.
- **PACKAGES-14** Before each Ceph hop Bootwright MUST derive
  `bw.target.allDaemons` and `bw.target.imageDaemons` from the same inventory verified
  against the expected cluster identity and the [declared transition](versions.md).
  Require complete expected membership. Block an empty, inconsistent or
  unreadable inventory with `safety.unknown-state` before changing packages
  or starting a daemon upgrade. Recheck both sets before accepting an
  observation, starting a transition or recording completion. An unexpected
  daemon requires a fresh inventory and review.
- **PACKAGES-15** Bootwright MUST give each Secret part and each produced
  value to a playbook as a file that only Bootwright's user can read, and
  that exists only while the step works. Bootwright's user is root on the
  controller: the account that runs Bootwright, directly or through the
  host's `sudo` ([controller](../base/controller.md)). A file left by an
  interrupted step is removed as
  [ARCHITECTURE-14](../architecture.md) states.
- **PACKAGES-16** Bootwright MUST build the inventory of a playbook only from
  its `hosts` entries: one group per entry, reached with the login of
  [access](../trust/access.md) and `sudo`. The refusal of `delegate_to`,
  `local_action` and `add_host` (PACKAGES-2) guards the authoring of an
  inventory. It is not a security boundary: package code is trusted
  controller code ([TRUST-43](../trust/trust.md)).
- **PACKAGES-17** Bootwright MUST run a play for `localhost` on the
  controller, as Bootwright's user (root, PACKAGES-15) and without `sudo`.
- **PACKAGES-18** Where a `hosts` entry has `cephadmLabel`, Bootwright MUST
  put into its group only the Ceph hosts with that label, in name order, and
  at most `count` of them.
- **PACKAGES-19** Bootwright MUST run the read-only `observe` playbook on
  the recorded target before acting, after an attempt and before any retry.
  For a proposed change observe the last successful request with its
  recorded inputs and credentials first. Treat a revoked credential as
  unavailable evidence. Once a change starts, observe the pinned attempt,
  including the old and new identities for a [rotation](../trust/secrets.md).
  Its `observation` file holds one [observation answer](../lifecycle/plan.md)
  as text. An observer may qualify `unknown` as `unknown:<check>` using a
  fixed check identifier. Show only controller-defined guidance for
  recognized checks. Never display the file contents. The playbook output
  reaches the operator only as retained output
  ([OUTPUT-34](../cli/output.md)) through `logs --raw`.
  A check the controller defines to carry fields MAY follow its identifier
  with fixed `name=value` words. Bootwright MUST show only values that match
  that check's grammar and drop all of them when one is missing, extra or
  invalid.
  An observer may instead return only `credentials:<input>` to request a
  declared `prompt` input of that step. This is a request for authorization,
  never a decision to act. Resolve it under SECRETS-6 and SECRETS-73, then
  repeat the observation with the credential. Reject repeated, unbound or
  undeclared requests. An observer that received the login and whose vendor
  refused it may return only `credentials-refused:<input>`; the step then
  blocks with `secrets.login-refused`. Only the requesting step receives the login through
  `bw.secrets`. A prompt input must be a directly bound, operator-supplied
  `usernamePassword` or `token` for a playbook targeting its Machine alone.
  Never export, place, generate or obtain it from an output.
  Missing, contradictory or unreadable evidence gives `unknown`.
  An ended process alone proves nothing. The [plan](../lifecycle/plan.md)
  decides from this observation, the recorded request and ownership.

- **PACKAGES-20** If a completed action playbook lacks any declared output,
  Bootwright MUST record the step `failed` (`apply.step-failed`).
- **PACKAGES-21** Bootwright MUST keep a secret output only in the keyring, as
  a version keyed by stable run identity, step and output name ([secrets](../trust/secrets.md)).
  Persist outputs by attempt before the post-action observation. Supply
  only this step's matching outputs for verification, retry or undo. During
  migration preserve the old request and its output versions until the
  transition and any authorized cleanup are complete.

- **PACKAGES-22** On an interrupted attempt Bootwright MUST recover a
  `present` result and its required outputs without repeating the effect.
  It MUST block if required outputs cannot be proved or recovered. Only
  `retry: safe` permits retry of a proved absent or partial effect, with the
  identical request and no conflicting work in progress. For `retry: manual`
  report `apply.pending-object` until the operator resolves the effect and
  observation proves the outcome. Never retry `foreign` or `unknown`.
- **PACKAGES-55** When the request of a `done` action step that declares
  outputs changes, Bootwright MUST plan an `update` that runs the step again
  with the new request only for `retry: safe`, when the recorded observer
  proves the recorded request `present` and the proposed observer, given the
  recorded outputs, proves the same identity `present`. The plan note names
  the step and says that it runs again to refresh its outputs. The run and
  its verification read the outputs of the last verified attempt. Those
  output versions stay the evidence until the new attempt's outputs are
  recorded and verified; only then do consumers receive the new versions. A
  failed or interrupted run leaves them the evidence and the step `partial`
  and retry-safe. A step that places those outputs waits for the run
  (`prepare`) and changes its Secret only in a later plan. Bootwright MUST
  block (`safety.unknown-state`) a `retry: manual` step, a `foreign` or
  `unknown` answer, an unavailable recorded playbook, changed output
  declarations and a Ceph release transition.
- **PACKAGES-23** For `vendorScript`, Bootwright MUST resolve the operator
  release and script identity from the admitted vendor source, compare the
  live ConfigMap's script to those bytes and pass only the verified file.
  Missing proof or different bytes block the step before any privileged
  execution (`apply.step-failed`). A script from the cluster alone is
  insufficient. The operator supplies no checksum.
- **PACKAGES-58** Where an `ansible` step declares `trust` and the
  effective binding value of its `inputRef` is a nonempty string or `true`,
  Bootwright MUST list each `create`, `update` or `prepare` of that step
  as a `trust` effect ([safety](../lifecycle/safety.md)). The effect names
  the action, the target, the binding, the step, its request, the
  effective values of `inputRef` and `shows`, and the name and pinned
  version of each Secret bound to the step's `secrets`, so a replaced
  Secret asks again. It never carries Secret values or playbook output.
  When the value of `inputRef`, a shown input or a bound Secret is still a
  pending output of another binding, Bootwright MUST block that step
  (`safety.unknown-state`) instead of failing the review. The declaration
  only adds consent: an unset input, a read-only decision or another step
  adds no effect, and the package still enforces its own preconditions.
  See DEC-147.

The package README describes observation evidence, retry behavior and what
cleanup can leave behind. For a Ceph hop the [transition checks](versions.md)
also apply. An observer never starts or reverses a native operation.

### Undo and placed Secrets

- **PACKAGES-24** Bootwright MUST run an `undo` playbook only during
  `destroy`, with the `bw` that the step's record gives.
- **PACKAGES-25** Bootwright MUST list each `undo` playbook as a `data-loss`
  effect ([safety](../lifecycle/safety.md)).
- **PACKAGES-26** For each `placeSecrets` entry, Bootwright MUST create the
  Kubernetes Secret `namespace`/`name` with one key per part, named like the
  part, or named `key` when the entry remaps its sole part. Reject `key`
  on a source with multiple parts.
- **PACKAGES-27** Bootwright MUST list each Secret that a `placeSecrets` step
  places where it was not before as a `trust` effect
  ([safety](../lifecycle/safety.md)).

A placed Secret gets the Kubernetes type that [secrets](../trust/secrets.md)
gives for its Secret type; a secret output of a step is placed as `Opaque`.
An `undo` playbook rechecks ownership, live consumers and the approved
scope. It removes only covered objects, verifies the result and reports
what remains, including shared dependencies and effects without an undo.

- **PACKAGES-56** An `ansible` step MAY name in `reverts` the package-sourced
  `k8s` step right before it in the flow. Bootwright MUST refuse the package
  with `packages.invalid` (`playbook`) when such a step has no `undo` or no
  `target.access`, and (`reference`) when `reverts` names another step, a
  `source: repository` step or an `applyBy: bootwright` step. Under
  `destroy --disposition remove` of the run, Bootwright MUST retire the
  named step before the reverting step: it withdraws the step's Application
  (DESTROY-22) or ends its direct management without deleting any of the
  step's resources, and without the cascade of DESTROY-24. Only then does it
  run the `undo`, which owns those resources from that point. A run whose
  `k8s` step holds a kind that DESTROY-24 refuses to cascade, and that no
  step reverts, still blocks `remove` (`destroy.in-use`).

### Capabilities and outputs

- **PACKAGES-28** Bootwright MUST start an add-on run only after each
  capability of `requires` is delivered on the same target, or, with
  `onInput`, on the object bound to that input. A Fleet package may
  instead require a capability on the active hub or every member via
  `onFleet`. Reject an empty member set for a member requirement.
- **PACKAGES-29** Bootwright MUST count a capability as delivered on a target
  only when the flow of the add-on run is done and every `ready` check of
  that capability holds.
- **PACKAGES-30** Bootwright MUST give to the `inputs.from` of another binding
  only the outputs that `delivers[].outputs` declares.
- **PACKAGES-31** Where `repeatable: true`, Bootwright MUST make the binding's
  name part of the identity of each add-on run. A repeatable Helm step
  can request `bindingName` in `target.facts` to receive the binding's
  metadata name as `target.bindingName`.

- **PACKAGES-43** Bootwright MUST require distinct capability names and
  distinct exported output names across the whole package. Infer `string`
  for a literal and the exact type and parts for a forwarded input or step
  output. Never export an object input. A consumer requires the same
  type and, for `opaque`, the same set of parts. Refuse Secret-to-value
  conversion and keep all generated Secret parts outside Git.
- **PACKAGES-44** Bootwright MUST check the declared signature of each
  built-in capability before admission. `gitOpsEngine.namespace` and
  `gitServer.url` are strings. `gitServer.trustBundle` is `caBundle`.
  Read and write credentials must each be `token` or `usernamePassword`.
  Verify the actual outputs before marking a run complete. A missing
  or malformed value fails the step (`apply.step-failed`).

The output file holds raw bytes for a single Secret part or a string.
For a multipart Secret it holds a JSON object keyed by part name with
base64-encoded bytes. Other values use JSON of the declared type.
An expiry output is an RFC 3339 string. Verify parts against the
[Secret type](../trust/secrets.md) before exposing a value to a consumer.

Bootwright itself reads `gitServer` ([git](git.md)) and `gitOpsEngine`
([engine](engine.md)); the output `namespace` of `gitOpsEngine` is the engine's namespace.
A `gitServer` add-on grants its writer only the managed projects and branches,
with force pushes disabled by default ([publish](git.md)). The controller resolves the host and trust bundle from the approved binding. Engines use [separate grants](engine.md#the-project-and-the-git-credential).
For a token, use the password of HTTPS basic authentication and user `git`. A `gitOpsEngine` add-on must bring a changed trust bundle to the
running engine when its flow runs again.

### Identity and the catalog

- **PACKAGES-32** Bootwright MUST key a package in the catalog by its name and
  version. It MUST compute and record the package identity at admission,
  pin it in each request and verify it before use and on restore. Different
  bytes under that name and version are refused ([trust](../trust/trust.md)).
  Admit a new version and review the [migration](git.md).
- **PACKAGES-33** When `catalog addon add --from-dir` packs a folder,
  Bootwright MUST give the same bytes for the same file names, contents and
  modes, on any controller.
- **PACKAGES-34** If a binding names a name and version that the catalog does
  not hold, Bootwright MUST refuse the command with `packages.not-in-catalog`.
- **PACKAGES-35** If a binding or a `metadata.yaml` of any context on the
  controller names a name and version, Bootwright MUST refuse
  `catalog addon delete` of it with `destroy.in-use`.
- **PACKAGES-36** Bootwright MUST show in `catalog addon show`, for each
  input, its readers and owner for each supported delivery choice.
- **PACKAGES-37** When the operator runs `catalog addon export`, Bootwright
  MUST write the files of the package, unchanged, into a missing or empty
  output folder, and MUST NOT write into a folder that holds a file (`cli.usage`).

### Physical and virtual network delivery

- **PACKAGES-47** For a `networkAttachments` input, Bootwright MUST resolve
  each `networkRef` against a reachable Network before planning. It MUST
  refuse the binding (`bindings.invalid`) unless network names are unique,
  the namespace selector is positive, the MTU is bounded and there is a
  single tagging point. It projects the VLAN only for access tagging or host
  VLAN creation. It reserves enabled IPAM subnets against all address
  claims. A pinned overlay keeps the approved fabric references and
  allocation.
- **PACKAGES-48** The network add-ons that Bootwright ships MUST separate
  node policy enactment from namespace publication. They limit the initial
  policy rollout to one node at a time and never capture and relocate a live
  host address during reconciliation. A shared storage uplink uses an
  installation-time bridge or a separate VM path. The default route stays on
  the machine network. They verify node state, network readiness, storage
  source addresses and guest connectivity independently, and refuse
  overlapping bridge ownership. They apply an explicit absent state only
  after a reviewed removal shows that live consumers are drained: for
  `node-networks` that is the `undo` of PACKAGES-57.
- **PACKAGES-57** `node-networks` MUST mark and freeze its policies in the
  `policies` step, which follows `bridges` and reverts it (PACKAGES-56).
  The step reads, by each name of the `bridges` input, the
  `NodeNetworkConfigurationPolicy` with the label
  `app.kubernetes.io/part-of: node-networks`, sets the annotation
  `bootwright.io/owner` to `bw.addonRun.id` where it is missing, and refuses
  a missing policy or one whose annotation names another run. Its output
  `policies` records per policy the `uid`, the localnet names of its OVN
  bridge mappings, each bridge it creates with its ports, the nodes of its
  enactments, and the revert: its own desired state with every interface it
  adds and every bridge mapping set to `state: absent`. The revert comes from
  the live policy at that apply; a later Git change never changes it. On
  `destroy --disposition remove`, after `bridges` is withdrawn, its `undo`
  MUST, in this order:
  - (a) refuse while a consumer uses a recorded policy: a
    `ClusterUserDefinedNetwork` or `NetworkAttachmentDefinition` of a
    recorded localnet, an unfinished pod whose
    `k8s.v1.cni.cncf.io/network-status` names such an attachment, or a
    `NodeNetworkState` that reports a port on a recorded bridge that the
    policy did not add. A read that fails refuses too. The refusal names
    each consumer by kind, namespace and name;
  - (b) replace the desired state of each policy with its revert, by a JSON
    patch whose first operations test the recorded `uid` and the annotation,
    then wait until every enactment (label `nmstate.io/policy`) reports
    `Available` at the generation of the patch and each recorded node has
    such an enactment or no longer exists. An enactment that reports
    `Failing` or `Aborted` at that generation stops the undo before any
    deletion;
  - (c) delete each reverted policy with `preconditions.uid` set to the
    recorded `uid`, so an object recreated under the same name is never
    deleted;
  - (d) never patch or delete a policy without the run's annotation or with
    another `uid`. Such a policy counts as gone for the run and stays.

  Its observer reports `present` when every recorded policy is live with its
  `uid` and annotation, `absent` when none is, and `partial` otherwise.
  Without recorded outputs it reports `absent` when no policy carries the
  annotation and `partial` when one does. A read that fails reports
  `unknown:<check>`.

### The default add-ons

Each linked descriptor owns the exact version, step order, inputs, outputs
and direct delivery support. The capability columns describe dependencies
between add-ons. External services and storage remain separate prerequisites.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| [`nmstate`](../../addons/nmstate/addon.yaml) | OpenShiftCluster |  | `nmstate` | Install the operator and its instance. |
| [`fdf-external-ceph`](../../addons/fdf-external-ceph/addon.yaml) | OpenShiftCluster |  | `dataFoundation` | Connect external Ceph and export block and file storage classes. See PACKAGES-46. |
| [`fdf-external-import`](../../addons/fdf-external-import/addon.yaml) | OpenShiftCluster |  | `dataFoundation`, `drStorage` | Connect external Ceph from a vendor export with the Multicloud Object Gateway enabled. |
| [`openshift-virtualization`](../../addons/openshift-virtualization/addon.yaml) | OpenShiftCluster |  | `virtualization` | Install the operator and virtualization instance. |
| [`global-load-balancer`](../../addons/global-load-balancer/addon.yaml) | OpenShiftCluster, repeatable |  |  | Publish HTTPS applications across shared networks. See [operating limits](../../addons/global-load-balancer/README.md). |
| [`metallb`](../../addons/metallb/addon.yaml) | OpenShiftCluster |  | `loadBalancer` | Install the operator, instance and layer-2 address pools, each limited to the interfaces it names. See PACKAGES-53. |
| [`cert-manager`](../../addons/cert-manager/addon.yaml) | OpenShiftCluster |  | `certManager` | Install the certificate manager. |
| [`gitea`](../../addons/gitea/addon.yaml) | OpenShiftCluster |  | `gitServer` | Run a rootless instance with persistent storage and HTTPS. See [GIT-62](git.md#gitea-adapter). |
| [`gitlab-services`](../../addons/gitlab-services/addon.yaml) | OpenShiftCluster | `dataFoundation` | `gitlabServices` | Provide PostgreSQL, Redis and typed connection outputs. Wait for the Ceph buckets. |
| [`gitlab`](../../addons/gitlab/addon.yaml) | OpenShiftCluster | `certManager`, `dataFoundation` | `gitServer` | Install the operator and instance under [GIT-5](git.md#gitlab-adapter). |
| [`openshift-gitops`](../../addons/openshift-gitops/addon.yaml) | OpenShiftCluster |  | `gitOpsEngine` | Install the retained [engine](engine.md) and export its namespace. |
| [`acm`](../../addons/acm/addon.yaml) | OpenShiftCluster |  | `fleetHub` | Install the hub and approve its initial multicluster engine installation. |
| [`acm-ceph-backup-storage`](../../addons/acm-ceph-backup-storage/addon.yaml) | OpenShiftCluster | `fleetHub` | `hubBackupStorage` | Store ACM management backups in a dedicated Ceph object bucket through OADP. |
| [`acm-backup-storage`](../../addons/acm-backup-storage/addon.yaml) | OpenShiftCluster | `fleetHub` | `hubBackupStorage` | Connect ACM hub backups to an independent S3-compatible store through OADP. |
| [`acm-backup-schedule`](../../addons/acm-backup-schedule/addon.yaml) | OpenShiftCluster | `hubBackupStorage` | `hubBackupSchedule` | Schedule management state backups on the active ACM hub. |
| [`acm-passive-sync`](../../addons/acm-passive-sync/addon.yaml) | OpenShiftCluster | `hubBackupStorage` |  | Restore passive management state without activating managed clusters. |
| [`fdf-dr-hub`](../../addons/fdf-dr-hub/addon.yaml) | OpenShiftCluster | `fleetHub`, `gitOpsEngine` | `drHub` | Install Fusion Data Foundation Multicluster Orchestrator and its DR Hub dependency. |
| [`fdf-metro-dr`](../../addons/fdf-metro-dr/addon.yaml) | Fleet | `drHub` on the active hub, `drStorage` and `gitOpsEngine` on each member | `drPolicy` | Pair two Fleet members through one synchronous external Ceph DR policy. |
| [`fdf-dr-protection`](../../addons/fdf-dr-protection/addon.yaml) | Fleet, repeatable | `drPolicy`, `fleetGitOps` |  | Enroll an existing ACM pull-model application in a DR policy. |
| [`acm-gitops-registration`](../../addons/acm-gitops-registration/addon.yaml) | Fleet | `fleetHub` and `gitOpsEngine` on the active hub, `gitOpsEngine` on each member | `fleetGitOps` | Register Fleet members with the existing GitOps instance on the active hub. |
| [`secondary-networks`](../../addons/secondary-networks/addon.yaml) | OpenShiftCluster |  | `secondaryNetworks` | Publish Localnet secondary networks through OVN-Kubernetes. |
| [`node-networks`](../../addons/node-networks/addon.yaml) | OpenShiftCluster | `nmstate` | `nodeNetworks` | Configure OVN bridge mappings and dedicated uplinks using NMState, and revert them on removal (PACKAGES-57). |
| [`guest-bridge`](../../addons/guest-bridge/addon.yaml) | OpenShiftCluster | `virtualization` | `guestBridge` | Publish an installation-time Linux bridge to a dedicated KubeVirt namespace. |
| [`user-defined-networks`](../../addons/user-defined-networks/addon.yaml) | OpenShiftCluster |  | `userDefinedNetworks` | Publish isolated OVN Layer2 or Layer3 networks to selected namespaces. |
| [`network-policies`](../../addons/network-policies/addon.yaml) | OpenShiftCluster |  |  | Apply native primary and secondary network policies. |
| [`openshift-release`](../../addons/openshift-release/addon.yaml) | OpenShiftCluster |  |  | Request and verify the [OpenShift release](versions.md). |
| [`git-content`](../../addons/git-content/addon.yaml) | OpenShiftCluster, repeatable |  |  | Apply a selected repository folder. |
| [`rhel-update`](../../addons/rhel-update/addon.yaml) | Machine, repeatable |  |  | [Pin and update RHEL 9 from Satellite](../../addons/rhel-update/README.md) before cluster installation, optionally moving the registration to the declared Satellite (OS-67). |
| [`tuned-profile`](../../addons/tuned-profile/addon.yaml) | Machine |  | `tunedProfile` | Apply a tuning profile. |
| [`rhel-time-sync`](../../addons/rhel-time-sync/addon.yaml) | Machine |  | `timeSync` | Set the chrony time servers of a RHEL host ([OS-63](../base/os.md#day-2-host-settings)). |
| [`rhel-hostname`](../../addons/rhel-hostname/addon.yaml) | Machine |  | `hostName` | Set the static and kernel host name of a RHEL host (OS-64). |
| [`rhel-ssh-sources`](../../addons/rhel-ssh-sources/addon.yaml) | Machine |  | `sshSources` | Limit SSH to declared sources and the controller with firewalld (OS-65). |
| [`ceph-upgrade`](../../addons/ceph-upgrade/addon.yaml) | CephCluster, repeatable |  |  | Perform one [Ceph release transition](versions.md#ceph-and-machine-upgrades) without undo. |

- **PACKAGES-49** The global load balancer MUST isolate each declared
  binding and network pair in a dedicated namespace and schedule one
  proxy pair per enrolled node on that network. Both sites MUST derive
  identical per-VIP elections from the shared roster. Reject ambiguous
  addresses, identifiers or targets.
  A frontend MUST use a separate subnet unless `sharedIngressSubnet`
  explicitly selects the common subnet of both ingresses. In that mode
  the init container MUST preserve both backend routes through the primary
  pod interface and fail closed if either route cannot be verified.
  Only an explicit `localnet` mapping on a shared peer subnet may
  select `br-ex`. A dedicated OVN bridge MAY supply a separate peer
  segment through its existing mapping. Scope the secondary Localnet
  network to the binding namespace with IPAM disabled. Never enslave or replace the machine
  uplink. Require verified VRRP, ARP and return traffic before serving traffic.
  A peer network MAY attach additional `vipNetworks` by name. Each
  `virtualIPs` entry with a `networkRef` MUST use that attachment for
  the floating address and return gateway. Without a reference it uses
  the peer network. Keep unicast VRRP and router IDs on the peer network.
  Reject unknown references, overlapping attachments and unused bridges.
  Limit the binding name to 26 characters so the Helm release name fits.
  Use static participant addresses and unicast VRRP. Bindings on the
  same clusters MUST reserve distinct participant addresses and VIPs
  and distinct router IDs on a shared segment. Check both cluster overlays
  and all affected bindings together before syncing a Git revision.
  Operators MUST select the HAProxy and Keepalived repositories, version
  tags and SHA-256 digests in the GitOps values. Both overlays MUST agree.
  Pin initialization and runtime to the same Keepalived build. An image
  change MUST roll the pods without changing the election order.
- **PACKAGES-50** Keepalived owns VIP availability. HAProxy MUST admit
  only the configured VIP and hostname combinations and require exactly
  one eligible backend for single-active traffic. Forward the original
  TLS stream. Use the OpenShift injected trust bundle for backend checks,
  preserving client SNI and the encrypted HTTP Host. Neither may authorize
  storage ownership or trigger application recovery. A partition can
  produce two VIP owners. Verify fencing separately before serving writes.

See DEC-122.

- **PACKAGES-38** Bootwright MUST ship the default add-ons of the table inside
  its build, in the package format of this file. It MUST pack a default
  add-on without the `__pycache__` folders and `.pyc` files that a test run
  leaves in the source tree, so that the shipped digest depends only on the
  tracked content.
- **PACKAGES-39** When the content of a default add-on changes, Bootwright
  MUST ship it under a new version.
- **PACKAGES-40** Bootwright MUST ship network configuration as independent
  add-ons (DEC-74): `node-networks` for NMState, `secondary-networks` for
  Localnet, `guest-bridge` for an existing Linux bridge and
  `user-defined-networks` for isolated OVN Layer2 or Layer3 networks. These
  add-ons reserve primary network selection at namespace creation. The
  `network-policies` add-on takes a separate governance route. They require
  explicit opt-in labels, restrict their assignment to platform
  administrators and verify enforcement on each attachment before admitting
  traffic.
- **PACKAGES-46** For `fdf-external-ceph`, Bootwright MUST hold the verified
  Ceph FSID under [SAFETY-38](../lifecycle/safety.md) across observation,
  export or undo, read-back and publication of the result. Verify the
  vendor script under PACKAGES-23 using the controller's declared egress
  route for catalog and image retrieval. Honor explicit bypasses and stop
  on an unsupported route. Mark only users created by the run
  and stop on unexpected key rotation. Verify export completeness and
  both storage-class parameters before placing credentials. Undo may
  remove only verified, unshared users created by this run.
- **PACKAGES-52** `fdf-external-ceph` MUST take an optional CephX key type
  input, `aes` or `aes256k`, and MUST give the vendor script that type. An
  absent input takes the type that `spec.security.cephx.keyType` of the Ceph
  cluster declares, else the key type of the Ceph cluster. The playbook MUST
  refuse a type that differs from the declared one of the cluster
  ([CEPH-82](../base/ceph.md)), and a type that the `auth_allowed_ciphers` of
  the monitors does not list, before it reserves or creates a user. A cluster
  whose monitors list no cipher policy gives no such refusal. This package
  never changes the cipher policy of the monitors.
- **PACKAGES-54** `fdf-external-ceph` MUST take an optional object input of
  kind `CephObjectGateway` and an optional `caBundle` Secret input for the
  certificate authority of that gateway. With the gateway, the playbook MUST
  give the vendor script the endpoint name and port of the gateway, its
  realm, zone group and zone, and the zone as the pool prefix. With a TLS
  gateway it MUST give the script the authority bundle as a private file
  that it removes with the work folder. Before it reserves or creates a
  user it MUST refuse a gateway of another Ceph cluster, a TLS gateway
  without the bundle, a bundle for a gateway without TLS or without a
  gateway, and an endpoint
  name that the Ceph host does not resolve. After the script it MUST
  refuse a result that has no `ceph-rgw` entry for exactly the endpoint and
  port, that has no `ceph-rgw-tls-cert` entry for a TLS gateway or has one
  for a gateway without TLS, or whose `rgw-admin-ops-user` entry lacks a
  non-empty access key or secret key, because the script can end with exit
  code 0 and still drop these entries. The script creates or reuses the
  one RGW user `rgw-admin-ops-user` of the realm and Bootwright gives it no
  key of a `CephObjectUser`. The undo MUST leave that RGW user, because the
  clusters that share the gateway share it. The details reach the Secret
  that PACKAGES-46 places, and never Git. Without the gateway the details
  have no object storage entry.

## Scenarios

### PACKAGES-S1 A binding names a version that the catalog lacks

Proves: PACKAGES-34.

- Given the binding `load-balancer` names `metallb` `0.3.0`, and the catalog
  holds only `metallb` `0.2.0`
- When the operator runs `bootwright apply`
- Then Bootwright refuses before any change with `packages.not-in-catalog`

### PACKAGES-S2 Only the first install plan is approved

Proves: PACKAGES-11.

- Given the `load-balancer` add-on run on `ocp-east`, whose step folder in
  Git names `metallb-operator.v4.22.0-202611031655`
- When OLM creates the first install plan for that CSV
- Then Bootwright approves it
- And it leaves a later install plan for a newer CSV unapproved

### PACKAGES-S3 A Subscription that does not match Git

Proves: PACKAGES-12.

- Given a person set `installPlanApproval: Automatic` in the `operator` step
  folder of `nmstate` for `ocp-west`
- When `ocp-west` is lost and the operator runs `bootwright apply`
- Then the `nmstate` add-on run on the rebuilt `ocp-west` is blocked with
  `packages.approve-mismatch`, and the one on `ocp-east` is not touched

### PACKAGES-S4 An interrupted playbook continues

Proves: PACKAGES-19, PACKAGES-22.

- Given the operator interrupted `bootwright apply` while the `ceph-details`
  step of `data-foundation` on `hub-east` worked
- When the operator runs `bootwright apply` again, with the same binding
- Then the observer verifies the FSID, expected users, ownership marks
  and live keys against the recorded export from the keyring
- And a `present` result recovers the step without creating users again
- And an unconfirmed mark beside a live user blocks with `safety.unknown-state`
- And missing protected outputs block the step pending manual resolution

### PACKAGES-S5 A changed export script

Proves: PACKAGES-23.

- Given the admitted release contains the vendor export script
- When the live ConfigMap differs from the release
- Then Bootwright blocks the step and runs no script on a Ceph host

### PACKAGES-S6 Empty daemon inventory

Proves: PACKAGES-14.

- Given a Ceph hop with a verified cluster id
- When the release image inventory returns no daemon names
- Then the operation blocks before any package or daemon changes

### PACKAGES-S7 Ambiguous exports and incompatible outputs

Proves: PACKAGES-2, PACKAGES-43, PACKAGES-44.

- Given a second capability exporting `url` on the Git server package
- When an administrator admits the package
- Then Bootwright refuses it with `packages.invalid`
- And replacing the trust bundle with a writer token also fails admission

### PACKAGES-S8 Two sites select one address range

Proves: PACKAGES-7.

- Given east and west targets of the same binding and a range on the eastern LAN
- When a second override assigns that range on the isolated western LAN
- Then validation names the western target and refuses the unreachable range

### PACKAGES-S9 A pre-Git service is unavailable

Proves: PACKAGES-41, PACKAGES-42.

- Given an admitted Git service with an operator-supplied database
- When validation passes but the runtime cannot authenticate to the database
- Then Bootwright blocks the dependent installation and reports the service
  and its recovery owner without printing credentials

### PACKAGES-S10 Unsupported chart selection

Proves: PACKAGES-45.

- Given the GitLab package with its pinned operator and supported chart list
- When a binding selects a chart version outside that list
- Then validation names the affected target and `chartVersion` before any host changes

### PACKAGES-S11 Shared fabric

Proves: PACKAGES-47, PACKAGES-48.

Render two clusters on the same physical network with different reserved
addresses. Reject a missing segment, a second tag, a reused IPAM subnet or
a namespace selector admitting every project. Rehearse a reboot, loss of
one bond port and an interrupted policy rollout before enabling production.

### PACKAGES-S12 Shared application VIPs

Proves: PACKAGES-49, PACKAGES-50.

Render two bindings with the same network name on both sites. Verify
separate Git paths, namespaces, security grants and workloads. Refuse
duplicate IPs or router IDs on a shared segment. Check every candidate's full
priority order and the distribution after removing one site. Reject a
duplicate reservation, malformed image pin or unknown backend. Change
each image in Git and compare the pod templates and priorities on both
sites. Exercise a pod failure, a partition, recovery and a Git-only
route edit on real infrastructure.
For shared ingress, verify that both backend addresses use the primary
pod interface after attaching the secondary address. Reject a partial
overlap, a duplicate participant or a missing primary route. Confirm the
original client hostname reaches both ingress routers.
With multiple VIP segments on one peer roster, verify unicast stays on the
peer interface, the elected addresses use their assigned links and a second
binding creates separate pods. Test VIP movement and replies on each VLAN
on live infrastructure.

### PACKAGES-S13 A stale condition

Proves: PACKAGES-9.

Given a `ready` check on the `Available` condition of a Deployment whose
`metadata.generation` is 4,
When the Deployment reports `Available=True` while `status.observedGeneration`
is 3, or the condition itself carries `observedGeneration: 3`,
Then the check does not hold until the controller reports generation 4.

### PACKAGES-S14 Address pools on a secondary network

Proves: PACKAGES-53, PACKAGES-7.

- Given the `metallb` binding on `ocp-east` with the pool `services` in its
  machine network and the pool `storage` in the Network `storage-east`,
  limited to the interface `br-storage`
- When the operator runs `bootwright validate`
- Then validation accepts both pools
- And it refuses `storage` without `interfaces`, with a range that holds a
  node address, a virtual IP or a range of another pool, in another
  Network, or for `br-ex`
- And it refuses `storage` when the cluster does not declare `routingViaHost`
- And a pool that lists no interface advertises on every interface

### PACKAGES-S15 Object storage with the Data Foundation hand-off

Proves: PACKAGES-54.

- Given the binding `data-foundation` names the gateway `rgw-default` as
  `objectGateway` and the bundle `internal-ca-bundle` as `gatewayTrust`,
  and the gateway ends TLS
- When the `ceph-details` step of `hub-east` runs
- Then the vendor script gets the endpoint, port, realm, zone group, zone
  and the bundle, and the details Secret holds `ceph-rgw`,
  `rgw-admin-ops-user` and `ceph-rgw-tls-cert`
- And a binding without `gatewayTrust` is refused before any Ceph user exists
- And a result whose `rgw-admin-ops-user` has no secret key is refused
  before Bootwright places the Secret
- And a binding that gives neither input runs the export with no object
  storage flag and no object storage entry in the details

### PACKAGES-S16 A changed request for the Ceph details

Proves: PACKAGES-21, PACKAGES-55.

- Given the `ceph-details` step of `data-foundation` on `hub-east` is done,
  and a new package version changes its request
- When the operator runs `bootwright apply`
- Then the observer proves the recorded users `present` with the recorded
  export, and the plan shows an `update` of `ceph-details` with a note that
  it runs again to refresh its outputs
- And `details-secret` waits for the run and places the new details in the
  next plan
- And the new export becomes the step's outputs only after the observer
  verifies the live keys against it
- And a failed run keeps the recorded export, and the next apply runs the
  step again
- And with `retry: manual` the step blocks with `safety.unknown-state`

### PACKAGES-S17 Removing node networks

Proves: PACKAGES-25, PACKAGES-56, PACKAGES-57.

- Given the `node-networks` run on `ocp-east` is done, its `policies` step
  recorded the policy `storage` with its `uid` and revert, and the review
  of DESTROY-50 is in place
- When the operator runs `bootwright destroy --kind AddonBinding --name
  node-networks --target ocp-east --disposition remove`
- Then the plan lists the `undo` of `policies` as a `data-loss` effect, and
  retires `bridges` before `policies`
- And the withdrawal of `bridges` deletes no policy
- And the `undo` refuses while the `ClusterUserDefinedNetwork` of the
  `storage` localnet exists, and names it
- And after that network is retired, the `undo` applies the revert, waits
  for every enactment, and deletes `storage` only with its recorded `uid`
- And an enactment that reports `Failing` stops the `undo` before the delete
- And a policy `storage` recreated by a person, without the annotation or
  with another `uid`, stays

### PACKAGES-S18 A package asks for consent through an input

Proves: PACKAGES-58, SAFETY-21.

- Given the `rhel-update` step `update` declares `trust` with the action
  `re-register`, the input `reregisterFrom` and the shown input
  `contentBaseURL`
- And a binding on Machine `ceph-dc3-arbiter` sets `reregisterFrom:
  sat-a.example.com` and `contentBaseURL:
  https://sat-b.example.com/pulp/content`
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists a `trust` effect `re-register` on
  `Machine/ceph-dc3-arbiter` naming the binding, both values and the
  pinned version of `satellite-ca-bundle`, and the acceptance id covers it
- And a new version of `satellite-ca-bundle` changes the acceptance id
- And the same binding without `reregisterFrom` lists no such effect
- And a binding whose `reregisterFrom` comes from another binding's
  pending output blocks only that step with `safety.unknown-state`

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `packages.not-in-catalog` | refused | PACKAGES-34 | Run `bootwright catalog addon add --from-file <file>`, or name a version that `bootwright catalog addon list` shows. |
| `packages.invalid` | refused | PACKAGES-2 | Fix the package as the message says, then run `bootwright catalog addon add` again. |
| `packages.approve-mismatch` | blocked | PACKAGES-12, VERSIONS-25 | Make the Subscription in Git `Manual`, its values equal to the step's values, and its `startingCSV` a version that the catalog source offers. For an installed CSV past `startingCSV`, keep the approved Manual InstallPlans that chain it to `startingCSV`, or pin the Git `startingCSV` to a CSV in that chain. Then run `bootwright apply`. |

## Fields

### Addon

The descriptor of a package, in `<name>/addon.yaml`. Every field is
`immutable`: other content is a new version.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `apiVersion`, `kind` | string | yes | | | `bootwright.io/v1alpha1` and `Addon`. |
| `metadata.name` | string | yes | | | The package name. A DNS label, equal to the top folder. |
| `metadata.labels` | map | no | | | Labels. |
| `spec.version` | string | yes | | | The package version. Bootwright compares versions only for equality. |
| `spec.description` | string | no | | | One sentence about the add-on. |
| `spec.target.kind` | enum | yes | | | `OpenShiftCluster`, `Fleet`, `CephCluster` or `Machine`. |
| `spec.target.hubRole` | enum | no | | | `active` or `passive`. Only for an OpenShift cluster. Every Fleet listing the selected hub must declare this role. A missing or conflicting role blocks the binding. |
| `spec.supportsDirect` | boolean | no | `false` | | Allows a binding to request direct Kubernetes delivery. |
| `spec.repeatable` | boolean | no | `false` | | Several bindings may put the add-on on one object. |
| `spec.inputs.{values,objects,secrets}[].name` | string | yes | | | The name of the input, unique among all inputs. |
| `spec.inputs.values[].type` | enum | yes | | | `string`, `integer`, `boolean`, `list` (a YAML list), `object` (a YAML map), `addressRanges`, `addressPools` (see PACKAGES-53) or `networkAttachments` (see PACKAGES-47). |
| `spec.inputs.objects[].kind` | enum | yes | | | `OpenShiftCluster`, `CephCluster`, `Machine`, `CephPool`, `CephFilesystem`, `CephObjectGateway`, `CephObjectBucket`, `LDAPServer` or `OIDCProvider`. An object input of a Ceph resource kind makes the add-on run wait for that resource to be done. |
| `spec.inputs.secrets[].type` | enum | yes | | | The Secret type of [secrets](../trust/secrets.md) that the bound Secret must have. |
| `spec.inputs.secrets[].onMissing` | enum | no | `fail` for required, `skip` for optional | | `fail` requires a supplied value. `skip` permits omission. A bound Secret remains strict unless explicitly marked `skip` or `prompt`. Both require playbook consumers. Only an optional input may declare `skip`. `prompt` requires an explicit reference to grant access, even when the binding input is optional. See PACKAGES-19. |
| `spec.inputs.secrets[].parts` | string list | for `opaque` | | | Exact set of part names. Other Secret types define their parts. |
| `spec.inputs.*[].required` | boolean | no | `true` | | Whether a binding must give the input. |
| `spec.inputs.*[].description` | string | no | | | Text for `catalog addon show`. |
| `spec.externalRequirements[].name` | string | yes | | | A unique DNS label identifying a service. |
| `spec.externalRequirements[].inputRef` | string | yes | | | A required string input identifying the service or bucket prefix. |
| `spec.externalRequirements[].check` | enum | yes | | | `dnsTLS`, `postgresql`, `redis` or `s3`. |
| `spec.requires[].capability` | string | yes | | | A capability that must be delivered first. |
| `spec.requires[].onInput` | string | no | | | An object input: the capability must be delivered on the bound object. Mutually exclusive with `onFleet`. Without either field, use the target. |
| `spec.requires[].onFleet` | enum | no | | | `activeHub` or `members`. Only for Fleet packages. |
| `spec.flow[]` | list | yes | | | The ordered steps. At least one. |
| `spec.flow[].name` | string | yes | | | A DNS label, unique in the flow. |
| `spec.flow[].timeout` | duration | no | `30m` | | The time limit of the step. |
| `spec.flow[].k8s` | map | one of | | | A `k8s` step. A step has exactly one of `k8s`, `ansible` and `placeSecrets`. |
| `spec.flow[].k8s.source` | enum | no | `package` | | `package`: the step folder comes from the package (`k8s.path`). `repository`: the step applies a folder that people keep in the GitOps repository of the binding ([git](git.md)); the package holds no folder for it. At most one such step per add-on. |
| `spec.flow[].k8s.path` | string | with `package` | | | The folder `k8s/<step>` of the package. |
| `spec.flow[].k8s.values[]` | list | no | | | Value inputs written as first values. |
| `spec.flow[].k8s.secrets[]` | list | no | | | Controller-only engine trust inputs of type `caBundle` (PACKAGES-6). |
| `spec.flow[].k8s.target.facts[]` | list | no | | | Target facts written as first values. |
| `spec.flow[].k8s.applyBy` | enum | no | `gitOps` | | `gitOps` follows the binding's placement, including an eligible direct selection. `bootwright` is reserved for the engine package ([engine](engine.md)). |
| `spec.flow[].k8s.sync.{selfHeal,prune,serverSideApply}` | boolean | no | `serverSideApply`: `false` | | First settings of the step's Application file. Absent `selfHeal` or `prune`: [engine](engine.md) decides. `serverSideApply`: the engine applies with server-side apply. |
| `spec.flow[].ansible` | map | one of | | | An `ansible` step. |
| `spec.flow[].ansible.playbook` | string | yes | | | A playbook under `ansible/`. |
| `spec.flow[].ansible.observe` | string | yes | | | Read-only playbook under `ansible/`. Reports live state for output recovery from protected records or verified native evidence. |
| `spec.flow[].ansible.retry` | enum | yes | | | `safe` or `manual` under PACKAGES-22. |
| `spec.flow[].ansible.vendorScript` | string | no | | | For an OpenShift target with `target.access`, the vendor ConfigMap name identifying one script in the operator release. Match the exact namespace, key and release or block. |
| `spec.flow[].ansible.undo` | string | no | | | Cleanup playbook under `ansible/`. Omission leaves the effect for operator cleanup. |
| `spec.flow[].ansible.reverts` | string | no | | | The package-sourced `k8s` step right before this one, whose resources the `undo` reverts and deletes (PACKAGES-56). Requires `undo` and `target.access`. |
| `spec.flow[].ansible.hosts[].group` | string | yes | | | The inventory group. |
| `spec.flow[].ansible.hosts[].inputRef` | string | one of | | | An object input of kind `CephCluster` or `Machine`. |
| `spec.flow[].ansible.hosts[].target` | boolean | one of | | | `true`: the target, when it is a `CephCluster` or a `Machine`. |
| `spec.flow[].ansible.hosts[].cephadmLabel` | string | no | | | For a Ceph cluster: only Ceph hosts with this cephadm label. |
| `spec.flow[].ansible.hosts[].count` | integer | no | all | | For a Ceph cluster: at most this many Ceph hosts. |
| `spec.flow[].ansible.target.access` | boolean | no | `false` | | A login to the target cluster. `OpenShiftCluster` only. |
| `spec.flow[].ansible.target.facts[]` | list | no | | | Target facts given in `bw.target`. |
| `spec.flow[].ansible.{values,objects,secrets}[]` | list | no | | | Value, object and Secret inputs given in `bw.inputs`, `bw.objects` and `bw.secrets`. |
| `spec.flow[].ansible.outputs[].name` | string | yes | | | The name of an output. |
| `spec.flow[].ansible.outputs[].type` | enum | yes | | | A value type except network attachments or a [Secret type](../trust/secrets.md). All Secret outputs stay in the keyring. |
| `spec.flow[].ansible.outputs[].parts` | string list | for `opaque` | | | The exact Secret part names. |
| `spec.flow[].ansible.outputs[].expiryOf` | string | no | | | A Secret input of the step. Requires a `string` output holding the time, as an RFC 3339 date-time, at which the value that the step registered in a product expires ([secrets](../trust/secrets.md)). |
| `spec.flow[].ansible.trust` | map | no | | | A `trust` sensitive effect of each run of the step whose binding sets `inputRef` (PACKAGES-58). |
| `spec.flow[].ansible.trust.action` | string | with `trust` | | | A DNS label that the effect shows as its action, such as `re-register`. |
| `spec.flow[].ansible.trust.inputRef` | string | with `trust` | | | An optional `string` or `boolean` value input of the step. A nonempty string or `true` makes the run sensitive. |
| `spec.flow[].ansible.trust.shows[]` | list | no | | | Other distinct value inputs of the step that the effect shows. |
| `spec.flow[].placeSecrets[]` | list | one of | | | The Secrets that the step places. |
| `spec.flow[].placeSecrets[].inputRef` | string | one of | | | A Secret input. |
| `spec.flow[].placeSecrets[].fromStep.{stepRef,outputRef}` | string | one of | | | An earlier `ansible` step and one of its secret outputs. |
| `spec.flow[].placeSecrets[].{namespace,name}` | string | yes | | | The namespace and the name of the Kubernetes Secret. |
| `spec.flow[].placeSecrets[].key` | string | no | | | The key of a value with one part. |
| `spec.flow[].approve[].{namespace,subscription}` | string | yes | | | The namespace and the name of the Subscription. |
| `spec.flow[].approve[].expect` | map | yes | | | Keys of [approve](#checks-and-approve), each mapped to a value input of the step. |
| `spec.flow[].approve[].expect.startingCSV` | string | yes | | | Name of the starting CSV input. |
| `spec.flow[].approve[].expect.{catalogSource,catalogImage}` | string | one of | | | Name of the existing catalog or pinned image input. |
| `spec.flow[].approve[].expect.channel` | string | no | | | Name of the channel input. |
| `spec.flow[].ready[]` | list | no | | | [Checks](#add-on-check) that must hold for the step to be done. |
| `spec.flow[].failed[]` | list | no | | | [Checks](#add-on-check) that fail the step. |
| `spec.flow[].failed[].for` | duration | yes | | | How long the check must hold. |
| `spec.delivers[].capability` | string | yes | | | The capability, in lower camel case. |
| `spec.delivers[].ready[]` | list | no | | | [Checks](#add-on-check) that prove the capability. Not for `CephCluster` and `Machine`. |
| `spec.delivers[].outputs[].name` | string | yes | | | Unique across all capabilities. The name that other bindings read through `outputRef`. |
| `spec.delivers[].outputs[].value` | string | one of | | | A fixed value. |
| `spec.delivers[].outputs[].inputRef` | string | one of | | | An input of the add-on that does not go to Git. |
| `spec.delivers[].outputs[].fromStep.{stepRef,outputRef}` | string | one of | | | An output of an earlier step. |

### Add-on check

Each entry of `spec.flow[].ready`, `spec.flow[].failed` and
`spec.delivers[].ready` selects one [check](#checks-and-approve).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `{condition,field,exists}` | object | one of | | | What to verify. |
| `{condition,field,exists}.{apiVersion,kind}` | string | yes | | | Exact resource type. |
| `{condition,field,exists}.namespace` | string | no | | | Resource namespace. |
| `{condition,field,exists}.name` | string | one of | | | One named resource. |
| `{condition,field,exists}.selector.matchLabels` | map | with selector | | | Instead of a name, match every label. |
| `condition.{type,status}` | string | yes | | | Required condition and status. |
| `condition.reason` | string | no | | | Further restrict the condition. |
| `field.path` | string | yes | | | Field of each resource. |
| `field.values` | string list | one of | | | Accepted values. |
| `field.valueFrom` | string | one of | | | Read the expected value from pinned content. |
