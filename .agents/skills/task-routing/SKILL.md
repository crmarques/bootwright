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
stronger one.

| Work | Claude | Codex |
| --- | --- | --- |
| Find, list, count, extract. Nothing is judged. | haiku, low | gpt-6-luna, high |
| Mechanical edits, docs or an inventory with an obvious check | sonnet, low | gpt-6.1-terra, low |
| Routine code or tests that follow an existing pattern | sonnet, medium | gpt-6.2-sol, medium |
| A bounded defect or tricky edge cases under a clear rule; checking one finding | sonnet, high | gpt-6.2-sol, high |
| Architecture, an interface or the protocol, behavior across modules, authorization, secrets, ownership, concurrency, records; reviewing such work | opus, high | gpt-6.3-astra, high |
| A costly decision on conflicting evidence, or a failure that is hard to reproduce | opus, xhigh | gpt-6.3-astra, xhigh |

This table decides for this repository. If your client does not offer a name,
take the newest model of the same family.

## Assign

The owner of this repository asks for a model and an effort on **every** call.
This is the explicit request that the tools of some clients wait for.

- **Claude:** agent type `worker`, with `model` and `effort`. In a workflow
  script: `agent(brief, {agentType: 'worker', model, effort, label})`. Take
  `general-purpose` only when a session does not know `worker`, or a task needs
  other tools.
- **Codex:** `spawn_agent` with `model`, `reasoning_effort` and
  `fork_turns: "none"`. Without the last one the worker copies this whole
  conversation and takes no model. Name `.claude/agents/worker.md` first
  under `Read`: it holds the rules of a worker. Never give a worker `ultra` or
  `persistent`, which delegate or go on by themselves.

A worker knows neither this conversation nor your memory. Let one inherit the
conversation only when the brief would have to repeat most of it. A brief has
these parts, and nothing that the worker can read in a named file:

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
  branch. Do not use `isolation: worktree`: nothing brings its changes back.
- While they run, do work that they do not touch. Do not poll, and do not do a
  worker's task again.

## When a task fails

- An unsolved reasoning problem goes to a new worker with the next stronger
  model, with the evidence and the attempts. If the last row fails too, try once
  Fable (Claude) or `max` (Codex), or ask the user.
- Missing access or a missing rule goes to the user. No model solves it.
- Never send the same brief twice. Two failed attempts mean that the brief, the
  rule or the split is wrong.

## Finish

Read the combined diff yourself and run the checks of the whole. Work of the last
two rows also gets a reviewer that did not write it: give it the rule and the
diff, not your opinion.

Report in a few lines: each task with the model and effort that you requested,
the checks with their results, and what is open. If a model or effort was not
available, or you cannot confirm it, say so.
