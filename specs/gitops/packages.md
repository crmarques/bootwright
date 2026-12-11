# Add-on packages

An add-on package adds a capability that Bootwright can bind to objects. This
file defines the package format and its `Addon` kind: inputs, steps, checks,
capabilities, identity, the `catalog addon` commands and the default add-ons.

- **Area:** `packages` (rules `PACKAGES-n`, codes `packages.*`)
- **Owns:** the package files; the `Addon` kind; target kinds; inputs and value types; the step types `k8s`, `ansible` and `placeSecrets`; checks and `approve`; the `sync` block; what a playbook receives; `requires`, `delivers` and `repeatable`; `undo`; identity and packing; the `catalog addon` commands; the default add-ons.
- **Related:** [bindings](bindings.md), [git](git.md), [engine](engine.md), [plan](../lifecycle/plan.md), [trust](../trust/trust.md), [secrets](../trust/secrets.md)

## Scope

- Targets, binding inputs and add-on runs: [bindings](bindings.md); fleet
  targets: [fleet](fleet.md); hops and OLM upgrades: [versions](versions.md).
- What Bootwright writes to Git: [git](git.md); the bootstrap set and the
  hand-off: [engine](engine.md); removal: [destroy](../lifecycle/destroy.md).
- The step model: [plan](../lifecycle/plan.md); the catalog store:
  [trust](../trust/trust.md); Secret types and parts: [secrets](../trust/secrets.md);
  logins: [access](../trust/access.md); the build tools: [environment](../api/environment.md).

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
destination project's [access policy](engine.md).

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Build a step folder | kustomize or Helm, on the controller, offline |
| Apply the content of a `k8s` step | An Argo CD Application of the engine; for the bootstrap set and `applyBy: bootwright`, the cluster's API ([engine](engine.md)) |
| Run a playbook | `ansible-playbook` from the Ansible that ships with Bootwright |
| Approve the first install plan | The OLM `InstallPlan`: `spec.approved: true` |
| Read a check, place a Secret | The Kubernetes API of the target cluster |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A Kubernetes resource of a step folder | The step and resource identities in the [hand-off record](engine.md). | Before transfer, check for an interrupted step. After transfer, only the engine reconciles it. |
| A placed Secret | The owner mark ([secrets](../trust/secrets.md)). | Bootwright places it again. |
| A thing that a playbook creates outside the cluster, for example the Ceph users of `fdf-external-ceph` | The mark that the playbook sets from `bw.addonRun.id`. The `undo` playbook removes only approved, unshared objects with that mark. | The read-only observer proves absence on the original target. |

## Rules

### Package format

- **PACKAGES-1** Bootwright MUST take package content only from the catalog,
  and MUST NOT download package content during an operation.
- **PACKAGES-2** When the operator adds a package, Bootwright MUST refuse it
  with `packages.invalid` if one of these holds:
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
  - a kustomize step lists a value of type `list`, `object` or
    `addressRanges`, or a Secret input whose type has no public part;
  - a step type, a check or `approve` is not allowed for the target kind;
  - an input goes both to Git and to Bootwright (PACKAGES-5), or an output
    of `delivers` names an input that goes to Git;
  - `applyBy: bootwright` appears in an add-on that does not deliver
    `gitOpsEngine`, or a `k8s` step of an add-on that delivers it lacks it;
  - an add-on delivers `gitServer` without the outputs `url`,
    `writeCredentials`, `readCredentials` and `trustBundle`, or delivers
    `gitOpsEngine` without the output `namespace`.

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
  Rests on DEC-82.

### Inputs

Inputs come in three groups: `values`, `objects` and `secrets`. A value of
type `addressRanges` is a list of IP ranges, each a CIDR (`192.0.2.96/28`)
or `first-last` (`192.0.2.100-192.0.2.109`).

- **PACKAGES-5** Bootwright MUST write to Git only the inputs that a `k8s`
  step with `applyBy: gitOps` lists. Every other input reaches only
  Bootwright: playbooks, `placeSecrets`, `hosts` and `applyBy: bootwright`.
- **PACKAGES-6** When a `k8s` step lists a Secret input under `k8s.secrets`,
  Bootwright MUST write as first values only the public parts that
  [secrets](../trust/secrets.md) lists: in a Helm step as the map `<input>`
  of those parts, in a kustomize step as the keys `<input>.<part>` of the
  ConfigMap `inputs`.
  Rests on DEC-87.
- **PACKAGES-7** When `validate` reads a binding value of type
  `addressRanges`, Bootwright MUST refuse it with `bindings.invalid`
  ([bindings](bindings.md)) if a range is malformed, lies in no declared
  `Network`, or holds a Machine address, a virtual IP of a cluster, a range
  that another binding gives, or a pod or service network of a cluster.

### Steps

- **PACKAGES-8** Bootwright MUST record a `k8s` step `done` only after its
  content is applied and every `ready` check holds. An engine step requires
  a successful sync at the exact pinned commit. A direct step requires
  observation of the rendered request. Transfer to branch tracking has
  separate [hand-off checks](engine.md).

The `sync` block seeds the step's Application file. A step with
`applyBy: bootwright` stays outside Git ([engine](engine.md)). A `k8s`
step has no `undo` of its own. A `placeSecrets` step observes each Secret,
owner mark and version. [Retirement](../lifecycle/destroy.md) governs
withdrawal, retention and deletion.

### Checks and approve

| Check | Fields | Holds when |
| --- | --- | --- |
| `condition` | `apiVersion`, `kind`, `namespace` (optional), `name`, `type`, `status`, `reason` (optional) | The resource has the condition `type` with that `status`, and with that `reason` when one is given. |
| `field` | `apiVersion`, `kind`, `namespace` (optional), `name`, `path`, and `values[]` or `valueFrom` | The field at `path` equals one of `values`, or the value named by `valueFrom` in the selected commit of this step folder. |
| `exists` | `apiVersion`, `kind`, `namespace` (optional), `name` | The resource exists. |

In place of `name`, a check may give `selector.matchLabels`. It then covers
every resource of the kind with those labels: a `ready` check holds when at
least one exists and each one passes, a `failed` check when any one passes.
A `path` names fields with dots and one entry of a list with `[n]`:
`status.history[0].version`. `valueFrom` names a value of the step for
that cluster: a key of the ConfigMap `inputs` in a kustomize folder, a member
of the chart's values in a Helm folder ([git](git.md)).

`approve` names a Subscription by `namespace` and `subscription`, also one
that an OLM operator creates. `expect` maps fields to value inputs of the
same step: `startingCSV` (the CSV that the install plan installs), exactly
one of `catalogSource` (the `source` of the Subscription) and `catalogImage`
(the image of that catalog source), and optionally `channel`.

- **PACKAGES-9** Bootwright MUST read every `ready`, `failed` and `approve`
  check from the live API of the target cluster. Engine health alone cannot
  satisfy these checks.
- **PACKAGES-10** When a `failed` check has held for its `for` duration,
  Bootwright MUST record the step `failed` (`apply.step-failed`) without
  waiting for the timeout.
- **PACKAGES-11** When the first install plan of a named Subscription matches
  every `expect` value of the pinned step folder (for `applyBy: bootwright`,
  of the binding) and the [OLM checks](versions.md) pass, Bootwright MUST
  approve that exact plan and MUST NOT approve a later
  one, except as [engine](engine.md) says for the engine's own add-on run.
- **PACKAGES-12** If the Subscription is not `installPlanApproval: Manual`,
  an expected value cannot be read, or the first install plan does not match
  it, Bootwright MUST block the add-on run with `packages.approve-mismatch`.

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
| `CephCluster` | `name`, `fsid`, `allDaemons` (complete sorted native roster), `imageDaemons` (nonempty subset sharing the Ceph release image, such as `mon.a`), `packagesRepository` (the declared `spec.packages.repository`, or empty) |
| `CephPool` | `name`, `nativeName`, `cluster` |
| `CephFilesystem` | `name`, `cluster` |
| `Machine` | `name`, `address` (where Bootwright reaches it) |
| `Fleet` | `name` |

- **PACKAGES-13** Bootwright MUST give values to a playbook only as data that
  Ansible never templates. Supply only listed facts, inputs and necessary
  credentials for the declared targets. A host selector alone grants no
  access to private material.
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
  that exists only while the step works.
- **PACKAGES-16** Bootwright MUST build the inventory of a playbook only from
  its `hosts` entries: one group per entry, reached with the login of
  [access](../trust/access.md) and `sudo`.
- **PACKAGES-17** Bootwright MUST run a play for `localhost` on the
  controller, as Bootwright's user and without `sudo`.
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
  as text. Missing, contradictory or unreadable evidence gives `unknown`.
  An ended process alone proves nothing. The [plan](../lifecycle/plan.md)
  decides from this observation, the recorded request and ownership.

- **PACKAGES-20** If a completed action playbook lacks any declared output,
  Bootwright MUST record the step `failed` (`apply.step-failed`).
- **PACKAGES-21** Bootwright MUST keep a secret output only in the keyring, as
  the produced value `<binding>.<output>` of the target ([secrets](../trust/secrets.md)).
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
- **PACKAGES-23** For `vendorScript`, Bootwright MUST resolve the operator
  release and script identity from the admitted vendor source, compare the
  live ConfigMap's script to those bytes and pass only the verified file.
  Missing proof or different bytes block the step before any privileged
  execution (`apply.step-failed`). A script from the cluster alone is
  insufficient. The operator supplies no checksum.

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
  part (a step output is one part, named after the output), or named `key`
  where the entry sets it.
- **PACKAGES-27** Bootwright MUST list each Secret that a `placeSecrets` step
  places where it was not before as a `trust` effect
  ([safety](../lifecycle/safety.md)).

A placed Secret gets the Kubernetes type that [secrets](../trust/secrets.md)
gives for its Secret type; a secret output of a step is placed as `Opaque`.
An `undo` playbook rechecks ownership, live consumers and the approved
scope. It removes only covered objects, verifies the result and reports
what remains, including shared dependencies and effects without an undo.

### Capabilities and outputs

- **PACKAGES-28** Bootwright MUST start an add-on run only after each
  capability of `requires` is delivered on the same target, or, with
  `onInput`, on the object bound to that input.
- **PACKAGES-29** Bootwright MUST count a capability as delivered on a target
  only when the flow of the add-on run is done and every `ready` check of
  that capability holds.
- **PACKAGES-30** Bootwright MUST give to the `inputs.from` of another binding
  only the outputs that `delivers[].outputs` declares.
- **PACKAGES-31** Where `repeatable: true`, Bootwright MUST make the binding's
  name part of the identity of each add-on run.

A value output fills a value input. An output that names a Secret input, or a
secret output of a step, fills only a Secret input whose type matches.
Bootwright itself reads `gitServer` ([git](git.md)) and `gitOpsEngine`
([engine](engine.md)); the output `namespace` of `gitOpsEngine` is the engine's namespace.
A `gitServer` add-on grants its writer only the managed projects and branches,
with force pushes disabled by default ([publish](git.md)). Its credentials
are Secrets of type `usernamePassword` or `token`; Bootwright and the engine
send a token as the password of HTTPS basic authentication, with the user
name `git`. A `gitOpsEngine` add-on must bring a changed trust bundle to the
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
- **PACKAGES-36** Bootwright MUST show in `catalog addon info`, for each
  input, whether it goes to Git or to Bootwright.
- **PACKAGES-37** When the operator runs `catalog addon export`, Bootwright
  MUST write the files of the package, unchanged, into a missing or empty
  output folder, and MUST NOT write into a folder that holds a file (`cli.usage`).

### The default add-ons

All thirteen have version `0.1.0`.

| Add-on | Target | Requires | Delivers | Steps |
| --- | --- | --- | --- | --- |
| `nmstate` | OpenShiftCluster | | `nmstate` | `operator` (k8s, approve), `instance` (k8s) |
| `secondary-networks` | OpenShiftCluster | `nmstate` | `secondaryNetworks` | `networks` (k8s, Helm: one node network policy per bridge, one cluster user-defined network per network) |
| `fdf-external-ceph` | OpenShiftCluster | | `dataFoundation` (outputs `blockStorageClass`, `fileStorageClass`) | `operator` (k8s, approve), `ceph-details` (ansible on a Ceph admin host: runs the verified vendor export script and adds the mark from `bw.addonRun.id` on each Ceph user it creates, a stop on a rotated key, a completeness check and the two storage-class parameters; its `undo` removes only marked users), `details-secret` (placeSecrets), `ceph-connection` (k8s, Helm: the optional input `multiCloudGateway` turns the Multicloud Object Gateway off) |
| `openshift-virtualization` | OpenShiftCluster | | `virtualization` | `operator` (k8s, approve), `instance` (k8s) |
| `metallb` | OpenShiftCluster | | `loadBalancer` | `operator` (k8s, approve), `instance` (k8s), `pool` (k8s, Helm) |
| `cert-manager` | OpenShiftCluster | | `certManager` | `operator` (k8s, approve) |
| `gitlab` | OpenShiftCluster | `certManager`, `dataFoundation` | `gitServer` (outputs `url`, `writeCredentials`, `readCredentials`, `trustBundle`) | `operator` (k8s, approve), `secrets` (placeSecrets for the root password, TLS, database, Redis and object storage), `instance` (k8s, external database, Redis and object storage), `tokens` (ansible, registers credentials and records `writeTokenId`, `readTokenId` and expiry for [rotation](../trust/secrets.md)) |
| `openshift-gitops` | OpenShiftCluster | | `gitOpsEngine` (output `namespace`: `openshift-gitops`) | `operator` (k8s, approve), `instance` (k8s); both `applyBy: bootwright` |
| `acm` | OpenShiftCluster | | `fleetHub` | `operator` (k8s, approve), `hub` (k8s, Helm, approve: the `multicluster-engine` Subscription that the ACM operator creates) |
| `openshift-release` | OpenShiftCluster | | | `release` (k8s, `selfHeal: false`, server-side apply; `ready`: the newest update history entry is `Completed` at the folder's version; `failed`: `ReleaseAccepted=False`) |
| `git-content` | OpenShiftCluster, repeatable | | | `content` (k8s, `source: repository`) |
| `tuned-profile` | Machine | | `tunedProfile` | `profile` (ansible) |
| `ceph-upgrade` | CephCluster, repeatable | | | `upgrade` (ansible, no `undo`; inputs `fromImage`, `fromPackagesVersion`, `image`, `packagesVersion`; the packages come from the cluster's `packagesRepository`) |

- **PACKAGES-38** Bootwright MUST ship the default add-ons of the table inside
  its build, in the package format of this file.
- **PACKAGES-39** When the content of a default add-on changes, Bootwright
  MUST ship it under a new version.
- **PACKAGES-40** Bootwright MUST deliver the secondary networks of an
  OpenShift cluster only through the `secondary-networks` add-on.
  Rests on DEC-74.

## Scenarios

### PACKAGES-S1 A binding names a version that the catalog lacks

Proves: PACKAGES-34.

- Given the binding `load-balancer` names `metallb` `0.2.0`, and the catalog
  holds only `metallb` `0.1.0`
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

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `packages.not-in-catalog` | refused | PACKAGES-34 | Run `bootwright catalog addon add --from-file <file>`, or name a version that `bootwright catalog addon list` shows. |
| `packages.invalid` | refused | PACKAGES-2 | Fix the package as the message says, then run `bootwright catalog addon add` again. |
| `packages.approve-mismatch` | blocked | PACKAGES-12 | Make the Subscription in Git `Manual`, its values equal to the step's values, and its `startingCSV` a version that the catalog source offers. Then run `bootwright apply`. |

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
| `spec.repeatable` | boolean | no | `false` | | Several bindings may put the add-on on one object. |
| `spec.inputs.{values,objects,secrets}[].name` | string | yes | | | The name of the input, unique among all inputs. |
| `spec.inputs.values[].type` | enum | yes | | | `string`, `integer`, `boolean`, `list` (a YAML list), `object` (a YAML map) or `addressRanges`. |
| `spec.inputs.objects[].kind` | enum | yes | | | `OpenShiftCluster`, `CephCluster`, `Machine`, `CephPool` or `CephFilesystem`. An object input of a Ceph resource kind makes the add-on run wait for that resource to be done. |
| `spec.inputs.secrets[].type` | enum | yes | | | The Secret type of [secrets](../trust/secrets.md) that the bound Secret must have. |
| `spec.inputs.*[].required` | boolean | no | `true` | | Whether a binding must give the input. |
| `spec.inputs.*[].description` | string | no | | | Text for `catalog addon info`. |
| `spec.requires[].capability` | string | yes | | | A capability that must be delivered first. |
| `spec.requires[].onInput` | string | no | | | An object input: the capability must be delivered on the bound object. Absent: on the target. |
| `spec.flow[]` | list | yes | | | The ordered steps. At least one. |
| `spec.flow[].name` | string | yes | | | A DNS label, unique in the flow. |
| `spec.flow[].timeout` | duration | no | `30m` | | The time limit of the step. |
| `spec.flow[].k8s` | map | one of | | | A `k8s` step. A step has exactly one of `k8s`, `ansible` and `placeSecrets`. |
| `spec.flow[].k8s.source` | enum | no | `package` | | `package`: the step folder comes from the package (`k8s.path`). `repository`: the step applies a folder that people keep in the GitOps repository of the binding ([git](git.md)); the package holds no folder for it. At most one such step per add-on. |
| `spec.flow[].k8s.path` | string | with `package` | | | The folder `k8s/<step>` of the package. |
| `spec.flow[].k8s.values[]` | list | no | | | Value inputs written as first values. |
| `spec.flow[].k8s.secrets[]` | list | no | | | Secret inputs whose public parts are written as first values. |
| `spec.flow[].k8s.target.facts[]` | list | no | | | Target facts written as first values. |
| `spec.flow[].k8s.applyBy` | enum | no | `gitOps` | | `gitOps`: written to Git, applied by the engine. `bootwright`: applied by Bootwright, never in Git ([engine](engine.md)). |
| `spec.flow[].k8s.sync.{selfHeal,prune,serverSideApply}` | boolean | no | `serverSideApply`: `false` | | First settings of the step's Application file. Absent `selfHeal` or `prune`: [engine](engine.md) decides. `serverSideApply`: the engine applies with server-side apply. |
| `spec.flow[].ansible` | map | one of | | | An `ansible` step. |
| `spec.flow[].ansible.playbook` | string | yes | | | A playbook under `ansible/`. |
| `spec.flow[].ansible.observe` | string | yes | | | Read-only playbook under `ansible/`. Reports live state for output recovery from protected records or verified native evidence. |
| `spec.flow[].ansible.retry` | enum | yes | | | `safe` or `manual` under PACKAGES-22. |
| `spec.flow[].ansible.vendorScript` | string | no | | | For an OpenShift target with `target.access`, the vendor ConfigMap name identifying one script in the operator release. Match the exact namespace, key and release or block. |
| `spec.flow[].ansible.undo` | string | no | | | Cleanup playbook under `ansible/`. Omission leaves the effect for operator cleanup. |
| `spec.flow[].ansible.hosts[].group` | string | yes | | | The inventory group. |
| `spec.flow[].ansible.hosts[].inputRef` | string | one of | | | An object input of kind `CephCluster` or `Machine`. |
| `spec.flow[].ansible.hosts[].target` | boolean | one of | | | `true`: the target, when it is a `CephCluster` or a `Machine`. |
| `spec.flow[].ansible.hosts[].cephadmLabel` | string | no | | | For a Ceph cluster: only Ceph hosts with this cephadm label. |
| `spec.flow[].ansible.hosts[].count` | integer | no | all | | For a Ceph cluster: at most this many Ceph hosts. |
| `spec.flow[].ansible.target.access` | boolean | no | `false` | | A login to the target cluster. `OpenShiftCluster` only. |
| `spec.flow[].ansible.target.facts[]` | list | no | | | Target facts given in `bw.target`. |
| `spec.flow[].ansible.{values,objects,secrets}[]` | list | no | | | Value, object and Secret inputs given in `bw.inputs`, `bw.objects` and `bw.secrets`. |
| `spec.flow[].ansible.outputs[].name` | string | yes | | | The name of an output. |
| `spec.flow[].ansible.outputs[].secret` | boolean | no | `false` | | The output is kept in the keyring. |
| `spec.flow[].ansible.outputs[].expiryOf` | string | no | | | A Secret input of the step. The output then holds the time, as an RFC 3339 date-time, at which the value that the step registered in a product expires ([secrets](../trust/secrets.md)). |
| `spec.flow[].placeSecrets[]` | list | one of | | | The Secrets that the step places. |
| `spec.flow[].placeSecrets[].inputRef` | string | one of | | | A Secret input. |
| `spec.flow[].placeSecrets[].fromStep.{stepRef,outputRef}` | string | one of | | | An earlier `ansible` step and one of its secret outputs. |
| `spec.flow[].placeSecrets[].{namespace,name}` | string | yes | | | The namespace and the name of the Kubernetes Secret. |
| `spec.flow[].placeSecrets[].key` | string | no | | | The key of a value with one part. |
| `spec.flow[].approve[].{namespace,subscription}` | string | yes | | | The namespace and the name of the Subscription. |
| `spec.flow[].approve[].expect` | map | yes | | | Keys of [approve](#checks-and-approve), each mapped to a value input of the step. |
| `spec.flow[].ready[]` | list | no | | | [Checks](#checks-and-approve) that must hold for the step to be done. |
| `spec.flow[].failed[]` | list | no | | | Checks that fail the step. |
| `spec.flow[].{ready,failed}[].{condition,field,exists}` | map | one of | | | One check per entry, with the fields that [Checks and approve](#checks-and-approve) gives. |
| `spec.flow[].failed[].for` | duration | yes | | | How long the check must hold. |
| `spec.delivers[].capability` | string | yes | | | The capability, in lower camel case. |
| `spec.delivers[].ready[]` | list | no | | | Checks that prove the capability, one of `condition`, `field` and `exists` per entry. Not for `CephCluster` and `Machine`. |
| `spec.delivers[].outputs[].name` | string | yes | | | The name that other bindings read. |
| `spec.delivers[].outputs[].value` | string | one of | | | A fixed value. |
| `spec.delivers[].outputs[].inputRef` | string | one of | | | An input of the add-on that does not go to Git. |
| `spec.delivers[].outputs[].fromStep.{stepRef,outputRef}` | string | one of | | | An output of an earlier step. |
