# Writing YAML

Use the same layout in generated files, command output, code fixtures,
add-ons and documentation. Readers should be able to scan the sections of a
document and follow a list without counting punctuation.

- **Area:** `yaml` (rules `YAML-n`)
- **Owns:** the presentation of YAML that Bootwright writes or ships
- **Related:** [objects](objects.md), [output](../cli/output.md),
  [Git](../gitops/git.md), [packages](../gitops/packages.md)

## Rules

- **YAML-1** Every nonempty map or list MUST use block style. Give each
  field and each list item its own line, even for a single value. In a
  list of maps, put the first key on the same line as the dash.
- **YAML-2** Writers MUST preserve types and values. Use brackets `[]` and
  braces `{}` only for explicit empty lists and maps whose omission would
  change the meaning. A key without a value denotes null. Brackets inside
  strings, expressions and embedded files are data.
- **YAML-3** Writers MUST indent each level by two spaces, including list
  markers under a key. Keep the first child directly below its parent.
- **YAML-4** At every mapping level, writers MUST leave one blank line
  between fields when either opens a nonempty map or list. Group adjacent
  scalars and empty collections. Keep the leading `apiVersion`, `kind` and
  `metadata` together as the object's identity. In Ansible, keep each
  task's directives together.
- **YAML-5** Writers MUST separate list records with one blank line when
  either has multiple fields or a nested block. Keep scalar lists and
  single-line items compact. Put the blank line before any introductory
  comments or the `---` marker of the next document.
- **YAML-6** Readers MUST accept otherwise valid input regardless of layout.
  Bootwright MUST NOT reformat an operator's existing files to impose this
  style. Preserve the content of literal and folded strings.

## Example

The [fleet policies binding](../../examples/cloud-platform/input-files/addon-bindings/fleet-policies.yaml)
has two one-item lists. The blank lines separate the binding's main choices.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: fleet-policies

spec:
  addon:
    name: git-content
    version: 0.1.0

  targets:
    kind: OpenShiftCluster

    names:
      - hub-east

  gitOps:
    repositoryRef: governance
    path: policies

  afterRefs:
    - cluster-management
```

## Scenarios

### YAML-S1 A binding in a file and in the documentation

Proves: YAML-1, YAML-3, YAML-4, YAML-5.

- Given the binding above
- When Bootwright writes it as YAML
- Then each list starts below its key and one blank line separates `spec`
  from the identity fields
- And adding a second target adds one adjacent dash line

### YAML-S2 Empty values and operator input

Proves: YAML-2, YAML-6.

- Given a valid input with an inline list and a string containing brackets
- When Bootwright reads it and prints a successful command result as YAML
- Then the original file and the string value are unchanged
- And an empty `diagnostics` list remains a list when parsed
