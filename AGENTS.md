# Working on Bootwright

Read [specs/README.md](specs/README.md) for the intent, then the one row of
your task in [specs/index.md](specs/index.md). [PLAN.md](PLAN.md) says what the
first version does and what comes later. Do not load more to be sure.

| Folder | Holds |
| --- | --- |
| `specs/` | What Bootwright must do |
| `apis/core/` | The kinds and interfaces, as data |
| `internal/`, `cmd/` | The core, in Go. It names no product |
| `runtime/` | The launcher and the helpers for Python modules |
| `extensions/`, `addons/` | One folder per product: descriptor, Python, content, tests |
| `examples/` | Input files that must stay valid |
| `knowledge_base/` | How products behave, and why things are as they are |

Go commands go through `./scripts/go`. Run the smallest test while you edit, for
example `./scripts/go test ./internal/plan` or
`python3 -I scripts/test-python.py extensions/rhel`. `make -j check` is the whole
gate. A landing runs it.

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

Start a subagent only through task routing. It names the model and the effort.
**If you are a subagent,** finish your assignment yourself. Do not delegate
again. Report results, checks and blockers.

## Always

- Stay within the requested outcome. Preserve work that is not yours.
- Prefer less: a smaller rule, a shorter function, no option that nobody asked
  for. Features under "Later" in the plan are not prepared for.
- When no rule covers the case and the request does not settle it, or when two
  rules disagree, stop and propose the rule. Never decide it in code.
- For an error text or a symptom, search the knowledge base first.
- Run independent checks at the same time, and a long one in the background.
- Read the whole diff before a commit. One commit per change: a short
  Conventional Commit subject, a body with what changed, why, and each check
  with its result, then `Refs:` with the spec. No attribution trailer.

## Keep operations separate

Use synthetic fixtures. Keep private inventories, credentials, controller
state, logs and backups out of tracked content and Git metadata. Run live
commands, use real credentials, publish or remove resources only when the
operator asks for that action and scope. A request to edit or test code grants
no access to a live platform. A permission setting of a client is no consent.

[CLAUDE.md](CLAUDE.md) imports this file, and Codex reads it directly. Keep it
below 4 KB and a skill below 5 KB. When an agent went wrong, write what it did not
know where it belongs, and delete a line that agents no longer need. Personal
settings stay local.
