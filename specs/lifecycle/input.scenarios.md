# Input and validation: scenarios

Rules: [input](input.md).

### INPUT-S1 Validating the example platform

Proves: INPUT-2, INPUT-8, INPUT-16, INPUT-17.

- Given the `blueprint` copy of the example, with no error, and its
  extensions and add-ons in the catalog
- When the operator runs `bootwright validate`
- Then Bootwright names the head commit of `blueprint` that it checked
- And it lists the add-on runs of each binding, for example `storage` on
  `east`, `hub` and `west`
- And the command ends with exit code 0

### INPUT-S2 An unknown field

Proves: INPUT-7, INPUT-8, INPUT-12.

- Given a Network file with the field `spec.mtuSize`, which `Network` does
  not admit, and a `StorageCluster` file with a field below `config` that its
  extension does not have
- When the operator runs `bootwright validate`
- Then Bootwright reports `input.invalid` for both, each with the file, the
  line and the field path, but not the value
- And it prints no selections, and the command ends with exit code 3

### INPUT-S3 A broken file stops the later stages

Proves: INPUT-5, INPUT-10.

- Given a YAML syntax error in the file of Machine `store-01`
- When the operator runs `bootwright validate`
- Then Bootwright reports one `input.invalid` that names that file and line
- And it reports no `input.unknown-reference` for `store`, which names that
  Machine

### INPUT-S4 A capability that nothing delivers

Proves: INPUT-8, INPUT-12, INPUT-14.

- Given a commit that removes the binding `ingress`, while the add-on of
  `git-service` requires its capability on `hub`
- When the operator runs `bootwright apply`
- Then Bootwright refuses at validation with `bindings.not-delivered`, naming
  `git-service` and `hub`
- And no step runs and no native object changes
- And `bootwright validate` on the same commit gives the same diagnostic

### INPUT-S5 Checking a folder before a commit

Proves: INPUT-15, INPUT-18, INPUT-19.

- Given a clone of `blueprint` where a person adds a Machine for `east`
- When a check before the merge runs `bootwright validate --from-dir <clone>`
  on a controller with the same catalog
- Then Bootwright checks the folder with every stage and names the folder in
  its result
- And it needs no context and changes neither a copy nor the catalog

### INPUT-S6 Effective objects

Proves: INPUT-15, INPUT-20, INPUT-21.

- Given the `GitRepository` objects `infra` and `apps`, where `infra` does
  not declare `spec.branch`
- When the operator runs `bootwright validate --effective`
- Then the printed `infra` object holds `spec.branch` with the default of its
  definition
- And the input file in `blueprint` stays unchanged
- And the printed objects follow the kind order of
  [kinds](../api/kinds.md), and `apps` comes before `infra`

### INPUT-S7 Two allocation errors

Proves: INPUT-8, INPUT-12, INPUT-22, INPUT-23.

- Given an address range override on `west` that repeats the range of `east`
  outside the network of `west`, and two steps with the same Application name
- When the operator validates the blueprint
- Then the independent failures name the affected targets and no step acts

### INPUT-S8 File order and disconnected validation

Proves: INPUT-3, INPUT-4, INPUT-6, INPUT-9, INPUT-11, INPUT-13.

- Given the catalog, no network, and two bindings that each name a missing
  object
- When a person moves the bindings into different folders, swaps the file
  extensions `.yaml` and `.yml`, and adds an unrelated text file
- Then validation names both broken references by object and field, as before
- And only the source locations and the display order change
- And checks that need a missing object are skipped
- And no credential is read and no server is contacted

### INPUT-S9 Omitted settings behave like explicit ones

Proves: INPUT-26, INPUT-14, NETWORKS-29, MACHINES-25.

- Given a cluster without service ranges in its file
- When a Network overlaps the default service range, or a retained data disk
  has no consumer
- Then the Go admission function and the CLI refuse the blueprint, as they do
  for the same values written out
- And after the correction the install request holds the resolved defaults

### INPUT-S10 Export and target review

Proves: INPUT-27, INPUT-28, INPUT-17.

- Given a default proxy, a client with an explicit null and a GitOps binding
- When the operator validates the portable documents in a new folder
- Then the client still connects directly and the same destinations appear
- And a later label change shows which destinations joined or left

### INPUT-S11 An object of an extension passes every stage

Proves: INPUT-8, INPUT-11, INPUT-13, INPUT-29.

- Given a `StorageCluster` `store` with one error that its extension finds,
  and a `MachineProvider` `rack` with an unknown key in `config`
- When the operator runs `bootwright validate`
- Then `rack` is refused with `input.invalid` at the path of that key
- And `store` is refused with the code of its extension at the field path
  that `validate` gave
- And `validate` was not called for `rack`, and no target was contacted
- When `store` names an extension that the catalog does not have
- Then Bootwright reports `extensions.not-in-catalog` for `store`, and no error
  that only follows from it

### INPUT-S12 Two objects that exclude each other

Proves: INPUT-29, INTERFACES-3, PROTOCOL-2.

- Given two storage clusters with the same address, which name no common
  object, and an extension whose rules forbid that
- When the operator runs `bootwright validate`
- Then the `validate` of each store gets both objects, without a secret value,
  and the command refuses them with the code of the extension
- And no other operation gets an object that the store does not name
