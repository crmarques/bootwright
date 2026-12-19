---
name: spec-driven-development
description: Translate a Bootwright requirement or defect into an owning specification, failure scenarios and implementation evidence. Use for architecture decisions and reviews of contract coverage.
---

# Spec-driven development

For implementation, follow [parallel work](../parallel-work/SKILL.md)
to register before editing and to merge and verify the completed task.

## Find the obligation

Start with the operator's intended outcome and the [spec map](../../../specs/README.md).
Identify the owner, the rule and the scenario that would reveal a regression.
Check the relevant [decision](../../../specs/decisions.md) and search the
[knowledge index](../../knowledge/index.md) by symptom. Separate current
implementation evidence from the target behavior in the [plan](../../../PLAN.md).
Check the [backlog](../../../BACKLOG.md) for a matching outcome and its
completion evidence.

## Specify the change

- For a defect against an existing rule, reproduce it at the failing boundary.
  Keep the rule unless the requested behavior changes.
- For new behavior, write the condition, responsible actor, observable result
  and failure outcome in the owning spec. Put obligations in a numbered
  rule with the [specified keywords](../../../specs/README.md), a field
  table or a diagnostic row. Preserve existing IDs and link to shared rules.
- Add a scenario with a concrete starting state, action and expected result.
  Include an invalid or interrupted path where relevant. Name the rules it
  proves. Mark evidence that requires hardware.
- Record material alternatives and their consequences in the decision log.
  For a rule following a proposal, include the corresponding decision ID
  in a `Rests on` line. Keep recommendations distinct from owner decisions.

## Verify the result

For implementation work, start with a test that exposes the discrepancy.
Exercise the smallest boundary that can prove the behavior. Update affected
examples with the contract. Run the relevant checks in [AGENTS.md](../../../AGENTS.md).
Report the rule and scenario, evidence obtained, and any untested assumptions.
When the requested work closes a backlog item, record the evidence with
the change and remove the row. If a live check is still needed, narrow
the item to that gap. For a review, give file locations and a reproducible
counterexample for each finding. Keep proposed fixes in the review until
edits are requested.
