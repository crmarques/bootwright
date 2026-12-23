# Definitions: scenarios

Rules: [definitions](definitions.md). `demo-store` is an extension with a
`StorageCluster` and a `StorageObject`. The latter defines the resource type
`snapshotSchedule`.

### DEFINITIONS-S1 What an extension defines works in every command

Proves: DEFINITIONS-1, DEFINITIONS-8.

- Given a `StorageResource` of the type `snapshotSchedule`, whose schema has a
  default, a reference and the fact `nextRun`
- When the operator runs `validate`, `diff`, `get` and `schema`
- Then each command treats its `config` like native fields: the default is
  filled in, a name that leads nowhere is refused with the field path, and
  `get` shows `nextRun`

### DEFINITIONS-S2 A definition with a gap

Proves: DEFINITIONS-2, DEFINITIONS-3, DEFINITIONS-4.

- Given `config` schemas that each lack one of these: `additionalProperties`, a
  `description`, a change class, the types of a Secret field
- When the operator adds the extension
- Then each is refused with `extensions.invalid`, the reason `definition` and
  the field path

### DEFINITIONS-S3 Configuration of the wrong product

Proves: DEFINITIONS-5, DEFINITIONS-27.

- Given a provider with `extension: demo-rack` and a `config` field that only
  another product has
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` and names the field
- And it refuses any `config` where `demo-rack` has no schema for that place
- And a provider without a `config`, whose extension requires `config.url`, is
  refused with the path `spec.config.url`

### DEFINITIONS-S4 A check between two fields

Proves: DEFINITIONS-6.

- Given the `x-rules` of the `config` of `demo-store` say that `spare` needs
  `mirror`
- When a storage cluster has `config.spare` and no `config.mirror`
- Then `validate` refuses it with the message of that rule, and starts no
  process

### DEFINITIONS-S5 Go types and definitions agree

Proves: DEFINITIONS-9, OBJECTS-1.

- Given the valid and invalid documents of every kind
- When the Go decoder and the definition each judge a document
- Then both accept it, or both refuse it at the same field

### DEFINITIONS-S6 A name that gives no order

Proves: DEFINITIONS-3, INTERFACES-11.

- Given two networks of one provider that each name the other in a field with
  `x-order: false`, and a machine on one of them
- When the operator runs `bootwright apply --dry-run`
- Then neither network waits for the other, and there is no cycle
- And a name that leads nowhere is still refused in that field
