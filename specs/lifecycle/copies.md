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
| Some machines, or a whole site | `forget --name` with the lost machines, `capture`, `apply` |
| Everything but the controller | `destroy --all` for what still answers, `forget --all` for the rest, `capture`, `apply` |
| The controller too | `import` of the last [`export`](context.md#export-and-import), then the same |

It is always the same context. So everything that survived is still known as ours, and the
units that use a lost one are [connected again](build.md#connecting-again). New hardware
gets its new addresses and disks in the input files before the `apply`. A disk that still
has old content needs `onInstall: overwrite`.

A new build brings back what the input files and the repositories say. It does not bring
back data: volumes, buckets, and of the Git server everything but the repositories, such
as accounts, issues and tokens. They need the backup of their vendor.

The controller stands at another site than the Git server, or both can be lost together.
Then only the copies in the last export are left, and they are as old as it.

## Rules

- **COPIES-1** From the first push on, Bootwright MUST fetch the branch of each
  `GitRepository` every 15 minutes, by a timer of `systemd` on the controller, with
  `context fetch`, and after each push and each `capture` of it. So a copy is never older
  than the record. It uses only the read login and changes nothing on the platform.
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
  of that at its end, and that the timer starts the present build of Bootwright. When this
  fails, the command gives a note (`copies.no-timer`) and does not fail: the platform
  never needs the timer.
- **COPIES-7** When a `GitRepository` has a copy, and no record or a server that does not
  answer, `capture` MUST take its content from the copy, and say how old that is.
- **COPIES-8** Before `apply` makes a repository of which a copy exists, it MUST refuse as
  long as `gitops-repos/<name>/` is not the content of the copy (`git.behind`). Else the
  build would take back what people changed in Git.
- **COPIES-10** The first push to such a repository MUST bring the copy, and on top of it
  the commit of GIT-90 when it adds a file, both at once. So the history goes on.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `copies.refused` | COPIES-2: a note | Look at the named repository on the server. When somebody changed its history on purpose, delete the copy with the command that the message shows, and fetch again. |
| `copies.old` | COPIES-4: a note | Run `bootwright context fetch` and read the reason. |
| `copies.no-timer` | COPIES-6: a note | Remove the cause that the message names, then run `bootwright context fetch`. |
