# Input and validation

- **Area:** `input` (rules `INPUT-n`, codes `input.*`)
- **Owns:** Discovery of input files, the order of checks, the `validate`
  command
- **Related:** [objects](../api/objects.md),
  [definitions](../api/definitions.md), [extensions](../core/extensions.md),
  [plan](plan.md), [compatibility](../gitops/compatibility.md)

## Model

Validation reads two sources and nothing else (INPUT-13):

| Source | What it gives |
| --- | --- |
| The input tree | The input files. For an operation, the tree of the pinned commit of `blueprint`. For `validate`, the tree of the head commit of the `blueprint` copy, or a folder given with `--from-dir`. |
| The catalog | The extensions that the objects name, each in its active version, and the `Addon` of each package that a binding names, with its templates. |

So `validate` needs no network and contacts no target. It gives the same
answer before a commit as after it. What only Git knows is the work of the
[compatibility check](../gitops/compatibility.md).

The core reads every kind and every `config` from their
[definitions](../api/definitions.md). Code of an extension runs in one stage
only, the pure operation `validate`.

Validation runs in stages, in the fixed order of
[Order of checks](#order-of-checks). Each stage reads what the stages before
it produced. For example, a binding takes the input `storageClass` from the
binding `storage`. If `blueprint` has no binding `storage`, stage 6 gives
`input.unknown-reference` at `spec.inputs.from.storageClass.bindingRef`, and
stage 10 skips the check of that input.

## Rules

### Reading the input

- **INPUT-1** When an operation validates its input, Bootwright MUST read
  only the tree of the `blueprint` commit that the operation pinned.
- **INPUT-2** When `validate` runs without `--from-dir`, Bootwright MUST read
  the tree of the head commit of the `blueprint` copy and MUST NOT read files
  that are not committed.
- **INPUT-3** Bootwright MUST read every file whose name ends in `.yaml` or
  `.yml`, in any folder of the input tree, and MUST NOT read any other file as
  an input file. The one exception is the folder `runbook/` at the top of the
  tree: it is written from the input and is never input ([runbook](runbook.md)).
- **INPUT-4** Bootwright MUST NOT derive the kind, the name or the owner of an
  object from the path or the folder of its file.
- **INPUT-5** If a file of a `blueprint` tree is a symbolic link, or an input
  file is not valid YAML, Bootwright MUST refuse the command with
  `input.invalid`.
- **INPUT-6** Bootwright MUST produce the same objects and the same
  diagnostics whatever the order of the files, and of the Secrets inside one
  file.
- **INPUT-7** An input diagnostic MUST name the repository and commit, or the
  supplied folder, and the file, line and field path as far as decoding
  permits. It MUST NOT repeat an authored value, because that value may be a
  credential typed into the wrong place.
- **INPUT-24** If a supplied tree or a recovery archive exceeds a supported
  size limit, Bootwright MUST refuse it (`input.limit`) before it reads
  further, and the message MUST name the limit.
- **INPUT-25** When the operator supplies a folder with `--from-dir`,
  Bootwright MUST refuse the command before it reads an input file, and name
  the path, if a condition of this table holds.

  | Code | Condition |
  | --- | --- |
  | `input.not-found` | The path does not exist. |
  | `input.not-directory` | A component of the path is not a directory. |
  | `input.symlink` | A symbolic link lies in the path, or an input file is a symbolic link or has more than one hard link. |
  | `input.read` | The folder cannot be read, or an entry that can be an input file is not a regular file. |

### Order of checks

- **INPUT-26** The public Go admission function and the CLI MUST use one
  offline pipeline. It resolves operational defaults before it checks their
  consumers. It resolves defaults that depend on the address family after it
  knows the install address and before it compares ranges. It reports which
  package checks or live checks remain deferred.
- **INPUT-8** Bootwright MUST run the stages of the table below in its order,
  and each stage MUST raise the code in its row.

| Stage | What is checked | Code |
| --- | --- | --- |
| 1. Read | Every input file reads as YAML, with no anchor, alias or custom tag. No file is a link. A file holds one object, except a file that holds only Secrets. No key is repeated ([objects](../api/objects.md)). | `input.invalid` |
| 2. Extensions | There is exactly one `Environment`. Each extension that an object or a gate of a bound add-on names is in the catalog and loads together with its `requires` ([extensions](../core/extensions.md)). | `input.invalid` for the `Environment`; `extensions.not-in-catalog` |
| 3. Definitions | The authored document fits the definition of its kind: `apiVersion`, a kind that lives in `blueprint`, no unknown field (OBJECTS-1), types, names and labels. There is one object per kind and name. The two cluster kinds share one set of names. | `input.invalid` |
| 4. Defaults | The partial `Environment` defaults are valid. Omitted fields are then resolved, and the effective object fits its definition, required fields included. Origins point to the authored files. An explicit `null` stops inheritance ([environment](../api/environment.md)). | `input.invalid` |
| 5. Object rules | The object has only fields of its form (OBJECTS-35). The extension that it names or inherits serves its kind (OBJECTS-34). The CEL rules of the definition (`x-rules`) hold. Each `config` fits the schema that this extension gives for that place (DEFINITIONS-5, DEFINITIONS-27). | `interfaces.unsupported` for the extension; `input.invalid` |
| 6. References | Every `x-ref` names a declared object of its kind, and every `x-ref-entry` names an entry of its list. So does every name in a target set, and every object and Secret that a binding names in `inputs.objects`, `inputs.secrets`, `inputs.from.<input>.bindingRef`, `dependsOn.sameTargetRefs` or `dependsOn.allTargetRefs`. A Secret has a type that the field accepts. | `input.unknown-reference`; `secrets.invalid` for a Secret of a type that the field does not accept |
| 7. Implementation | The pure operation `validate` of the selected implementation finds no error in the effective object, alone and compared with the other declared objects (INPUT-29). | the code that the finding names, or `input.invalid` |
| 8. Packages | The catalog holds the add-on name and version that each binding names. | `packages.not-in-catalog` |
| 9. Selectors | Every target set resolves against the objects that were read. A `selector` has at least one entry. The `overrides` of a binding stay inside its selection. A selector that matches nothing gives only a note. | `input.invalid`; `bindings.invalid` for an override outside its selection; `objects.empty-selection` (note) |
| 10. Add-on inputs | Each binding fits its `Addon`, as [Add-on inputs](#add-on-inputs) lists. | `bindings.invalid`; `secrets.invalid` for a Secret type that the input does not accept or an authority Secret as an input |
| 11. Relations | The rules between objects that a core file states, for example addresses inside their networks, the services that one host may run, or two Machines with the same hardware identity ([safety](safety.md)). | the `<area>.invalid` code of the file that states the rule, or `input.invalid` when it has none; `services.host-not-supported` for the host rule of [services](../infra/services.md); `safety.duplicate-hardware` |
| 12. Capabilities | The selected implementation has each feature that a declared field needs (INTERFACES-2). Something delivers each capability that a target needs: a field with `x-capability-on`, and the `requires` of an add-on, with `onInput` too. The binding that a `GitOpsEngine` names delivers `gitOpsEngine`. Each cluster that a `GitOpsBinding` reaches gets an engine from its `engineRef`. Each hub of a `Fleet` has `fleetHub` and `gitOpsEngine` delivered ([engine](../gitops/engine.md), [fleet](../gitops/fleet.md)). | `interfaces.unsupported`; `bindings.not-delivered`; `engine.invalid` for an engine binding that does not deliver `gitOpsEngine` |
| 13. Engine wiring | The delivery routes fit, as [Engine wiring](#engine-wiring) lists. | `engine.not-bound`; `engine.invalid` for the other engine checks; `git.invalid` for step names and binding paths |
| 14. Order | The needs between steps form no cycle ([plan](plan.md)). | `plan.cycle` |

- **INPUT-29** In stage 7, Bootwright MUST call `validate` only for an object
  without an error in the stages before. It passes the effective object and,
  to compare it with, every declared object. A fact that only a step can give
  is absent, and the check that needs it is reported as deferred.
- **INPUT-9** Bootwright MUST report every error that a stage finds in every
  object, not only the first one.
- **INPUT-10** If stage 1 finds an error, Bootwright MUST NOT run the stages
  after it. A file that does not read may hide any object.
- **INPUT-11** If an object or a field fails a stage after stage 1, Bootwright
  MUST skip each later check that reads that object or field. So an error is
  reported once, where it starts.
- **INPUT-12** If any stage finds an error, Bootwright MUST refuse the whole
  command before any change.
- **INPUT-13** While Bootwright validates, it MUST NOT read a GitOps
  repository, a Git server, the keyring or a native object.
- **INPUT-14** `validate` and every operation that validates its pinned input
  MUST run the same stages and MUST raise the same codes for the same input.

### Add-on inputs

Stage 10 checks for each binding ([packages](../gitops/packages.md),
[bindings](../gitops/bindings.md), [secrets](../trust/secrets.md)):

- the target kind, the input names and the required inputs;
- value types (`addressRanges` included), object kinds and Secret types, and
  that no input is an authority Secret;
- the same-target runs that supply `from` and `dependsOn.sameTargetRefs`, and
  the outputs that they are asked for;
- a nonempty set for each entry of `dependsOn.allTargetRefs`;
- each named external prerequisite, or the step that produces it;
- the selected delivery mode and its authority;
- output types and required parts, before any effect.

- **INPUT-22** For each target, Bootwright MUST apply overrides in order,
  then check the effective address ranges against the network that the target
  reaches and the chosen advertisement method. It checks collisions with
  reserved addresses, with other runs of the same binding and with other
  bindings. It MUST refuse ambiguous claims in a shared address space.
  Isolated networks may reuse a range only with proof of their isolation.

### Engine wiring

Stage 13 checks ([engine](../gitops/engine.md), [git](../gitops/git.md)):

- Each Git-delivered `k8s` step, including a future transfer from the
  bootstrap set, has one `GitOpsBinding` per cluster and repository. The
  installation of the engine and direct-only steps need no Git wiring; their
  own authorization is checked.
- A repository reaches a cluster through at most one `GitOpsBinding`.
- Generated identities, such as projects and Applications, do not collide.
- The templates of the bootstrap set use no sync wave and no hook.
- No two steps get the same name in Git, and no two binding paths in one
  repository overlap.

- **INPUT-23** Bootwright MUST check derived names against every other writer
  in the same cluster, namespace, API group and kind, and check project, path
  and Application names after expansion. It MUST refuse an invalid name or a
  duplicate in stage 13, and verify live ownership again before it writes.

### The `validate` command

- **INPUT-15** `validate` MUST NOT change the context, its copies, the catalog
  or any native object.
- **INPUT-16** When `validate` ends, Bootwright MUST name the input that it
  checked: the `blueprint` commit, or the folder of `--from-dir`.
- **INPUT-17** When `validate` finds no error, Bootwright MUST print the
  objects that each target set selects, and for a binding one add-on run per
  selected object. For physical Machines that get an operating system, it
  reports how many root disks declare `overwrite` and how many
  `requireBlank`, after defaults. Data disks, created machines and provided
  systems do not count.
- **INPUT-18** Where `--from-dir <dir>` is given, Bootwright MUST read the
  input files of that folder in the same way as a tree of `blueprint`.
- **INPUT-19** Where `--from-dir` is given, `validate` MUST read only that
  folder and the catalog of the controller, and MUST NOT need a context. It
  uses the named or current context when there is one.
- **INPUT-20** Where `--effective` is given and `validate` finds no error,
  Bootwright MUST print every object with its defaults filled in, in the
  envelope form. A client that selects or suppresses an egress profile gets
  `egress` entries with the policy and the origin of the field.
  `imageSources` shows canonical repositories and allowed pull routes. It
  never prints credentials.
- **INPUT-21** Where `--effective` is given, Bootwright MUST print the kinds
  in the order of [kinds](../api/kinds.md), and the objects of one kind
  ordered by name.
- **INPUT-27** With `--portable`, Bootwright MUST return a self-contained
  `portable` array of authored envelopes, including the `Environment` and
  explicit nulls. Reading the whole set again under the same catalog MUST
  give the same effective values. Bootwright refuses this option together
  with `--effective`.
- **INPUT-28** A successful validation and a plan preview MUST show the
  blueprint `selections`: source identity, field, sorted targets, and the
  resolved GitOps destinations or Fleet hub where one applies. They include
  empty matches. They compare with the last recorded blueprint when it is
  available, and show an unavailable comparison differently from a verified
  empty set. A scope limits execution, not this list.

A person or a check before a merge can so test a change before it becomes a
commit. A refused `validate` prints only its diagnostics
([output](../cli/output.md)).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `input.not-found` | refused | INPUT-25 | Check the path and name the folder that holds the input files. |
| `input.not-directory` | refused | INPUT-25 | Name a folder, with no file as a component of the path. |
| `input.symlink` | refused | INPUT-25 | Name a path with no symbolic link in it, such as the output of `realpath`, and replace each linked input file with a copy of the file. |
| `input.read` | refused | INPUT-25 | Give the invoking account read access to the folder, or copy the folder to a local directory and name the copy. |
| `input.limit` | refused | INPUT-24 | Inspect the reported limit and select a complete input or a verified backup within it. |
| `input.invalid` | refused | INPUT-5, INPUT-8, DEFINITIONS-5, DATAFLOW-1: a file, an object or a `config` does not fit its definition, a rule of the definition fails, a `selector` has no entries, or a rule that has no code of its own fails | Correct the named file and field. Run `bootwright validate --from-dir <dir>` before updating a context. |
| `input.unknown-reference` | refused | INPUT-8, OBJECTS-21, OBJECTS-22, ENVIRONMENT-4: stage 6, a reference names no declared object of its kind, or no entry of its list | Declare the missing target or correct the reference. Run `bootwright validate --from-dir <dir>` before updating a context. |
