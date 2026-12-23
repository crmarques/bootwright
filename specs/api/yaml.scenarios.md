# YAML layout: scenarios

Rules: [yaml](yaml.md).

### YAML-S1 A binding in a file and in the documentation

Proves: YAML-1, YAML-3, YAML-4, YAML-5.

- Given the binding of the example
- When Bootwright writes it as YAML
- Then each list starts below its key and one blank line separates `spec`
  from the identity fields
- And `names` follows `kind` directly, even when a second target is added

### YAML-S2 Empty values and operator input

Proves: YAML-2, YAML-6.

- Given a valid input with an inline list and a string containing brackets
- When Bootwright reads it and prints a successful command result as YAML
- Then the original file and the string value are unchanged
- And an empty `diagnostics` list remains a list when parsed

### YAML-S3 A selector with two expressions

Proves: YAML-4, YAML-5.

- Given a target set whose `selector` has an `In` and a `NotIn` expression
- When Bootwright writes the target set
- Then `selector` follows `kind` directly
- And each expression keeps `key`, `operator` and `values` together
- And one blank line separates the expressions

### YAML-S4 A list of members

Proves: YAML-4, YAML-5.

- Given a cluster with several members and a list of labels on each member
- When Bootwright writes the members
- Then `labels` follows `machineRef` directly on each member
- And one blank line separates members, with no blank lines between labels
