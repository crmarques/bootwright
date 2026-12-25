# YAML layout

- **Area:** `yaml` (rules `YAML-n`; no codes of its own)
- **Owns:** The layout of YAML that Bootwright writes or ships: generated files, command
  output, definitions, add-ons and examples
- **Related:** [objects](objects.md), [repositories](../gitops/git.md)

## Model

One layout for all files makes them easy to compare. It binds what Bootwright writes and
what this repository holds, never the files of an operator.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: ingress

spec:
  addon: ingress

  targets:
    kind: KubernetesCluster
    names:
      - hub

  overrides:
    - targets:
        names:
          - hub
      inputs:
        values:
          replicas: 3

  dependsOn:
    - storage
```

## Rules

- **YAML-1** Every map and list with content MUST use block style: one line for each
  field and each entry. In a list of maps, the first key is on the line of the dash.
- **YAML-2** Writers MUST keep types and values. `[]` and `{}` stand only for an empty
  list or map that has a meaning. A key without a value is `null`.
- **YAML-3** Each level MUST be indented by two spaces, also a list below its key.
- **YAML-4** One blank line MUST stand between two fields when either of them opens a
  map or a list. Exceptions, which stay together:
  - the direct fields of a list entry;
  - `apiVersion`, `kind` and `metadata` at the top;
  - `kind` with `names` or `selector`, and `key`, `operator` and `values`, when the map
    has exactly these keys.
- **YAML-5** One blank line MUST stand between two entries of a list when either has
  several fields or a nested block. Lists of plain values stay compact. The blank line
  comes before the comment of an entry.
- **YAML-7** A plain or folded text MUST wrap at 88 characters. A text that YAML could
  read as something else gets double quotes.
- **YAML-6** Bootwright MUST accept any valid layout, and MUST NOT change the layout or
  the comments of a file of an operator. `capture` replaces only values.
