# Runbook

- **Area:** `runbook` (rules `RUNBOOK-n`, codes `runbook.*`)
- **Owns:** Who provisions, what a runbook holds, how it lives in Git and
  follows the input files, the `runbook` command
- **Related:** [plan](plan.md), [input](input.md), [state](state.md),
  [interfaces](../core/interfaces.md), [protocol](../core/protocol.md)

## Model

A plan has two ways out. `apply` does each step. A **runbook** says how a person
does each step, in Markdown, with the tools of the vendors. Both come from the
same input files, the same planner and the same order. Whoever pastes the
commands of a runbook from top to bottom, without knowing the platform, ends in
the same real state as after `apply`.

```
                                    ┌─► apply:   Bootwright does each step
 input files ─► validate ─► plan ───┤
                                    └─► runbook: pages that people follow
```

`Environment.spec.provisioning` says who provisions:

| Value | Who changes the platform | `blueprint` holds a runbook |
| --- | --- | --- |
| `apply` (default) | Bootwright | no |
| `runbook` | People, with the runbook. Bootwright changes nothing (RUNBOOK-2). | yes |
| `both` | Bootwright. The runbook shows what it does, and lets people do it. | yes |

The command `bootwright runbook` writes one at any time, whatever the field says:
for a folder with input files or for a context. For a folder it needs no context,
network or secret, so it also runs in a pipeline.

### The folder

The runbook is the folder `runbook/` at the top of `blueprint`. It is in the
same commit as the input files that it was written for, so one review sees both.

| Path below `runbook/` | Holds | Written by |
| --- | --- | --- |
| `README.md` | The start page: what to have ready, the variables with their values, the order of the pages, and the versions. No other page holds a value or the order. | Bootwright |
| `functions.sh` | The few shell functions that the commands of the pages use. | Bootwright |
| `input.yaml` | The authored objects that the runbook was written for (INPUT-27), one document each. The next change is worked out from it. | Bootwright |
| `build/<Kind>/<name>.md` | How to make this object where nothing exists. Its files are in a folder of the same name beside the page. | Bootwright |
| `packages/<name>-<version>/` | The add-on packages whose content the pages use, unpacked. | Bootwright |
| `changes/<nnnn>/` | How to go from the former input files to the next ones, in the same layout: a `README.md`, a `functions.sh`, and one page per object. | Bootwright, once |
| `notes/` | What people want to keep, such as which changes are done, and where. | People |

A platform that does not exist yet is made with `build/`. One that exists is
brought to the newest input files with each change that it did not get yet, in
their order.

A change is worked out from a **former runbook**: the one of the commit that the
new input files follow (RUNBOOK-25).

### The variables

Pages hold only **variables**. The start page has one block that sets them all.
A person pastes it once in each new shell. For example:

```sh
OWNER=$(bootwright context current -o json | jq …)
secret STORE_KEY bootwright secret reveal --context "$ENVIRONMENT" --name store-key --part password
DATA_ADDRESS=192.0.2.20  # Where the network answers
```

An instruction names a value by its path. The core makes the variable from it:

| Path | Value | Where the variable gets it |
| --- | --- | --- |
| `values/<name>` | A value of the input, or a text made from such values | It stands on the start page. |
| `owner` | The id in the owner marks | `context current`: the id of the context. So Bootwright can take over at any time. |
| `operation` | The id of this pass, in the form of an operation id | Made once per pass, and saved. |
| `secrets/<Secret>/<part>` | A part of a declared Secret | `secret reveal --name` |
| `produced/<Kind>/<name>/<value>/<part>` | A secret value that a page makes | `secret reveal --of`, after the page gave it to `secret set` |
| `produced/<Kind>/<name>/<value>` | A secret that a page works out from another one, such as the hash of a password | Only the page that makes it |
| `outputs/<Kind>/<name>/<output>` | A fact or an output that an instruction gave, or a value that only this object needs. A member follows after a `/`. | The page that gives it, and saved |

A produced value that fills a declared Secret has the path of that Secret. The
part of a produced value with several parts is `<value>.<part>` for `secret set`
and `secret reveal`, else `<value>`. `functions.sh` saves what is no secret in
the private folder `$WORK`, and reads it in the next shell.

### A page

Each page says what it makes and what must be done first. Then come its parts,
each with its instructions in order:

| Part | Holds | Changes the platform |
| --- | --- | --- |
| Reach it | What only fills variables, such as the host key of a machine. | no |
| Look first | Only in a change: what shows that the thing is still as before. | no |
| Do | How to make, change or remove the thing. | yes |
| Check | What shows that the thing is as declared. It also gives the outputs that later pages use. | no |

An implementation gives an **instruction** as data
([Instruction](../../apis/core/interfaces/protocol.yaml)): a title, and commands
or files in order, each with the host where it belongs. The core makes the
Markdown and the shell from it. For example, this instruction:

```yaml
title: Create the network
about: The mark of its owner is part of the call.
do:
  - run:
      - netctl
      - create
      - later: values/name
      - parts:
          - owner=
          - later: owner
    gives: id
```

becomes this part of a page:

````markdown
### 2. Create the network

The mark of its owner is part of the call.

```sh
page build/Network/data DATA_NAME OWNER &&
take DATA_ID netctl create "$DATA_NAME" "owner=$OWNER" &&
save DATA_ID &&
echo ok
```
````

## Rules

### Who provisions

- **RUNBOOK-1** Bootwright MUST take who provisions only from
  `Environment.spec.provisioning`: `git update` from the supplied folder, and
  every other command from the head commit of `blueprint`. No flag replaces it,
  so Git always says who changes the platform.
- **RUNBOOK-2** With `runbook`, Bootwright MUST refuse these commands before any
  effect (`runbook.people-provision`). Every other command works, also these
  with `--dry-run`, and a session in which a person acts.

  | Refused | Because it |
  | --- | --- |
  | `apply`, `destroy`, `operation resume` | Runs steps |
  | `maintenance replace`, `maintenance resume`, `maintenance recover` | Changes a cluster |
  | `machine enroll`, `machine discover`, `machine power`, `machine media eject`, `machine bmc restart` | Changes a machine |
  | `secret rotate`, `secret enroll`, `git repair-access` | Changes a login in a product |

- **RUNBOOK-3** The start page MUST say who provisions. With `both` it also
  says: use the runbook only while nobody runs `apply`, and what was changed by
  hand the next `apply` finds and shows ([plan](plan.md)).
- **RUNBOOK-28** The start page MUST say how somebody else goes on with a
  platform that stands: with its context, or with one that a backup restored.
  Then "Reach it" and "Check" of each page fill the other variables. None of
  this makes a new value or changes the platform.
- **RUNBOOK-44** The last step of the start page, and of each change, MUST be
  `recovery backup` (DEC-85).

### What a runbook holds

- **RUNBOOK-4** Bootwright MUST write a runbook only for input that passes every
  stage of `validate`, and only from the input tree and the catalog. The same
  input, packages and build give the same bytes on every host.
- **RUNBOOK-5** `build/` MUST hold each step that `apply` would run for this
  input in a new context where nothing exists yet, once and after its needs. A
  step of a Secret stands on the start page instead, with the command that gives
  it a value: `secret generate`, or `secret set` for one that a person brings.
- **RUNBOOK-6** When a step needs an implementation without the feature
  `runbook`, Bootwright MUST refuse the command (`interfaces.unsupported`), name
  each such object with its extension, and write nothing. A runbook with a gap
  never exists.
- **RUNBOOK-7** After a person followed every page, `observe` of each step MUST
  answer `present` for the request that `apply` would have for it. Only these
  may differ from an `apply`: native ids, random values, times, and what a
  declared tag or channel names on that day.
- **RUNBOOK-8** For a flow, the core MUST ask the `runbook` of the
  implementation for each operation, in the order of the
  [flow](../core/interfaces.md#flows), and end the step with the one for
  `observe`. What the core does itself it writes itself:

  | Part | The page says |
  | --- | --- |
  | A value that the core makes, such as the SSH host keys of a system (OS-24), the random path of private media (SERVICES-39) or an install id | The command of a common tool that makes it. The request holds its path. |
  | A file to download | Where it comes from, how to verify it as `apply` would ([downloads](../infra/downloads.md)), and where to put it. |
  | A tag that `apply` resolves | How to read its digest, which every later instruction then uses. |
  | A login and the host key of a machine | For a machine of others: how to compare the key with the one that its owner gives. For an installed one: to trust exactly the key that was made for it. |
  | A new key of an installed machine | How to add its public part, to log in with it alone, and only then to remove the old one (SECRETS-103). |
  | A `k8s` step | Its rendered resources as files, or how to render them when a value comes later. Then how to apply them, and each `ready` check as a command. |
  | A `placeSecrets` step | How to create each Secret from the variables. |
  | An `ansible` step | How to run the playbook of the package, with its inventory and its values, and then its observer. |
  | Content for a Git repository | The commit to make and to push. A folder that is there already stays as it is (GIT-32). |
  | A comparison between two operations | What to compare, and to stop when it differs. |

### Instructions

- **RUNBOOK-9** An instruction MUST change a product only with the tools that the
  spec of its extension names (EXTENSIONS-24), and never run code of the
  extension. To read, compare and copy, it may use common programs. The start
  page lists every program that the person needs on their host. Where a program
  must have a version, also on a machine, an instruction checks it before the
  first one that needs it.
- **RUNBOOK-10** The words of a command MUST pass as data. The core quotes each
  one for the shell, on the host of the person and on a machine, so that no name
  and no value can become a command or end a line of the page. A value for a file
  that a tool reads as settings, such as the account for `ssh`, is refused when a
  character has a meaning there.
- **RUNBOOK-37** No page and no file beside a page may hold a value of the input
  or a value that a run gives. It MUST name a variable. The names of the objects
  are no values: they stand in titles, paths and links. The name of a variable
  comes from the object and the value. When two would be equal, or a shell or a
  tool gives the name a meaning, the kind goes in front.
- **RUNBOOK-38** An implementation MUST name each value of its request in
  `values` of its answer, and use it in an instruction only as a `Later`. Two
  requests that differ only in such values give the same instructions.
- **RUNBOOK-39** One block of the start page MUST set every variable that no page
  gives. It says `ready`, or what is missing, and without `ready` no page works. It
  holds no secret, only the command that reads it from the keyring. A person can
  put the command of another vault there. A change has a block of its own, and one
  shell takes the block of one runbook only.
- **RUNBOOK-11** When an instruction uses a value that no earlier instruction, no
  `values` and no part of the core gives, Bootwright MUST refuse the runbook
  (`runbook.invalid-instruction`) and name both.
- **RUNBOOK-29** A command of a page MUST NOT start while one of its variables is
  empty. It names the empty one. Each block reads its secrets again.
- **RUNBOOK-12** A runbook MUST hold no secret value. An instruction gives a
  secret to a tool as a private file or on standard input. Bootwright MUST refuse
  one that makes it a word of a command, as SECRETS-3 does for a run, that puts a
  `Secret` manifest beside the page (SECRETS-75), or that keeps an answer which a
  secret can be in without saying whether it is one. The code is
  `runbook.invalid-instruction`.
- **RUNBOOK-41** The commands MUST keep a secret only in a variable that no other
  program gets, in a private file in memory that goes with the shell, and in the
  keyring. A secret that a page makes goes to `secret set` before another
  instruction needs it. Only what a tool of the vendor reads or writes in a
  folder of its own lies in `$WORK`. The start page says so, and when to delete
  that folder.
- **RUNBOOK-40** The commands MUST judge the result themselves: a block stops at
  the first command that fails or gives another answer than it must, and a block
  that worked ends with `ok`. Only what the instruction names (`saysNo`) means `no`.
  Any other failure of a question (a broken connection, a missing tool, Ctrl-C)
  stops it too (SAFETY-3). A person judges only what no command can see,
  such as the fingerprint of a machine of others.
- **RUNBOOK-43** What changes or removes a thing MUST begin with an instruction that
  stops unless the thing is absent or has the mark of `owner` (SAFETY-2).
- **RUNBOOK-13** For an instruction with an effect of the class `data-loss` or
  `trust`, the page MUST show the effect before the command: what is lost or
  trusted, and how to see that it is the right thing. It has the class that the
  plan would show (SAFETY-25).
- **RUNBOOK-14** An instruction MUST be safe to follow again. A value that it
  makes stays the first one, a secret as well as a random one. What makes a secret
  runs only while Bootwright does not have it. So a person can go on after an
  interruption, as `apply` does.
- **RUNBOOK-15** An instruction without a command is work by hand, such as
  putting a cable into a host. The start page MUST list each page that has one.

### In Git

- **RUNBOOK-16** With `runbook` or `both` in the supplied folder, `git update` of
  `blueprint` MUST write the runbook into this folder after the consent, and then
  commit the folder. The preview names the pages and the change.
  `context init` commits its folder as it is.
- **RUNBOOK-25** Bootwright MUST work out what changed from the runbook of one
  commit, and not from another one that lies in the folder. A commit without a
  runbook stands for its input files.

  | Command | Former runbook |
  | --- | --- |
  | `git update` | The one of the synced head |
  | `runbook --base <commit>` | The one of this commit |
  | `runbook` in a Git clone | The one of the commit that is checked out |
  | `runbook` in another folder | The one in the folder |

- **RUNBOOK-34** Bootwright MUST refuse a `--base` that is not in the history of
  the commit that is checked out, or of the one that is being merged into it
  (`cli.usage`). Else the change would take back what others merged since. The
  message says to fetch or to merge that commit first.
- **RUNBOOK-17** Bootwright MUST never change, move or delete a file below
  `notes/`. `git update` copies a note that the head has and the folder lacks
  into the folder, so that a folder that never had the runbook removes none. A
  person deletes a note with Git.
- **RUNBOOK-30** The runbook names the folders on a machine (STATE-116) as a
  context with the name of the `Environment` does. So with `runbook` or `both`,
  `git update` MUST refuse in a context of another name (`runbook.other-name`).
- **RUNBOOK-18** Bootwright MUST write everything but `changes/` and `notes/`
  anew each time, and remove the page of an object that is no longer declared.
  Each page says so in its first lines: what a person corrects there is lost.
- **RUNBOOK-19** When a step of the plan is new, changed or gone since
  `input.yaml` of the former runbook, Bootwright MUST add one change, with the
  next number. This build makes both plans, with the packages of both
  (`packages.not-in-catalog`). In both, each Git server of the former input
  runs (ENGINE-58).
- **RUNBOOK-31** A change MUST hold everything that a person needs, also the
  start text, the shell functions and how to reach each machine. It has no link that leaves its folder,
  because a later commit can rewrite what lies there.
- **RUNBOOK-20** Bootwright MUST never rewrite or remove a change of the former
  runbook. One that only the folder has is not published yet, so it is written
  again. Two branches that both add a change get the same number, so that Git
  reports a conflict and nobody merges two changes that do not know each other.
- **RUNBOOK-21** A change MUST hold for each object what `apply` would do, by
  the [change class](../api/objects.md#change-classes) of each changed field:

  | The input files | The change says |
  | --- | --- |
  | Have a new object, or a step is new | How to make it, as in `build/`. |
  | Changed a `live` field | How to change the thing in place, from the former value to the new one. |
  | Changed a `live` field that the implementation cannot change (PLAN-70) | That `apply` would block it, and what is missing. |
  | Changed an `initial` field | That nothing is to do now. |
  | Changed an `immutable` field | That `apply` would refuse it, and what is lost. How to remove the thing with its [dependents](destroy.md#what-counts-as-a-dependent), in the order of `destroy`, and how to make all of them again. |
  | Changed a value that Git owns since the hand-off (BINDINGS-24) | That a person changes it in the Git repository, and in which file. |
  | No longer have an object | How to remove it, in the order of `destroy`, because `apply` never does (APPLY-1). |

- **RUNBOOK-35** A page of a change MUST begin with "Look first": the check for
  the former input. When it succeeds, the change is still to do. When it fails
  and "Check" succeeds, the change is done already, by a person or by `apply`.
  When both fail, the page says to stop. It also says: who stopped in the middle
  of this page skips "Look first" and begins again with "Do".
- **RUNBOOK-36** Before a removal, a change MUST show how to see who uses the
  thing in the product, as DESTROY-6 asks, and say to stop at a user that it does
  not name. The input files alone hide a real user whose reference was removed.
- **RUNBOOK-32** The removal of objects that are no longer declared MUST be the
  last part of a change. One exception: what the new input uses again, such as
  a name, an address with its port or a disk, is removed before the page that
  uses it. The change says what does not work until that page is done.
- **RUNBOOK-33** When `input.yaml` of the former runbook has a form that this
  build does not know, the change MUST say so (`runbook.former-unreadable`). It
  names each object that is new, gone or in both, and the pages of `build/` at
  its own commit. A person makes only what is absent, removes nothing by it, and
  stops at a thing whose "Check" fails: then they compare the two `input.yaml`.
- **RUNBOOK-22** When only the build or the version of an extension changed, and
  not the input files, Bootwright MUST write the pages anew without a change, as
  a new version changes no step that is done (EXTENSIONS-10).
- **RUNBOOK-23** When `runbook/` holds files besides `notes/` and no `input.yaml`,
  when the former one is no YAML, or when the folder cannot be written,
  Bootwright MUST refuse and change nothing (`runbook.folder-unusable`).

### The command

- **RUNBOOK-24** `runbook --from-dir <dir>` MUST read the input files of that
  folder, write the runbook into `<dir>/runbook/`, and change no other file. It
  ends with the pages and the change that it wrote.
- **RUNBOOK-42** `runbook --output-dir <dir>` MUST write the head of the
  `blueprint` copy of the context into a new or empty folder, and the runbook for
  it. It changes nothing in the context.
- **RUNBOOK-26** With `--check`, `runbook` MUST write nothing, and end with
  `runbook.differs` and the name of each file that it would write, change or
  remove. With `--base` this also finds a change of that commit that the folder
  lost, for example with a `git revert`.
- **RUNBOOK-27** `validate`, `apply` and `status` MUST show the note
  `runbook.outdated` when `blueprint` holds a runbook for other input, or holds
  none although `provisioning` asks for one.

## Working with it

| You want to | Do |
| --- | --- |
| Start | Set `provisioning` in the `Environment`. `bootwright git update --from-dir .` then writes the runbook and commits it with the input files. Or run `bootwright runbook --from-dir .` in a clone of `blueprint`, and commit with Git. |
| Change something | Change the input files, not the pages. Write again and commit: the review shows the input, the new pages and the change to follow. |
| Work in a merge request | Write with `--base origin/main`, the target branch: the branch then adds one change, however many commits it has. When others merged first, merge the target branch, settle the input files and your notes, and write again in the same way. The pipeline runs the same command with `--check`. |
| Take a change back | Revert only the input files, and write again. People may have followed the old change, so the way back is a new one. |
| Follow it | Read `runbook/README.md` at the commit that you want to build, from top to bottom. Note in `notes/` what is done. |
| Replace a secret | No input file changes, so there is no change to follow. `bootwright secret describe` names what uses it. The column "Renew" in the spec of each extension says how its product takes a new value. |
| Get a runbook without keeping it in Git | `bootwright runbook --output-dir <dir>`. |
| Correct a page | The page is wrong for everybody: correct the extension or the add-on. Until then, write it down in `notes/`. |
| Let Bootwright take over | Set `provisioning: apply`. `apply` looks at each thing and shows what people changed. It needs the context, or its backup. |
| Let people take over from Bootwright | Finish or end each open operation first. Then set `provisioning: runbook`. |
| Stop keeping a runbook | Set `provisioning: apply`, and delete `runbook/`. |

A runbook covers what follows from the input files. Restarting and restoring
what stands is in the
[handover guide](../../knowledge_base/operations/handover.md).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `runbook.people-provision` | refused | RUNBOOK-2 | Follow `runbook/` of `blueprint`. Or set `Environment.spec.provisioning` to `apply` or `both`, and run `bootwright git update`. |
| `runbook.invalid-instruction` | refused | RUNBOOK-11, RUNBOOK-12 | It is a fault of the extension or the add-on that the message names. Take another version of it (`bootwright extension list`), or report it. |
| `runbook.folder-unusable` | refused | RUNBOOK-23 | Move your own files out of `runbook/`, restore the folder from Git, or make it writable. Then run `bootwright runbook --from-dir <dir>`. |
| `runbook.other-name` | refused | RUNBOOK-30 | Give the `Environment` the name of the context, or use a context with the name of the `Environment`. Or set `Environment.spec.provisioning` to `apply`. |
| `runbook.differs` | blocked | RUNBOOK-26 | Run the same `bootwright runbook` without `--check`, and commit the result. |
| `runbook.outdated` | note | RUNBOOK-27 | Run `bootwright runbook --from-dir <dir>` and commit the result. With `provisioning: apply` and no use for the runbook, delete `runbook/`. |
| `runbook.former-unreadable` | note | RUNBOOK-33 | The new change cannot say what differs. To get a full one, write the runbook for your last change with the former build first, and only then change the form of the input files. |

## Fields

`Environment.spec.provisioning` is in [Environment](../../apis/core/Environment.yaml).
The operation `runbook` is in [Object](../../apis/core/interfaces/Object.yaml),
which every interface has.
