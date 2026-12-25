# Working on Bootwright

Read [specs/README.md](specs/README.md) for the intent, then the one row of
your task in [specs/index.md](specs/index.md). The [harness](specs/harness.md)
says what to load, where a change goes and what an agent must not do
(HARNESS-11 to HARNESS-13). Do not load more to be sure.

This branch holds `specs/`, `apis/`, `knowledge_base/` and their checks, and no
code of Bootwright yet. [PLAN.md](PLAN.md) holds the order in which it comes.
For one rule, word, code, kind or field, do not open its file:
`python3 -I scripts/lookup.py PLAN-6 "owner mark" Machine.hardware`.
`make -j check` takes two seconds: run it after each edit. The landing runs
`make focus`. Some checks of the harness come with the code: never report one
that does not exist.

## Pick the way by size

| The request | Way |
| --- | --- |
| A question or a review | Read and answer. Change nothing, and make no worktree. |
| One small edit whose result is obvious | Do it yourself, then run the smallest check that can fail. |
| One behavior: a rule, a field, a command, a defect | [Spec-driven development](.agents/skills/spec-driven-development/SKILL.md) |
| Support for a product | [Extension development](.agents/skills/extension-development/SKILL.md) |
| Content for a cluster or a machine | [Add-on development](.agents/skills/addon-development/SKILL.md) |
| Several outcomes that can be tested apart | [Task routing](.agents/skills/task-routing/SKILL.md) splits it. Each part then goes one of the ways above. |

Every change is made in its own worktree and lands through
[parallel work](.agents/skills/parallel-work/SKILL.md). One that touches
privilege, secrets, ownership, deletion, trust or records also gets a
[safety review](.agents/skills/safety-review/SKILL.md).

Before you say that something works, run it if it can run, and try to break it
([verify](.agents/skills/verify/SKILL.md)). A passed check is no proof.

Start a subagent only through task routing. It names the model and the effort,
for Claude and for Codex.

**If you are a subagent,** finish your assignment yourself. Do not delegate
again. Report results, checks and blockers.

## Always

- Stay within the requested outcome. Preserve work that is not yours.
- A spec holds only what Bootwright must do. A fact about a product, a lesson or
  the reason for a choice goes to the [knowledge base](knowledge_base/README.md).
- When no rule covers the case and the request does not settle it, or when two
  rules disagree, stop and propose the rule. Never decide it in code.
- For an error text or a symptom, search the knowledge base before you diagnose.
- Run independent checks at the same time, and a long one in the background.
- Read the whole diff before a commit. One commit per change: a short
  Conventional Commit subject, a body with what changed, why, and each check
  with its result, then `Refs:` with the spec. No attribution trailer.

## Keep operations separate

Use synthetic fixtures. Keep private inventories, credentials, controller
state, logs and backups out of tracked content and Git metadata. Check
`git check-ignore` before you store local material in the worktree.
Run live commands, use real credentials, publish or remove resources only
when the operator asks for that action and scope. A request to edit or test
code grants no access to a live platform. A permission setting of a client is
no consent.

## This guidance

[CLAUDE.md](CLAUDE.md) imports this file, and Codex reads it directly. Every
session and every worker reads it, so it holds only what an agent gets wrong
without it. A procedure is a skill in `.agents/skills/`, with a link in
`.claude/skills/` and a line in [.gitignore](.gitignore). A fact that a spec
owns gets a link, not a copy. Keep this file below 4 KB and a skill below 5 KB.
When an agent went wrong, ask what it did not know, and write that where it
belongs. Delete a line that agents no longer need.

Personal settings, tool servers, hooks and overrides stay local, in
`.claude/settings.local.json`, `~/.codex/config.toml` or `AGENTS.override.md`.
