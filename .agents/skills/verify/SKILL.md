---
name: verify
description: Run a Bootwright change for real and try to break it, before you call it done. Use after a change to a definition, an example, a script, an extension, an add-on, a runbook or a program, and when asked whether something works. Not for the text of a spec or a note. The full gate of a landing is `work verify` in parallel-work.
---

# Verify

A check proves that the files fit together. It does not prove that the change
does what was asked. So use the change as its user would.

1. **Run it**, on a copy in your scratch folder. Never use a live system or a
   real credential.
2. **Try to break it.** Take what fits: a misspelled or missing field, a
   reference to nothing, the same request twice, an interruption in the middle, a
   thing of someone else under the same name, a product that does not answer. A
   refusal counts only when it comes for the expected reason.
3. **See the proof fail.** Run it once without your change, or with the fault
   that it should find. What passes both times has proved nothing.
4. **Say what you ran and what it showed:** the command, the input and the line
   that decides. Name what you did not run, and why.

| Changed | Run |
| --- | --- |
| A definition, an example | Copy one folder of `examples/`, change an object in it, `make build`, then `bin/bootwright validate --repository <copy>` |
| The core | `./scripts/go test ./internal/<package>`. It runs the made-up product of `internal/build/testdata` with a cut at each effect |
| The program | `./scripts/go test -run FromTheInput ./internal/cli` runs `bin/bootwright` from the input to `destroy` |
| An extension, an add-on | `python3 -I -B scripts/test-python.py extensions/<name>`, with a foreign thing, a lost answer and an end in the middle in its fake product |
| The runbook | `bootwright runbook --to <folder>` for each example, and the pages of the module with `bootwright.testing.Runbook` |
| A real machine or cluster is needed | [scripts/lab](../../../scripts/lab/README.md): virtual machines without root |
| A check | Plant the fault that it must find |
| A skill or `AGENTS.md` | Give a typical request to a new worker, read-only, and see which way it takes |

For speed or size, take the number of the request, or propose one. Measure before
and after with the same command, and go on until the number is reached. No test
may get weaker for it.

If a change has no row here, find out how to test it from end to end without
shortcuts. Then add the row, so that the next one does not have to search.
