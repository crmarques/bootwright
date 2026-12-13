---
name: api-contracts
description: Change or review Bootwright v1alpha1 kinds, strict YAML decoding, field defaults, selectors, command flags, diagnostics and machine-readable results.
---

# API contracts

Use [block YAML](../../../specs/api/yaml.md) in examples and fixtures.
Exercise the shared writer with nested lists, strings and empty values.

## Object changes

Find the kind and its authoring location in the [kind index](../../../specs/api/kinds.md).
Read its field table with the [shared grammar](../../../specs/api/objects.md).

1. Describe type, requirement, default, change class and meaning. Identify
   the consumer. For a reference, specify whether it names an object, a
   list entry or a package output.
2. Match the public spelling in [v1alpha1](../../../api/v1alpha1), including
   JSON tags and nested types. Test omitted, null, empty, zero and false
   where they differ. Compare both schema views with the field table.
   Show that inherited values point to their source, explicit nulls survive
   edits and defaults cannot select an alternative or confer a grant.
3. Pair a valid example with the nearest invalid input. Include the field
   path and a useful diagnostic. Exercise duplicate keys, unexpected fields
   and wrong scalar types at decode time. Test cross-object references and
   effects separately at their owning boundary.
4. Exercise the [standalone](../../../examples/standalone/README.md), [delivery](../../../examples/delivery/README.md) or [platform](../../../examples/cloud-platform/README.md) example that uses the change.
   Run `./scripts/go test ./api/v1alpha1/...` and, for fixture changes,
   `python3 -I tests/test_contracts.py -v`.

## Command changes

Trace the operator journey through the [command table](../../../specs/cli/commands.md),
[flag grammar](../../../specs/cli/cli.md) and [output contract](../../../specs/cli/output.md).
Compare attended and unattended outcomes, selection scope, preview, refusal
and consent. Define each diagnostic in its domain. Check streams, exit code,
a single machine-readable document and safe next actions. Keep mutually
exclusive remedies separate from commands intended to run in sequence.
