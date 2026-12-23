# Interfaces: scenarios

Rules: [interfaces](interfaces.md). All of them run against the extension
`fake`.

### INTERFACES-S1 A plan needs a feature that the extension lacks

Proves: INTERFACES-2, INTERFACES-15.

- Given a provider whose implementation does not list `firmware`, and a
  physical Machine of it with `spec.hardware.firmware`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `interfaces.unsupported` and names the object,
  its extension and `firmware`
- And a `StoragePool` whose native field the extension of its cluster cannot
  carry out is refused in the same way, and the field is named

### INTERFACES-S2 Outputs reach the next step

Proves: INTERFACES-1, INTERFACES-3, INTERFACES-4, CORE-4.

- Given a cluster of an extension whose `validate` names three members,
  one release and one endpoint, and whose `prepare` gives one medium per
  member
- When the operator runs `bootwright apply`
- Then each call gets only the inputs of its operation, with every reference,
  Secret file and address resolved, and with the network and disks of each
  member
- And a `prepare` that leaves out the medium of one member fails with
  `apply.step-failed`, before any machine starts
- And an `observe` that answers `absent` without any output is complete

### INTERFACES-S3 A flow stops in the middle

Proves: INTERFACES-8.

- Given `boot` of `store-01` ended, and the controller lost power before
  `eject`
- When the operator runs `bootwright operation resume`
- Then the flow observes the machine and continues with `eject`
- And it calls neither `publish` nor `boot` again

### INTERFACES-S4 Reads change nothing

Proves: INTERFACES-5.

- Given an implementation whose `observe` creates a file on its fake product
- When its conformance suite runs
- Then the suite fails and names the operation

### INTERFACES-S5 A thing of someone else

Proves: INTERFACES-6, INTERFACES-7, CORE-11.

- Given a volume with the declared name and the owner mark of another context
- When the operator runs `bootwright destroy --dry-run`
- Then the core turns the answer `present` into `foreign`, and the plan
  removes nothing
- And for an own volume, the plan shows the class `data-loss`

### INTERFACES-S6 Order comes from the definitions

Proves: INTERFACES-11, DEFINITIONS-3, CORE-8.

- Given a `StorageCluster` that names the Network `storage`, and a second one
  that names no network
- When the operator runs `bootwright apply --dry-run`
- Then the first one waits for `storage`, and the second one for nothing

### INTERFACES-S7 A vendor with one difference

Proves: INTERFACES-12, EXTENSIONS-6.

- Given an implementation that extends the generic hardware controller, names
  only `boot` in `extends.operations` and lists the feature `firmware`
- When Bootwright installs and later erases a host of its provider
- Then `boot` comes from the vendor, and every other operation from the
  generic one, with the time limits of the generic one
- And `restartController`, which it does not list, is refused with
  `interfaces.unsupported`
- And a `config` field that both define makes `extension add` refuse the
  package

### INTERFACES-S8 The suite finds what an implementation lacks

Proves: INTERFACES-10, INTERFACES-13, HARNESS-9, HARNESS-10.

- Given an implementation in a repository of its own, whose `undo` answers
  nothing
- When its author runs `bootwright extension check`
- Then the suite of its interface fails at the removal
- And it also fails for an operation that ends with a core code that its
  interface does not list

### INTERFACES-S9 An implementation for another version of the interface

Proves: INTERFACES-14, EXTENSIONS-6.

- Given an implementation with `interfaceVersion: 2`, and a build that speaks
  version 1 of that interface
- When the operator adds its extension
- Then Bootwright refuses with `extensions.invalid` and the reason
  `interface`, and names both versions
- And a build that speaks both accepts it beside one of version 1
