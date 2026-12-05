# Verification Tiers

| Tier | Command | When |
| --- | --- | --- |
| Probe | Narrow test of the changed behavior | After an edit |
| Focus | `make focus` | Before an intermediate commit or handoff |
| Quick | `make quick` | During a Go change with many importers |
| Integration | `make verify` | On the final tree under the integration reservation and in CI |
| Safety | `make verify` with `BOOTWRIGHT_SAFETY=1`, plus `make race` and independent review | When the [safety class](../SKILL.md#safety-class) applies |
| Release | `make release` | On the clean candidate before shipping artifacts |

`make verify` prints its route and the commands it runs. CI supplies the
comparison commit through `BOOTWRIGHT_VERIFY_BASE`. Local integration sets
the same variable from the reservation. Run
`python3 -I -B scripts/tools/verification.py --explain` to preview the route.

- Documentation uses the repository guidance tests, Markdown YAML checks and
  named parity tests for the changed documents. Normative specs and the
  acceptance ledger use the full documentation inventory. Commit-range
  checks hold normative specification literals.
- The reviewed CLI diff presentation paths use formatting, affected vet and
  the CLI package tests with its coverage floor. Documentation checks join
  this route when both types change.
- Other paths, missing comparisons and safety changes use `make check`.
  CI also runs race and coverage on that route. Use the separate Ansible,
  example and dependent probes during iteration.

Coverage ratchets remain in force. Run `make cover` and then
`make cover-floors` when a new package or changed tests need a floor update.
The selected CLI check enforces its floor from a temporary profile.

Release qualification runs the standard gate with full Ansible and all
completion shells, the race suite, coverage, the full removal walk and
continuation against the pinned fix-pack baseline. It runs in a temporary
checkout of the exact candidate and completes before the build ships.

## Probe

The probe is the empirical check: the narrowest command that exercises the
changed behavior. For a defect, write the regression test first and watch it
fail before the fix; a defect probe that never failed proves nothing.

- One Go test: `./scripts/go test -count=1 -run '^TestName$' ./internal/<package>`.
- One collection test file:
  `./scripts/ansible-check --suite units <path to a test_*.py file>`.
- One role or playbook: `./scripts/ansible-check --suite lint <path>` or
  `--suite syntax <path to a playbook>`.
- The command itself: `make build`, then the changed command on an example it
  affects, such as `bin/bootwright validate --input-dir
  examples/ceph-clusters/libvirt-3-nodes-ceph`, which needs no context.

## Focus

`make focus` derives every check from the branch's diff from main, runs the
Go, Ansible units, other Ansible checks and text lanes at once, stops each lane
at its first failure, and prints the command that reproduces it. It selects as
[architecture verification](../../../../specs/architecture.md#architecture-verification)
describes: Go tests of the changed packages, vet over every affected package so
a broken dependent still fails, the collection tests that import or name a
changed plugin or list the plugins tree, every Ansible check for a change to
the Ansible configuration or locks, and docs-check for guidance.

It never proves what only the gate runs: the dependents' tests, the
fitness suites unless the change selects them, the second vet platform,
the static analyzer, completion, vulnerability and module checks, the ansible-test units, the unit
run under the managed-host floor, full sanity and syntax, and the integration
targets. A collection test that reads a role or a plugin as data without
importing or naming it is reached only through the whole-tree run a non-Python
change triggers. Its parallel unit runs settle each failure by a serial rerun;
the gate's ansible-test unit phases run on pytest-xdist workers
(`-n auto`, selected explicitly), and the plain pytest loop in its own lane beside them runs
the tests marked `serial` (those that fork or signal their own process) in-process, alone. A failure that passes only on the serial
rerun is flaky, not a pass, and is recorded as flaky: the units step exits 75,
and focus prints its output and FLAKY and exits 75, not 0 or 1; any other
check exiting 75 fails. Each parallel lane is bounded in time (900 s) and
prints its reproduce command when the bound expires, and an interrupt or
termination of focus kills every running check.

## End-of-turn hook

The Stop hooks of Claude Code (`.claude/settings.json`) and Codex
(`.codex/hooks.json`, the only tracked file under `.codex/`) run
`scripts/hooks/stop-check` with a 300 s timeout. It is advisory: it does nothing
in the primary checkout, in a clean worktree, or while the runtime reports
`stop_hook_active`; otherwise it runs `make focus` at the worktree's top level
and asks for one more turn (exit 2, reason on stderr, stdout empty as Codex
requires) only when that fails. A pass records a key over `HEAD`, the tracked
diff and the untracked files' names and contents in `stop-check.ok` in the
worktree's Git directory, so an unchanged tree is not checked twice; a failure
records its key in `stop-check.failed`, so the same content never blocks twice
even when the runtime omits `stop_hook_active`. A failure the task did not
cause is reported, not fixed. Codex runs project hooks only once the project's
`.codex/` layer and the hook are trusted (`/hooks`), and skips the hook again
after it changes until it is re-trusted.

## Change classes

One line per class, naming only the owner to follow and the guard to run; the
linked page owns the rule.

- Spec or guidance: the [conventions](../../../../specs/index.md#conventions);
  `make docs-check`.
- Go: [Go engineering](go.md); the changed package's tests.
- Ansible: [Ansible engineering](ansible.md); `./scripts/ansible-check --suite units`.
- Durable format or contract version:
  [contract versions](go.md#contract-versions-and-content-digests) and the
  [`Contract:` line](git-integration.md#contract-line).
- API kind or field: the [kind catalog](../../../../specs/api.md#kind-catalog),
  the [ux-and-apis](../../ux-and-apis/SKILL.md) skill, and the example goldens
  `TestEveryExampleEffectiveStateMatchesItsGolden` and
  `TestEveryExampleObjectIsClaimedOncePerFamily`.
- Example: `bin/bootwright validate --input-dir <example>` and the example tests
  above.
- Knowledge page: the closing paragraphs of the
  [knowledge index](../../../knowledge/index.md).
- Milestone bookkeeping:
  [milestones-and-knowledge](../../milestones-and-knowledge/SKILL.md).

## Vulnerability findings

`make build` and `make check` run the
[vulnerability gate](../../../../specs/security.md#the-vulnerability-gate).
When it fails, handle each finding it names yourself, then continue the task
that met it ([D250](../../../../specs/milestones/backlog.md#d250) (15)):

1. Read the advisory (`https://api.osv.dev/v1/vulns/<id>`): what code it
   affects, its aliases and its fixed releases.
2. A fixed release exists: raise the component to it, in its own commit. For a
   client, move the default in `internal/controller/tooltable/tooltable.json`,
   and the minimum too when the advisory reaches it, then run `make tool-table`; for a
   wheel, refresh the runtime lock; for a Go module, `./scripts/go get` it. A
   client's findings name the toolchain or module its own release file holds
   and the release that fixes it, so the fix is a client release built with it;
   `make tool-table-outdated` says whether its publisher has one.
3. No fixed release exists, or the build does not contain or reach the
   affected code: add one entry to `cmd/bootwright/vulnerability-exceptions.json`
   with the advisory, its aliases, the component's `bom-ref` from
   `bootwright sbom`, `not_affected` with the CycloneDX justification that
   holds or `no_fix`, the reason in one or two sentences an owner can check,
   and an expiry at most 90 days ahead, in its own commit whose body repeats
   the reasoning.
4. Rerun the gate, continue the task, and name every exception added or
   renewed in the task's reported outcome. An expired exception is decided
   anew the same way; remove one the gate reports as matching no finding.

`VULNCHECK=skip` is for a build with no route to the databases, never a way
past a finding.

## Recording

Before a long run, use the
[integration reservation](git-integration.md#integration-reservation) to check
for another session and a required rebase. A busy reservation is an opportunity
to continue probes, review or unrelated authorized work, not to start a second
gate. After a rebase, inspect incoming changes and conflict resolutions and run
focus; do not restart every earlier probe or quick run merely because commit
IDs changed. The gate still covers the combined tree, including disjoint
incoming paths whose behavior may interact.

Keep Go's normal test cache and the Ansible input-keyed reuse enabled. Reuse is
decided by those tools, never by changed-path overlap, an old branch name, a
commit message or another session's claim. Do not add `-count=1`, clear caches
or force the Ansible full run simply for a rebase; use them when the check's
inputs or a reproducibility investigation require them. Freeze the checked
inputs during the gate-to-fast-forward window. An edit invalidates
the verdict for those inputs. A commit created after the gate must contain
exactly the checked tree; recording results in its message needs no second
gate when that tree and the external inputs are unchanged.

A commit body names the tier commands that ran and their results. An
intermediate commit on a task branch may rest on `make focus`; the commit that
integrates into main records `make verify`, the selected route, and any
safety additions.
When `make check` reused a recorded pass of the Ansible check, which it prints
([the Ansible check](../../../../scripts/tools/ansible-check.md)), the body says
the Ansible check was reused for unchanged inputs, not that it ran. A change
whose verdict the record's inputs may not capture, such as one to a tool the
host provides outside its package directories, runs the gate with
`BOOTWRIGHT_ANSIBLE_CHECK_FULL=1`.
