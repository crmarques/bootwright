# Fields and commands

Read this only when a kind, a field, a reference, a command or a diagnostic
changes.

## A field

1. **Place.** A field is native only when two products would understand it in the
   same way. Any other field goes into the `config` schema of an implementation. The
   definition below `apis/` is the only field table. Read it with the
   [grammar](../../../specs/api/objects.md) and the
   [keywords](../../../specs/api/definitions.md).
2. **Meaning.** Give type, requirement, default, meaning and who reads it. A mark of a
   reference decides what a unit waits for, so never order units by a list in code.
3. **Values.** Try omitted, null, empty, zero and false where they differ. A default
   never picks an alternative and never gives a right.
4. **Refusal.** Pair one valid object with the nearest invalid one. The message names
   the path of the field and what to do.
5. **Real value.** Say whether `read` can give it back, for `capture`.
6. **Examples.** Correct the example that uses the field, in the
   [YAML layout](../../../specs/api/yaml.md).

## A command

Follow the way of the operator through the [command line](../../../specs/cli/cli.md).

- Compare a run with a person and one without: scope, refusal, consent.
- Check both streams, the exit code and that a machine gets exactly one document.
- A diagnostic has one owner, the spec of its area. Its next step is safe and can
  be run as printed. When remedies exclude each other, say so.
