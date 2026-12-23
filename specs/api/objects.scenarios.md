# Objects: scenarios

Rules: [objects](objects.md).

### OBJECTS-S1 An input file with an unknown field

Proves: OBJECTS-1.

- Given `clusters/east/cluster.yaml` declares `spec.verson`, a typing error
  for `spec.version`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `input.invalid`, naming the file and the field
- And nothing changes on any native object

### OBJECTS-S2 A selector that selects nothing yet

Proves: OBJECTS-16, OBJECTS-17.

- Given a binding whose target set selects `KubernetesCluster` objects with
  `location: north`, and no cluster carries that label
- When the operator runs `bootwright apply`
- Then the plan shows the note `objects.empty-selection` for the binding
- And every other object is applied
- When a later commit adds a cluster with `location: north`
- Then the next `apply` selects that cluster

### OBJECTS-S3 An empty selector

Proves: OBJECTS-13.

- Given the binding `ingress` declares `targets.selector: {}`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` at that field

### OBJECTS-S4 A renamed object

Proves: OBJECTS-9.

- Given the `DemoVolume` `data` of `store` exists, and a commit renames it to
  `data-main`
- When the operator runs `bootwright apply`
- Then the plan creates the volume `data-main`
- And it reports `data` as undeclared, with its `destroy` command

### OBJECTS-S5 An add-on descriptor in `blueprint`

Proves: OBJECTS-29, OBJECTS-30.

- Given a file in `blueprint` declares an object of kind `Addon`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid`
- And the message says that an `Addon` lives in a package in the catalog

### OBJECTS-S6 Invalid documents

Proves: OBJECTS-2, OBJECTS-3, OBJECTS-4, OBJECTS-5, OBJECTS-6.

- Given a valid Machine file
- When the file repeats a key, uses an alias, holds a second Machine or names
  another API version, each change alone
- Then each validation refuses the file with `input.invalid`
- And two files with the same Machine give a message that names both
- And one file with two different Secrets is valid

### OBJECTS-S7 Reference boundaries

Proves: OBJECTS-20, OBJECTS-21, OBJECTS-22, OBJECTS-23.

- Given a Machine that names a `BareMetalHost` and an attachment of its
  provider
- When the host is removed from `blueprint`, while a Machine of the same name
  stays
- Then validation reports `input.unknown-reference` at
  `spec.hardware.hostRef`
- And a missing attachment gives the same code at the NIC reference
- And a name that occurs twice in a target set gives `input.invalid`

### OBJECTS-S8 Equivalent intent

Proves: OBJECTS-31, OBJECTS-32, MACHINES-26.

- Given recorded disks and members, and an endpoint that a default fills in
- When keyed lists are reordered, and the same endpoint is written explicitly
- Then the plan keeps each request and immutable digest and reports no field
  change
- And a different address still changes the immutable identity

### OBJECTS-S9 Names across cluster kinds

Proves: OBJECTS-8, OBJECTS-15, OBJECTS-16, OBJECTS-18, OBJECTS-19.

- Given a `KubernetesCluster` and a `StorageCluster` that are both named `store`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` and names both files
- When the storage cluster is renamed, and a target set with the kind
  `KubernetesCluster` selects a label that both carry
- Then the target set selects only the Kubernetes cluster

### OBJECTS-S10 The two forms of an object

Proves: OBJECTS-6, OBJECTS-34, OBJECTS-35.

- Given a `Registry` with `managed: false` and a `url`, and one with
  `extension: demo-registry` and a `machineRef`
- When the operator runs `bootwright validate --effective`
- Then the first one has no step, and the second one is made by `demo-registry`
- And each of these is refused with `input.invalid` at its field: a `Registry`
  with only a `url`, one with `managed: false` and a `machineRef`, a
  `StorageCluster` without `extension` or with `managed: false`, and an object
  of the kind `DemoStore`
- And the message for the `Registry` with only a `url` names `extension` and
  `managed: false`
- And a `StoragePool` with a field `extension` is refused, because it takes
  that of its cluster

### OBJECTS-S12 An edition that extends another extension

Proves: OBJECTS-36, INTERFACES-12.

- Given `demo-store-plus` extends the `StorageCluster` of `demo-store`, and an
  add-on whose target is a `StorageCluster` with `extension: demo-store`
- When the operator binds it to a cluster of each of the two extensions
- Then both are accepted
- And a cluster of a third extension is refused

### OBJECTS-S13 Another extension for a thing that exists

Proves: OBJECTS-37.

- Given a `done` DNSServer with `extension: demo-dns`
- When the operator changes only its `extension` and runs `bootwright apply`
- Then the object is blocked, as for any `immutable` field, and nothing changes

### OBJECTS-S11 A default for an explicit field

Proves: OBJECTS-26, OBJECTS-33.

- Given `spec.defaults` gives a field that its definition marks as explicit
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` at `spec.defaults`
- When a commit instead changes a default that a `done` object uses for an
  immutable field
- Then the plan blocks that object, as for a declared change
