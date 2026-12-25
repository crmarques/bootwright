# Environment

- **Area:** `environment` (rules `ENVIRONMENT-n`; no codes of its own)
- **Owns:** `Environment`: DNS zones, sites, and how defaults are filled in
- **Related:** [objects](objects.md), [definitions](definitions.md),
  [input](../lifecycle/input.md)

## Model

An input has exactly one `Environment`. It holds what many objects share.

| Part | Holds |
| --- | --- |
| `domains` | The DNS zones for the names of machines and of clusters |
| `sites` | The locations that other objects name, for example `dc1` |
| `defaults` | Per kind, values that its objects take when they do not declare them |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Environment
metadata:
  name: demo-platform

spec:
  domains:
    base: example.test
    machines: machines.example.test
    clusters: clusters.example.test

  sites:
    - name: dc1
    - name: dc2

  defaults:
    MachineOS:
      egressProfileRef: platform

      ntp:
        - serverRef: time-01
        - serverRef: time-02
```

The object with every default filled in is the **effective object**. Everything after
the check works with it, and `validate --effective` prints it.

### How defaults are filled in

The core goes through an object from the top. At each place where a map stands, the
**schemas that apply** are the one of the definition and those that step 2 adds.

1. Each absent field that an `if` of these schemas names takes the `default` of its
   definition, when it has one.
2. Each `if` is decided. Its `then` or `else` applies here too, and so does each schema
   of an `allOf`. New ones go through steps 1 and 2 as well.
3. A field is **closed** when a schema that applies says `false` for it, or has
   `additionalProperties: false` and does not list it. A closed field is not filled.
4. Each other absent field takes its value from `spec.defaults`, else the `default` of
   its definition.
5. Each field that is there and holds a map or a list goes through the same steps, with
   what the schemas that apply say about it.

For example, `KubernetesCluster` says `ntp: false` for `managed: false`. So a default
for `ntp` fills only the clusters that Bootwright builds.

## Rules

### Names

- **ENVIRONMENT-2** The full DNS name of a Machine MUST be the address of its contact
  `fqdn`, else `<name>.<domains.machines>`.
- **ENVIRONMENT-3** The DNS domain of a cluster of any kind MUST be
  `<name>.<domains.clusters>`. An absent `machines` or `clusters` is `domains.base`.

### Defaults

- **ENVIRONMENT-6** The value of a field MUST be the one that the object declares, else
  that of `spec.defaults` for its kind, else the `default` of the definition.
- **ENVIRONMENT-22** Defaults MUST be filled in by the steps above, before the object is
  checked. So a default never makes a valid object invalid by its form.
- **ENVIRONMENT-5** A block that the object declares MUST take the values of the block
  in `spec.defaults` for each field that it omits. A block that it omits is taken from
  there as a whole. The `default` of a definition never creates the block around it.
- **ENVIRONMENT-7** A list and a map with free keys MUST count as one value. A default
  fills it only when it is absent, and never adds entries.
- **ENVIRONMENT-23** A field that an object declares without a value (`null`) MUST NOT
  take one from `spec.defaults`. The `default` of the definition still fills it. For
  example, `egressProfileRef: null` means a direct connection where the default names a
  proxy.
- **ENVIRONMENT-11** An entry of `spec.defaults` MUST name a kind of the input files
  other than `Environment`, and MUST hold only fields that this kind has, with values
  that fit them (`input.invalid`).
- **ENVIRONMENT-21** An entry MUST NOT hold a field that is marked `x-explicit` or
  `x-config`, such as `extension` (`input.invalid`). What decides over the form of an
  object, gives a right or can lose data stands on the object itself.
- **ENVIRONMENT-20** Bootwright MUST keep for each value of the effective object where
  it comes from: file, line and path, or the definition. A message names this place,
  and `capture` writes there (CAPTURE-3).

## Kinds

- [Environment](../../apis/core/Environment.yaml)
