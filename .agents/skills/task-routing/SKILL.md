---
name: task-routing
description: Split a large Bootwright request into small tasks and give each one a worker with a fitting model and effort. Use when a request has several outcomes that can be tested apart, before spawning any subagent, and when writing a workflow script.
---

# Task routing

Only the main conversation splits, assigns and reviews. A small request that
stands alone needs none of this: do it yourself. A worker starts with an empty
context and must read again what you know already.

## Split

Read the specs or code concerned first. Then cut the request into tasks:

- One task has one domain or one extension, the rule or scenario to satisfy and
  the check that ends it (HARNESS-11). Work in two domains is two tasks, the
  core first.
- Group tiny edits that belong together. Cut a task that has two checks which
  can fail apart. Every request of a worker sends its whole context again, so
  two short tasks cost less than one long one.
- Write down for each task what it needs from another one and which files it may
  change. Two tasks that change one file are one task, or run in order.

Keep the scope of the request. A review stays read-only, and a plan stays a
plan.

## Choose model and effort

Judge how unclear the task is, how much hangs together, and what an error would
cost. The size of the diff says nothing. In doubt between two rows, take the
stronger model.

| Work | Model | Effort |
| --- | --- | --- |
| Find, list, count, extract. Nothing is judged. | haiku | low |
| Mechanical edits, docs or an inventory with an obvious check | sonnet | low |
| Routine code or tests that follow an existing pattern | sonnet | medium |
| A bounded defect or tricky edge cases under a clear rule; checking one finding | sonnet | high |
| Architecture, an interface or the protocol, behavior across modules, authorization, secrets, ownership, concurrency, records; reviewing such work | opus | high |
| A costly decision on conflicting evidence, or a failure that is hard to reproduce | opus | xhigh |

This table decides for this repository. The names are those of Claude. With
another client, take its small, standard and strongest model.

## Assign

Use the agent type `worker` (`.claude/agents/worker.md`) and pass `model` and
`effort` on every call. In a workflow script the call is
`agent(brief, {agentType: 'worker', model, effort, label})`. A worker cannot
delegate. It starts with a fraction of the context of `general-purpose`, because
it gets neither your memory nor your personal instructions: put what matters of
them into the brief. Take
`general-purpose` only when a session does not know `worker`, or a task needs
other tools. Use a fork only when the brief would have to repeat most of this
conversation: it runs on your own model.

A brief has these parts, and nothing that the worker can read in a named file:

```text
Goal: <one outcome, with the rule or scenario>
Read: <files and sections; a skill by its path>
Change: <files, or "read-only">
Known: <facts, decisions and failed attempts that no file holds>
Done when: <the check and its expected result>
Worktree: <absolute path>
```

## Run

- Start all tasks that wait for nothing in **one message**. Start each other
  task as soon as its own needs are met, not when the whole group is done.
- Tasks that only read can share a worktree. Tasks that write can share one only
  if their files differ and no check of one reads the files of another. Then you
  run the checks of the whole tree, after all of them.
- Otherwise give each its own. Create it as in
  [parallel work](../parallel-work/SKILL.md), but from your task branch. Name its
  path in the brief, let the worker commit there, and take the commits into your
  branch. With `isolation: worktree` you would not know the path for the brief,
  and nothing would bring the changes back.
- While they run, do work that they do not touch. Do not poll, and do not do a
  worker's task again.

## When a task fails

- An unsolved reasoning problem of a Sonnet worker goes to a new Opus worker,
  with the evidence and the attempts. If Opus at `xhigh` fails too, try Fable
  once or ask the user.
- Missing access or a missing rule goes to the user. No model solves it.
- Never send the same brief twice. Two failed attempts mean that the brief, the
  rule or the split is wrong.

## Finish

Read the combined diff yourself and run the checks of the whole. Work of the two
Opus rows also gets a reviewer that did not write it: give it the rule and the
diff, not your opinion.

Report in a few lines: each task with the model and effort that you requested,
the checks with their results, and what is open. If a model or effort was not
available, or you cannot confirm it, say so.
