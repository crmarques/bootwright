---
name: spec-driven-development
description: Turn a Bootwright requirement, defect or unclear behavior into a rule, a scenario, a failing test and the code. Use for one behavior change, for kinds, fields, defaults, references, commands, flags and diagnostics, for architecture decisions, and to review whether specs and tests cover a change.
---

# Spec-driven development

The specs live as long as the code. A change that leaves them wrong is not done.
The [harness](../../../specs/harness.md) owns the steps, the place of a change
and its smallest check. This skill adds how to do each step well.

## 1. Find the rule

Take the row of the task in the [index](../../../specs/index.md) and read that
file. Name the rule and the scenario that would show the error.

- **A rule covers it, and the behavior differs:** a defect. Reproduce it at the
  narrowest level. Keep the rule.
- **A rule covers it, and the request wants something else:** change the rule
  first. Look for the [decision](../../../knowledge_base/README.md#decisions)
  behind it, and say when you go against one.
- **No rule covers it, but the request says what must happen:** write the rule
  from the request, and show it in the report.
- **No rule and no request settles it, or two rules disagree:** stop (HARNESS-13).
  Propose the rule, with the alternatives and what each one costs. Ask one exact
  question. Do not write code on a guess.

## 2. Write the rule

Follow [how to change a rule](../../../specs/index.md#how-to-change-a-rule).

- It says under which condition who does what, what one can observe, and what
  happens when it fails. If two readers could build two different things, it is
  not finished.
- It says what, not how. A rule that reads like code belongs into the code.
- Its scenario has a start, an action and an expected result with real values.
  Add the refused or interrupted case when the rule has one.
- For a field, a reference, a command or a diagnostic, also read
  [fields and commands](fields-and-commands.md).
- A choice that had real alternatives gets a row in the decisions. Mark what the
  owner has not confirmed.

Write no separate plan, task list or summary file. The rule, the scenario and
the commit are the record.

## 3. Prove it

1. Write the test and see it fail for the expected reason. It names what it
   proves: `// Proves: AREA-n`.
2. Write the smallest code that passes. Correct the examples that the rule
   touches.
3. Run the smallest check that can fail, then those that the harness names.

Where the branch has no code yet, the change ends with the spec. Then check that
each link and ID resolves, that no other file contradicts the new text
(`grep` the ID and the key words), and say that no test exists.

## Review

Judge the change against the rule, not against its description. Give for each
finding the file and line, the rule, and an input or state that shows the
failure. Keep apart what you confirmed and what lacks proof. Leave out style.
Change nothing until somebody asks for it.

## Report

Name the rules and scenarios, the checks with their results, and what still
needs a live system or an answer from the owner.
