# API definitions

`core/` has one file for each kind, in the format of
[definitions](../specs/api/definitions.md). It holds the fields with their meaning,
defaults and references. `bootwright explain --kind <Kind>` shows the same. What the
kinds are for is in [kinds](../specs/api/kinds.md).

| Path | Holds |
| --- | --- |
| `core/<Kind>.yaml` | One kind: of the input files, or of a definition itself (`KindDefinition`, `InterfaceDefinition`, `Extension`, `Implementation`, `Addon`) |
| `core/common.yaml` | Shapes that several kinds share |
| `core/interfaces/<Interface>.yaml` | The operations of one [interface](../specs/core/calls.md), with inputs and outputs |
| `core/interfaces/call.yaml` | The request, the events and the result of a call, and an instruction of a runbook |

No file here names a product. The fields of one product are in
`extensions/<name>/<Interface>/implementation.yaml`, below `config`.

These files are part of the program: the core reads them to check, complete, order and
show objects. Go code has no second list of fields.
