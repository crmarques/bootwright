# Copies of the repositories

- **Area:** `copies` (rules `COPIES-n`, codes `copies.*`)
- **Owns:** The copies of the platform repositories on the controller, and how they serve
  a new build after a loss
- **Related:** [repositories](../gitops/git.md), [context](context.md),
  [capture](capture.md), [destroy](destroy.md), [controller](../infra/controller.md)

## Model

After the hand-over, the platform repositories say what the clusters run. The Git server
is a part of the same platform, so it can be lost together with it. The controller
therefore keeps a **copy** of the branch of each repository, with its history.

```
 Git server ──every 15 minutes──► copies on the controller
                                      │  after a loss
                            forget ─► capture ─► apply
```

| What was lost | What the operator does |
| --- | --- |
| Some machines, or a whole site | `forget --name` with the lost machines, name the new primary of each [group](../gitops/groups.md) that lost its own, `capture`, `apply` |
| Everything but the controller | The same, with every machine except the one of the controller |
| The controller, alone or too | `import` of the last [`export`](context.md#export-and-import), then the same, also with the machine of the controller |

It is always the same context. So everything that survived is still known as ours, and the
units that use a lost one are [connected again](build.md#connecting-again). New hardware
gets its new addresses and disks in the input files before the `apply`. A disk that still
has old content needs `onInstall: overwrite`. As long as a storage cluster has a member that
is lost, it does not answer: `capture` names it, ends with exit code 1, and takes everything
else. When this member never comes back, take it out of the cluster with the tools of its
vendor. The next `capture` then takes it out of the input files too. An
add-on can also give no answer as long as something that it needs is lost. `apply` connects
it with the values that Git has, and a later `capture` takes them into its binding.

A new build brings back what the input files and the repositories say. It does not bring
back data: volumes, buckets, and of the Git server everything but the repositories, such
as accounts, issues and tokens. They need the backup of their vendor.

The controller stands at another site than the Git server, or both can be lost together.
Then only the copies in the last export are left, and they are as old as it.

## Rules

- **COPIES-1** From the first push on, Bootwright MUST fetch the branch of each
  `GitRepository` every 15 minutes, by a timer of `systemd` on the controller, with
  `context fetch`, and after each push and each `capture` of it, but not after
  `capture --check`. So a copy is never older than the record. It uses only the read login
  and changes nothing on the platform. The address comes from the input of the record, and
  the proxy from that of the last `apply` or `capture`.
- **COPIES-2** A copy MUST only move to a commit that follows its present one. Any other
  answer, such as an empty repository or another history, leaves it as it is
  (`copies.refused`).
- **COPIES-3** A fetch MUST NOT wait for a command that works on the context, and MUST
  hold up none.
- **COPIES-4** `status` MUST show for each copy the time of its last good fetch, and give
  a note with the reason when that is more than a day ago (`copies.old`).
- **COPIES-5** `export` MUST hold the copies, and `import` brings them back, but not with
  `--rebuild`. They stay when the `GitRepository` is destroyed or forgotten, until
  `context delete`.
- **COPIES-6** The timer MUST exist exactly while the context has a record of a
  `GitRepository`. Each command that changes the context, and `context fetch`, makes sure
  of that at its end, and that the timer starts the present build of Bootwright. With the
  timer goes a fetch of it that still runs, and no failed unit stays. When this
  fails, the command gives a note (`copies.no-timer`) and does not fail: the platform
  never needs the timer.
- **COPIES-9** A copy MUST remember the last commit that the input has: Bootwright made it,
  `capture` took it, or it has exactly the content of the input. Every other commit since
  is a change of people that the input lacks, also below a newer one of Bootwright.
- **COPIES-7** `capture` MUST take the content of a `GitRepository` from its copy, and say
  how old that is, in two cases: its server does not answer or has no branch, or the
  repository has no record. In the second case it first fetches once more, when a server
  and a login for it are there.
- **COPIES-8** Before `apply` or `plan` makes a repository of which a copy exists, it MUST
  fetch in the same way, and refuse in two cases. The copy has a commit that the input
  lacks, and another content than `gitops-repos/<name>/` (`git.behind`): the build would
  take back what people changed. Or a finished run that the input no longer declares uses
  the repository (`build.undeclared`): its engine would remove it.
- **COPIES-10** The first push to such a repository MUST be one commit on top of the copy
  that makes it the content of GIT-90. The folders of a run that still stands stay as the
  copy has them. So the history goes on, a change of the input counts, and nothing changes
  on what survived. This is also so when the object names another server or project now.
  `plan` and `apply` MUST say before it which files of the copy this commit changes or
  takes away (`copies.replaced`). A folder that Bootwright makes again for a run is not
  named, because its content is not known yet.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `copies.refused` | COPIES-2: a note | Look at the named repository on the server. When somebody changed its history on purpose, delete the copy with the command that the message shows, and fetch again. |
| `copies.old` | COPIES-4: a note | Run `bootwright context fetch` and read the reason. |
| `copies.replaced` | COPIES-10: a note | Compare the named files. When you want to keep them, stop here and run `bootwright capture`, or check out the newest commit of the input. |
| `copies.no-timer` | COPIES-6: a note | Remove the cause that the message names, then run `bootwright context fetch`. |
