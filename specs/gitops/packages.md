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

`addon.yaml` has no loops, no conditions and no template language. A step
that takes a list is a Helm chart, because kustomize cannot loop. The
`addon.yaml` of the default add-on `metallb`:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Addon
metadata: {name: metallb}
spec:
  version: 0.1.0
  target: {kind: OpenShiftCluster}
  inputs:
    values:
      - {name: catalogSource, type: string}
      - {name: channel, type: string}
      - {name: startingCSV, type: string}
      - {name: poolName, type: string}
      - {name: addresses, type: addressRanges}
      - {name: autoAssign, type: boolean, required: false}
  flow:
    - name: operator
      k8s: {path: k8s/operator, values: [catalogSource, channel, startingCSV]}
      approve:
        - namespace: metallb-system
          subscription: metallb-operator-sub
          expect: {catalogSource: catalogSource, channel: channel, startingCSV: startingCSV}
      ready:
        - condition: {apiVersion: apiextensions.k8s.io/v1, kind: CustomResourceDefinition, name: metallbs.metallb.io, type: Established, status: "True"}
    - name: instance
      k8s: {path: k8s/instance}
      ready:
        - condition: {apiVersion: metallb.io/v1beta1, kind: MetalLB, namespace: metallb-system, name: metallb, type: Available, status: "True"}
    - name: pool
      k8s: {path: k8s/pool, values: [poolName, addresses, autoAssign]}
  delivers:
    - capability: loadBalancer
      ready:
        - condition: {apiVersion: metallb.io/v1beta1, kind: MetalLB, namespace: metallb-system, name: metallb, type: Available, status: "True"}
```

Adding a package to the catalog and binding it is the trust decision. A
playbook runs with Bootwright's rights on the controller, and as root on the
machines of its `hosts` entries. Templates can create anything that the
engine may create ([trust](../trust/trust.md)).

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
| A Kubernetes resource of a step folder | None of its own. It is content of an owned cluster ([safety](../lifecycle/safety.md)). | The step is created again, as [engine](engine.md) and the plan decide; after the hand-off the engine applies it again. |
| A placed Secret | The owner mark ([secrets](../trust/secrets.md)). | Bootwright places it again. |
| A thing that a playbook creates outside the cluster, for example the Ceph users of `fdf-external-ceph` | The mark that the playbook sets from `bw.addonRun.id`. The `undo` playbook removes only things with that mark. | The package decides. Bootwright sees only the record of the step. |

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
  - a playbook or an `undo` file is missing, or a playbook uses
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

- **PACKAGES-8** Bootwright MUST record a `k8s` step `done` only when its
  content is applied at the commit that holds its folder, or, for a step that
  the engine applies, at a commit that descends from it, and every `ready`
  check holds.

The `sync` block gives the first settings of the step's Application file, and
a step with `applyBy: bootwright` never reaches Git ([engine](engine.md)). A
`k8s` step has no `undo` of its own: [destroy](../lifecycle/destroy.md)
removes its Application. A `placeSecrets` step observes each Secret, its
owner mark and its version; its `undo` deletes the Secret.

### Checks and approve

| Check | Fields | Holds when |
| --- | --- | --- |
| `condition` | `apiVersion`, `kind`, `namespace` (optional), `name`, `type`, `status`, `reason` (optional) | The resource has the condition `type` with that `status`, and with that `reason` when one is given. |
| `field` | `apiVersion`, `kind`, `namespace` (optional), `name`, `path`, and `values[]` or `valueFrom` | The field at `path` equals one of `values`, or the value named by `valueFrom` in this step folder as Git holds it now. |
| `exists` | `apiVersion`, `kind`, `namespace` (optional), `name` | The resource exists. |

In place of `name`, a check may give `selector.matchLabels`. It then covers
every resource of the kind with those labels: a `ready` check holds when at
least one exists and each one passes, a `failed` check when any one passes.
A `path` names fields with dots and one entry of a list with `[n]`:
`status.history[0].version`. `valueFrom` names a first value of the step for
that cluster: a key of the ConfigMap `inputs` in a kustomize folder, a member
of the chart's values in a Helm folder ([git](git.md)).

`approve` names a Subscription by `namespace` and `subscription`, also one
that an OLM operator creates. `expect` maps fields to value inputs of the
same step: `startingCSV` (the CSV that the install plan installs), exactly
one of `catalogSource` (the `source` of the Subscription) and `catalogImage`
(the image of that catalog source), and optionally `channel`.

- **PACKAGES-9** Bootwright MUST read every `ready`, `failed` and `approve`
  check from the live API of the target cluster, and MUST NOT read the health
  that the engine reports.
- **PACKAGES-10** When a `failed` check has held for its `for` duration,
  Bootwright MUST record the step `failed` (`apply.step-failed`) without
  waiting for the timeout.
- **PACKAGES-11** When the first install plan of a named Subscription matches
  every `expect` value of the step folder in Git (for `applyBy: bootwright`:
  of the binding), Bootwright MUST approve it and MUST NOT approve a later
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
| `bw.inputs.<name>` | Each value input that the step lists. |
| `bw.objects.<input>.<fact>` | The facts of each object input that the step lists under `objects` or names in `hosts`. |
| `bw.secrets.<input>.<part>` | The path of a private file per part of each listed Secret input. |
| `bw.outputs` | The path of a private folder. A file `<output>` written there is that output. |

The facts of a target or of a bound object:

| Kind | Facts |
| --- | --- |
| `OpenShiftCluster` | `name`, `appsDomain`, `apiUrl`, `releaseChannel`, `releaseVersion` (from the input file) |
| `CephCluster` | `name`, `fsid`, `packagesRepository` (the declared `spec.packages.repository`, or empty), `adminConfig`, `adminKeyring` (the last two as paths of private files on the controller) |
| `CephPool` | `name`, `nativeName`, `cluster` |
| `CephFilesystem` | `name`, `cluster` |
| `Machine` | `name`, `address` (where Bootwright reaches it) |
| `Fleet` | `name` |

- **PACKAGES-13** Bootwright MUST give values to a playbook only as data that
  Ansible never templates.
- **PACKAGES-14** Bootwright MUST give each Secret part and each produced
  value to a playbook as a file that only Bootwright's user can read, and
  that exists only while the step works.
- **PACKAGES-15** Bootwright MUST build the inventory of a playbook only from
  its `hosts` entries: one group per entry, reached with the login of
  [access](../trust/access.md) and `sudo`.
- **PACKAGES-16** Bootwright MUST run a play for `localhost` on the
  controller, as Bootwright's user and without `sudo`.
- **PACKAGES-17** Where a `hosts` entry has `cephadmLabel`, Bootwright MUST
  put into its group only the Ceph hosts with that label, in name order, and
  at most `count` of them.
- **PACKAGES-18** When Bootwright observes a playbook step whose last attempt
  is `unknown` and whose process has ended, Bootwright MUST answer `partial`.
- **PACKAGES-19** If a playbook ends without a file for each declared output,
  Bootwright MUST record the step `failed` (`apply.step-failed`).
- **PACKAGES-20** Bootwright MUST keep a secret output only in the keyring, as
  the produced value `<binding>.<output>` of the target ([secrets](../trust/secrets.md)).

A playbook has no read-only view of its effects, so it must be safe to run
again with the same inputs and must wait for the vendor work that it starts.

### Undo and placed Secrets

- **PACKAGES-21** Bootwright MUST run an `undo` playbook only during
  `destroy`, with the `bw` that the step's record gives.
- **PACKAGES-22** Bootwright MUST list each `undo` playbook as a `data-loss`
  effect ([safety](../lifecycle/safety.md)).
- **PACKAGES-23** For each `placeSecrets` entry, Bootwright MUST create the
  Kubernetes Secret `namespace`/`name` with one key per part, named like the
  part (a step output is one part, named after the output), or named `key`
  where the entry sets it.
- **PACKAGES-24** Bootwright MUST list each Secret that a `placeSecrets` step
  places where it was not before as a `trust` effect
  ([safety](../lifecycle/safety.md)).

A placed Secret gets the Kubernetes type that [secrets](../trust/secrets.md)
gives for its Secret type; a secret output of a step is placed as `Opaque`.
An `undo` playbook takes back everything that carries the mark of its add-on
run, also what that add-on run made for earlier input values.

### Capabilities and outputs

- **PACKAGES-25** Bootwright MUST start an add-on run only after each
  capability of `requires` is delivered on the same target, or, with
  `onInput`, on the object bound to that input.
- **PACKAGES-26** Bootwright MUST count a capability as delivered on a target
  only when the flow of the add-on run is done and every `ready` check of
  that capability holds.
- **PACKAGES-27** Bootwright MUST give to the `inputs.from` of another binding
  only the outputs that `delivers[].outputs` declares.
- **PACKAGES-28** Where `repeatable: true`, Bootwright MUST make the binding's
  name part of the identity of each add-on run.

A value output fills a value input. An output that names a Secret input, or a
secret output of a step, fills only a Secret input whose type matches.
Bootwright itself reads `gitServer` ([git](git.md)) and `gitOpsEngine`
([engine](engine.md)); the output `namespace` of `gitOpsEngine` is the engine's namespace.
A `gitServer` add-on must let its write credentials push and force-push the
branch of every repository (`git repo publish --force`). Its two credentials
are Secrets of type `usernamePassword` or `token`; Bootwright and the engine
send a token as the password of HTTPS basic authentication, with the user
name `git`. A `gitOpsEngine` add-on must bring a changed trust bundle to the
running engine when its flow runs again.

### Identity and the catalog

- **PACKAGES-29** Bootwright MUST key a package in the catalog by its name and
  version, and MUST take the SHA-256 recorded at `catalog addon add` as its
  identity; other bytes at use give only a note ([trust](../trust/trust.md)).
  Rests on DEC-91.
- **PACKAGES-30** When `catalog addon add --from-dir` packs a folder,
  Bootwright MUST give the same bytes for the same file names, contents and
  modes, on any controller.
- **PACKAGES-31** If a binding names a name and version that the catalog does
  not hold, Bootwright MUST refuse the command with `packages.not-in-catalog`.
- **PACKAGES-32** If a binding or a `metadata.yaml` of any context on the
  controller names a name and version, Bootwright MUST refuse
  `catalog addon delete` of it with `destroy.in-use`.
- **PACKAGES-33** Bootwright MUST show in `catalog addon info`, for each
  input, whether it goes to Git or to Bootwright.
- **PACKAGES-34** When the operator runs `catalog addon export`, Bootwright
  MUST write the files of the package, unchanged, into a missing or empty
  output folder, and MUST NOT write into a folder that holds a file (`cli.usage`).

### The default add-ons

All thirteen have version `0.1.0`.

| Add-on | Target | Requires | Delivers | Steps |
| --- | --- | --- | --- | --- |
| `nmstate` | OpenShiftCluster | | `nmstate` | `operator` (k8s, approve), `instance` (k8s) |
| `secondary-networks` | OpenShiftCluster | `nmstate` | `secondaryNetworks` | `networks` (k8s, Helm: one node network policy per bridge, one cluster user-defined network per network) |
| `fdf-external-ceph` | OpenShiftCluster | | `dataFoundation` (outputs `blockStorageClass`, `fileStorageClass`) | `operator` (k8s, approve), `ceph-details` (ansible on a Ceph admin host: runs the export script that the OLM operator ships, without a checksum, and adds the mark from `bw.addonRun.id` on each Ceph user it creates, a stop on a rotated key, a completeness check and the two storage-class parameters; its `undo` removes only marked users), `details-secret` (placeSecrets), `ceph-connection` (k8s, Helm: the optional input `multiCloudGateway` turns the Multicloud Object Gateway off) |
| `openshift-virtualization` | OpenShiftCluster | | `virtualization` | `operator` (k8s, approve), `instance` (k8s) |
| `metallb` | OpenShiftCluster | | `loadBalancer` | `operator` (k8s, approve), `instance` (k8s), `pool` (k8s, Helm) |
| `cert-manager` | OpenShiftCluster | | `certManager` | `operator` (k8s, approve) |
| `gitlab` | OpenShiftCluster | `certManager`, `dataFoundation` | `gitServer` (outputs `url`, `writeCredentials`, `readCredentials`, `trustBundle`) | `operator` (k8s, approve), `secrets` (placeSecrets: root password, TLS certificate), `instance` (k8s), `tokens` (ansible: registers the two declared tokens and their expiry date) |
| `openshift-gitops` | OpenShiftCluster | | `gitOpsEngine` (output `namespace`: `openshift-gitops`) | `operator` (k8s, approve), `instance` (k8s); both `applyBy: bootwright` |
| `acm` | OpenShiftCluster | | `fleetHub` | `operator` (k8s, approve), `hub` (k8s, Helm, approve: the `multicluster-engine` Subscription that the ACM operator creates) |
| `openshift-release` | OpenShiftCluster | | | `release` (k8s, `selfHeal: false`, server-side apply; `ready`: the newest update history entry is `Completed` at the folder's version; `failed`: `ReleaseAccepted=False`) |
| `git-content` | OpenShiftCluster, repeatable | | | `content` (k8s, `source: repository`) |
| `tuned-profile` | Machine | | `tunedProfile` | `profile` (ansible) |
| `ceph-upgrade` | CephCluster, repeatable | | | `upgrade` (ansible, no `undo`; inputs `image`, `packagesVersion`; the packages come from the cluster's `packagesRepository`) |

- **PACKAGES-35** Bootwright MUST ship the default add-ons of the table inside
  its build, in the package format of this file.
- **PACKAGES-36** When the content of a default add-on changes, Bootwright
  MUST ship it under a new version.
- **PACKAGES-37** Bootwright MUST deliver the secondary networks of an
  OpenShift cluster only through the `secondary-networks` add-on.
  Rests on DEC-74.

## Scenarios

### PACKAGES-S1 A binding names a version that the catalog lacks

Proves: PACKAGES-31.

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

Proves: PACKAGES-18.

- Given the operator interrupted `bootwright apply` while the `ceph-details`
  step of `data-foundation` on `hub-east` worked
- When the operator runs `bootwright apply` again, with the same binding
- Then Bootwright answers `partial` for that step and runs the playbook again

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `packages.not-in-catalog` | refused | PACKAGES-31 | Run `bootwright catalog addon add --from-file <file>`, or name a version that `bootwright catalog addon list` shows. |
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
| `spec.flow[].ansible.undo` | string | no | | | The playbook that takes the step back. |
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
