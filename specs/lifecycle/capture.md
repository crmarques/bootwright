# Capture

- **Area:** `capture` (rules `CAPTURE-n`, codes `capture.*`)
- **Owns:** How real values come back into the input files
- **Related:** [context](context.md), [hand-over](handover.md),
  [calls](../core/calls.md)

## Model

After the hand-over the platform changes without Bootwright: clusters through
Git, other things with the tools of their vendor. `bootwright capture` compares
the real values with the input files and brings the files up to date. The result
is a state that is `captured`: true, but never built.

```
 platform ──read──┐
                  ├─► differences ─► ask ─► commit + tag `captured`
 input files ─────┘
```

| Found | What `capture` does |
| --- | --- |
| A field has another real value than the input gives, or than Bootwright builds without it | Writes the real value into the input file. |
| The content of a platform repository differs | Copies its branch into `gitops-repos/<name>/`. |
| A field that cannot be read, for example a password or a choice of the installer | Leaves it, and lists it as not checked. |
| A real thing that no file declares, for example a new member | Lists it. The operator declares it. |
| A declared thing that is gone | Lists it. The operator removes the object or builds it again. |
| No answer | Leaves the object as it is, and lists it. |

## Rules

- **CAPTURE-1** `capture` MUST change nothing on the platform. It uses only `read`
  of each implementation, and a fetch from the Git server.
- **CAPTURE-2** Each implementation MUST name in `reads` the fields whose real
  value its `read` gives. `capture` compares exactly these with the effective
  input. A field that the input leaves out differs when `read` gives it
  ([CALLS-4](../core/calls.md)). Every other field counts as not checked.
- **CAPTURE-3** A changed value MUST be written where its value comes from: into
  the object, or into the default or the override that gave it when all its users
  agree. Else the object gets its own value. When users of a shared object disagree, or
  one did not answer, nothing is written, and the value is listed. Comments, order and
  layout of the file stay.
- **CAPTURE-4** After the write, `capture` MUST validate the whole input. When that
  fails, it writes nothing and shows the findings (`capture.invalid`).
- **CAPTURE-5** `capture` MUST show every difference and every list of the table
  above before it asks. It also shows what somebody changed in the input since the last
  record, and whether the platform proves it. With `--check` it writes nothing. It
  ends with exit code 1 when something gave no answer, else with 3 when something
  differs. A unit that was never built, or that `destroy` has begun with (DESTROY-89), is
  named and not compared with the platform, and no sentence says that it is as declared.
- **CAPTURE-6** After the OK, `capture` MUST commit exactly these changes on the
  checked out branch, as the account of the operator, and mark the commit. It
  refuses to start with uncommitted changes (`input.uncommitted`).
- **CAPTURE-7** The records MUST take the new input as `known`, with its needs, and keep
  `built`. An output of a run that repeats an input takes its new value too. So `apply` afterwards finds nothing to do but to connect again (BUILD-21), and `state show` names what was
  never built, also each platform repository whose content was only captured. A workload
  that Git does not own yet, and whose [group](../gitops/groups.md) has another primary
  now, keeps its record as it was: `apply` and `destroy` still have to find it on the old
  one.
- **CAPTURE-8** A value that is secret MUST NOT enter a file. A changed login
  looks like a thing that does not answer. So the note of such a thing names each Secret
  that the operator gave for it, and `secret set` takes the new value.
- **CAPTURE-9** `capture --name <unit>` MUST limit itself to these units.
- **CAPTURE-10** The folder of a step in a repository holds the values of its run
  (ADDONS-23), and people change them there, for example the version of an operator. When
  one of them is not the value that the binding gives, `capture` MUST write it into the
  binding, because a new build also gives it to the programs of the add-on. It reads the
  run with this value. CAPTURE-3 says where it goes. When other targets share the old
  value and do not have the new one, this target gets it in an override. A value that the
  binding does not give, such as a fact or an output of another add-on, one that is gone
  in Git, one that two steps have with different contents, and one that cannot be read
  are only listed. A run that was never finished, or that `destroy` has begun with, is
  compared with Git too, because the next build needs these values.

A captured state is proved by building it: on spare machines with
[`import --rebuild`](context.md#export-and-import), or [after a loss](copies.md).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `capture.invalid` | CAPTURE-4 | The platform has a value that the input cannot express. Correct the platform, or the named rule of the input. |
| `capture.no-answer` | A note: a thing did not answer | Bring it back and run `capture` again. When it is lost for good, run `forget` with everything that is lost. When only a member of a storage cluster is lost, take it out of the cluster with the tools of the vendor instead. Name no add-on, engine or part of a storage cluster for `forget`: it only lacks what it needs, and `apply` connects it again. |
