# Environment

- **Area:** `environment` (rules `ENVIRONMENT-n`; no codes of its own)
- **Owns:** `Environment`: DNS domains, sites, defaults and build tools
- **Related:** [objects](objects.md), [input](../lifecycle/input.md),
  [downloads](../infra/downloads.md)

## Model

`Environment` is the root object, by convention `environment.yaml` at the top
of `blueprint`. Its name is a label for people. It is never an identity and
never proves ownership.

| Part | What it holds |
| --- | --- |
| `domains` | The DNS zones for Machine names and for cluster names. |
| `sites` | The locations that other objects name, for example `dc1`. |
| `remoteMachinesAccessKey` | The key pair of the lifecycle login that Bootwright uses on Machines. |
| `buildTools` | The versions of Kustomize and Helm that build step folders. |
| `approval` | Who accepts a plan with sensitive effects or confirmations: the operator, or also a second person ([consent](../lifecycle/consent.md)). |
| `provisioning` | Who changes the platform: Bootwright, or people with a [runbook](../lifecycle/runbook.md). |
| `defaults` | Values that objects of one kind get when they omit them. |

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

  remoteMachinesAccessKey:
    keyPairRef: bootwright-machine-key

  defaults:
    MachineOS:
      egressProfileRef: platform

      ntp:
        - serverRef: time-01
        - serverRef: time-02
```

It lists no products. Each object names the extension that it uses
([objects](objects.md)), so the root file stays the same when a product is
added.

## Rules

- **ENVIRONMENT-1** If `blueprint` does not hold exactly one `Environment`,
  Bootwright MUST refuse the input with `input.invalid`.

### Names and sites

- **ENVIRONMENT-2** Where a Machine does not declare its own FQDN,
  Bootwright MUST use `<Machine name>.<domains.machines>` as its FQDN.
- **ENVIRONMENT-3** Bootwright MUST use `<cluster name>.<domains.clusters>`
  as the DNS domain of each cluster of any kind.
- **ENVIRONMENT-4** If an object names a site that `spec.sites` does not
  declare, Bootwright MUST refuse the input with `input.unknown-reference`,
  naming the object and the site.

### Defaults

- **ENVIRONMENT-5** Where `spec.defaults` has an entry for a kind,
  Bootwright MUST give each object of that kind the entry's value for every
  field that the object omits, also inside a block that the object declares.
- **ENVIRONMENT-6** Bootwright MUST choose between a declared value, an entry
  of `spec.defaults` and the default of the definition in the order that
  OBJECTS-24 sets.
- **ENVIRONMENT-7** Bootwright MUST treat a list or a map as one value: a
  default fills it only when the object omits the whole list or map, and
  never adds entries to it.
- **ENVIRONMENT-8** Where an object declares a field as `null`, Bootwright
  MUST leave that field without a value and MUST NOT fill it from
  `spec.defaults`.
- **ENVIRONMENT-9** Bootwright MUST check each object after its defaults are
  filled in, with the same checks as an object that the operator wrote in
  full.
- **ENVIRONMENT-10** When a diagnostic concerns a value that a default
  filled in, Bootwright MUST name `spec.defaults` as the origin of that
  value.
- **ENVIRONMENT-11** If an entry of `spec.defaults` names `Environment`, a
  kind that `blueprint` cannot hold, or a field that its kind does not have,
  Bootwright MUST refuse the input with `input.invalid`.
- **ENVIRONMENT-12** Bootwright MUST NOT create an object from an entry of
  `spec.defaults`.
- **ENVIRONMENT-13** When a value of `spec.domains` or `spec.defaults`
  changes, Bootwright MUST treat it as a change of each value that it gives
  to an object, with the change class of the field that holds that value.
- **ENVIRONMENT-19** A default MUST NOT choose an alternative: an `extension`,
  who installs an operating system, or how a machine is reached. It fills
  fields only inside the alternative that the object declares, and an
  alternative that is not declared stays inactive.
- **ENVIRONMENT-22** A default MUST NOT fill a field that the form of the
  object does not have (OBJECTS-35). For example, a default port of a
  `Registry` has no effect on one that others run.
- **ENVIRONMENT-21** If `spec.defaults` holds an `extension` or a `config`,
  Bootwright MUST refuse it with `input.invalid`. The schema of a `config`
  depends on the extension of each object.
- **ENVIRONMENT-20** Bootwright MUST keep the authored bytes apart from the
  decoded result. For every declared, inherited or suppressed value it keeps
  the source file, line and path, and for a default of a definition the name
  of that definition. Diagnostics give the origin, never a value.

The key of an entry is a kind. A default never holds a secret value: a field
that needs one names a `Secret`. An object keeps a default away with `null`: a
`MachineOS` that must connect directly declares `egressProfileRef: null`.

### Build tools

Bootwright builds a step folder when it runs a direct or bootstrap step
([engine](../gitops/engine.md)) and when it checks that a folder builds
([compatibility](../gitops/compatibility.md)). After the hand-off the engine
builds the same folder with its own tools.

- **ENVIRONMENT-14** Bootwright MUST select Helm and Kustomize only for
  steps that use them, following [downloads](../infra/downloads.md).
- **ENVIRONMENT-15** A three-part version MUST select the exact catalog
  artifact. A quoted major or major.minor MUST restrict the selection to
  versions with that prefix. The artifact is named `helm-<version>` or
  `kustomize-<version>`, and CONTROLLER-19 gives the precedence.
- **ENVIRONMENT-16** A declared version that is unavailable or incompatible
  MUST block rendering. Bootwright never uses a program of the host in its
  place.
- **ENVIRONMENT-17** A change of `spec.buildTools` alone MUST NOT change the
  request of a done step. Rendering is checked again before a new transfer.

### Lifecycle login

- **ENVIRONMENT-18** If a Machine has Bootwright install its operating
  system and `spec.remoteMachinesAccessKey` is absent, Bootwright MUST refuse
  the input with `input.invalid`.

## Kinds

[Environment](../../apis/core/Environment.yaml). Every field is `live`: the
object creates nothing, and a change acts through the objects that use the
value (ENVIRONMENT-13).
