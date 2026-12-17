# A string the installer reads as a number or a boolean

The OpenShift installer reads `install-config.yaml` and `agent-config.yaml` with
`sigs.k8s.io/yaml` `UnmarshalStrict` over a YAML 1.1 resolver, which differs from
PyYAML's. Plain scalars that PyYAML leaves unquoted are read back as other types
into string fields without any error. The build writes both files through the
[`to_installer_yaml` filter](../../ansible/collections/ansible_collections/bootwright/core/plugins/filter/to_installer_yaml.py)
in [the media role's build task](../../ansible/collections/ansible_collections/bootwright/core/roles/containercluster_media_agent/tasks/build.yml),
owned by [the install inputs](../../specs/base/openshift.md#install-inputs-and-secrets).
Do not replace it with `to_nice_yaml` or `to_nice_json`.

| Written plain | Read as |
| --- | --- |
| `1e3`, `1E+3` | `1000` |
| `5E2` | `500` |
| `0o17` | `15` |
| `0987654321` | `9.8765434e+08` |
| `09876`, `08` | `9876`, `8` |
| `12E45` | `+Inf` |
| `Y`, `y` | `true` |
| `n` | `false` |

A hostname of `y` reaches the installer as `true`, and a rewritten root-device hint
(`hctl`, `serialNumber`, `wwn`, all compared exactly) selects no disk.

JSON syntax is YAML whose strings are all double-quoted, but `to_nice_json` is not
safe either. With `ensure_ascii` on, a code point above U+FFFF becomes a surrogate
pair, and the reader refuses any `\u` escape from U+D800 to U+DFFF. With it off, the
reader refuses a raw DEL, a C1 control or U+FFFE and folds a raw NEL in a quoted string
into a space. The filter therefore writes every string double-quoted, every
character outside printable ASCII escaped, and a code point above U+FFFF as the
eight-digit `\UXXXXXXXX` escape. Its test pins each escape, and a hostname or an
NMState `description` (free text) is a likely carrier. Probed with the reader at the
versions the 4.21 installer pins; the install configuration's own reader was read,
not probed.
