# API definitions

One file per kind, in the format of [definitions](../specs/api/definitions.md).
A file holds the fields, their meaning, defaults, change classes and
references. The rules of each domain are in the [specs](../specs/README.md); no
table there repeats a field.

| Folder | Holds |
| --- | --- |
| `core/` | All 40 kinds, and `common.yaml` with the shapes that several kinds share. No file names a product. |
| `core/interfaces/` | The 17 interfaces: operations, flows, facts and codes of each. `protocol.yaml` has the request and the records of a call, `types.yaml` their shared shapes, `examples/boot.yaml` one whole call. |
| `extensions/<name>/extension.yaml` | The descriptor of one of the 22 extensions. |
| `extensions/<name>/<Interface>/implementation.yaml` | What serves an interface: its features, rights, client tools, limits, and the schema of each `config`. |
| `addons/<name>/addon.yaml` | The descriptors of the 33 add-ons. |
| `extensions/emulated-baremetal/examples/lab/` | A lab on one machine: an emulated physical host with RHEL. |
| `extensions/vsphere/examples/lab/` | Virtual machines from a template on vSphere. |
| `examples/` | Sixteen examples, each with its plan: from one service (`standalone`) to a whole platform (`cloud-platform`) and disaster recovery between two data centers (`metro-dr`). `existing-host` uses a machine that others provide, and has a runbook for people. Five of them try everything that the definitions know: `site-services`, `machine-park`, `storage-pair`, `cluster-shapes` and `three-regions`. Two of these bring extensions of others in a folder beside their input. |

A folder below `extensions/` moves to `extensions/<name>/` at the top of the
repository together with the code of that product.

## Adding a product

A vendor whose hardware controllers differ only in how they start from a
medium is one small folder: the descriptor `extension.yaml`, a `README.md`, a
playbook `boot.yaml`, and this file:

```yaml
# extensions/<vendor>/MachineProvider/implementation.yaml
apiVersion: bootwright.io/v1alpha1
kind: Implementation
metadata:
  name: MachineProvider

spec:
  interfaceVersion: 1

  extends:
    extension: redfish

    operations:
      - boot

  machines: physical
  mediaBy: url

  features:
    - boot
    - firmware
    - restartController
    - trustMedia

  stateVersion: 1

  rights:
    - name: network
```

`boot.yaml` is beside it. After `bootwright extension add --from-dir <folder>`,
an input file says `extension: <vendor>`. No build of Bootwright is needed.
