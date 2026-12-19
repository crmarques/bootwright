# Input and validation

- **Area:** `input` (rules `INPUT-n`, codes `input.*`)
- **Owns:** Blueprint file discovery, strict decoding, validation order and `validate`
  output
- **Related:** [objects](../api/objects.md), [kinds](../api/kinds.md), [plan](plan.md),
  [compatibility](../gitops/compatibility.md)

## Model

Validation reads two things and nothing else (INPUT-13):

| Source | What it gives |
| --- | --- |
| The input tree | The input files. In an operation, the tree of the pinned commit of `blueprint`. For `validate`, the tree of the head commit of the `blueprint` copy, or a folder given with `--from-dir`. |
| The catalog | The `Addon` of each package that a binding names, with its templates. |

So `validate` needs no network, and it gives the same answer before a commit
as after it. What only Git knows is the work of the
[compatibility check](../gitops/compatibility.md).

Validation runs in stages, in a fixed order (see
[Order of checks](#order-of-checks)). Each stage reads what the stages before
it produced.

```yaml
# excerpt of examples/cloud-platform/input-files/addon-bindings/git-server.yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: git-server

spec:
  addon:
    name: gitlab
    version: 0.3.0

  targets:
    kind: OpenShiftCluster
    names:
      - hub-east

  inputs:
    from:
      storageClass:
        bindingRef: data-foundation
        outputRef: blockStorageClass
```

If `blueprint` had no binding named `data-foundation`, stage 4 would raise
`input.unknown-reference` at `spec.inputs.from.storageClass.bindingRef`.
Stage 7 would then skip the check of that `from` input.

## Rules

### Reading the input

- **INPUT-1** When an operation validates its input, Bootwright MUST read
  only the tree of the `blueprint` commit that the operation pinned.
- **INPUT-2** When `validate` runs without `--from-dir`, Bootwright MUST read
  the tree of the head commit of the `blueprint` copy and MUST NOT read
  files that are not committed.
- **INPUT-3** Bootwright MUST read every file whose name ends in `.yaml` or
  `.yml`, in any folder of the input tree, and MUST NOT read any other file
  as an input file.
- **INPUT-4** Bootwright MUST NOT derive the kind, the name or the owner of
  an object from the path or the folder of its file.
- **INPUT-5** If a file of a `blueprint` tree is a symbolic link, or an
  input file is not valid YAML, Bootwright MUST refuse the command with
  `input.invalid`.
- **INPUT-6** Bootwright MUST produce the same objects and the same
  diagnostics whatever the order of the files, and of the Secrets inside one
  file.
- **INPUT-7** An input diagnostic MUST name the repository and commit or
  the supplied folder. Include the file, line and field path as far as
  decoding permits. Never repeat an authored value.
- **INPUT-24** If a supplied tree or a recovery archive exceeds a supported
  size limit, Bootwright MUST refuse it (`input.limit`) before it reads
  further, and the message MUST name the limit.
- **INPUT-25** When the operator supplies a folder with `--from-dir`,
  Bootwright MUST refuse the command before it reads an input file, and name
  the path, if the path does not exist (`input.not-found`), if a component
  of it is not a directory (`input.not-directory`), if a symbolic link lies
  in the path or an input file is a symbolic link or has more than one hard
  link (`input.symlink`), or if the folder cannot be read, or an entry that
  can be an input file is not a regular file (`input.read`).

An authored value may be a credential typed into the wrong place. So a
diagnostic names where the value is, never the value. Anchors, aliases, tags,
duplicate keys and the other rules of strict input are owned by
[objects](../api/objects.md).

### Order of checks

- **INPUT-26** The public Go admission function and CLI MUST use one offline
  pipeline. Resolve operational defaults before checking consumers. Resolve
  family-dependent defaults after identifying the install address and before
  comparing ranges. Report which package or live checks remain deferred.
- **INPUT-8** Bootwright MUST run the stages of the table below in its
  order, and each stage MUST raise the code in its row.

| Stage | What is checked | Rule owner | Code |
| --- | --- | --- | --- |
| 1. Read | Every input file reads as YAML, with no anchor, alias or custom tag. No file is a link. A file holds one object, except a file that holds only Secrets. No key is repeated. | this file, [objects](../api/objects.md) | `input.invalid` |
| 2. Schema | The [authored schema](../cli/cli.md), `apiVersion`; a kind that lives in `blueprint`; no unknown field (`OBJECTS-1`); authored types, names and labels; one object per kind and name, and no `OpenShiftCluster` and `CephCluster` with the same name; exactly one `Environment`. | [objects](../api/objects.md), [environment](../api/environment.md), the field table of each kind | `input.invalid` |
| 3. Defaults | Validate partial `Environment` defaults, then resolve omitted fields. Check the effective schema, including required fields. Retain origins from the authored files. An explicit `null` suppresses inheritance. | [objects](../api/objects.md), [environment](../api/environment.md) | `input.invalid` |
| 4. References | Every object reference names a declared object of the kind that the field fixes, and every entry reference names an entry of the list that its field table names ([objects](../api/objects.md)). So does every name in a target set, and every object and Secret that a binding names in `inputs.objects`, `inputs.secrets`, `inputs.from.<input>.bindingRef`, `dependsOn.sameTargetRefs` or `dependsOn.allTargetRefs`. A Secret that a field of a kind names has a type that the field accepts. | [objects](../api/objects.md), [secrets](../trust/secrets.md), the field table of each kind | `input.unknown-reference`; `secrets.invalid` for a Secret of a type that the field does not accept |
| 5. Packages | The catalog holds the add-on name and version that each binding names. A package that delivers `gitOpsEngine` or has a shipped role is the one the build ships (TRUST-46). | [packages](../gitops/packages.md), [trust](../trust/trust.md) | `packages.not-in-catalog`; `trust.package-untrusted` |
| 6. Selectors | Every target set resolves against the objects that were read. A `selector` with no entries is refused (`input.invalid`). A selector that matches nothing gives only the note `objects.empty-selection`. The `overrides` of a binding stay inside its selection. | [objects](../api/objects.md), [bindings](../gitops/bindings.md) | `input.invalid`; `bindings.invalid` for an override outside its selection; `objects.empty-selection` (note) |
| 7. Add-on inputs | Each binding fits its `Addon`: the target kind, input names, required inputs, value types (`addressRanges` included), object kinds, Secret types, the same-target runs that supply `from` and `dependsOn.sameTargetRefs`, the requested outputs, nonempty sets for `dependsOn.allTargetRefs`, and no authority Secret as an input. Resolve named external prerequisites or their producers. Check the selected delivery mode and its authority. Validate output types and required parts before an effect. | [packages](../gitops/packages.md), [bindings](../gitops/bindings.md), [secrets](../trust/secrets.md) | `bindings.invalid`; `secrets.invalid` for a Secret type that the input does not accept or an authority Secret as an input |
| 8. Kind checks | The rules across objects that the file of a kind states, for example addresses inside their networks, or two Machines with the same hardware identity. | the file of each kind, [safety](safety.md) | the `<area>.invalid` code of the kind's file, or `input.invalid` for a file that has none; `services.host-not-supported` for the host rule of [services](../base/services.md); `safety.duplicate-hardware` for two Machines with the same hardware identity |
| 9. Capabilities | Something delivers each capability that a target needs: the `requires` of an add-on (with `onInput` too), and the `requires` of a KubeVirt `MachineProvider` on its host cluster. The binding that a `GitOpsEngine` names delivers `gitOpsEngine`. Each cluster that a `GitOpsBinding` reaches gets an engine from its `engineRef`, and each hub of a `Fleet` has `fleetHub` and `gitOpsEngine` delivered ([engine](../gitops/engine.md), [fleet](../gitops/fleet.md)). | [bindings](../gitops/bindings.md), [providers](../base/providers.md), [engine](../gitops/engine.md), [fleet](../gitops/fleet.md) | `bindings.not-delivered`; `engine.invalid` for an engine binding that does not deliver `gitOpsEngine` |
| 10. Engine wiring | Each Git-delivered `k8s` step, including future transfers from the bootstrap set, has one `GitOpsBinding` per cluster and repository. Engine installation and direct-only steps require no Git wiring. Check their own authorization. Reject collisions among generated identities, including projects and Applications. A repository reaches a cluster through at most one `GitOpsBinding`. The templates of the bootstrap set use no sync wave and no hook. No two steps get the same name in Git. No two binding paths in one repository overlap. | [engine](../gitops/engine.md), [git](../gitops/git.md) | `engine.not-bound`; `engine.invalid` for the other engine checks; `git.invalid` for step names and binding paths |
| 11. Order | The dependencies between steps form no cycle. | [plan](plan.md) | `plan.cycle` |

- **INPUT-9** Bootwright MUST report every error that a stage finds in every
  object, not only the first one.
- **INPUT-10** If stage 1 finds an error, Bootwright MUST NOT run the stages
  after it.
- **INPUT-11** If an object or a field fails a stage after stage 1,
  Bootwright MUST skip each later check that reads that object or field.
- **INPUT-12** If any stage finds an error, Bootwright MUST refuse the whole
  command before any change.
- **INPUT-13** While Bootwright validates, it MUST NOT read a GitOps
  repository, a Git server, the keyring or a native object.
- **INPUT-14** `validate` and every operation that validates its pinned input
  MUST run the same stages and MUST raise the same codes for the same input.

A file that does not read may hide any object, so the later stages cannot be
judged. After stage 1, an error is reported once, where it starts, and not
again in the checks that follow from it.

- **INPUT-22** For each target, Bootwright MUST apply overrides in order,
  then check effective address ranges against the network reachable by
  that target and the chosen advertisement method. Check collisions with
  reserved addresses and other runs of the same binding as well as other
  bindings. Reject ambiguous claims in a shared address space. For isolated
  networks require proof of isolation before permitting reuse.
- **INPUT-23** Bootwright MUST check derived names against every other writer
  in the same cluster, namespace, API group and kind. Check project, path
  and Application names after expansion. Reject an invalid name or duplicate
  at stage 10. Verify live ownership again before writing.

### The `validate` command

- **INPUT-15** `validate` MUST NOT change the context, its copies, the
  catalog or any native object.
- **INPUT-16** When `validate` ends, Bootwright MUST name the input that it
  checked: the `blueprint` commit, or the folder of `--from-dir`.
- **INPUT-17** When `validate` finds no error, Bootwright MUST print the
  objects that each target set selects, and for a binding one add-on run per
  selected object. For physical machines with an OS installation target,
  report the counts for `overwrite` and `requireBlank` from the effective
  root disk declarations. Exclude data disks, guests and provided systems.
- **INPUT-18** Where `--from-dir <dir>` is given, Bootwright MUST read the
  input files of that folder in the same way as a tree of `blueprint`.
- **INPUT-19** Where `--from-dir` is given, `validate` MUST read only that
  folder and the catalog of the controller, and MUST NOT need a context.
- **INPUT-20** Where `--effective` is given and `validate` finds no error,
  Bootwright MUST print every object with its defaults filled in, in the
  envelope form. For clients selecting or suppressing an egress profile,
  include `egress` entries with the policy and field origin. Show canonical
  repositories and allowed pull routes in `imageSources`. Never print credentials.
- **INPUT-27** With `--portable`, Bootwright MUST return a self-contained
  `portable` array of authored envelopes, including the Environment and
  explicit nulls. Reimporting the whole set under the same catalog must
  preserve effective values. Reject combining this option with `--effective`.
- **INPUT-28** Successful validation and plan previews MUST expose blueprint
  `selections` with source identity, field, sorted targets and resolved GitOps
  destinations or Fleet hub where applicable. Include empty matches. Compare
  with the last recorded blueprint when available. Distinguish an unavailable
  comparison from a verified empty set. Scope limits execution independently.
- **INPUT-21** Where `--effective` is given, Bootwright MUST print the kinds
  in the order of [kinds](../api/kinds.md), and the objects of one kind
  ordered by name.

`validate --from-dir` uses the named or current context when there is one,
and runs without one otherwise. So a person or a check before a merge can test
a change before it becomes a commit. A refused `validate` prints only its
diagnostics ([output](../cli/output.md)).

## Scenarios

### INPUT-S9 Omitted operational settings

Proves: INPUT-26, INPUT-14, OS-35, NETWORKS-29, MACHINES-25.

- Given a profile without an updates block and a cluster without service CIDRs
- When a Network overlaps the default service CIDR or a retained disk has no consumer
- Then both clients refuse the blueprint as they do for explicit defaults
- And after correction the installation request selects release updates

### INPUT-S10 Export and target review

Proves: INPUT-27, INPUT-28, INPUT-17.

- Given a default proxy, a client with an explicit null and a GitOps binding
- When the operator validates the portable documents in a new folder
- Then the client still connects directly and the same destinations appear
- And a later label change shows which destinations joined or left

### INPUT-S1 Validating the example platform

Proves: INPUT-2, INPUT-8, INPUT-16, INPUT-17.

- Given the `blueprint` copy of the example, with no error, and the default
  add-ons in the catalog
- When the operator runs `bootwright validate`
- Then Bootwright names the head commit of `blueprint` that it checked
- And it lists the add-on runs of each binding, for example
  `data-foundation` on `ocp-east`, `ocp-west`, `hub-east` and `hub-west`
- And the command ends with exit code 0

### INPUT-S2 An unknown field

Proves: INPUT-7, INPUT-8, INPUT-12.

- Given `infra/networks/ceph-public.yaml` with the field `spec.mtuSize`,
  which `Network` does not admit
- When the operator runs `bootwright validate`
- Then Bootwright reports `input.invalid` with the file, the line and the
  field path, but not the value
- And it prints no selections, and the command ends with exit code 3

### INPUT-S3 A broken file stops the later stages

Proves: INPUT-5, INPUT-10.

- Given a YAML syntax error in `infra/machines/ceph-stretch/machine-03.yaml`
- When the operator runs `bootwright validate`
- Then Bootwright reports one `input.invalid` that names that file and line
- And it reports no `input.unknown-reference` for `ceph-stretch`, which
  names that Machine

### INPUT-S4 A capability that nothing delivers

Proves: INPUT-8, INPUT-12, INPUT-14.

- Given a commit that removes the `cert-manager` binding, while the `gitlab`
  add-on of `git-server` requires `certManager` on `hub-east`
- When the operator runs `bootwright apply`
- Then Bootwright refuses at validation with `bindings.not-delivered`,
  naming `git-server` and `hub-east`
- And no step runs and no native object changes
- And `bootwright validate` on the same commit gives the same diagnostic

### INPUT-S5 Checking a folder before a commit

Proves: INPUT-15, INPUT-18, INPUT-19.

- Given a clone of `blueprint` where a person adds a Machine to
  `infra/machines/ocp-east/`
- When a check before the merge runs `bootwright validate --from-dir <clone>`
  on a controller with the same catalog
- Then Bootwright checks the folder with every stage and names the folder in
  its result
- And it needs no context and changes neither a copy nor the catalog

### INPUT-S6 Effective objects

Proves: INPUT-15, INPUT-20, INPUT-21.

- Given the `GitRepository` objects `infra-basic` and `cluster-base`, where
  `infra-basic` does not declare `spec.branch`
- When the operator runs `bootwright validate --effective`
- Then the printed `infra-basic` object holds `spec.branch` with the default
  of its field table
- And the input file in `blueprint` stays unchanged
- And the printed objects follow the kind order of [kinds](../api/kinds.md), and the `GitRepository` objects are ordered by name, `cluster-base` before `infra-basic`.

### INPUT-S7 Two allocation errors

Proves: INPUT-8, INPUT-12, INPUT-22, INPUT-23.

- Given a pool override on the west cluster that repeats the east pool
  outside the west network and two steps with the same Application name
- When the operator validates the blueprint
- Then the independent failures identify the affected targets and no step acts

### INPUT-S8 File order and disconnected validation

Proves: INPUT-3, INPUT-4, INPUT-6, INPUT-9, INPUT-11, INPUT-13.

With the catalog available offline, move two invalid bindings into
different subdirectories, interchange their file extensions `.yaml` and
`.yml` and add an unrelated text file. Validation identifies both broken
references by object and field. Only source locations and display order
change. Checks that need either missing object are skipped. No credential
or server access occurs.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `input.not-found` | refused | INPUT-25 | Check the path and name the folder that holds the input files. |
| `input.not-directory` | refused | INPUT-25 | Name a folder, with no file as a component of the path. |
| `input.symlink` | refused | INPUT-25 | Name a path with no symbolic link in it, such as the output of `realpath`, and replace each linked input file with a copy of the file. |
| `input.read` | refused | INPUT-25 | Give the invoking account read access to the folder, or copy the folder to a local directory and name the copy. |
| `input.limit` | refused | INPUT-24 | Inspect the reported limit and select a complete input or verified backup within it. |
| `input.invalid` | refused | INPUT-5; stages 1 and 2; a `selector` with no entries (stage 6); a rule across objects of a kind file that has no `.invalid` code (stage 8) | Correct the named file and field. Run `bootwright validate --from-dir <dir>` before updating a context. |
| `input.unknown-reference` | refused | INPUT-8, OBJECTS-21, OBJECTS-22, ENVIRONMENT-4: stage 4, a reference names no declared object of its kind, or no entry of its list | Declare the missing target or correct the reference. Run `bootwright validate --from-dir <dir>` before updating a context. |
