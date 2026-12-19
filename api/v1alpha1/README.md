# Bootwright v1alpha1

The [blueprint design](design.md) explains ownership and change boundaries.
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
- `PlanBindings(objects, packages)` checks the graph and returns delivery by
  target in prerequisite order. A bootstrap run will need an explicit transfer.
- `Kinds()` lists registered kinds. `Kind.Location()` distinguishes blueprint
  inputs, package descriptors, layer files and controller policy. Callers
  reading individual files check the location against the expected source.
- `ResolveBlueprint(files)` also retains authored bytes and field origins.
  Use `Source(file)` for edits and `Origin("GitRepository/apps", "spec.serverRef")`
  to trace an effective value. Lists have zero-based indices and maps use
  quoted subscripts. A suppressed field points to its explicit null.
- `SchemaFor(kind, Authored)` describes input before inheritance.
  `SchemaFor(kind, Effective)` requires complete documents and is also
  available as `JSONSchema(kind)`. Both use Draft 2020-12. An empty kind
  selects the full union. Session policies have no inheritable fields.
- Use `addons.Admit(files, catalog)` for the CLI's offline package policy and
  resolved dependency graph. Supply regular files read under the input
  limits. The result retains original bytes and a list of deferred checks.
  `Admit(files, descriptors, checks)` accepts an explicit package policy.
  An empty policy defers catalog trust and package reservation checks.
- `ValidateBlueprint(objects, packages)` takes the complete decoded tree
  and the pinned `Addon` descriptors. It checks infrastructure assignments,
  Ceph and service identities, typed inputs and outputs, effective ranges,
  binding dependencies, grants and GitOps routes. It joins independent errors. It cannot verify package artifacts.
- `ResolveDependencies(objects, packages)` returns the admitted runs, edges
  and GitOps destinations. Use `Dependencies.BindingGoals` to filter these
  runs by the operator's scope. A nil scope selects the full tree. A cluster selection
  includes optional runs on that cluster only when explicitly requested.
  The planner must still include all transitive prerequisites.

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
explicit `null` suppresses inheritance. Re-encoding a resolved object
discards that suppression, omissions and comments. Keep the source for edits.

The complete [validation pipeline](../../specs/lifecycle/input.md) still
needs artifact checks, rendered
identity and access checks, ordering across native effects, and staged
diagnostics with origins. Only observation can prove available capacity,
ownership, working credentials or a successful transfer. The API performs
no provisioning and grants no authority to act.

## Admission and export

Use `ResolvedBlueprint.EditSource` with a byte edit to produce an isolated
authored tree. Re-admit it before planning. `Portable()` returns the complete
declarations in admission order. Call `YAML()` on each returned envelope.
Keep the Environment with them. This form omits comments and preserves
nulls, omissions, empty mappings and the distinction between false and absent.
The [round-trip test](portable_test.go) exercises proxy suppression.

Admission resolves literal and inherited policy before consumer checks.
Pod and service defaults follow the install address family. Each retained
disk needs a declared consumer. A node or endpoint cannot take another
owner's DNS name. Plan requests compare physical disks by serial, Ceph
hosts by machine, services by type and ID, and credentials by service and
path. Only the ordering of collections with a stable key is normalized.
A first plan after upgrading can show changed request fingerprints for
previously unsorted inputs. Review the plan against the original commit.

### Security boundaries

- Repository and signing-key sources require absolute HTTPS URLs without
  user information. Omitted update policy selects release updates.
- The [Ceph option types](ceph_public.go) list the supported public service
  fields. Unclassified options are refused. Use `access.grafanaRef` for
  the Grafana login and `orchestration.serviceSecrets` for approved bindings.
  Inline SNMP credentials have no supported destination. Go clients should
  construct `CephOIDC.ServiceSpec` with `*CephDashboardOptions`. The three
  native YAML keys retain their spelling.
- The [delegated catalog](gitops.go) names the allowed Kubernetes kinds.
  Admission and rendering use that catalog. Live discovery must confirm
  namespaced scope before a grant or direct delivery.

Run `python3 -I -B tests/test_schema_parity.py` to exercise both JSON Schema
views, rejected documents and portable exports against the CLI.

## Change the API

Update the owning field table and scenario. Match them in the Go type,
its JSON tags and local validation. Register new kinds in
[object.go](object.go). [decode.go](decode.go) and [schema.go](schema.go)
read the same fields. Use pointers for optional scalars whose zero value
has meaning and `omitzero` on collections whose empty value matters.
Use the `explicit` tag to exclude a whole field (`*`) or specific enum
values from inherited defaults. Use `arm:"true"` for exclusive alternatives
where the author selects the mode and eligible fields can inherit inside it.
Exercise both accepted and rejected documents with
`./scripts/go test -count=1 ./api/v1alpha1/...`.
