# Add-on packages

- **Area:** `packages` (rules `PACKAGES-n`, codes `packages.*`)
- **Owns:** The `Addon` format, inputs, steps, checks, gates, capabilities,
  and the `addon` commands
- **Related:** [playbooks](playbooks.md), [bindings](bindings.md),
  [engine](engine.md), [interfaces](../core/interfaces.md),
  [trust](../trust/trust.md)

## Model

An add-on is content for a target. Its `flow` is a list of ordered steps, and
each add-on run executes the whole flow on one target. A binding fills the
inputs. A capability is what the add-on delivers, with its checks and outputs.

```
<name>-<version>.tar.gz
  <name>/
    addon.yaml     the Addon object: the only file that Bootwright interprets
    README.md      what it installs, its inputs and outputs, its observation
                   evidence and retry, its limits, what a removal leaves
    k8s/<step>/    one kustomize folder or one Helm chart per k8s step
    ansible/       playbooks, with their roles and collections
```

The descriptor has no loops, conditions or inline templates. A list input
goes to a Helm chart. Each rendered resource must also fit the
[access policy](engine.md) of its destination, also with direct delivery.

| Step type | Does | With |
| --- | --- | --- |
| `k8s` | Builds one folder and applies it. | Kustomize or Helm on the controller, offline. Then the [engine](engine.md) for Git delivery, or the cluster API for direct delivery, the bootstrap set and the engine itself. |
| `ansible` | Runs a [playbook](playbooks.md). | `ansible-playbook` of the Ansible that ships with Bootwright. |
| `placeSecrets` | Places Kubernetes Secrets. | The Kubernetes API of the target. |

### Targets

The `target` of an add-on names one [kind](../api/kinds.md). With `extension`
it fits only objects of that extension, for content that needs one product
(OBJECTS-36). An object input can be narrowed in the same way. The kind decides
what is allowed:

| Target | Steps | Content in Git | Gates, `ready`, `failed` |
| --- | --- | --- | --- |
| `KubernetesCluster` | `k8s`, `ansible`, `placeSecrets` | yes | yes |
| `Fleet` | `k8s` | yes, through the engine of the active hub | yes, on the active hub |
| Any other object with a login or an API, such as a `Machine` or a `StorageCluster` | `ansible` | no | no |

### Ownership proof

| Object | Proof | What absent means |
| --- | --- | --- |
| A Kubernetes resource of a step folder | The step and resource identities in the [hand-off record](engine.md). | Before transfer, check for an interrupted step. After transfer, only the engine acts on it. |
| A placed Secret | The owner mark ([secrets](../trust/secrets.md)). | Bootwright places it again. |
| A thing that a playbook creates outside the cluster | The mark that the playbook sets from `bw.addonRun.id`. | The read-only observer proves absence on the original target. |
| A Kubernetes resource that an `ansible` step reverts (PACKAGES-56) | The annotation `bootwright.io/owner` that the playbook sets from `bw.addonRun.id`, and the `uid` in the outputs of the step. | No object has the recorded `uid`. An object of the same name with another `uid` is not the package's. |

### Checks

| Check | Holds when |
| --- | --- |
| `condition` | The resource has the condition `type` with that `status`, and that `reason` when given, and the condition is current: its `observedGeneration`, or else `status.observedGeneration`, when present, equals `metadata.generation`. |
| `field` | The field at `path` equals one of `values`, or the value that `valueFrom` names in the selected commit of this step folder. |
| `exists` | The resource exists. |

Each check names `apiVersion`, `kind`, optional `namespace`, and `name` or
`selector.matchLabels`. With a selector, a `ready` check holds when at least
one resource exists and each one passes; a `failed` check when any one passes.
A `path` uses dots, and `[n]` for a list entry: `status.history[0].version`.
`valueFrom` names a key of the ConfigMap `inputs` in a kustomize folder, or a
member of the chart's values in a Helm folder ([git](git.md)).

### Gates

A gate guards a step with product knowledge that a check cannot express. It
has a `name`, an `extension` that decides it
([Gate](../../apis/core/interfaces/Gate.yaml)), and a `config`.

| Step | When the core calls its gates |
| --- | --- |
| `k8s` | After the content is applied, before the `ready` checks count. |
| `ansible` | After the observation, before the playbook starts. |
| Any step for a `Fleet` | Also before it: only `check`, of the step that delivers `fleetHub`, with the members (FLEET-22). |

| Answer of `check` | The core then |
| --- | --- |
| `pass` without effect | Goes on with the step. |
| `pass` with an effect | Records the effect, calls `approve` for exactly it, and checks again. |
| `wait` | Asks again until the step's timeout (`apply.step-failed`). |
| `stop` | Blocks the step with `packages.approve-mismatch`. |
| A refusal with `apply.step-failed` | Fails the step. |

## Rules

### Package format

- **PACKAGES-1** Bootwright MUST take package content only from the catalog,
  and MUST NOT download package content during an operation.
- **PACKAGES-2** When the operator adds a package, Bootwright MUST refuse it
  with `packages.invalid` if a condition of this table holds, and MUST put
  the reason key in `details.reason`.

  | Reason key | Condition |
  | --- | --- |
  | `descriptor` | `addon.yaml` does not hold exactly one valid `Addon`, or `README.md` is missing. |
  | `identity` | `metadata.name` differs from the top folder, or `spec.version` from the version in the file name. |
  | `package-path` | A `k8s` step with `source: package` has no `path` that is a folder under `k8s/` with exactly one of `kustomization.yaml` or `Chart.yaml`. |
  | `repository-step` | A `k8s` step with `source: repository` has a `path`, `values`, `secrets` or `target.facts`, or two steps have that source. |
  | `playbook` | A playbook, required observer or declared `undo` file is missing, the retry policy is missing or invalid, or a playbook uses `delegate_to`, `local_action` or `add_host`. |
  | `reference` | Two steps share a name, a reference points at nothing, or a `fromStep` names a step that does not come earlier. |
  | `kustomize-input` | A kustomize step lists a value of type `list`, `object`, `addressRanges` or `addressPools`, or a Kubernetes template requests a Secret input outside PACKAGES-6. |
  | `target-kind` | The target does not allow a step type, a check or a gate. |
  | `git-input` | An output of `delivers` names an input that goes to Git. |
  | `apply-by` | `applyBy: bootwright` is in an add-on that does not deliver `gitOpsEngine`, or a `k8s` step of one that does lacks it. |
  | `supports-direct` | `supportsDirect: true` without package-sourced `k8s` steps, on a target other than a `KubernetesCluster`, with a repository source, or on the engine or Git service package. |
  | `export` | An export is ambiguous, an output or requirement is ill-typed, or a required service has no supported check. |
  | `built-in-capability` | An add-on delivers `gitServer` without its required `host` string and `trustBundle` CA input and output, or `gitOpsEngine` without the output `namespace`. |
  | `bytecode` | A path has a `__pycache__` folder or ends in `.pyc`, for `--from-dir` and `--from-file` alike. Bootwright refuses it and never drops it, because the identity is the exact bytes. |

- **PACKAGES-3** An add-on MUST name exactly one target kind. Where it names
  an extension, for its target, an object input or a gate, Bootwright looks it
  up when a binding uses the add-on (EXTENSIONS-1). A target or an input object
  of another extension, or without one, is refused (`bindings.invalid`).
- **PACKAGES-4** For the target kind `Fleet`, Bootwright MUST read checks from
  the API of the fleet's active hub ([fleet](fleet.md)). See DEC-82.
- **PACKAGES-71** An add-on that plays one of these parts MUST state it in
  `spec.role`: `clusterRelease` (its folder holds a cluster's release in Git),
  `releaseHop`, `clusterExport` or `hostUpdate`. No name of a package gives a
  part (TRUST-53).

### Inputs

Inputs have three groups: `values`, `objects` and `secrets`.

- **PACKAGES-5** Bootwright MUST seed only non-secret values and target facts.
  A Git-deliverable `k8s` step cannot consume Secret inputs, even before
  handover or with direct delivery. `placeSecrets` places the exact cluster,
  namespace and name, and workloads reference it. A rendered Secret, sealed
  or not, is refused (SECRETS-61), whatever the project allows.
- **PACKAGES-6** Only a step with `applyBy: bootwright` of a `gitOpsEngine`
  add-on may list `k8s.secrets`. Bootwright MUST accept only `caBundle` there
  and give only `ca.crt` to the local renderer, for engine trust. The
  rendered trust configuration stays outside Git.

[Bindings](bindings.md#input-values) owns the checks of an input's value and
the external services that a package requires.

### Steps, checks and gates

- **PACKAGES-8** Bootwright MUST record a `k8s` step `done` only after its
  content is applied, its gates pass and every `ready` check holds. An engine
  step needs a successful sync at the exact pinned commit. A direct step
  needs an observation of the rendered request.
- **PACKAGES-9** Bootwright MUST read every `ready` and `failed` check from
  the live API of the target cluster. Engine health alone never satisfies
  one. A `condition` check MUST NOT count a condition that a controller wrote
  for an older generation of the object.
- **PACKAGES-10** When a `failed` check has held for its `for` duration,
  Bootwright MUST record the step `failed` (`apply.step-failed`) without
  waiting for the timeout.
- **PACKAGES-60** The core MUST call the gates of a step at the point that
  [Gates](#gates) gives, in their order, and MUST follow each answer as the
  table there states. No `ready` check counts while a gate has not passed.
- **PACKAGES-61** For one gate and one request of a step, the core MUST call
  `approve` for at most one effect: the one that `check` reported and the
  core recorded. A gate never approves a later change of the product, except
  as [engine](engine.md) says for the engine's own add-on run.
- **PACKAGES-62** The core MUST give each file of a passed gate to the
  playbook of that step as `bw.gates.<name>.<file>`, a private file under
  PACKAGES-15. A playbook never runs without the files of its gates.

- **PACKAGES-26** For each `placeSecrets` entry, Bootwright MUST create the
  Secret `namespace`/`name` with one key per part, named like the part, or
  named `key` when the entry remaps its only part. `key` on a source with
  several parts is refused. The Kubernetes type follows the
  [Secret type](../trust/secrets.md); an output of a step is `Opaque`.
- **PACKAGES-27** Bootwright MUST list each Secret that a `placeSecrets` step
  places where it was not before as a `trust` effect.

The `sync` block seeds the engine's file for a Git-delivered step; direct
delivery uses only its apply method. A `placeSecrets` step observes each
Secret, owner mark and version. Transfer to branch tracking has its own
[checks](engine.md), and [destroy](../lifecycle/destroy.md) governs removal.

### Capabilities

- **PACKAGES-28** Bootwright MUST start an add-on run only after each
  capability of `requires` is delivered on the same target, or, with
  `onInput`, on the object bound to that input. A Fleet package may use
  `onFleet`: the active hub, or every member. An empty member set is refused.
- **PACKAGES-29** Bootwright MUST count a capability as delivered on a target
  only when the flow of the add-on run is done and every `ready` check of
  that capability holds.
- **PACKAGES-30** Bootwright MUST give to the `inputs.from` of another binding
  only the outputs that `delivers[].outputs` declares.
- **PACKAGES-31** Where `repeatable: true`, Bootwright MUST make the binding's
  name part of the identity of each add-on run. A repeatable Helm step can
  list `bindingName` in `target.facts` to get it as `target.bindingName`.
- **PACKAGES-43** Capability names and exported output names MUST each be
  distinct in the whole package. A literal is a `string`; a forwarded input
  or step output keeps its type and parts. An object input is never exported.
  A consumer needs the same type and, for `opaque`, the same parts. A Secret
  never becomes a value.
- **PACKAGES-44** Bootwright MUST check the signature of each built-in
  capability at admission and its actual outputs before a run is complete. A
  missing or malformed value fails the step (`apply.step-failed`).
  `gitOpsEngine.namespace` and `gitServer.url` are strings,
  `gitServer.trustBundle` is `caBundle`, and read and write credentials are
  each `token` or `usernamePassword`.

A `gitServer` add-on gives its writer only the managed projects and branches,
without force push ([git](git.md)). A token is the password of HTTPS basic
authentication for the user `git`. A `gitOpsEngine` add-on must bring a
changed trust bundle to the running engine when its flow runs again.

### Identity and the catalog

- **PACKAGES-32** Bootwright MUST key a package by name and version. It
  computes and records its identity at admission, pins it in each request and
  verifies it before use and on restore. Other content under a known name and
  version is refused. A changed package is a new version with a reviewed
  [migration](git.md).
- **PACKAGES-33** An add-on MUST have the same identity for the same file
  names, contents and modes, on any controller, as EXTENSIONS-8 says.
- **PACKAGES-34** If a binding names a name and version that the catalog does
  not hold, Bootwright MUST refuse the command with `packages.not-in-catalog`.
- **PACKAGES-35** If a binding or a `metadata.yaml` of any context on the
  controller names a name and version, Bootwright MUST refuse
  `addon delete` of it with `destroy.in-use`.
- **PACKAGES-36** `addon show` MUST show, for each input, its readers
  and its owner for each supported delivery choice.
- **PACKAGES-37** `addon export` MUST write the files of the package,
  unchanged, into a missing or empty folder, and MUST NOT write into a folder
  that holds a file (`cli.usage`).
- **PACKAGES-38** Bootwright MUST ship the default add-ons, those in `addons/`
  of its repository, inside its build in this format. It packs them without
  `__pycache__` folders and `.pyc` files, so that the digest depends only on
  tracked content.
- **PACKAGES-39** When the content of a default add-on changes, Bootwright MUST
  ship it under a new version.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `packages.not-in-catalog` | refused | PACKAGES-34 | Run `bootwright addon add --from-file <file>`, or name a version that `bootwright addon list` shows. |
| `packages.invalid` | refused | PACKAGES-2, PACKAGES-56 | Fix the package as the message says, then run `bootwright addon add` again. |
| `packages.approve-mismatch` | blocked | PACKAGES-60: a gate answered `stop` | Correct what the gate names: the live object, or the value in Git. Then run `bootwright apply`. |

## Kinds

- [Addon](../../apis/core/Addon.yaml): the descriptor. Every field is
  `immutable`: other content is a new version.
