# Preview

- **Area:** `plan` (rules `PLAN-n`)
- **Owns:** What the operator sees before a change: the plan, its notes, and
  `diff`
- **Related:** [plan](plan.md), [safety](safety.md), [apply](apply.md),
  [output](../cli/output.md)

## Rules

### What a plan shows

- **PLAN-33** Before any change, Bootwright MUST show the plan. Every plan that
  changes something MUST show its acceptance id ([consent](consent.md)). The
  plan shows:

  | Part | Content |
  | --- | --- |
  | Work | Actions by object, blocked objects with reasons, notes, compatibility results, sensitive effects. |
  | Bindings | Targets added and lost by each one. |
  | Each consumer | Effective source and override, current and intended writer, change class, expected action, and the exact field or layer path to edit. A changed creation-only route stands beside the active one. |
  | Needs | Ordinary prerequisites separately from optional bindings, with the reason of each need across targets. |
  | Open checks | Each check that needs a future identity or a live service. |

- **PLAN-34** A command with `--dry-run` MUST reach the same decisions as the
  same command without it.
- **PLAN-71** When the request, the `immutable` part or the `initial` part of a
  step differs from its record, the plan MUST name each object whose input to
  that step changed since the commit that the record holds, with each changed
  field path and its class for that step. It compares the step's object, its
  direct prerequisites and the declarations that its request reads. The notes
  for `immutable` and `initial` fields name the paths of their class.
- **PLAN-80** The text form of the list of PLAN-71 MUST show at most five
  objects with three paths each and say how many it left out. The document
  lists them all. A Secret shows only "version changed", never a field or a
  value. When the recorded commit can no longer be read, the plan says
  `previous input unavailable` and still decides every step.

### Notes

- **PLAN-35** A plan MUST show a note about a difference between the desired
  state and what exists only when its cause is new: in the first plan that
  meets it, or in the first plan after a new commit touched the object or file
  that causes it. The exception is `apply.undeclared-owned`: every plan shows
  it until the operator records a disposition or removes the object.
- **PLAN-36** A plan MUST show a note about a condition of the operation itself
  each time it occurs, such as a Git server that does not answer, content with
  other bytes, or a value that the plan reads and that expires within 30 days
  ([secrets](../trust/secrets.md)).
- **PLAN-37** A note MUST NOT block or start a step.

### diff

- **PLAN-40** Without `--observe`, `diff` MUST show what the next `apply`
  would do, object by object, without an observation. It uses the records, the
  pins of unfinished work and the known head commits for new work, and shows
  pending changes separately. It continues the unfinished steps in its scope
  as `apply` does (APPLY-4), and names the others in a note. An unfinished
  retirement is never shown as an apply. A step whose record is `unknown` is
  shown as one to observe first.
- **PLAN-41** `diff` MUST list every standing difference, also one that a plan
  no longer shows as a note:
  - the steps that would act, and those that need an observation first;
  - the objects that a changed `immutable` field would block, and the changed
    `initial` fields;
  - the folders that the next apply would add to Git, and each seed value that
    differs from its owning Git file, with its path;
  - targets added and lost by each binding;
  - undeclared effects and their dispositions;
  - each cluster in scope whose Git release and input release differ, and
    whether an install is planned.
- **PLAN-42** `diff` MUST change nothing: it syncs no copy, holds no object and
  records nothing.
- **PLAN-43** `diff` MUST say when each copy was last synced.
- **PLAN-44** Where `--observe` is given, `diff` MUST also observe each step,
  show its answer, and show where a running version differs from the version
  that Git names.
- **PLAN-45** Where `--exit-code` is given, `diff` MUST exit with code 1 when
  it shows at least one difference, and with code 0 when it shows none.
- **PLAN-72** Where `--output-dir <dir>` is given, `diff` MUST write, for each
  object of PLAN-71 except a Secret, the document at the record's commit to
  `applied/<kind>/<name>.yaml` and the current one to
  `desired/<kind>/<name>.yaml`, as [YAML](../api/yaml.md). It refuses a
  directory that exists and is not empty. Only the owner can read the
  directories, and files have mode `0600`.
