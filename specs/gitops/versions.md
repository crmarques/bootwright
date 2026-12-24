# Releases and upgrades

- **Area:** `versions` (rules `VERSIONS-n`, codes `versions.*`)
- **Owns:** Who decides a target release, release hops, and a rebuild when Git
  names another release than the input
- **Related:** [bindings](bindings.md), [compatibility](compatibility.md),
  [engine](engine.md), [apply](../lifecycle/apply.md),
  [clusters](../infra/clusters.md)

## Model

The owner of the content decides the target release. A request records
intent. Only native completion evidence proves the release that a target
reached.

| Target | Release at installation | Change after installation |
| --- | --- | --- |
| Cluster, release not in Git | `spec.release` of the cluster | A declared hop. Without one, Bootwright leaves the running release alone. |
| Cluster, release in Git | `spec.release`, unless the operator chooses `direct` | A reviewed change of the release folder in Git. The updater of the product does it. |
| Content of an add-on | The version in the selected Git tree or package | A reviewed change by its owner. |
| Operating system of a Machine | `spec.version` of its `MachineOS` ([os](../infra/os.md)) | One binding per maintenance window. |

A **hop** is one step from one release to the next. It is one add-on run, one
transition of a replay, or one reviewed change of the release folder.

A cluster has its release in Git when an add-on seeds a **release folder** for
it. The extension of the cluster names that add-on, the resource and field
that hold the release, and the form of a route.

| Method of a rebuild | Installs | Then |
| --- | --- | --- |
| `direct` | The release that Git names | Nothing. |
| `replay` | The release that the input names | Each hop of the declared route, up to the release that Git names. |

## Rules

### No product knowledge

- **VERSIONS-26** The core MUST NOT hold a version number, a comparison with
  one or a list of releases. What differs between releases is data of the
  extension or an answer of the vendor's tool (CORE-9). One general flow
  serves every release.

### Target and operator choice

- **VERSIONS-1** For a cluster with its release in Git, Bootwright MUST seed
  the release folder from `spec.release` once. After that it MUST read the
  release from the rendered folder at the selected Git commit. A missing
  recorded folder fails [compatibility](compatibility.md).
- **VERSIONS-2** On every `apply`, including a preview, Bootwright MUST compare
  the input release of each selected cluster with the Git target. A new
  installation with a mismatch and no explicit method MUST stop before any
  effect (`versions.rebuild-way-required`). An installation in progress
  keeps its recorded choice (VERSIONS-6).
- **VERSIONS-3** The refusal MUST name each affected cluster, its repository,
  and its input and Git releases, explain both methods, and show the original
  command with each flag. In [document output](../cli/output.md) the two
  commands are in `details.alternatives` and a read-only inspection command
  is in `next`. No input field, approval or default supplies a choice.
- **VERSIONS-4** `--release-rebuild replay|direct` MUST apply only to
  mismatched installs in scope. A comma-separated list of `cluster=direct` or
  `cluster=replay` pairs, each mismatch once, mixes the methods. On a running
  cluster the comparison MUST NOT start an installation or upgrade; it gives
  the note `versions.input-differs-from-git`. A flag without any mismatch
  gives `versions.rebuild-way-unused`.
- **VERSIONS-5** When seeding a new folder or installing with matching
  releases, Bootwright MUST use the input release. For an existing Git target,
  `direct` MUST use the installer and media for that target. Missing material
  blocks the installation.
- **VERSIONS-6** Bootwright MUST record the choice, commits, target and
  resolved artifacts before acting. A later command that continues the
  installation MUST use the recorded choice and needs no flag. Another choice
  is refused (`versions.rebuild-way-conflict`).
- **VERSIONS-27** `replay` MUST use only a route that the operator declares in
  Git for that cluster. Bootwright MUST NOT infer a hop from commits, tags or
  earlier approvals. A missing or invalid route, or one that the vendor
  withdrew, blocks before installation, names the failing hop, and never
  selects another method.
- **VERSIONS-28** In a replay, every hop MUST finish before the engine and the
  other add-ons of the cluster are installed.

### Rebuild evidence

- **VERSIONS-24** Before a new installation whose Git and input releases
  differ, Bootwright MUST prove by itself, with the cluster implementation,
  that every release content, installer and client of the route is available,
  signed and pinned, and that the vendor supports each hop. Of a signature that
  only the updater of the cluster can verify, it proves the form. A failure or a
  missing answer blocks the installation (`compatibility.source-unknown`, or the
  code that a rule of the implementation names), and so does a hop that the
  vendor does not support (`versions.release-not-accepted`). Only VERSIONS-29
  takes the place of an answer.
- **VERSIONS-29** The plan MUST ask for the confirmation `release-supported`
  where no source of the vendor answers whether a method is supported, for
  example for a direct installation, and where Git declares that a cluster has
  no source to ask for a hop. Its subject is the cluster, the method or the hop,
  the releases and their digests. A declared source that gives no answer still
  blocks, and what the release itself shows is still proved.
- **VERSIONS-30** Bootwright MUST record that evidence with the installation.
  A new digest, method or route MUST NOT replace an installation in progress.

### One hop at a time

- **VERSIONS-19** Each hop MUST be declared as one transition with its source
  and its target. Each release identity MUST resolve to content pinned by
  digest; the place it is pulled from is no part of the identity. Bootwright
  MUST check one ordered chain from the installed release, in the order of
  `dependsOn.sameTargetRefs` for bindings. A repeated, unsupported,
  disconnected or ambiguous hop blocks planning.
- **VERSIONS-11** Before each hop Bootwright MUST verify the native cluster
  identity, the completed source release, the readiness for an upgrade and the
  vendor's current support for that hop. An unresolved risk, a missing
  approval or an unavailable answer stops the hop
  (`versions.release-not-accepted`), except for VERSIONS-29. Bootwright MUST NOT force an upgrade or
  give an acknowledgement in place of the operator.
- **VERSIONS-13** Bootwright MUST record the request before each hop, and go on
  only when native evidence shows that the target completed the expected
  release with the expected content. The record holds the native identity,
  source, target, content identity and result.
- **VERSIONS-14** After an interruption, Bootwright MUST observe before acting.
  It skips a verified completed prefix on the same cluster and waits for a
  matching upgrade in progress, and never starts a second one. An ambiguous
  outcome stays `unknown`. A rejected or different transition stops with
  `versions.release-not-accepted`. When its cause was repaired, a new `apply`
  goes on with the same rejected transition. Hand-off needs a fresh check of the final
  target.
- **VERSIONS-20** Bootwright MUST accept a completed prefix only when the
  recorded hops of that native identity agree with the observed release. A
  later verified release MUST NOT make an earlier hop run again. A new
  cluster starts a new chain and never inherits the prefix of an earlier
  one. When completed bindings are retired, the verified release identity
  stays recorded with the cluster.
- **VERSIONS-22** Bootwright MUST hold dependent resources until all required
  hops finish, including the child objects of the cluster and its consumers.
  A rebuilt machine or cluster follows its declared chain only after a
  verified installation.
- **VERSIONS-23** Changing a completed hop MUST NOT run it again on a running
  system. To shorten a later rebuild, advance the installed release in the
  input to a verified baseline, retire the obsolete bindings and connect the
  next hop to it. Retiring a hop keeps its evidence and never downgrades the
  target.

### After the hand-off

- **VERSIONS-18** `diff --observe` and a live `git check` MUST compare the
  completed release of each cluster, and the installed version that the `check`
  of a gate gives in `versions`, with Git. They report
  `versions.running-differs-from-git` on a difference and name any pending
  approval. A check of a candidate commit alone never proves an installation.

- **VERSIONS-31** For a running cluster whose release is in Git, the merge is the
  decision of the person: the engine applies it without Bootwright. Where Git
  declares that the cluster has no source to ask, `git check` MUST show each new
  hop with the note `versions.support-not-asked`, the release that Git named
  before, the new one, its digest and the page of the vendor. `git publish` of
  such a hop asks for `release-supported`.

A Git revert cannot undo an installed upgrade. The owner of the content keeps
the release in Git in step with the approved upgrade.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `versions.rebuild-way-required` | refused | VERSIONS-2 | Repeat with an explicit choice. |
| `versions.rebuild-way-conflict` | refused | VERSIONS-6 | Leave the flag out, or name the recorded choice. To change it, remove the unfinished cluster with `destroy` first. |
| `versions.rebuild-way-unused` | note | VERSIONS-4 | Omit the flag when the releases agree. |
| `versions.input-differs-from-git` | note | VERSIONS-4 | Nothing: a running cluster keeps the release that Git names. |
| `versions.release-not-accepted` | blocked | VERSIONS-11, VERSIONS-14, VERSIONS-24 | Inspect the vendor's reason and repair the prerequisite before resuming. |
| `versions.support-not-asked` | note | VERSIONS-31 | Look at the named page of the vendor before you merge: it may have withdrawn this update. |
| `versions.running-differs-from-git` | note | VERSIONS-18 | Check the pending approval, then update Git or complete the approved change. |
