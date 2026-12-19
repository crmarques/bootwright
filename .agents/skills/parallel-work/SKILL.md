---
name: parallel-work
description: Coordinate Bootwright implementation tasks in one local clone, including solo work. Use before editing, when merging into local main and when recovering pending verification. Skip read-only reviews.
---

# Parallel work

## Register before editing

Create one temporary branch and linked worktree from local `main` for each
independent task. Reuse them for all its changes, reviews and repairs.
If several agents contribute to one task, one owner registers, commits and
merges it. Respect explicit instructions to leave work unmerged.

From the task root, use the [helper](scripts/work) for the entire task.
Set `work` again in each new shell.

```sh
work=.agents/skills/parallel-work/scripts/work
"$work" start
```

Registration covers implementation, checks and retries. `"$work" status`
shows registered worktrees and whether a merge still needs verification.
Only participating tasks in this clone count. A parked branch or an idle
checkout says nothing about agent activity.

## Merge the task

1. Run targeted tests while editing. Sync your temporary branch with the
   latest local `main`. Resolve conflicts there, preserving others' work.
   Follow [agent guidance](../../../AGENTS.md) to inspect and commit the
   complete change. Keep the task checkout clean.
2. Run `"$work" land`. It runs `make focus` against that base, then takes a
   shared lock, rechecks both tips and fast-forwards the clean `main`
   checkout. If focus fails, fix it. If `main` advances, sync and review
   again. Retry `land` on the same branch. Never overwrite a dirty checkout.
3. After merging, the helper checks for other registered tasks under the
   same lock. If any remain, it unregisters this task. Report the merged
   commit, fast checks and pending full checks, then **stop**.

## Finish the combined checks

The last agent, including a solo agent, automatically runs `make verify`
on local `main` under the lock. This includes `make check`, race and native
tests. Report success only for the clean, unchanged commit that passed.

On failure, keep the registration. Fix **every failure**, including
pre-existing and unrelated defects. Reproduce each problem, make separate
reviewed repair commits on the same temporary branch, and run `"$work" land`
again. Repeat until verification passes or another active task takes over.
Keep checks intact. Report concrete blockers and pending verification if
you cannot proceed. This workflow grants no push or live access.

## Interruption or cancellation

Resume in the same worktree. Rerunning `land` after an interrupted merge
can finish verification without merging again. If withdrawing without
merging, run `"$work" leave`. It preserves the branch and also runs any
pending full check if you are last. If that fails, register a separate
repair task from `main`, then repeat `leave` in the withdrawn worktree.
Keep withdrawn changes out of the repair.

Resolve a stale registration only after confirming the owner has stopped,
using `leave` in that task's worktree with permission. Never remove another
task's lock or files.
