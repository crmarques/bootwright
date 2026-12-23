# Extensions: scenarios

Rules: [extensions](extensions.md). `demo-store` is an extension that the build
does not ship. Its folder lies outside this repository.

### EXTENSIONS-S1 A product is added without a new build

Proves: EXTENSIONS-4, EXTENSIONS-7, EXTENSIONS-12, EXTENSIONS-16, TRUST-54,
CORE-2, CORE-3.

- Given an unchanged Bootwright binary and a new `blueprint` with one
  `StorageCluster` that says `extension: demo-store`
- When the operator runs `bootwright extension add --from-dir ./demo-store`,
  accepts it and runs `bootwright apply`
- Then adding it asked for one `trust` acceptance with its rights, and ran no
  code of it
- And the plan names `demo-store` with its version, SHA-256 and rights, and
  asks nothing more for it
- And the cluster goes through the same decisions, records and messages as one
  of a shipped extension

### EXTENSIONS-S2 An extension that the catalog does not have

Proves: EXTENSIONS-1, EXTENSIONS-9.

- Given the catalog has no `demo-store`, and a `StorageCluster` names it
- When the operator runs `bootwright validate`
- Then Bootwright refuses the object with `extensions.not-in-catalog`, lists
  the extensions that serve a `StorageCluster`, and downloads nothing
- And a `DNSServer` with `extension: demo-rack`, which is in the catalog and
  serves only machines, is refused with `interfaces.unsupported`

### EXTENSIONS-S3 Which version is active

Proves: EXTENSIONS-2, EXTENSIONS-5.

- Given the build ships `demo-rack` `2.1.0`, and the operator added `2.0.0`
  of another author
- When a new build that ships `2.2.0` is installed
- Then `extension list` shows `2.0.0` as active, and marks that it hides `2.2.0`
- And `extension add` of `2.1.0`, which the catalog still holds, makes that
  one active without a new acceptance
- And every context then plans with `2.1.0`

### EXTENSIONS-S4 Two extensions with one client tool

Proves: EXTENSIONS-3.

- Given `demo-store` has the client tool `democtl`
- When the operator adds a second extension that also has `democtl`
- Then Bootwright refuses it with `extensions.conflict`, names both, and the
  catalog does not change
- And when a new build brings such a second extension, `controller install`
  names both, `demo-store` stays active, and only an object that selects the
  new one is refused, with `extensions.not-in-catalog`

### EXTENSIONS-S15 New outside code under a second approver

Proves: EXTENSIONS-12, SAFETY-76.

- Given a context with `approval: independent`, an extension of another author
  at `1.0.0` that it uses, and `1.1.0`, which one operator added and accepted
- When that operator runs `bootwright apply` for a `live` change
- Then the plan shows the first use of `1.1.0` as a `trust` effect and its
  steps as `observe`, and refuses with `safety.approval-required` until the
  approval file exists
- And before that, only pure operations of `1.1.0` run
- And in a context with `approval: operator` the plan names `1.1.0` and asks
  nothing more for it

### EXTENSIONS-S5 A package that breaks a condition

Proves: EXTENSIONS-6, EXTENSIONS-18, PROTOCOL-4.

- Given one copy of `demo-store` per row of the table of EXTENSIONS-6, each
  with that one fault
- When the operator adds it
- Then each is refused with `extensions.invalid` and its own reason, and the
  catalog does not change

### EXTENSIONS-S6 The same folder gives the same identity

Proves: EXTENSIONS-6, EXTENSIONS-8, EXTENSIONS-23.

- Given the folder of `demo-store` on two controllers with other file times and
  owners
- When it is packed on each
- Then both have the same SHA-256, also when another tool compressed one of them
- And a changed file under the same version is refused by the catalog that
  already has it
- And an archive to which somebody added `tests/run.yaml` is refused with
  `extensions.invalid` and the reason `content`

### EXTENSIONS-S7 A new version changes no finished step

Proves: EXTENSIONS-5, EXTENSIONS-10.

- Given a `done` step of a storage cluster made with `demo-store` `1.0.0`, and
  an approved operation of another context that runs with it
- When the operator adds `1.1.0` and nothing else changes
- Then `diff` shows no step of the cluster
- And the running operation ends with `1.0.0`, which its record names

### EXTENSIONS-S8 A version that cannot read the state

Proves: EXTENSIONS-11, EXTENSIONS-17.

- Given a recorded state of version 1, and `demo-store` `2.0.0`, which reads
  only version 2
- When the operator adds `2.0.0` and runs `bootwright apply`
- Then the object is blocked with `extensions.state-unreadable`, and the
  message names `1.0.0`
- And after `extension add` of `1.0.0` again, the object can be finished
- And `1.0.0` cannot be removed from the catalog while that record names it,
  nor later while its `leftovers` finds a program on the controller host

### EXTENSIONS-S9 An extension moves to its own repository

Proves: EXTENSIONS-14, EXTENSIONS-15, CORE-3.

- Given a shipped extension that a context uses
- When its folder is copied to an empty repository, packed there, and added to
  a build without that folder
- Then its conformance cases pass in the new repository
- And `diff` of the context shows no step

### EXTENSIONS-S10 An extension gives a weaker class

Proves: EXTENSIONS-13.

- Given an implementation whose answer gives the removal of a volume the class
  `change`
- When the operator runs `bootwright destroy --dry-run`
- Then the plan shows the removal as `data-loss`

### EXTENSIONS-S11 A changed tree and a stopped add

Proves: EXTENSIONS-19.

- Given a file in the unpacked tree of `demo-store` that somebody changed
- When an operation needs the extension
- Then Bootwright makes the tree again from the archive before it runs code
- And an add that is killed before its end leaves no entry: `extension list`
  does not show the package, and the next add removes the rest

### EXTENSIONS-S12 A revoked version is deleted

Proves: EXTENSIONS-20, TRUST-55.

- Given the revoked version `1.0.0` of `demo-store`, which no context names
- When the operator runs `bootwright extension delete --name demo-store
  --version 1.0.0 --yes`
- Then no code of it runs, and Bootwright refuses with
  `safety.acceptance-required`: the effect says that nobody checked what the
  version left on this host
- And with `--accept <id>` it deletes the archive, the tree and the entry, and
  the digest stays in `revoked`

### EXTENSIONS-S13 An extension that needs another one

Proves: EXTENSIONS-21, EXTENSIONS-15.

- Given `demo-store` requires `demo-rack` in the range `>=2.0.0 <3.0.0`, and
  the active version of `demo-rack` is `2.1.0`
- When the operator runs `bootwright validate` with one object of `demo-store`
- Then Bootwright loads `demo-rack` `2.1.0` too, and the plan names both
- And once `demo-rack` `1.9.0` is the active version, the object is refused
  with `extensions.not-in-catalog`, which names the range

### EXTENSIONS-S14 What does the work

Proves: EXTENSIONS-24, CORE-14.

- Given the extension `demo-rack`, which starts and clears machines
- When its table of effects has a row `Clear a disk | a script |` without a
  document of the vendor
- Then the check of the specs fails and names the row
- And with `Own: a script`, the rule that allows it and a link it passes: a
  reader sees that this effect is not the vendor's way, and why
