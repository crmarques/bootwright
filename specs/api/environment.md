# Environment

The `Environment` kind declares what all objects of one environment share:
its sites, its DNS domains and its defaults. It also names the versions of
kustomize and Helm, the two build tools that build step folders on the
controller. `blueprint` holds exactly one `Environment`, and every object in
`blueprint` is part of the environment.

- **Area:** `environment` (rules `ENVIRONMENT-n`; no codes of its own)
- **Owns:** the fields of `Environment`; the DNS domains and the sites; how shared defaults fill omitted fields; which kustomize and Helm build a step folder
- **Related:** [objects](objects.md), [kinds](kinds.md), [input](../lifecycle/input.md), [controller](../base/controller.md), [machines](../base/machines.md), [os](../base/os.md), [engine](../gitops/engine.md), [compatibility](../gitops/compatibility.md), [trust](../trust/trust.md)

## Scope

Out of this file:

- The envelope, names, references, strict input, change classes, and which value wins over a default: [objects](objects.md).
- How `validate` reads input and prints `--effective`: [input](../lifecycle/input.md).
- The client tools of each product version: [controller](../base/controller.md).
- The controller as a declared Machine (`spec.access.local`): [controller](../base/controller.md).
- Mirrors and other services: [services](../base/services.md).
- Sources, the order in which Bootwright uses them, and the catalog: [trust](../trust/trust.md).
- How a step folder of the bootstrap set is built and applied: [engine](../gitops/engine.md).
- The request of a step: [plan](../lifecycle/plan.md).
- The lifecycle login on a machine: [os](../base/os.md) and [access](../trust/access.md).
- The fields of the objects that receive defaults: the file that owns each kind ([kinds](kinds.md)).
- Secret types and values: [secrets](../trust/secrets.md).

## Model

`Environment` is the root object of the platform. The recommended file is
`environment.yaml` at the top of `blueprint`. The name of the `Environment`
is a label for people. It is never an identity and never proves ownership.

| Part | What it holds |
| --- | --- |
| `domains` | The DNS zones for Machine names and for cluster names. |
| `sites` | The locations that other objects name, for example `dc1`. |
| `remoteMachinesAccessKey` | The key pair of the lifecycle login that Bootwright uses on Machines. |
| `buildTools` | The versions of kustomize and Helm that build step folders. |
| `defaults` | Values that objects of one kind get when they omit them. |

A mirror is a declared service, not a field of `Environment`.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Environment
metadata:
  name: cloud-platform

spec:
  domains:
    base: example.test
    machines: machines.example.test
    clusters: clusters.example.test

  sites:
    - name: dc1
    - name: dc2
    - name: dc3

  remoteMachinesAccessKey:
    keyPairRef: bootwright-machine-key

  defaults:
    OpenShiftCluster:
      install:
        proxy:
          proxyRef: default

          noProxy:
            - .example.test
            - 192.0.2.0/24
            - 198.51.100.0/24

        ntp:
          - serverRef: default-01
          - serverRef: default-02

    MachineInstallProfile:
      proxy:
        proxyRef: default

        noProxy:
          - .example.test
          - 192.0.2.0/24
          - 198.51.100.0/24

      ntp:
        - serverRef: default-01
        - serverRef: default-02
```

## Rules

### One Environment

- **ENVIRONMENT-1** If `blueprint` does not hold exactly one `Environment`,
  Bootwright MUST refuse the input with `input.invalid`.

### Domains

- **ENVIRONMENT-2** Where a Machine does not declare its own FQDN,
  Bootwright MUST use `<Machine name>.<domains.machines>` as its FQDN.
- **ENVIRONMENT-3** Bootwright MUST use `<cluster name>.<domains.clusters>`
  as the DNS domain of each OpenShift cluster and each Ceph cluster.

[openshift](../base/openshift.md) and [ceph](../base/ceph.md) say which
names live under that domain.

### Sites

- **ENVIRONMENT-4** If an object names a site that `spec.sites` does not
  declare, Bootwright MUST refuse the input with `input.unknown-reference`,
  naming the object and the site.

### Defaults

- **ENVIRONMENT-5** Where `spec.defaults` has an entry for a kind,
  Bootwright MUST give each object of that kind the entry's value for every
  field that the object omits, also inside a block that the object declares.
- **ENVIRONMENT-6** Bootwright MUST choose between a value that an object
  declares, an entry of `spec.defaults` and the default of the field table
  in the order that [objects](objects.md) sets.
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

`validate --effective` shows each object with its defaults filled in. A
default never holds a secret value: a field that needs one names a `Secret`.
An object keeps a default away with `null`: an install profile that must
connect directly declares `proxy: null`.

### Build tools

Bootwright builds a step folder with kustomize or Helm in two cases: when it
applies an add-on run of the bootstrap set itself ([engine](../gitops/engine.md)),
and when it checks that a folder builds ([compatibility](../gitops/compatibility.md)).
After the hand-off the engine builds the same folder with its own tools. The
aim is the same result from both builds.

- **ENVIRONMENT-14** Bootwright MUST build every step folder on the
  controller with the kustomize and the Helm of the versions in
  `spec.buildTools`, or with the version that ships with the Bootwright build
  for a tool whose version is not declared.
  Rests on DEC-81.
- **ENVIRONMENT-15** Where a version of a tool is declared, Bootwright MUST
  look for it in the catalog as the artifact named `<tool>-<version>`, for
  example `helm-3.17.1`.
  Rests on DEC-81.
- **ENVIRONMENT-16** If a declared version of a tool cannot be obtained from
  the catalog or a declared source, Bootwright MUST block each add-on run
  whose step folder needs that tool, with `trust.content-unavailable`.
  Rests on DEC-81.
- **ENVIRONMENT-17** Bootwright MUST NOT treat a change of a version in
  `spec.buildTools` as a change of the request of a done step.
  Rests on DEC-81.

[trust](../trust/trust.md) says in which order Bootwright uses the catalog
and the declared sources. A difference between the tools of Bootwright and
those of the engine shows as an Application that is out of sync after the
hand-off. The operator then declares the versions that the engine uses.

### Lifecycle login

- **ENVIRONMENT-18** If a Machine has Bootwright install its operating
  system and `spec.remoteMachinesAccessKey` is absent, Bootwright MUST refuse
  the input with `input.invalid`.

## Scenarios

### ENVIRONMENT-S1 Names from the domains

Proves: ENVIRONMENT-2, ENVIRONMENT-3.

- Given the `Environment` of the example platform
- And the Machine `ceph-dc1-01` does not declare its own FQDN
- When the operator runs `bootwright validate --effective`
- Then the FQDN of `ceph-dc1-01` is `ceph-dc1-01.machines.example.test`
- And the DNS domain of the cluster `ocp-east` is `ocp-east.clusters.example.test`

### ENVIRONMENT-S2 A default fills an omitted field

Proves: ENVIRONMENT-5, ENVIRONMENT-6, ENVIRONMENT-7, ENVIRONMENT-8.

- Given the `defaults` of the example
- And the `MachineInstallProfile` `rhel-ceph-node` omits `ntp` and declares `proxy: null`
- And the cluster `ocp-east` declares its own `install.ntp` list with one server
- When the operator runs `bootwright validate --effective`
- Then `rhel-ceph-node` shows the servers `default-01` and `default-02`, and no proxy
- And `ocp-east` shows only its own server

### ENVIRONMENT-S3 A site that is not declared

Proves: ENVIRONMENT-4.

- Given the Machine `ceph-dc1-01` names the site `dc4`, and `spec.sites` has no `dc4`
- When the operator runs `bootwright apply`
- Then Bootwright refuses the command with `input.unknown-reference` before any change
- And the diagnostic names `ceph-dc1-01` and `dc4`, and the exit code is 3

### ENVIRONMENT-S4 Two Environments

Proves: ENVIRONMENT-1.

- Given two input files in `blueprint` that each declare an `Environment`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.invalid`

### ENVIRONMENT-S5 A default that breaks a check

Proves: ENVIRONMENT-9, ENVIRONMENT-10.

- Given `spec.defaults.MachineInstallProfile.ntp` names the server `default-09`
- And no `NTPServer` named `default-09` exists
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.unknown-reference` for `rhel-ceph-node`
- And the diagnostic names `spec.defaults` as the origin of the value

### ENVIRONMENT-S6 A build tool that is not available

Proves: ENVIRONMENT-14, ENVIRONMENT-15, ENVIRONMENT-16.

- Given `spec.buildTools.helm: 3.17.1`, and a catalog without `helm-3.17.1`
- And the vendor's source does not answer
- When the operator runs `bootwright apply`
- Then the add-on run of `secondary-networks` on `ocp-east` is blocked with `trust.content-unavailable`
- And every add-on run that needs no Helm build continues

### ENVIRONMENT-S7 A new tool version and a done step

Proves: ENVIRONMENT-17.

- Given a done step whose step folder was built with Helm `3.17.1`
- When the operator changes `spec.buildTools.helm` and runs `bootwright apply`
- Then Bootwright skips the done step
- And it uses the new version for the next build

### ENVIRONMENT-S8 An install without a lifecycle key

Proves: ENVIRONMENT-18.

- Given a Machine that Bootwright installs, and an `Environment` without `remoteMachinesAccessKey`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.invalid`

## Diagnostics

This file owns no code. Its rules raise `input.invalid` and
`input.unknown-reference` ([input](../lifecycle/input.md)) and
`trust.content-unavailable` ([trust](../trust/trust.md)); those files give
the next step.

## Fields

### Environment

The shared facts of one environment. Every field is `live`: the
`Environment` creates no native object. A change of `domains` or `defaults`
changes the objects that use it (ENVIRONMENT-13).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.domains.base` | string | yes | | live | The base DNS zone. A lower-case DNS name without a trailing dot. |
| `spec.domains.machines` | string | no | `base` | live | The zone of Machine FQDNs (ENVIRONMENT-2). |
| `spec.domains.clusters` | string | no | `base` | live | The zone of cluster domains (ENVIRONMENT-3). |
| `spec.sites[]` | list of objects | no | none | live | The declared sites. |
| `spec.sites[].name` | string | yes | | live | A DNS label, unique in the list. Other objects name the site by it. |
| `spec.sites[].description` | string | no | | live | A text for people. |
| `spec.remoteMachinesAccessKey.keyPairRef` | string | when | | live | A `Secret` of type `sshKeyPair`: the key pair of the lifecycle login. Required when Bootwright installs a Machine (ENVIRONMENT-18). |
| `spec.buildTools.kustomize` | string | no | the build's version | live | An exact version, for example `5.6.0`. No `v` prefix, no `latest`, no range. |
| `spec.buildTools.helm` | string | no | the build's version | live | An exact version, for example `3.17.1`, in the same form. |
| `spec.defaults.<Kind>` | object | no | none | live | A partial `spec` of the kind `<Kind>`. It may leave out the kind's required fields. |
