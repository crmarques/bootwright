# Bootwright v1alpha1

The [kind index](../../specs/api/kinds.md) lists each document's source and
field table. [Object rules](../../specs/api/objects.md) govern the shared
envelope. The package reads `bootwright.io/v1alpha1` documents without
filesystem, network or controller access.

## Read documents

- `Decode(data)` accepts a complete YAML or JSON document. Multiple YAML
  documents in one file are legal only for `Secret` declarations.
- `DecodeBlueprint(files)` takes the contents of regular files in one
  selected tree. The caller checks the commit and rejects symbolic links.
  The decoder reads `.yaml` and `.yml` files, requires one `Environment`,
  checks input locations and unique identities and returns objects in
  kind/name order.
- `Kinds()` lists registered kinds. `Kind.Location()` distinguishes blueprint
  inputs, package descriptors, layer files and controller policy. Callers
  reading individual files check the location against the expected source.
- `JSONSchema(kind)` returns a Draft 2020-12 structural schema. An empty
  kind selects the full union. Use it on complete documents after applying
  shared defaults. The decoder also checks YAML syntax, conditional fields
  and local invariants that the schema cannot express.

Every decoded `Object.Spec` points to its concrete `<Kind>Spec`. Use
`Decode` for strict input. Direct unmarshalling into a Go struct bypasses
the wire checks.

```go
objects, err := v1alpha1.DecodeBlueprint(files)
if err != nil {
    return err
}
for _, obj := range objects {
    if repo, ok := obj.Spec.(*v1alpha1.GitRepositorySpec); ok {
        fmt.Println(obj.Identity(), repo.Project)
    }
}
```

## Write YAML

Use `obj.YAML()` for a new document. It preserves struct field order and
applies the [YAML layout](../../specs/api/yaml.md). For command output,
use `internal/yamlformat.Marshal` with public JSON tags.
Select and redact the output fields before formatting.

## What the result means

The decoder rejects duplicate keys, unknown fields, aliases, wrong scalar
types and reserved labels. [Environment defaults](../../specs/api/environment.md)
fill omitted fields recursively. Lists and maps replace as a whole. An
explicit `null` suppresses inheritance. Keep the original bytes for edits
and provenance. A decoded value cannot reproduce comments, omissions or
the source of every inherited field.

The [validation pipeline](../../specs/lifecycle/input.md) also requires
field-table defaults, cross-object references, catalog, topology, access
and dependency checks. Those stages and the CLI diagnostics are pending.
A decoded document alone cannot authorize an operation.

## Change the API

Update the owning field table and scenario. Match them in the Go type,
its JSON tags and local validation. Register new kinds in
[object.go](object.go). [decode.go](decode.go) and [schema.go](schema.go)
read the same fields. Use pointers for optional scalars whose zero value
has meaning and `omitzero` on collections whose empty value matters.
Use the `explicit` tag to exclude a whole field (`*`) or specific enum
values from inherited defaults.
Exercise both accepted and rejected documents with
`./scripts/go test -count=1 ./api/v1alpha1/...`.
