# Trust: scenarios

Rules: [trust](trust.md).

### TRUST-S1 An install from the vendor's source

Proves: TRUST-1, TRUST-7, TRUST-30.

- Given `east` declares release `1.4.2` and no image mirror
- When the operator runs `bootwright apply`
- Then each fetch goes over TLS that is verified against the system trust
- And the operation records each image with its source and its digest

### TRUST-S2 Content from an endpoint that is not declared

Proves: TRUST-3.

- Given the binding `storage` names its `image` on `registry.example.test`
- And no `Registry` object, no vendor default and no field declares that
  registry as a source, and the catalog has no entry for it
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `trust.source-not-declared` before any change

### TRUST-S3 Other bytes under a catalog key

Proves: TRUST-19.

- Given the catalog holds the add-on `ingress` version `0.2.0`
- When the operator runs `addon add` with a changed
  `ingress-0.2.0.tar.gz`
- Then Bootwright refuses with `trust.catalog-key-taken`
- And the catalog entry and its SHA-256 do not change
- And `extension add` and `catalog artifact add` refuse other bytes
  under a known key in the same way

### TRUST-S4 A package added again on a new controller

Proves: TRUST-32.

- Given a restored operation records the SHA-256 of `git-service` `0.2.0`
- And the new controller's catalog holds different bytes for that version
- When an operator runs `bootwright apply` with a binding to that package
- Then Bootwright refuses with `trust.package-changed` and both identities
- And it starts no playbook

### TRUST-S5 A tag that moved

Proves: TRUST-15, TRUST-31.

- Given `store` names its image by the tag `v9.1`
- And the vendor rebuilt that tag after the last operation
- When the operator runs `bootwright apply`
- Then the plan reports `trust.content-changed` and requires acceptance
- And only a new approved operation can use the changed digest

### TRUST-S6 Trusting a machine's host key without a question

Proves: TRUST-36, TRUST-38.

- Given the context was made with `recovery reconstruct --from-git`, so it has
  no trusted host key for `store-01`
- When the operator runs `machine trust --name store-01 --dry-run`
- Then Bootwright shows the fingerprint as a `trust` effect, with an
  acceptance id
- When the operator runs the command again with `--accept <id>`, and the key
  has not changed since the command with `--dry-run`
- Then Bootwright records the key, and later SSH connections to `store-01`
  succeed

### TRUST-S7 A host key that changed

Proves: TRUST-37.

- Given the key that `store-01` shows differs from its trusted host key
- When the operator runs `bootwright apply` and a step needs `store-01`
- Then Bootwright blocks `store-01` with `trust.host-key-not-trusted` and
  sends it no credential
- And every step that does not need that machine goes on

### TRUST-S8 A declared TLS exception

Proves: TRUST-9.

- Given a new commit of `blueprint` declares unverified TLS for the hardware
  controller of `store-01`
- When a pipeline runs `bootwright apply --yes` with no terminal
- Then Bootwright refuses with `safety.acceptance-required`
- And the plan lists the exception as a `trust` effect, with its acceptance
  id

### TRUST-S9 A binding moves to a new package version

Proves: TRUST-44.

- Given the run of the binding `ingress` on `east` is done with version
  `0.1.1` of its add-on
- And the operator added version `0.2.0` to the catalog, and a new commit of
  `blueprint` names `0.2.0` in the binding
- When a pipeline runs `bootwright apply --yes` with no terminal
- Then Bootwright refuses with `safety.acceptance-required` before any change
- And the plan lists the run as a `trust` effect with the old and the new
  SHA-256 and each `localhost` play of `0.2.0`

### TRUST-S10 A changed CA bundle

Proves: TRUST-9.

- Given `StorageCluster/store` names the `caBundle` Secret `mirror-ca` as the
  trust bundle of its package repository
- And the operator stored a new version of `mirror-ca` with `secret set`
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists a `trust` effect that names the package repository
  endpoint and the fingerprints of the old and the new certificates
- And the effect has an acceptance id

### TRUST-S12 A catalog entry changed under its key

Proves: TRUST-26.

- Given the catalog entry `os-9.6-dvd` keeps its recorded size, but its bytes
  changed on disk
- When a step reads the entry in full to publish it
- Then Bootwright fails the step with `trust.catalog-entry-changed`
- And no machine boots from those bytes

### TRUST-S13 A Machine is dropped and comes back

Proves: TRUST-41, TRUST-37.

- Given the operator ran `bootwright forget --kind Machine --name store-01`
- And a later commit declares `store-01` again, as a `provided` machine
- When the operator runs `bootwright apply`
- Then Bootwright blocks `store-01` with `trust.host-key-not-trusted`
- And it sends the machine no credential until `machine trust` records a key

### TRUST-S14 A same-name fork of a role package

Proves: TRUST-44, TRUST-46, TRUST-53.

- Given the build ships an add-on that delivers `gitOpsEngine`, and the
  catalog holds a copy with the same name, another version and another SHA-256
- And the binding `engine` on `hub` names that copy
- When a pipeline runs `bootwright apply --yes` with no terminal
- Then Bootwright refuses with `safety.acceptance-required` before any change
- And the plan lists a `trust` effect that names the SHA-256, the role GitOps
  engine, and the administration of `hub` and the Git read login that it gets
- When the operator accepts that effect
- Then the add-on runs like any other, without a new build
- Given instead a package with the name of the shipped one that does not
  deliver `gitOpsEngine`
- Then the effect names no role, and the package gets no right of one

### TRUST-S20 An entry without provenance

Proves: TRUST-28, TRUST-48.

- Given the catalog holds `helm-4.3.10` whose record has no provenance
- When `controller prepare` needs `helm-4.3.10`, or the operator runs
  `bootwright catalog verify` or `catalog artifact show --name helm-4.3.10`
- Then Bootwright refuses with `trust.content-unavailable`, names the entry
  and says to delete it with `catalog artifact delete` and add it again,
  after a context that uses it releases it
- And `bootwright catalog artifact delete --name helm-4.3.10` removes it
- Given instead the `blueprint` of context `prd` declares an object that names
  `helm-4.3.10`
- Then `catalog artifact delete` refuses with `destroy.in-use`, names `prd`
  and that object, and says to remove the use or delete `prd` with
  `context delete --name prd`, naming `--abandon` for a context that owns
  resources

### TRUST-S23 An unsafe archive

Proves: TRUST-17, TRUST-50, TRUST-51, TRUST-52.

- Given a tar.gz file that holds a symbolic link, a path with `..`, or two
  files with the base name of the wanted executable
- When the operator runs `catalog artifact add` without `--member`
- Then Bootwright refuses the add, writes no entry and executes nothing
- Given a safe archive with two files of that base name
- When the operator adds it with `--member <path>`
- Then the catalog holds only the selected file, and its record has the
  format, the member path, and the size and SHA-256 of the archive and of the
  payload
- Given an archive with more than 10,000 entries, or an executable that is
  larger than 1 GiB only after decompression
- Then Bootwright refuses the add

### TRUST-S24 A package is accepted before its code runs

Proves: TRUST-54, PROTOCOL-14, SAFETY-4.

- Given the package `demo-store`, which the build does not ship and which fills
  the role of a cluster
- When a script runs `bootwright extension add --from-file
  demo-store.tar.gz --yes`
- Then Bootwright refuses with `safety.acceptance-required`, shows the SHA-256,
  the kinds that it serves, each right, the role with what it gets and the
  acceptance id, and adds nothing
- When the script passes `--accept <id>`
- Then the entry records the account and the time, and no code of the package
  has run
- And a `validate` of any context can now call it, within the limits of a pure
  operation

### TRUST-S25 A package is revoked while it is in use

Proves: TRUST-55, EXTENSIONS-11.

- Given `demo-store` `1.0.0` in the records of two contexts, and an unfinished
  operation that pins it
- When the administrator runs `bootwright controller trust revoke --sha256
  <digest of its archive>`
- Then the command names both contexts, each object and the operation
- And `operation resume`, a removal and a restored context are blocked with
  `trust.content-unavailable`, and no code of the package runs
- When the operator adds `1.0.1`, which reads the same state, and runs
  `bootwright apply`
- Then the work goes on with `1.0.1`

### TRUST-S26 The first use in a second context

Proves: TRUST-56, TRUST-44, EXTENSIONS-12.

- Given the extension `demo-store` and the add-on `demo-panel`, which the build
  does not ship, are accepted on the controller, and only the context `lab`
  used them
- When the operator of the context `prd` declares both and runs `bootwright
  apply`
- Then the plan names `demo-store` with its version, SHA-256 and rights, and
  asks nothing more for it
- And it has a `trust` effect that names `demo-panel`, shows its step as
  `observe`, and no code of `demo-panel` has run in `prd`
- When the operator accepts, and the observation finds something that the plan
  would have to remove
- Then Bootwright changes nothing and asks for a new consent that names it

### TRUST-S27 A package is revoked while a call runs

Proves: TRUST-57, TRUST-55.

- Given a call of `demo-store` that works for ten minutes, in a flow with two
  more operations
- When the administrator revokes the package during that call
- Then the command names the running operation, and the call goes on
- And no other operation of the flow starts: the step is blocked with
  `trust.content-unavailable`
- And with a `tools.json` that its group can write, no call of any package
  starts
