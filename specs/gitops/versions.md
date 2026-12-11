# Versions

This file governs the versions of what Bootwright builds once the first
install is done. It covers the version of an OpenShift cluster in Git, how a
lost cluster gets back to that version, OLM operators, and upgrades as hops.
It also states the error that `apply` gives when the rebuild way is missing.

- **Area:** `versions` (rules `VERSIONS-n`, codes `versions.*`)
- **Owns:** the `openshift-release` add-on and the release folder, the
  rebuild way (`--release-rebuild replay|direct`) and its error, replay and
  direct, a cluster without an update service, the versions of OLM operators
  and their catalogs, hops, Ceph upgrades
- **Related:** [openshift](../base/openshift.md), [ceph](../base/ceph.md),
  [os](../base/os.md), [packages](packages.md), [bindings](bindings.md),
  [git](git.md), [engine](engine.md), [compatibility](compatibility.md),
  [apply](../lifecycle/apply.md), [decisions](../decisions.md)

## Scope

- The install of an OpenShift cluster, its installer and its fields:
  [openshift](../base/openshift.md). The client tools of each version:
  [controller](../base/controller.md).
- The install image and host packages of a Ceph cluster: [ceph](../base/ceph.md).
- The update mode of an operating-system install, and the update of an
  installed system: [os](../base/os.md).
- The checks, `approve`, `repeatable` and the `sync` block of a step:
  [packages](packages.md). `afterRefs` and the change class of binding
  values: [bindings](bindings.md).
- Whether every version of a replay path is in Git and in the declared
  source, and the block of a release folder that sets `force`:
  [compatibility](compatibility.md).
- Filling a managed mirror with the releases that Git names:
  [services](../base/services.md).
- Removing a hop's add-on run: [destroy](../lifecycle/destroy.md).
- What `--yes` accepts: [safety](../lifecycle/safety.md).

## Model

Git declares the versions of a cluster. Bootwright writes the first values,
then reads Git. A person changes a version in Git, and the vendor's own
updater does the upgrade.

| Thing | Where the version lives | How it changes | How a rebuild gets it back |
| --- | --- | --- | --- |
| OpenShift cluster with `openshift-release` | The release folder in Git | A person changes it in Git; the cluster version operator upgrades. | `replay` or `direct`, chosen by the operator. |
| OpenShift cluster without `openshift-release` | `spec.release.version` of the input file | Bootwright never changes it after the install. | The input version. No flag. |
| OLM operator | `startingCSV` of its Subscription in Git | The approval of a later install plan, with Git's `startingCSV` moved in the same change. | Directly at Git's `startingCSV`. |
| Ceph cluster | The input image and its hop bindings | A new hop binding. | The input image, then every hop again. |
| RHEL Machine | Its install and its hop bindings | A new hop binding. | The install, then every hop again. |

The **release folder** of a cluster is the step folder of the `release` step
of `openshift-release` for that cluster, with the add-on's common templates.
One binding turns the add-on on and names the layer `cluster-base`:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: cluster-release
spec:
  addon:
    name: openshift-release
    version: 0.1.0
  targets:
    kind: OpenShiftCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values: [workload, hub]
  gitOps:
    repositoryRef: cluster-base
```

The add-on has no inputs. Its first values are the target facts
`releaseChannel` and `releaseVersion`. For `ocp-east` the folder
`cluster-base/openshift-release/clusters/ocp-east/release/` first holds the
channel `stable-4.22` and the version `4.22.22`. The step sets
`spec.channel` and `spec.desiredUpdate.version` of the cluster's
`ClusterVersion` object. Its Application file syncs with `selfHeal: false`
and server-side apply, so Git holds only these fields. `selfHeal: false` only
keeps the engine from reverting a change by itself: the next commit to the
repository syncs the folder again and sets Git's version. So a person changes
the version only in Git, never with `oc adm upgrade` on the cluster. The
template marks the object with Argo CD's sync option `Delete=false`, so the
removal of the add-on run leaves the cluster's `ClusterVersion` in place
([destroy](../lifecycle/destroy.md)).

A cluster that cannot reach an update service needs more than a version: the
vendor's updater then wants the release image and the release signatures
that the vendor's mirror tool writes. A person adds both to the release
folder, in the commit that changes the version. An upgrade that the vendor
gates on an administrator acknowledgement needs the `admin-acks` entry in
the release folder, in the commit that changes the version; a replay then
applies it with that version. Each object that a person adds to the release
folder carries the sync option `Delete=false`, like the `ClusterVersion`.

The **rebuild way** says how a cluster that is installed again reaches the
version that Git names. `replay` installs the input version, then applies
each later version that Git named, in order. `direct` installs the version
that Git names now. The two ways give different clusters, so only the
operator chooses, with a flag. There is no default and no input field.

A **hop** is one upgrade from one version to the next, declared by one
binding of a `repeatable` add-on. Hops of one object are ordered with
`afterRefs`. On a Ceph cluster or a Machine, every add-on run of a
`repeatable` add-on counts as a hop.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install a cluster at a version | The OpenShift agent-based installer of that version ([openshift](../base/openshift.md)). |
| Upgrade an OpenShift cluster | The `ClusterVersion` object `version`: `spec.channel` and `spec.desiredUpdate`. The cluster version operator does the upgrade. |
| See the progress of an upgrade | `ClusterVersion` `status.history` and the condition `ReleaseAccepted`. |
| Upgrade without an update service | `spec.desiredUpdate.image` and the release signature ConfigMaps that the vendor's mirror tool (`oc-mirror`) writes. |
| Install an OLM operator at a version | A `Subscription` with `startingCSV` and `installPlanApproval: Manual`. |
| Approve the first install of an OLM operator | `InstallPlan` `spec.approved: true`. |
| Upgrade a Ceph cluster | The vendor's cephadm preflight playbook moves `cephadm` and `ceph-common` on each host; then `ceph orch upgrade start --image <image>` and `ceph orch upgrade status`. |

## Rules

### The version of an OpenShift cluster in Git

- **VERSIONS-1** Where a binding of `openshift-release` selects a cluster,
  Bootwright MUST write the cluster's `spec.release.channel` and
  `spec.release.version` as the first values of its release folder.
- **VERSIONS-2** When `spec.release.version` of a running cluster differs
  from the version in its release folder, Bootwright MUST report a note
  (`versions.input-differs-from-git`) and MUST NOT change the cluster.
  Rests on DEC-71.
- **VERSIONS-3** Bootwright MUST NOT write a release image or release
  signatures to a release folder, nor ask the operator for them.
  Rests on DEC-90.

The `release` step of `openshift-release` has a `ready` check that the
newest update history entry is `Completed` at the folder's version, and a
`failed` check on `ReleaseAccepted=False`; the step then fails with
`apply.step-failed` and the updater's message ([packages](packages.md)). A
release folder that sets `force` fails the compatibility check
([compatibility](compatibility.md)). After the first write,
`spec.release.version` of the input file is the version of an install only.

### The rebuild way

- **VERSIONS-4** Bootwright MUST take the rebuild way only from the flag
  `--release-rebuild replay|direct` of `apply`, never from a default or an
  input file.
- **VERSIONS-5** If an operation installs a cluster that has no recorded way,
  whose release folder at the pinned commit names another version than
  `spec.release.version`, and the command has no `--release-rebuild`,
  Bootwright MUST refuse the whole command before any change
  (`versions.rebuild-way-required`).
  Rests on DEC-71.
- **VERSIONS-6** Bootwright MUST name in `versions.rebuild-way-required` the
  cluster, the version of the input file, the version in Git, that nothing
  changed, and the same command with each of the two flag values. For each
  value it MUST say what it installs: `replay` the input version and then
  each later version that Git named, `direct` the version in Git.
- **VERSIONS-7** When an operation installs a cluster whose release folder
  does not exist or names the input version, Bootwright MUST install the
  input version and MUST NOT require `--release-rebuild`.
  Rests on DEC-71.
- **VERSIONS-8** When the command has `--release-rebuild`, Bootwright MUST
  use that way for every cluster that the operation installs, and only for
  those.
- **VERSIONS-9** If an operation installs no cluster, Bootwright MUST ignore
  `--release-rebuild` and report `versions.rebuild-way-unused`.
- **VERSIONS-10** Bootwright MUST record the chosen way with the install of
  the cluster.
- **VERSIONS-11** While the install of a cluster is not complete, Bootwright
  MUST continue it with the recorded way, also when the command has no flag.
- **VERSIONS-12** If the command names the other way while the install of a
  cluster is not complete, Bootwright MUST refuse the whole command before
  any change (`versions.rebuild-way-conflict`).

A scope narrows the flag to the clusters that the scoped operation installs.

### Replay

- **VERSIONS-13** Where the way is `replay`, Bootwright MUST first install
  the version of the input file.
- **VERSIONS-14** Bootwright MUST take the path of a replay from the history
  of the release folder up to the pinned commit, along first parents only,
  starting after the first commit that names the installed version.
- **VERSIONS-15** Bootwright MUST apply each version of the path once, in the
  order of the history.
- **VERSIONS-16** If a commit of the path names a version earlier than the
  last version that the replay applied, Bootwright MUST NOT apply it.
- **VERSIONS-17** Bootwright MUST apply each version with the release folder
  as it was in the last commit before the history named the next version.
- **VERSIONS-18** Bootwright MUST apply the release folder of a replay
  itself, to the cluster's API, before the engine and every add-on run of
  that cluster.
- **VERSIONS-19** Bootwright MUST apply the next version of a replay only
  after the cluster's update history shows the current one as `Completed`.
- **VERSIONS-20** If the cluster's updater does not accept a version of the
  path, Bootwright MUST record the replay as `failed`
  (`versions.release-not-accepted`).

A replay reads the release folder from the copy at the pinned commit, so it
needs no answer from the Git server. It reads only ancestors of the pinned
commit, along first parents. This is the history of the pinned input, not a
rebuild from an older commit ([compatibility](compatibility.md)). Each
version is applied with what the folder held at that time, so the image and
the signatures of a cluster without an update service are replayed too.
When no commit names the installed version, or a release of the path is not
in the declared source, the compatibility check fails and the install does
not start. After the last version, the engine and the add-on runs follow,
and then the `release` step through its Application.

A replay is not a full repeat. OLM operators are not upgraded along the way,
and a version that Git named but the cluster never reached is applied too.

### Direct

- **VERSIONS-21** Where the way is `direct`, Bootwright MUST install the
  version that the release folder names at the pinned commit.

A direct install needs the installer of that version
([controller](../base/controller.md)).

### OLM operators

Bootwright approves only the first install plan, and only when it matches
the values in Git ([packages](packages.md)).

- **VERSIONS-22** When a cluster is built again, Bootwright MUST let each OLM
  operator start at the `startingCSV` that Git names and MUST NOT approve an
  install plan of an earlier version.
- **VERSIONS-23** Bootwright MUST NOT write a catalog source of a cluster to
  Git, other than one that an add-on's own step folder holds.
  Rests on DEC-89.
- **VERSIONS-24** When `diff --observe` reads a cluster, Bootwright MUST
  report the cluster and each OLM operator whose installed version differs
  from the version in Git (`versions.running-differs-from-git`).

`git repo check` reports the same differences with the same note
([compatibility](compatibility.md)). An upgrade of an OLM operator is the
approval of a later install plan, by a person or by content in Git. Git's
`startingCSV` must move in the same change; otherwise a rebuild installs the
older version. An operator that approves the install plans of its own
namespace, such as `odf-operator`, moves within its channel without a person;
the README of its add-on says so. Each add-on's Subscription names its
catalog source, its channel and its version. An add-on that needs a fixed catalog, for example
`fdf-external-ceph` with `icr.io/cpopen/isf-data-foundation-catalog`, keeps
the catalog image in its own folder.

### Hops

- **VERSIONS-25** Bootwright MUST change the version of a running Ceph
  cluster only through a hop: a binding of the `repeatable` add-on
  `ceph-upgrade`.
- **VERSIONS-26** When the Ceph cluster already runs the image of a hop, the
  `ceph-upgrade` add-on MUST end the hop as done without starting
  `ceph orch upgrade`.
- **VERSIONS-27** When an object with hops is built again, Bootwright MUST
  run every hop of that object again, in `afterRefs` order, after its
  install.
- **VERSIONS-28** Bootwright MUST start a step that needs a Ceph cluster or a
  Machine with hops only after every hop of that object is done, unless the
  step belongs to an add-on run on that object.

The inputs of a `ceph-upgrade` hop are `image`, an image reference (a tag or
a digest), and `packagesVersion`, the version of the `cephadm` and
`ceph-common` packages of that release. The add-on first moves the packages
of every Ceph host to `packagesVersion` with the vendor's preflight
playbook, from the repository that the cluster declares
([ceph](../base/ceph.md)), then drives `ceph orch upgrade`. A Ceph cluster has no direct way
and no `undo`: cephadm does not go back to an older release, so a hop to an
older image fails. Only the playbook reads these inputs, so a changed input
makes the hop act again at the next `apply` ([bindings](bindings.md)). An
installed RHEL Machine changes packages only through a hop of a Machine
add-on ([os](../base/os.md)); no default add-on is one.

To shorten the path of a Ceph cluster, the operator raises `spec.image` and
`spec.packages.version` of the `CephCluster`, removes the hop bindings that
are no longer needed, and sets `afterRefs` of the next hop. Then
`destroy --undeclared --kind AddonBinding --name <hop>` drops the records of
each removed hop; a hop has no `undo`, so nothing on the cluster changes.
The new values are used at the next install of the cluster
([ceph](../base/ceph.md)).

## Scenarios

### VERSIONS-S1 An upgrade through Git

Proves: VERSIONS-1, VERSIONS-2.

- Given `ocp-east` installed at `4.22.22`, and the first `apply` wrote
  `stable-4.22` and `4.22.22` to its release folder in `cluster-base`
- When a person sets the version `4.22.25` in that folder and merges
- Then the engine applies `ClusterVersion`, the cluster version operator
  upgrades `ocp-east`, and the `release` step is done at `4.22.25`
- And the next `apply` reports `versions.input-differs-from-git`, needs no
  flag and changes nothing on `ocp-east`

### VERSIONS-S2 A rebuild without a way

Proves: VERSIONS-5, VERSIONS-6.

- Given `ocp-east` is lost, its input file names `4.22.22`, and its release
  folder names `4.22.27`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `versions.rebuild-way-required` and exit code 3
- And the message names `ocp-east`, `4.22.22` and `4.22.27`, says that
  nothing changed, and says what each way installs
- And no step acted, on `ocp-east` or on any other object

```yaml
code: versions.rebuild-way-required
class: refused
message: OpenShiftCluster ocp-east is installed again at 4.22.22 while Git names 4.22.27, so nothing changed.
object: {kind: OpenShiftCluster, name: ocp-east}
details:
  inputVersion: 4.22.22
  gitVersion: 4.22.27
  repository: cluster-base
  replay: installs 4.22.22, then each later version that Git named
  direct: installs 4.22.27
next:
  - bootwright apply --release-rebuild replay
  - bootwright apply --release-rebuild direct
```

### VERSIONS-S3 A replay

Proves: VERSIONS-13, VERSIONS-15, VERSIONS-18, VERSIONS-19.

- Given the history of the release folder of `ocp-east` names `4.22.22`,
  `4.22.25` and `4.22.27`, in that order
- When the operator runs `bootwright apply --release-rebuild replay`
- Then Bootwright installs `4.22.22`, applies `4.22.25`, waits until it is
  `Completed`, then applies `4.22.27` and waits again
- And only then the engine and the add-on runs of `ocp-east` start

### VERSIONS-S4 A direct rebuild

Proves: VERSIONS-21, VERSIONS-22.

- Given the same lost `ocp-east`
- When the operator runs `bootwright apply --release-rebuild direct`
- Then Bootwright installs `4.22.27` with the installer of that version
- And each OLM operator starts at the `startingCSV` that Git names

### VERSIONS-S5 A replay that fails, then continues

Proves: VERSIONS-11, VERSIONS-12, VERSIONS-20.

- Given a replay of `ocp-east` where the updater does not accept `4.22.25`
- Then Bootwright records `versions.release-not-accepted` with the updater's
  message, the engine and the add-on runs of `ocp-east` do not start, and
  other objects continue
- When the operator runs `bootwright apply --release-rebuild direct`
- Then Bootwright refuses with `versions.rebuild-way-conflict` before any
  change
- When the operator repairs the cause and runs `bootwright apply` without
  the flag
- Then the replay continues with `4.22.25`

### VERSIONS-S6 The flag on an operation without an install

Proves: VERSIONS-9.

- Given every cluster is running
- When the operator runs `bootwright apply --release-rebuild replay`
- Then Bootwright reports `versions.rebuild-way-unused` and applies as
  without the flag

### VERSIONS-S7 A rebuilt cluster meets an install plan of an earlier version

Proves: VERSIONS-22.

- Given `ocp-west` is built again and Git's `startingCSV` of
  `data-foundation` on `ocp-west` is `odf-operator.v4.22.8`
- When the first install plan of its Subscription installs an earlier
  version
- Then Bootwright does not approve it and blocks that add-on run with
  `packages.approve-mismatch`
- And the add-on runs on the other clusters continue

### VERSIONS-S8 A Ceph rebuild runs its hops again

Proves: VERSIONS-25, VERSIONS-27, VERSIONS-28.

- Given `ceph-stretch` was installed with image `v9.9.1-27200` and upgraded
  by the hop `ceph-upgrade-01`
- When `ceph-stretch` is lost and the operator runs `bootwright apply`
- Then Bootwright installs `v9.9.1-27200`, then runs `ceph-upgrade-01` again
- And the pools of `ceph-stretch` and the `data-foundation` add-on runs start
  only after the hop is done
- And no `--release-rebuild` is needed

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `versions.rebuild-way-required` | refused | VERSIONS-5 | Run the same command with `--release-rebuild replay` or `--release-rebuild direct`. |
| `versions.rebuild-way-conflict` | refused | VERSIONS-12 | Run the command without the flag, or with the recorded way. To change the way, destroy the cluster and apply again. |
| `versions.rebuild-way-unused` | note | VERSIONS-9 | Nothing. The flag had no effect. |
| `versions.input-differs-from-git` | note | VERSIONS-2 | Nothing. To upgrade, change the version in Git. The input version is used at the next install. |
| `versions.release-not-accepted` | failed | VERSIONS-20 | Read the updater's message. Repair the cause that it names, or destroy the cluster and apply with `--release-rebuild direct`. Run `bootwright apply` again. |
| `versions.running-differs-from-git` | note | VERSIONS-24, and `git repo check` | Approve the waiting install plan, or change the version in Git. |
