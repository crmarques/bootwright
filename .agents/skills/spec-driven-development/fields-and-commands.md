# Fields and commands

Read this only when a kind, a field, a reference, a command or a diagnostic
changes.

## A field

1. **Place.** A field is native only when two products would understand it in the
   same way (DEFINITIONS-10, INTERFACES-15). Any other field goes into the
   `config` schema of an implementation. The definition below `apis/` is the only
   field table. Read it with the [grammar](../../../specs/api/objects.md) and the
   [keywords](../../../specs/api/definitions.md).
2. **Meaning.** Give type, requirement, default, change class, meaning and who
   reads it. For a reference, say whether it names an object, an entry of a list
   or an output of a package. The mark of a reference decides what a step waits
   for, so never order steps by a list in code.
3. **Values.** Try omitted, null, empty, zero and false where they differ. An
   inherited value points to its source, and an explicit null survives an edit.
   A default never picks an alternative and never gives a right.
4. **Refusal.** Pair one valid object with the nearest invalid one. The message
   names the path of the field and what to do. Include a duplicate key, an
   unknown field and a wrong scalar type.
5. **Examples.** Correct the example that uses the field, in the
   [YAML layout](../../../specs/api/yaml.md).

A change of an interface or the protocol takes the same steps in its file below
`apis/core/interfaces/`. Decide first whether it keeps the version
(INTERFACES-14).

## A command

Follow the way of the operator through the
[commands](../../../specs/cli/commands.md), the
[flags](../../../specs/cli/cli.md) and the
[output](../../../specs/cli/output.md).

- Compare a run with a person and one without: scope, preview, refusal, consent.
- Check both streams, the exit code and that a machine gets exactly one document.
- A diagnostic has one owner, the spec of its area. Its next step is safe and can
  be run as printed. When remedies exclude each other, say so.
