# Releases and upgrades

The delivery owner determines the upgrade target. A request records intent.
Native completion evidence proves the release a cluster reached.

- **Area:** `versions` (rules `VERSIONS-n`, codes `versions.*`)
- **Owns:** release selection, `ReleasePath`, operator versions and upgrade hops
- **Related:** [OpenShift](../base/openshift.md), [Ceph](../base/ceph.md),
  [bindings](bindings.md), [compatibility](compatibility.md),
  [apply](../lifecycle/apply.md), [trust](../trust/trust.md)

## Sources of intent

| Target | Installation | Change after installation |
| --- | --- | --- |
| OpenShift without `openshift-release` | `OpenShiftCluster.spec.release` | Bootwright leaves the running release alone. |
| OpenShift with `openshift-release` | Input release unless the operator chooses `direct` | A reviewed change to the release folder requests an update through the Cluster Version Operator. |
| Git-managed OLM operator | Subscription and catalog in the selected tree | An authorized person or policy approves a matching InstallPlan. |
| Ceph | `CephCluster.spec.release`, followed by declared hops | One `ceph-upgrade` binding per transition. |
| Installed RHEL machine | [OS contract](../base/os.md) | One binding per maintenance window. [rhel-update](../../addons/rhel-update/README.md) supports Satellite on RHEL 9. |

## Rules

### OpenShift target and operator choice

- **VERSIONS-1** For a cluster selected by `openshift-release`, Bootwright
  MUST seed the release folder from `spec.release.channel` and
  `spec.release.version` once. After that it MUST read the rendered
  `ClusterVersion/version` at the selected Git commit. A missing recorded
  folder fails [compatibility](compatibility.md).
- **VERSIONS-2** On every `apply`, including a preview, Bootwright MUST compare
  each selected cluster's input version with the Git target. A mismatched new installation
  without an explicit route MUST stop before effects (`versions.rebuild-way-required`).
  A resumed operation retains its explicit choice for the same inputs.
- **VERSIONS-3** The refusal MUST identify each affected cluster, repository,
  input and Git versions, explain both options, and show the original command
  with each alternative flag. In [document output](../cli/output.md), put
  the two commands in `details.alternatives` and a read-only inspection
  command in `next`. No input field, approval or default supplies a choice.
- **VERSIONS-4** `--release-rebuild replay|direct` MUST apply only to
  mismatched installs in scope. For mixed routes use a comma-separated
  list of `cluster=direct` or `cluster=replay` pairs. On a running cluster
  the comparison MUST NOT trigger installation or an upgrade. Report `versions.input-differs-from-git` for that cluster.
  If no version differs, report `versions.rebuild-way-unused` for a supplied flag.
- **VERSIONS-5** When seeding a new folder or installing with matching versions,
  Bootwright MUST use the input release. For an existing Git target,
  `direct` MUST use the installer and media for that target. Missing
  material blocks the installation.
- **VERSIONS-6** Bootwright MUST record the choice, commits, target and
  resolved artifacts before acting. A conflicting choice on resume MUST
  fail with `versions.rebuild-way-conflict`. Replanning cannot change the
  method of an installation already in progress.

For example, `--release-rebuild east=direct,west=replay` chooses a
different method for each new installation. Name each mismatch once.
A single `direct` or `replay` applies to every new mismatch in scope.

### Replay

`replay.yaml` is a sibling of the cluster's `release/` folder, outside the
Application's source path. The operator supplies it in Git. Changes to the
route do not request an upgrade. For example, if `ocp-east` has advanced
from 4.22.22 to 4.22.27, a tested route could look as follows. These sample
numbers make no claim about the vendor's current recommendations.

```yaml
# not in the example
apiVersion: bootwright.io/v1alpha1
kind: ReleasePath
metadata:
  name: ocp-east

spec:
  steps:
    - from: 4.22.22
      to: 4.22.25
      channel: stable-4.22

    - from: 4.22.25
      to: 4.22.27
      channel: stable-4.22
```

- **VERSIONS-7** For `replay` Bootwright MUST require one explicit route at
  `openshift-release/clusters/<cluster>/replay.yaml` in the selected tree.
  It MUST NOT infer transitions from commits, tags or previous approvals.
  Direct installation needs no route.
- **VERSIONS-8** Before installation, Bootwright MUST check that the route
  starts at the input version, connects consecutive steps, advances strictly
  by numeric release, visits each release once and ends at the Git version
  and channel. Each target image must match its declared release. The
  final image must match the release folder when that folder names one.
- **VERSIONS-9** The [compatibility check](compatibility.md) MUST verify
  available installers, payloads, signatures and evidence of a supported
  path before installation. A missing prerequisite, invalid route or
  withdrawn edge blocks replay. The report MUST identify the failing
  transition and MUST NOT select another method.
- **VERSIONS-10** Bootwright MUST install the input release, then request
  each transition through the cluster's updater before installing the
  engine and other add-ons. It MUST set only the declared channel and
  desired update for the current step. Arbitrary historical manifests
  MUST NOT run.
- **VERSIONS-11** Before each transition Bootwright MUST verify the native
  cluster identity, completed source release, upgrade readiness and current
  vendor recommendation for that cluster. An unresolved risk, missing
  approval or unavailable recommendation MUST stop the transition.
  Disconnected installations require equivalent verified vendor evidence
  for the selected release. Bootwright MUST NOT force an update or grant
  administrator acknowledgements on the operator's behalf.
- **VERSIONS-12** For a disconnected upgrade the operator MUST supply
  the vendor image reference by digest and signature material in Git. Intermediate signatures
  live under `signatures/<to>/` beside `replay.yaml`. Bootwright MUST
  accept only the vendor signature ConfigMaps there and let the native
  updater verify them. Final signatures accompany the live release folder.
  Rests on DEC-90.
- **VERSIONS-13** Bootwright MUST record the request before each action and
  advance only when the newest `status.history` entry is `Completed` at
  the expected version and resolved image. The record MUST include the
  native cluster ID, source, target, image identity and result.
- **VERSIONS-14** After interruption, Bootwright MUST observe before acting.
  Skip a verified completed prefix on the same cluster. Wait for a matching
  update in progress. An ambiguous outcome stays `unknown`. A rejected or
  different transition stops the sequence with `versions.release-not-accepted`.
  Hand-off requires a fresh check of the final target.

The release Application uses server-side apply and `selfHeal: false`.
The updater owns its status. Mark retained resources with `Delete=false`.
Keep administrator acknowledgements out of replay inputs. A Git revert
cannot undo an installed upgrade.

### Rebuild evidence

The review guards a new installation whose Git and input versions differ:
the cluster is built from a release that its inputs do not name. With equal
versions the ordinary install path applies (VERSIONS-5).

- **VERSIONS-24** Before a new installation whose Git and input versions
  differ, Bootwright MUST admit
  `/etc/bootwright/releases/<context-id>/<cluster>.<method>.json`, a
  protected evidence file as [safety](../lifecycle/safety.md#protected-evidence-files)
  states, with the fields of the table below
  and at most 15 minutes between `checked` and `expires`, and MUST match it
  to the operation as `Rebuild evidence` states. A missing, expired or
  mismatched file blocks the installation (`compatibility.source-unknown`).

The independent reviewer checks vendor support, payload availability,
signatures, and the installer and client archives before issuing the
review.

| Field | Required value |
| --- | --- |
| `context`, `cluster` | Context ID and target name |
| `blueprint`, `repository`, `commit` | Exact blueprint commit, layer name and layer commit |
| `method` | `direct` or `replay` |
| `checked`, `expires` | UTC timestamps in RFC 3339 format, at most 15 minutes apart, enclosing the time of admission |
| `available`, `signaturesVerified`, `supported` | Each must be true |
| `connected` | True for connected replay. A disconnected request requires VERSIONS-11 and the evidence proposed in VERSIONS-12. Refuse it while DEC-90 is open. |
| `build.version`, `build.image` | Initial release and full payload pullspec pinned by SHA-256 |
| `build.artifacts` | Map of catalog names to SHA-256 hashes without a prefix. Include the initial `openshift-install-<version>` or `openshift-install-fips-<version>` and `openshift-clients-<version>` for every release visited. |
| `build.steps` | For replay, each Git step in order with its resolved `image`. Omit for direct installation. |

An expired review can be renewed for the same build. Later checks of an
admitted review require the same file digest, not an unexpired time. A new
digest, method or route cannot replace an in-progress installation. The controller checks
the live update recommendation before each request. When the response is
lost, it reads the native updater and the recorded request before deciding
whether to wait, record completion or stop for inspection. A running
installation never uses the rebuild flag as upgrade authorization.

### OLM operators

- **VERSIONS-15** On installation, including a rebuild, Bootwright MUST
  check the selected Subscription, catalog, channel and `startingCSV` against
  the first InstallPlan as specified in [packages](packages.md). A different
  version or unexpected dependency blocks approval.
- **VERSIONS-16** For Git-managed operators Bootwright MUST NOT approve
  later InstallPlans, and MUST report the difference between the installed
  CSV and the version that Git names under VERSIONS-18. The engine's own
  [upgrade](engine.md) has a separate owner.

The upgrade owner keeps the desired install version and catalog in Git in
step with the approved upgrade.

- **VERSIONS-17** The Subscription selects its catalog by `source` and
  `sourceNamespace`. An add-on that supplies the CatalogSource MUST pin
  its image by SHA-256 digest in the same [step folder](packages.md#checks-and-approve).
  Bootwright MUST NOT generate a separate cluster catalog inventory.
- **VERSIONS-18** `diff --observe` and a live `git check` MUST compare
  the completed cluster release and each installed CSV to Git, report
  `versions.running-differs-from-git` on disagreement and identify any
  pending approval. A candidate check alone cannot prove installation.
- **VERSIONS-25** Until a transfer to Git, an observation, and the approval
  processing that Bootwright runs, MUST accept an installed CSV other than the
  pinned `startingCSV` only when the Subscription's own replacement chain
  reaches it, and MUST otherwise block with `packages.approve-mismatch`.
  After the transfer Git owns the Subscription, its approval mode, channel
  and `startingCSV`, and OLM may collect old InstallPlans, so the observation
  accepts the installed CSV when it reports `Succeeded` and requires no
  chain. Bootwright MUST prove each link from
  InstallPlans that survive: the plan names the Subscription's UID in its
  owner references, asks for `Manual` approval, is approved, lists the CSV and
  resolved every bundle lookup from the Subscription's `source` and
  `sourceNamespace`, and the lookup whose `identifier` is the CSV names the
  previous CSV as `replaces`. The generation of the plans MUST fall along the
  walk from the installed CSV, the installed CSV MUST report `Succeeded` and
  the replaced CSV it names MUST be the previous CSV, and the walk MUST reach the
  pinned CSV in at most sixteen links. OLM writes `replaces` whether the
  catalog reached the CSV by `replaces`, `skips` or a skip range, and an
  operator that approves its own later plans passes the same proof. The
  observation records each link as `CSV (plan)` in its note and approves
  nothing.

### Ceph and machine upgrades

- **VERSIONS-19** Each Ceph upgrade MUST declare a single transition through
  a `ceph-upgrade` binding. Each of `from` and `to` pairs a relative
  `daemonImage` with its `hostPackageVersion`. Registry routes are separate
  from the release identity and cannot authorize a new transition.
  Bootwright MUST resolve image identities and validate a single ordered
  chain from the install pair through `dependsOn.sameTargetRefs`. The playbook receives
  both images pinned by digest. For each endpoint the verifier supplies
  `daemonImage` for the selected pull and `verifiedImages` for observation.
  Include the recorded canonical image and only declared locations verified
  for that FSID, repository and digest. Blueprint inputs cannot supply this
  evidence. A repeated, unsupported,
  disconnected or ambiguous transition MUST block planning.
- **VERSIONS-20** Before starting an upgrade Bootwright MUST confirm native
  identity, the installed source and any active vendor action. A completed
  prefix is satisfied only when recorded transitions for that identity
  agree with the observed position. A later verified release MUST NOT
  cause an earlier upgrade to run again. A new cluster starts a new chain.
  Verify each completed step against its recorded request, package and
  FSID. Observe the terminal release against the current daemon inventory.
  Retain the verified daemon image digest and package version with the
  cluster when completed bindings are retired. A new installation must
  never inherit a previous generation's completed prefix.
- **VERSIONS-21** The package MUST verify the FSID before package changes,
  use the vendor's preflight procedure on every host and drive the daemon
  update through cephadm. It MUST wait for a matching active upgrade
  without starting a second one, and only when the durable attempt matches
  the FSID, source and target. A paused, foreign or unproved transition
  stops for inspection. Completion requires the target packages and
  daemon image on the intended cluster. Before a hop, compare recorded
  membership and placement with the current vendor inventory. Supply every
  expected host and the full roster of daemons using the Ceph image.
  A missing host, unknown daemon type, stale or incomplete inventory blocks
  the hop until the operator reconciles the discrepancy.
- **VERSIONS-22** Bootwright MUST hold dependent resources until all
  required upgrade hops finish, including Ceph pools and external storage
  consumers. A rebuilt machine or cluster follows its declared chain only
  after a verified installation.
- **VERSIONS-23** Changing a completed hop MUST NOT replay it against a
  running system. To shorten a future rebuild, advance the install pair to
  a verified baseline, retire the obsolete bindings and reconnect the next
  hop. Retiring a hop preserves its evidence and never downgrades the target.

## Scenarios

### VERSIONS-S1 Different input and Git releases

Proves: VERSIONS-1, VERSIONS-2, VERSIONS-3, VERSIONS-4.

Given a new installation with input 4.22.22 and Git 4.22.27, `bootwright apply` exits 3 before
effects. It offers `bootwright apply --release-rebuild direct` and
`bootwright apply --release-rebuild replay`. A running installation requires no choice.

### VERSIONS-S2 A reverted target

Proves: VERSIONS-5, VERSIONS-7, VERSIONS-8, VERSIONS-9.

Given Git history A → B → C → B and a route ending at C, replay refuses
before installing A. Direct checks the installer for B. No action attempts
to downgrade a running C.

### VERSIONS-S3 Interrupted replay

Proves: VERSIONS-6, VERSIONS-10, VERSIONS-11, VERSIONS-13, VERSIONS-14.

After a crash during A → B, a matching update is observed to completion.
The next transition B → C has been withdrawn. The operation stops at B
and reports the reason. It neither starts the engine nor switches to direct.

### VERSIONS-S4 A manual operator upgrade

Proves: VERSIONS-15, VERSIONS-16, VERSIONS-18.

A change to `startingCSV` leaves an InstallPlan pending. The live comparison
reports the installed CSV until the authorized approval and completion.

### VERSIONS-S5 A completed Ceph chain

Proves: VERSIONS-19, VERSIONS-20, VERSIONS-21, VERSIONS-22, VERSIONS-23.

Given verified A → B → C on one FSID, another `apply` on C invokes neither
upgrade. A replacement cluster at A requires both hops before pools start.
A change of FSID during a hop stops all writes.

### VERSIONS-S6 A catalog selected by the step

Proves: VERSIONS-15, VERSIONS-16, VERSIONS-17.

An existing catalog is selected by name and namespace. A step supplying
its own catalog fails validation if the image uses a tag alone or the
Subscription selects a different catalog. A changed live digest or a CSV
resolved from another catalog blocks approval. A matching first plan
may proceed. A later plan stays pending.

### VERSIONS-S7 An operator moves past the pinned CSV

Proves: VERSIONS-25.

Given `data-foundation` pinned at `odf-operator.v4.20.1` on `hub-east`,
When the installed operator's own Subscription reports `odf-operator.v4.20.3`
and two surviving approved Manual plans chain `v4.20.1`, `v4.20.2` and
`v4.20.3` through `replaces`, Then the observation reads the step installed
and notes the chain. A CSV with no such chain, an unapproved or Automatic
plan, another Subscription's plan, a gap in the chain or a CSV that is not
`Succeeded` blocks with `packages.approve-mismatch`. After the transfer the
same observation needs only a `Succeeded` installed CSV, whatever the plans.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `versions.rebuild-way-required` | refused | VERSIONS-2 | Repeat with an explicit choice. |
| `versions.rebuild-way-conflict` | refused | VERSIONS-6 | Resume with the recorded choice. |
| `versions.rebuild-way-unused` | note | VERSIONS-4 | Omit the flag when versions agree. |
| `versions.input-differs-from-git` | note | VERSIONS-4 | The choice acknowledged a difference on a running cluster. |
| `versions.release-not-accepted` | blocked | VERSIONS-11, VERSIONS-14 | Inspect the vendor's reason and repair the prerequisite before resuming. |
| `versions.running-differs-from-git` | note | VERSIONS-18 | Check the pending plan and update Git or complete the approved change. |

## Fields

### ReleasePath

The standard [envelope](../api/objects.md) applies. `metadata.name` must
match the target cluster. Changes affect only a newly planned replay.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.steps` | list | yes | | live | Ordered, nonempty list of transitions. |
| `spec.steps[].from` | string | yes | | live | Completed source release as major.minor.patch. |
| `spec.steps[].to` | string | yes | | live | Requested release in the same format. |
| `spec.steps[].channel` | string | yes | | live | Vendor channel for this transition. |
| `spec.steps[].image` | string | no | | live | Target release image. Required without a connected update service. |
