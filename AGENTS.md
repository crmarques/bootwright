# Working on Bootwright

Read the [overview](README.md) and the [plan](PLAN.md).
Before editing, follow [parallel work](.agents/skills/parallel-work/SKILL.md)
even when working alone. Register one temporary branch and linked worktree
per task. Keep implementation within the requested outcome. Preserve
unrelated work and inspect the diff before committing. Keep the pinned
versions and current contract unless the task changes them.

## Find the owner

- The [spec map](specs/README.md) routes behavior to the owning rule,
  field table, diagnostic and scenario. Follow the [architecture](specs/architecture.md)
  when deciding where code belongs.
- Follow the [YAML rules](specs/api/yaml.md) in code, generated files,
  command output, add-ons and documentation. Use `internal/yamlformat` for
  Go output and run `make docs-check` for files and examples.
- The [decision log](specs/decisions.md) distinguishes accepted decisions
  from proposals. State any dependency on an unresolved choice.
- The [backlog](BACKLOG.md) tracks open work by priority. Check for
  an existing outcome before adding one. A backlog entry alone does
  not authorize implementation or a live operation.
- Choose a [skill](.agents/skills/index.md) for the procedure. Search
  [knowledge](.agents/knowledge/index.md) by symptom before diagnosing a
  recurring problem. Keep examples, skills and lessons linked to the
  contract owner.

## Change one behavior at a time

1. Identify the operator outcome and the rule and scenario that prove it.
   For a changed contract, update the owning spec and any affected decisions
   first. For a defect, reproduce the existing contract's failure.
2. Write a test at the narrowest boundary that can demonstrate the outcome.
   Include refusal, interruption or replay when relevant. Name each rule or
   scenario that the test proves in a comment `// Proves: AREA-n` in Go or
   `# Proves: AREA-n` in Python. Match the
   [API](api/v1alpha1/README.md), fixtures and documentation to the contract.
3. Exercise the changed path. Inspect the full change for unintended effects
   and private material. Report the supporting rules, checks run and gaps
   that still need live evidence. Keep independent changes in separate
   commits with a short Conventional Commit subject and a reference to the
   owning spec or plan.

## Verify locally

Use `./scripts/go` for Go commands. Run the smallest relevant check while
editing. The [parallel work helper](.agents/skills/parallel-work/SKILL.md)
runs `make focus` before merging each task into local `main`. If another
task is active, report the merge and stop. The last agent runs `make verify`
on combined `main` and fixes every failure, including unrelated ones.
That run covers the `make check` requirements in the development guides.
Avoid running it separately for each task.

| Check | What it exercises |
| --- | --- |
| `./scripts/go test -count=1 ./api/v1alpha1/...` | Wire types, invalid inputs, defaults and example documents |
| `python3 -I tests/test_contracts.py -v` | Relationships in the example platform and shipped add-ons |
| `python3 -I -B tests/test_collection_units.py [FILE]` | The collection's unit tests under `ansible/collections/ansible_collections/bootwright/core/tests/unit`, each file in its own process through `tests/pytest_shim.py`; no pytest is needed. `--changed BASE` runs the files that name a changed plugin |
| `make docs-check` | Specification and guidance consistency |
| `make lint` | staticcheck (pinned in `scripts/tools/staticcheck`, baseline in `scripts/lint-baseline.txt`) and an undefined-name check over plugins, scripts and tests. Only a new finding fails |
| `make focus` | Fast tier for each landing: gofmt, vet and tests for the changed Go packages and their importers, and the Python tests and docs check that the changed files can break. It prints what it selected. It is never the full gate |
| `make native` | Tests that need the runtime wheels, helm and kustomize from PATH. They fail instead of skipping |
| `python3 -I scripts/spec-coverage` | Reports rules with no scenario and IDs that no `Proves:` test comment names; never fails |
| `make verify` | `make check`, Go race detection and `make native`, once after the last local merge and again after repairs |

## Keep operations separate

Use synthetic fixtures. Keep private inventories, credentials, controller
state, logs and backups outside tracked content and Git metadata. Check
`git check-ignore` before storing local material in the worktree.
Run live commands, use real credentials, publish or remove resources only
when the operator explicitly requests that action and scope. A request to
edit or test code grants no access to a live platform. Never infer consent
from a client permission setting.

## Shared and local guidance

[Claude](CLAUDE.md) imports this file. Codex reads it directly. Edit
skills only under [.agents/skills](.agents/skills/index.md). Each shared
skill has a relative link in `.claude/skills` and an explicit entry in
[.gitignore](.gitignore). Keep [Claude settings](.claude/settings.json)
and [Codex rules](.codex/rules/bootwright.rules) limited to shared prompts.
Command prefixes cannot cover every wrapper, alias or absolute path.

Keep personal settings, tool servers, generated rules, hooks, sessions
and overrides local. Use `.claude/settings.local.json` or
`.codex/config.toml` for personal settings. A local `AGENTS.override.md`
should direct the reader to this file first. Review new shared paths
explicitly before changing the ignore list.
