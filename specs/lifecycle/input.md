# Input and validation

- **Area:** `input` (rules `INPUT-n`, codes `input.*`)
- **Owns:** Where input files are, the order of checks, the `validate` command
- **Related:** [objects](../api/objects.md),
  [definitions](../api/definitions.md), [context](context.md),
  [bindings](../gitops/bindings.md)

## Model

| Source | Gives |
| --- | --- |
| `input-files/` of the input repository | The objects. |
| `gitops-repos/` beside it | The content of platform repositories, when it is known. |
| `addons/` beside it | Add-ons of the operator. |
| The build of Bootwright | The definitions, the extensions with the schema of each `config`, and the shipped add-ons. |

`validate` reads the files as they lie on the disk, so a person can test a change
before the commit. `plan` and `apply` read the commit (BUILD-1). No check of this
file needs a network, a secret value or a platform.

## Rules

### Reading

- **INPUT-3** Bootwright MUST read every file below `input-files/` whose name ends
  in `.yaml` or `.yml` as an input file, in any folder, and no other file.
- **INPUT-4** The kind, the name and the meaning of an object MUST NOT depend on
  the path of its file or on the order of the files.
- **INPUT-5** A symbolic link below `input-files/`, `gitops-repos/` or `addons/`, a
  file above 1 MiB and a file that is no regular file MUST be refused
  (`input.invalid`).
- **INPUT-7** A message about the input MUST name the file, the line and the path of
  the field. It does not repeat the value of a field that takes a secret or that is
  unknown, because it can be a password in the wrong place.

### Order of checks

- **INPUT-8** Bootwright MUST run the stages of this table in their order. Each
  object that fails one is left out of the later ones up to stage 6, and every error is
  reported at once. Stages 7 and 8 run only when the others found nothing.

| Stage | Checks | Code |
| --- | --- | --- |
| 1. Read | Strict YAML ([objects](../api/objects.md)). An error here ends the check. | `input.invalid` |
| 2. Names | One `Environment`. One object per kind and name. Each named extension and add-on exists. | `input.invalid`, `input.unknown-extension` |
| 3. Definitions | Defaults are filled in ([environment](../api/environment.md)). The object fits the schema of its kind, and each `config` that of its extension. | `input.invalid` |
| 4. References | Each `x-ref` and `x-ref-entry` names something that is declared, and each Secret has a type that the field takes. | `input.unknown-reference`, `input.invalid` |
| 5. Bindings | The targets, inputs and types fit the add-on ([bindings](../gitops/bindings.md)). | `bindings.invalid`, `bindings.not-delivered` |
| 6. Relations | The rules between objects that a core file states, for example an address inside its network. | the code of that rule |
| 7. Products | `validate` of the implementation finds nothing. | the code that it gives |
| 8. Order | The needs form no circle. | `build.circle` |

- **INPUT-12** When a stage finds an error, the command MUST be refused before any
  effect.
- **INPUT-14** `validate`, `plan`, `apply` and `capture` MUST use the same stages and
  give the same codes for the same input.

### The command

- **INPUT-15** `validate` MUST change nothing and need no context. It takes the
  folder of `--repository`, else the input repository of the context.
- **INPUT-17** Without an error, `validate` MUST print the number of objects by kind,
  what each binding selects, and each disk of a physical machine that an `apply` may
  overwrite.
- **INPUT-20** `validate --effective` MUST print every object with its defaults
  filled in, ordered by kind and name.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `input.invalid` | INPUT-5, INPUT-8 | Correct the named file and field, then run `bootwright validate`. |
| `input.unknown-reference` | INPUT-8, stage 4 | Declare the named object, or correct the reference. |
| `input.unknown-extension` | INPUT-8, stage 2 | Correct the name. `bootwright extension list` shows the known ones. |
| `input.uncommitted` | BUILD-1, CAPTURE-6 | Commit the named changes, or undo those that nobody needs. |
