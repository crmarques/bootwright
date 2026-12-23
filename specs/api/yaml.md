# YAML layout

- **Area:** `yaml` (rules `YAML-n`)
- **Owns:** The layout of YAML that Bootwright writes or ships: generated
  files, command output, code fixtures, packages and documentation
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
- **YAML-4** Writers MUST group adjacent scalars and empty collections.
  Leave one blank line between fields when either opens a nonempty map
  or list, with the following exceptions.
  - Keep all direct fields of a list item together, even when a field
    opens a map or list. Apply the usual rules inside those child blocks.
  - Keep a leading `apiVersion`, `kind` and `metadata` together.
  - In a [target set](objects.md), group `kind` with `names` or `selector`.
    In a label expression, group `key`, `operator` and `values`. These two
    exceptions apply only when the map has exactly the listed keys.
- **YAML-5** Writers MUST separate list records with one blank line when
  either has multiple fields or a nested block. Keep scalar lists and
  single-line items compact. Put the blank line before any introductory
  comments or the `---` marker of the next document.
- **YAML-6** Readers MUST accept otherwise valid input regardless of layout.
  Bootwright MUST NOT reformat an operator's existing files to impose this
  style. Preserve the content of literal and folded strings.

## Example

`kind` and `names` stay together because they identify the target. A blank
line separates the blocks of `spec`.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: ingress

spec:
  addon:
    name: ingress
    version: 0.1.1

  targets:
    kind: KubernetesCluster
    names:
      - hub

  gitOps:
    repositoryRef: apps
    path: ingress

  dependsOn:
    sameTargetRefs:
      - storage
```
