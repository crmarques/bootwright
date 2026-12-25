---
name: parallel-work
description: Give a Bootwright change its own worktree, coordinate with other sessions, land it on the integration branch and run the full gate once. Use before the first edit, when landing, and when a landing or a gate failed. Not for read-only work.
---

# Parallel work

The integration branch is `refactoring`. The helper names it in one line
([scripts/work](scripts/work), `TARGET`).

## Start

```sh
main=$(git worktree list --porcelain | sed -n '1s/^worktree //p')
git worktree add -b work/<task> "$main/.worktrees/<task>" refactoring
```

The path is below the main checkout. A worktree inside another one is lost when
the outer one is removed.

One worktree per change, and one owner who commits and lands it. If the task has
helpers, they report to the owner. Reuse the worktree for repairs.

Look at `git worktree list` for other work under way. If another session may
change the same files or land soon, ask it: which files, and who lands first
(`ListAgents` and `SendMessage` in Claude). A worktree alone proves no activity.

## Land

1. Commit. A change to code, a script or a check then gets a review by somebody
   who did not write it, unless this diff had one: `/code-review medium` in
   Claude, which starts its own reviewers, or a reviewer through
   [task routing](../task-routing/SKILL.md). Repair what is real.
2. Rebase on the integration branch and solve conflicts there, with the work of
   others intact.
3. Run `.agents/skills/parallel-work/scripts/work land` in your worktree. It runs
   `make focus`, then moves the integration branch forward. It refuses when your
   tree or the checkout of that branch has uncommitted changes, or when the
   branch moved meanwhile.
   - Your check failed: repair and commit in the same worktree.
   - The branch moved: rebase, look at what came in, and land again.
   - The other checkout has changes: they belong to another session. Ask it, and
     never stash, commit or move them.
4. Tell the sessions that wait for you the new commit.

## The full gate

It runs once for the combined result, not once per task. After your last landing,
run `.agents/skills/parallel-work/scripts/work verify` in the same worktree. It
runs `make verify` (the checks and the race detector) on the tip of the integration branch, and ends at once if that
commit has passed before. Others can land meanwhile, because it holds no lock on
the branch.

If another session still has a task to land, leave the gate to it and say so in
your report. A session that was left the gate runs it also when it lands
nothing itself. Repair **every** failure, also one that you did not cause: one
commit per defect, in your worktree, then land and verify again. Never weaken a
check to pass it.

## End

Report the landed commit, the checks that ran and what is still pending. Then
remove your own worktree and branch, never those of another session. No step here
allows a push or live access.
