# An agent install input does not do what its name suggests

- **Rules:** OPENSHIFT-8, OPENSHIFT-11, OPENSHIFT-57, OPENSHIFT-58,
  CONTROLLER-24, OPENSHIFT-115
- **Source:** read in the installer and assisted-service sources (main, not per
  release); the scalar table was probed with the YAML reader that the 4.21
  installer pins
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/filter/to_installer_yaml.py`,
  `internal/providers/chrony.go`

## FIPS

- `fips: true` reaches the agent as an `AgentClusterInstall` install-config
  override and as the `fips=1` kernel argument of the ISO.
- The installer refuses it unless its binary is FIPS-capable and its host is in
  FIPS mode. A static binary always refuses, and names the FIPS-capable
  installer. A documented bypass turns the check into a warning and marks the
  configuration. Do not set it.
- The FIPS-capable installer is a separate binary for one exact release, built
  for RHEL 9.
- With `fips: true` the installer rejects an `ssh-ed25519` node key. It accepts
  `ssh-rsa` and ECDSA. Without an early check, the image build stops late with
  the installer's own text.

## Disk encryption

- The only route is `diskEncryption` in `agent-cluster-install.yaml`. The
  install config and the agent config have no field for it.
- `enableOn` accepts `none`, `all`, `masters` or `workers`. A newer CRD lists
  `arbiters` and combinations, but the installer's own validation rejects them.
- `agent create cluster-manifests` deletes `install-config.yaml` and
  `agent-config.yaml` and writes manifests in their place. Make any later edit
  in those.
- Leftover TPM keys of an earlier system can leave the install stuck. Reset the
  TPM in firmware before the ISO boots.

## Install-time manifests

- The installer loads only top-level `openshift/*.yaml` and `openshift/*.yml`,
  sorted by name.
- The bootstrap creates each manifest and skips one that exists. It retries an
  unknown kind for up to 60 minutes, then fails with `timed out creating
  manifests`.
- A manifest whose CRD comes from an OLM Subscription in the same set succeeds
  only if OLM installs the operator in that window. That depends on the catalog
  being reachable.

## Time servers

- `additionalNTPSources` only adds servers. The `chrony.conf` of the live ISO
  has one `server <source> iburst` line per source and no pool.
- Installed nodes get the installer's own `MachineConfig` per pool,
  `50-<role>s-chrony-configuration`. It starts from
  `pool 0.rhel.pool.ntp.org iburst` and appends a `server` line per source, so
  the public pool stays.
- In the machine config merge, a later name wins the same path. So a
  `MachineConfig` that sorts after it (`99-<role>-...`) replaces the whole file.

## A string read back as a number or a boolean

A hostname or a root-device hint changes, and no error shows. The installer
reads `install-config.yaml` and `agent-config.yaml` with `sigs.k8s.io/yaml`
`UnmarshalStrict`, a YAML 1.1 resolver that differs from PyYAML's. PyYAML
leaves these unquoted:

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

A hostname `y` arrives as `true`. A rewritten hint (`hctl`, `serialNumber`,
`wwn`, all compared exactly) selects no disk.

JSON output (Ansible `to_nice_json`) is not safe either:

- With `ensure_ascii` on, a code point above U+FFFF becomes a surrogate pair.
  The reader refuses any `\u` escape from U+D800 to U+DFFF.
- With it off, the reader refuses a raw DEL, a C1 control or U+FFFE, and folds
  a raw NEL in a quoted string into a space.

What works: write every string double-quoted, escape every character outside
printable ASCII, and write a code point above U+FFFF as the eight-digit
`\UXXXXXXXX`. A hostname or an NMState `description` (free text) is a likely
carrier. The install config's own reader was read, not probed.
