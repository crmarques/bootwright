# Context

- **Area:** `context` (rules `CONTEXT-n`, codes `context.*`)
- **Owns:** Contexts, the input repository, records, states, logs, export and
  import
- **Related:** [build](build.md), [capture](capture.md),
  [secrets](../trust/secrets.md), [input](input.md)

## Model

A **context** is one environment on one controller. It joins an input repository
with the records of what Bootwright made from it.

| Part | Where | Holds |
| --- | --- | --- |
| Input repository | A Git repository of the operator, anywhere on the controller | `input-files/`: the objects. `gitops-repos/<name>/`: the content of each platform repository, when it is known. |
| Context folder | `/var/lib/bootwright/contexts/<name>/`, for `root` only | Identity, records, keyring, logs, and a copy of each commit that was used. |

The operator edits, commits and reviews the input repository with ordinary Git
commands. Bootwright reads commits from it, and writes to it only in
[`capture`](capture.md) and for tags.

### States

A **state** is one commit of the input repository, seen by one context. Since the
commit holds the objects and the content of the platform repositories, it is
everything that a new build needs, except secrets and data.

| State | Meaning | How it is marked |
| --- | --- | --- |
| `draft` | No `apply` has used this commit. | No tag |
| `incomplete` | An `apply` used it, and not every unit is `done`. | Tag `bootwright/<context>/<n>/incomplete` |
| `applied` | Every unit stood and was built from exactly these values. | Tag `bootwright/<context>/<n>/applied` |
| `captured` | Its values were read from the platform. At least one unit was never built from them. | Tag `bootwright/<context>/<n>/captured` |

`<n>` counts up in a context. The message of the tag holds the build of
Bootwright, the time, and for `incomplete` and `captured` the units that were not
built from it. So `git tag`, `git show` and `git diff` between two tags answer
most questions without Bootwright.

### A record

One file per [unit](build.md#what-gets-built).

| Member | Holds |
| --- | --- |
| `state` | `working`, `failed` or `done` ([build](build.md#model)). |
| `built` | The commit and the digest of the input that the thing was built from. |
| `known` | The commit and the digest that `apply` compares with: `built`, or those of the last `capture` or [connect](build.md#connecting-again) since. |
| `owner` | The owner mark that the thing carries. |
| `needs` | The units that it needs, for the order of `destroy`. |
| `made` | A random name. Each new try gives another one, and each time that the unit is connected again. |
| `uses` | Of each unit that it needs, the `made` of the time when this one ended well, or when `capture` found it with this need. When one of them is another now, BUILD-21 holds. For a cluster on which a connect began to write, and did not end, it is empty: `objects` then names what is on the new one. Of each group that it names, the members and the primary. `capture` keeps these and leaves out a new member, so that `apply` still connects it. |
| `facts` | What other units read from it, for example an address. |
| `outputs` | What its calls gave, without secret values. |
| `secrets` | The names of the values that it gave to the keyring. |
| `steps`, `objects` | Of an add-on: the steps that ended well, and each Kubernetes object that it applied, of a [workload](../gitops/groups.md) with its cluster. |
| `error` | Of a failed try: code, message, detail. |
| `started`, `ended`, `log` | The times of the last try, and the log of its last call. |
| `places` | Of an add-on: the group whose root its content [places](../gitops/groups.md#a-root-that-something-else-places). |
| `handedOver` | Since when Git owns it. |
| `offered`, `removing` | A hand-over, or a removal, began and did not end yet. |
| `destroying` | The removal is that of `destroy`, and not of an `apply` that makes room for a new try. |

## Rules

### Contexts

- **CONTEXT-1** `context init --name <name> --repository <path>` MUST make a
  random id, an empty keyring and an empty set of records. It refuses a name that
  exists (`context.exists`) and a path that is no Git repository
  (`context.repository`).
- **CONTEXT-2** The owner mark of everything that a context makes MUST hold this
  id. The id never enters the input repository.
- **CONTEXT-3** Bootwright MUST run Git in the input repository as the account
  that owns it, and MUST NOT run a hook of it. A repository whose own settings name
  a hook is refused (`context.repository`).
- **CONTEXT-4** Bootwright MUST keep a copy of each commit that a record or a
  state names. So a later change of the history of the input repository takes
  nothing away.
- **CONTEXT-5** While one command that changes something works on a context, each
  other one MUST be refused with the name of the running one (`context.busy`).
  `status`, `logs`, `plan` and `validate` always work.
- **CONTEXT-6** `context delete` MUST refuse while a record exists
  (`context.in-use`). With `--abandon` it lists what stays without an owner, asks
  for the name of the context, and deletes the folder.

### Records

- **CONTEXT-7** A record MUST be written completely or not at all, and MUST be on
  the disk before the work that it announces starts.
- **CONTEXT-8** A record that cannot be read MUST stop each command that needs it
  (`context.damaged`), with the name of the file. It is never taken for a missing
  one.
- **CONTEXT-9** A record MUST hold no secret value, only the name of a Secret.
- **CONTEXT-10** A record MUST name its format. Before 1.0 another format is
  refused and not converted.
- **CONTEXT-21** `context take --from <file>` MUST record what a person built with a
  [runbook](runbook.md). The file holds the commit of the runbook. For each unit it holds
  the commit with which its page was begun, the outputs that it kept, and the Kubernetes
  objects with their UIDs. When both commits differ, the command refuses a unit whose
  input, files of its add-on or folder in `gitops-repos/` changed between them
  (RUNBOOK-46). Each object of the content must be in the file, still have this UID, and
  have our mark or the engine that the input names for it. One that a product makes
  because of the run (ADDONS-29) has no mark: its UID is enough. In the order of a build,
  Bootwright calls `read` for each unit without a record. One that is `present` and as
  declared (CALLS-4) is `done` and built from this commit. The first other answer ends the
  command with the name of the unit. The command changes nothing on the platform, and a
  unit without a proof never gets a record. A secret that a page made has the name of its
  unit before this proof (SECRETS-117). A refusal leaves it as it is. Without a record,
  `destroy` leaves it too, and `apply` or a new runbook replaces it. A value that the
  operator stored stays theirs.

### States

- **CONTEXT-11** `apply` MUST mark its commit `incomplete` before the first effect, and
  `applied` in place of it when every declared unit is `done`, was built from this commit
  or from equal input, and is handed over where it has `gitOps`. A commit that is already
  `applied` keeps its tag.
- **CONTEXT-12** When every unit is `done` but at least one is known only from a
  capture, the commit MUST stay `captured`. An `apply` that built nothing never
  turns it into `applied`.
- **CONTEXT-13** `state list` MUST show number, state, commit and time, newest
  first. `state show` MUST also show the units that were not built from it, with
  the fields that differ from what they were built from.
- **CONTEXT-14** The records decide the state of a commit. The tags follow from
  them and MUST be written again when they are missing.

### Export and import

An export is the only way to move a context to another controller or to bring it back.
It holds the [copies of the repositories](copies.md). What it does not hold is data:
volumes, buckets and databases need the backup of their vendor.

- **CONTEXT-15** `export --to <file>` MUST write one file with the identity, the
  records, the keyring, the used commits and the copies, encrypted with a passphrase that
  is asked or read from a file. It MUST read the file back before it reports success
  (`context.export-unreadable`).
- **CONTEXT-16** `import --from <file> --repository <path>` MUST restore exactly
  this context: same id, records, keyring and states. It refuses a context of the
  same id or name, and a repository that lacks the commit of its newest state or gives a
  tag of this context to another commit (`context.repository`). It contacts nothing, and
  it says that the former controller must not work on this platform any more.
- **CONTEXT-17** `import --rebuild` MUST take only the input of one state and the values
  of the declared Secrets, but none that a unit gave, with a new id and without records.
  So the next `apply` builds everything anew, on machines that are free. It takes the
  newest state, and says so when that was only `captured` and never built. When the
  newest one is `incomplete`, it refuses and lists the states (`cli.usage`).
  `--state <number>` names the one to take. A repository that exists already must have
  the commit of this state checked out (`context.repository`).
- **CONTEXT-18** `apply`, `capture` and `status` MUST give a note while the last
  export is older than the last change of a record or of the keyring
  (`context.export-due`).

### Status and logs

- **CONTEXT-19** `status` MUST show from the records alone: each unit that is not
  `done` with its reason, each one that `apply` will connect again (BUILD-21), the state
  of the current commit, what is handed over,
  each certificate and login that ends within 60 days, and the next command.
- **CONTEXT-20** Each call MUST have one log file, for `root` only, with
  everything that it printed, after redaction (SECRETS-12). `logs` shows them by
  unit. Logs of the last 20 commands stay. A command that only reads the platform, such
  as `plan` or `capture`, keeps its logs only when it failed. So `logs` still shows how
  a unit was built.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `context.exists` | CONTEXT-1, CONTEXT-16 | Choose another name, or use the one that exists. |
| `context.repository` | CONTEXT-1, CONTEXT-3, CONTEXT-16, CONTEXT-17: the input repository cannot be used. | Correct what the message names, or name another folder. |
| `context.busy` | CONTEXT-5 | Wait for the named command to end. |
| `context.in-use` | CONTEXT-6 | When its platform goes on, `export` the context first, then give it up with `--abandon`: nothing of the platform is removed. Run `bootwright destroy --all` only when nobody needs the platform. |
| `context.damaged` | CONTEXT-8 | Copy the folder of the context to a safe place first. Then look for the last export and its date: import it after `context delete --abandon`. Without an export, keep everything and ask for help. |
| `context.export-unreadable` | CONTEXT-15, CONTEXT-16: the file is damaged, no export or of another build, or the passphrase is wrong. | Take another copy, or give the right passphrase. |
| `context.take` | CONTEXT-21: the file does not fit the commit, a unit or the keyring. | Correct what the message names. For another commit, check out the commit of the runbook. |
| `context.export-due` | CONTEXT-18: a note | Run `bootwright export --to <file>` and store the file away from the platform. |
