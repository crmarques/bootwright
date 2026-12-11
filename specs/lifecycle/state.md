# State

This file covers what a context keeps on the controller and how that state changes: `foundation` and its commits, the two marks, the records and the operations. It also covers the commands that read this state (`status`, `logs`, `get`), the `context` commands, and backup and restore. It says what comes back on a new controller that has no backup.

- **Area:** `state` (rules `STATE-n`, codes `state.*`)
- **Owns:** what a context holds; the context id and the context name; `foundation` and how commits reach it; `context update`; the applied mark and where the marks live; records as a cache; operations and their logs; `status`, `logs`, `get`; the `context` commands; `context backup` and `context restore`; what comes back on a controller without a backup.
- **Related:** [plan](plan.md), [apply](apply.md), [destroy](destroy.md), [safety](safety.md), [input](input.md), [git](../gitops/git.md), [compatibility](../gitops/compatibility.md), [secrets](../trust/secrets.md), [trust](../trust/trust.md), [access](../trust/access.md), [controller](../base/controller.md), [cli](../cli/cli.md), [output](../cli/output.md), [commands](../cli/commands.md)

## Scope

- The step model, what a record holds, the request and the observation answers: [plan](plan.md).
- Ownership proof, taking back, claims, holds, the commands that an operation makes busy, and the classes of sensitive effects: [safety](safety.md).
- Sync back, the sync timer, publish, import and the `git repo` commands: [git](../gitops/git.md).
- When the compatible mark moves: [compatibility](../gitops/compatibility.md).
- The keyring, produced values and the `secret` commands: [secrets](../trust/secrets.md).
- The catalog, and which content sources an operation records: [trust](../trust/trust.md).
- `SessionAccessPolicy` and the `policy` commands: [access](../trust/access.md).
- Where logs are kept on the host, and the timer units that `install` prepares: [controller](../base/controller.md).
- How a command picks its context (`--context`), questions and attended commands: [cli](../cli/cli.md).
- Text and JSON output, outcomes and exit codes: [output](../cli/output.md).
- When a record is dropped, and `forget`: [destroy](destroy.md).

## Model

A context is one isolated working set on the controller for one environment.
One controller may hold many contexts. Each context has a name and a context id.

| Item | What it is | Can it be rebuilt? |
| --- | --- | --- |
| context name | A DNS label that people use. Unique on the controller. | It is chosen again. |
| context id | `ctx-` and 32 hex digits. Proves ownership through the owner mark. | No. It is in the backup. |
| copies | `foundation` and each GitOps repository, with the applied mark and the compatible mark as Git refs. | From the Git server, by `import`. Commits that the server never got are lost. |
| keyring | Secret values and produced values, encrypted. | No. It is in the backup. |
| records | One per step. | Partly, by taking back marked things. Intents and hardware identities are not. They are in the backup. |
| host-key trust | The SSH host keys of machines. | No. It is in the backup. |
| operations | Id, command, account, scope, pinned commits, acceptance id, outcome per object, content sources used, log. | No. History only. |

The catalog and the claims on physical machines belong to the controller, not
to a context. All contexts on the controller share them.

Truth about the world comes from observation. Records only say what this context
did and where the native objects are. The desired state is in the copies.

```
$ bootwright status
context cloud-platform   id ctx-5d0c3e9a1f7b4c2e8a6d0b9f3e1c7a24   last backup 2 days ago, records changed since
operations
  op-42  apply    running    since 10:41   foundation 7f3a2c1
  op-41  apply    failed     ended 09:58   1 failed, 2 blocked, 31 done
repositories
  foundation    in-sync  synced 10:40   head 7f3a2c1   applied 91b0d4e (op-40), 2 commits not applied
  infra-basic   in-sync  synced 10:40   head 1c9e0aa   applied 1c9e0aa   compatible 1c9e0aa
hand-off
  ocp-east  infra-basic  done      ocp-west  infra-basic  done      hub-east  management  not yet
next
  bootwright logs --operation op-41
```

## Rules

### The context

- **STATE-1** When `context init` runs without `--from-git`, Bootwright MUST
  make a new random context id of `ctx-` and 32 lower-case hex digits.
- **STATE-2** Bootwright MUST keep the context id of a context unchanged for
  the whole life of the context, `context backup` and `context restore`
  included.
- **STATE-3** If a context with the same name or the same context id already
  exists on the controller, Bootwright MUST refuse `context init`, and
  `context restore` without `--replace`, before any change
  (`state.context-exists`).
- **STATE-4** Bootwright MUST NOT write the records or the operations to a Git
  repository.

The context id, the keyring and the host-key trust never go to Git either
([safety](safety.md), [trust](../trust/trust.md)). A new context with the name
of a deleted one gets a new context id, so it sees the old context's native
objects as `foreign`. The context id is not a secret: every owner mark carries
it. Write it down away from the controller. A controller without a backup
needs it.

- **STATE-5** `context use` MUST set the current context for the operator's
  own account and MUST NOT change the current context of another account.
- **STATE-6** `context list` MUST show each context of the controller with
  its name, its context id, whether it is the current context of the
  operator's account, and whether its keyring and copies can be read.
- **STATE-7** If Bootwright cannot read the keyring or a copy of one context,
  it MUST NOT refuse a command of another context for that reason.

### `foundation` and its commits

- **STATE-8** When `context init` runs with `--from-dir`, Bootwright MUST
  create `foundation` with one commit whose tree equals the folder.
- **STATE-9** When `context init` runs without `--from-dir` and without
  `--from-git`, Bootwright MUST create `foundation` with one commit that holds
  no file.
- **STATE-10** `context init` MUST NOT validate the input files. `validate` and
  the lifecycle commands judge them ([input](input.md)).
- **STATE-11** When `context update --from-dir` runs, Bootwright MUST make the
  tree of the copy equal to the folder, as one commit on its branch.
- **STATE-12** Before it commits, `context update` MUST show the objects that
  the commit adds, changes and removes, compared object by object.
- **STATE-13** If the folder's tree equals the head of the copy, `context
  update` MUST end without a commit and say that nothing changed.
- **STATE-14** `context update` MUST record the operator's local account as
  the author of the commit, and `--message` as its message when given.

Because the comparison is object by object, a changed comment shows as "no
object changed". The commit is still made, because the tree differs.

- **STATE-15** If `--repository` names a GitOps repository and `--local` is
  not given, `context update` MUST refuse before any change
  (`state.local-required`).

After the hand-off, Git owns a GitOps repository, and people change it through
the Git server. A local commit to it is the repair for a lost server
([compatibility](../gitops/compatibility.md)).

- **STATE-16** While `foundation` is published and `--local` is not given,
  `context update` MUST sync back `foundation` first and make its commit on
  the synced head.
- **STATE-17** If that sync back finds `foundation` `diverged`, `context
  update` MUST refuse before any change (`git.diverged`).
- **STATE-18** While `foundation` is published and `--local` is not given,
  `context update` MUST push its commit to the Git server before it ends.
- **STATE-19** If the Git server does not answer, or refuses the push,
  `context update` MUST leave the copy unchanged and refuse
  (`git.server-required`).
- **STATE-20** Where `--local` is given, `context update` MUST commit to the
  copy only and MUST NOT contact the Git server.

A local commit makes the copy `ahead`. The next publish pushes it when it is a
fast-forward; otherwise the repository is `diverged` ([git](../gitops/git.md)).
`--local` is how the operator changes the input while the Git server is down,
for example to repair the cluster that runs it.

- **STATE-21** Bootwright MUST NOT publish `foundation` while no
  `GitRepository` named `foundation` is declared.
- **STATE-22** Bootwright MUST NOT make a commit in `foundation` except
  through `context init` and `context update`.

Once `foundation` is published, a person may also commit through the Git
server, for example by a merged merge request. Sync back brings that commit to
the copy. A commit changes nothing on the platform until an operation pins it
(`PLAN-1`). To roll back, a person commits a revert and runs `apply`. Whoever can
write to `foundation` administers everything that Bootwright drives
([trust](../trust/trust.md)).

### The marks

- **STATE-23** When an `apply` without scope flags ends with every object
  done, Bootwright MUST move the applied mark of each repository to the last
  commit that the operation made in it, or to the pinned commit when it made
  none.
- **STATE-24** Bootwright MUST NOT move the applied mark at the end of any
  other operation.
- **STATE-25** Bootwright MUST NOT read the applied mark to make a decision.
- **STATE-26** Bootwright MUST keep the applied mark and the compatible mark
  as Git refs in the copy and MUST NOT push them to a Git server.

The applied mark is information for people: `status` and `git repo log` show the
commits after it as "not applied". [Compatibility](../gitops/compatibility.md)
says when the compatible mark moves.

### Records

- **STATE-27** If Bootwright cannot read a record, it MUST treat the step as
  `unknown` until an observation answers.

Every effect rests on an observation (`SAFETY-1`). A lost or old record costs
an observation, not the environment. A marked thing without a record is taken
back under the acceptance id ([safety](safety.md)). [Plan](plan.md) says what a
record holds, and [destroy](destroy.md) when it is dropped. A record names a
Secret only by its version id ([secrets](../trust/secrets.md)).

### Operations and logs

- **STATE-28** Bootwright MUST give every operation an id that is unique in
  its context.
- **STATE-29** Bootwright MUST record for each operation its command, the
  local account that ran it (the invoking account under `sudo`), its scope
  and flags, the commits it pinned, its acceptance id when it had one, its
  start and end times, and the outcome of each object.
- **STATE-30** Bootwright MUST write the log of each operation while the
  operation runs.
- **STATE-31** Bootwright MUST NOT read a log to make a decision, so a lost
  log changes no outcome.
- **STATE-32** Bootwright MUST keep every operation record until the context
  is deleted.

Several operations of one context may run at the same time on different
objects ([safety](safety.md)). Each has its own id and its own log. A log never
holds a secret value (`SECRETS-1`).

### `status`, `logs`, `get`

- **STATE-33** `status`, `logs` and `get` MUST read only the state of the
  context on the controller and MUST NOT contact a Git server or a native
  object.
- **STATE-34** `status`, `logs` and `get` MUST NOT wait for a hold or for an
  operation.
- **STATE-35** `status` MUST show the context name and context id, the
  running operations and the last finished operation with the account that
  ran each, the outcome of each object that is not done, and the next command.
- **STATE-36** `status` MUST show for each repository its state at the last
  sync back, the time of that sync back, its head, its applied mark with the
  number of commits after it, and its compatible mark.
- **STATE-37** `status` MUST show for each cluster and repository whether the
  hand-off happened.
- **STATE-38** `status` MUST show the time of the last `context backup`, and
  whether the records or the keyring changed since then.
- **STATE-39** `logs` MUST print the log of the operation that `--operation`
  names, or of the most recent operation when the flag is absent.
- **STATE-40** Where `--follow` is given, `logs` MUST keep printing the log
  of a running operation until that operation ends.
- **STATE-41** `get` MUST list the selected objects of the kind from the head
  of the copy of `foundation`, each with its outcome from the records.
- **STATE-42** Where `-o yaml` is given, `get` MUST print each declared
  object with what Bootwright recorded about it: its outcome, its native ids
  and the last operation that acted on it.

A selector of `get` that matches nothing gives an empty list. To compare the
records with the world, the operator uses `diff --observe` ([plan](plan.md)).
`get --kind Secret` never shows a value.

### Deleting a context

- **STATE-43** If a context still has a record of a native object that it
  owns, `context delete` MUST refuse before any change (`destroy.in-use`).
- **STATE-44** `context delete` MUST list, in its `data-loss` effect, each
  repository whose copy holds commits that the Git server lacks, a repository
  that was never published included.
- **STATE-45** When `context delete` ends, Bootwright MUST have removed the
  context's copies, keyring, records, operations, host-key trust and sync
  timer.
- **STATE-46** When `context delete` ends, Bootwright MUST have removed the
  `SessionAccessPolicy` of the context ([access](../trust/access.md)).
  Rests on DEC-95.
- **STATE-47** `context delete` MUST NOT change anything on a Git server, in
  the catalog or on a native object.

The ways out of that refusal are `destroy --all`, and `forget` for an object
that cannot be reached ([destroy](destroy.md)). A new context with the same
name inherits no session grant.

### Backup and restore

- **STATE-48** `context backup` MUST write one encrypted file that holds the
  context name, the context id, the keyring, the records, the host-key trust,
  the copies with all their refs, and each catalog package that a binding or
  a `metadata.yaml` of the copies names.
- **STATE-49** `context backup` MUST take the passphrase that encrypts the
  file at the question or on standard input, never on the command line.
- **STATE-50** `context backup` MUST NOT put operations, logs or catalog
  artifacts in the file.
- **STATE-51** When an operation that created a native object ends, or a
  command that changed the keyring ends, Bootwright MUST give the note
  `state.backup-due`.
  Rests on DEC-85.

The backup holds what Git and the vendors cannot give back. OS media,
installers and client tools are artifacts: the operator adds them to the
catalog again on a new controller ([trust](../trust/trust.md)). Keep the file
away from the controller.

- **STATE-52** If `context restore` cannot decrypt or read the file, it MUST
  refuse before any change (`state.backup-unreadable`).
- **STATE-53** The `trust` effect of `context restore` MUST state that the
  controller that made the backup is retired and will never run again;
  accepting its acceptance id is that confirmation.
- **STATE-54** `context restore` MUST add to the catalog each package of the
  file that the catalog does not hold.
- **STATE-55** After `context restore`, Bootwright MUST treat every step as
  `unknown` until an observation answers.
- **STATE-56** Where `--replace` is given and a context with another context
  id has the backup's name, `context restore` MUST refuse before any change
  (`state.context-exists`).
- **STATE-57** Where `--replace` is given and a context with the backup's
  context id exists, `context restore` MUST replace the keyring and the
  records of that context and MUST NOT change its copies.

`context restore` is a `trust` effect: this controller becomes the owner of
everything that carries the context id. Two controllers must never own one
context id, because both would act on the same native objects. Because every
step is `unknown` after a restore, the first `apply` observes everything, so a
backup that is older than the world is safe. A thing created after the backup
carries the owner mark and has no record, so the plan offers to take it back.
`--replace` is the way back for a context whose keyring cannot be read
([secrets](../trust/secrets.md)).

### A controller without a backup

- **STATE-58** `context init --from-git <url> --owner-id <id>` MUST create a
  context with the given context id and a copy of `foundation` imported from
  the URL.
  Rests on DEC-85.
- **STATE-59** If the Git server at the URL does not answer, `context init
  --from-git` MUST refuse before any change (`git.server-required`).
  Rests on DEC-85.
- **STATE-60** `context init --from-git` MUST import a copy of each GitOps
  repository that the head of `foundation` declares and whose server answers.
  Rests on DEC-85.
- **STATE-61** The `trust` effect of `context init --from-git` MUST name the
  context id and state that no other controller holds a context with it;
  accepting its acceptance id is that confirmation.
  Rests on DEC-85.
- **STATE-62** After `context init --from-git`, the context MUST have an empty
  keyring, no records, no operations and no host-key trust.
  Rests on DEC-85.

The command is attended only: the operator types the acceptance id at the
question, and an unattended one is refused ([cli](../cli/cli.md)). The operator
reads the context id from the owner mark of any native object, with the vendor
tool. A GitOps repository whose server did not answer comes later by
`git repo import`. The first plan then works through this table.

| Thing | Without a backup |
| --- | --- |
| A thing with an owner mark | Taken back. The first plan lists each one as a `trust` effect with its native id. |
| An OpenShift cluster | Taken back by its mark. Bootwright has no identity on it until the operator stores a saved administrator kubeconfig with `secret set --of OpenShiftCluster/<name>`. Until then it stays `unknown`. |
| A system that Bootwright installed on a physical machine | Reached only with the saved lifecycle key pair (`secret set`) and after `machine trust`. Without the key it stays `unknown`. The way out is `forget` and a new install under the acceptance id. |
| A Ceph cluster | Taken back by its mark. Bootwright reaches it through its hosts, as in the row above. The operator stores its saved admin keyring with `secret set --of CephCluster/<name>`. |
| A thing that cannot carry a mark (a registration, a Ceph user) | `foreign`: its object is blocked, and Bootwright never removes it. A person removes it with the vendor tool; then `apply` creates it again. |
| Secret values | Set again with `secret set`. A value that running things already use must be the saved one. Otherwise `secret generate` makes a new value, which takes effect by the change class of its field ([plan](plan.md)). |
| Hardware identities | Read again by `machine discover`. |
| Intents of effects that cannot be observed | Lost. Their objects stay `unknown` until the operator uses `forget`. |
| Local commits that the server never got, the marks, the operations | Lost. |

## Scenarios

### STATE-S1 A first context and a change of the input

Proves: STATE-1, STATE-8, STATE-11, STATE-12.

- Given a controller where `install` has run and no context exists
- When the operator runs `bootwright context init --name cloud-platform --from-dir ./input-files`
- Then the context gets a new `ctx-` id, and `foundation` has one commit whose tree equals the folder
- When the operator edits `addon-bindings/load-balancer.yaml` and runs `bootwright context update --from-dir ./input-files`
- Then Bootwright shows `~ AddonBinding load-balancer`, asks once, and makes one commit
- And no Git server is contacted, because `foundation` is not published yet

### STATE-S2 A change while the Git server is down

Proves: STATE-19, STATE-20.

- Given a published `foundation`, and `hub-east`, which runs the Git server, is unreachable
- When the operator runs `bootwright context update --from-dir ./input-files`
- Then the command refuses with `git.server-required`, and the copy is unchanged
- When the operator runs the same command with `--local`
- Then the commit is made in the copy only, and no Git server is contacted

### STATE-S3 Status after a failed apply

Proves: STATE-23, STATE-24, STATE-33, STATE-35, STATE-36.

- Given an `apply` `op-41` where the `data-foundation` add-on run on `hub-east` failed
- When the operator runs `bootwright status`
- Then it shows `op-41` as failed, the failed and blocked objects, and `bootwright logs --operation op-41` as the next command
- And the applied mark of `foundation` has not moved, so the pinned commit counts as "not applied"
- And `status` neither contacts the Git server nor observes `hub-east`

### STATE-S4 Restore on a new controller

Proves: STATE-2, STATE-48, STATE-53, STATE-54, STATE-55.

- Given a backup of `cloud-platform` written after `op-40`, and a lost controller
- When the operator runs `bootwright context restore --from-file cloud-platform.bwbackup` on a new controller after `install`
- Then Bootwright shows the `trust` effect, which states that the old controller is retired, and asks for its acceptance id
- And the context has the same context id, and the catalog gains the packages that the bindings name
- When the operator runs `bootwright apply`
- Then Bootwright observes every step before any effect, and offers to take back the marked things that `op-41` created after the backup

### STATE-S5 A lost controller without a backup

Proves: STATE-58, STATE-60, STATE-62.

- Given a lost controller, no backup, a Git server that answers, and the context id read from the owner mark of `ocp-east`
- When the operator runs `bootwright context init --name cloud-platform --from-git https://git.example.test/platform/foundation.git --owner-id ctx-5d0c3e9a1f7b4c2e8a6d0b9f3e1c7a24`
- Then the context has that context id, an empty keyring, and copies of `foundation` and of the five layers
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists each marked cluster and Machine as a `trust` effect to take back, with its native id
- And `ocp-east` stays `unknown` until the operator stores its saved administrator kubeconfig

### STATE-S6 Deleting a context that still owns things

Proves: STATE-43, STATE-47.

- Given the context `cloud-platform` with records of `ceph-stretch` and its Machines
- When the operator runs `bootwright context delete --name cloud-platform`
- Then the command refuses with `destroy.in-use` and names the objects
- And nothing on the Git server, in the catalog or on a native object changes

## Diagnostics

`git.diverged`, `git.server-required` and `destroy.in-use` are listed in
[git](../gitops/git.md) and [destroy](destroy.md).

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.context-exists` | refused | STATE-3, STATE-56 | For `context init`, choose another name; if the context id is the same, the context already lives on this controller: use it. For `context restore`, delete the other context first, or run it with `--replace` when the context ids are equal. |
| `state.local-required` | refused | STATE-15 | Change the GitOps repository through the Git server. While the server is lost, run the same command with `--local`. |
| `state.backup-unreadable` | refused | STATE-52 | Give the right passphrase, or use a backup file that this Bootwright build can read. |
| `state.backup-due` | note | STATE-51 | Run `bootwright context backup --output-file <f>` and store the file away from the controller. |
