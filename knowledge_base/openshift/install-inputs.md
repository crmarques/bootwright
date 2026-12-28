# An agent install input does not do what its name suggests

- **Rules:** OPENSHIFT-8, OPENSHIFT-57, OPENSHIFT-71, OPENSHIFT-138, OPENSHIFT-139,
  OPENSHIFT-140, OPENSHIFT-156
- **Source:** read in the sources of the installer and assisted-service (`main`, not per
  release); the table of values was tried with the YAML reader of the 4.21 installer;
  "seen" was seen in an install
- **Code on main-v3:** `internal/providers/chrony.go`, `internal/providers/openshift.go`,
  `ansible/collections/ansible_collections/bootwright/core/plugins/filter/agent_disk_encryption.py`

## Files

- `agent create image` **deletes** its input files. Keep what they are made from.
- `agent create cluster-manifests` puts manifests in the place of `install-config.yaml`
  and `agent-config.yaml`. Later changes belong there.
- Extra manifests: only `openshift/*.yaml` and `openshift/*.yml`, sorted by name. The
  bootstrap skips one that exists. An unknown kind is tried for 60 minutes, then
  `timed out creating manifests`.
- Without the section `compute`, the installer waits for three workers for ever. Write
  `replicas`, also when it is 0.
- A password in the pull secret with a line end gives HTTP 400 at the registry (seen).

## The network of the members

`192.0.2.0/24` and `2001:db8::/32` are made for examples. The installer and its service
take them. Then `bootkube` on the first member ends again and again with `machineNetwork
CIDR is reserved and unsupported`, and the installer says only `Waiting for bootkube`
(seen with 4.22.22; `getMachineCIDR` in cluster-etcd-operator). `198.51.100.0/24` and
`203.0.113.0/24` are not in that comparison.

## Disk encryption

- The only field is `spec.diskEncryption` in
  `cluster-manifests/agent-cluster-install.yaml`. It ran on one member with FIPS and an
  emulated TPM, and never on three physical ones.
- `enableOn` takes `none`, `all`, `masters` or `workers`. A newer CRD lists more, but
  the installer refuses them.
- This way the service of the installer refuses a member without a TPM before it writes.
  A `MachineConfig` with `storage.luks` works too, but nothing checks the TPM first.
- Old keys in the TPM can stop the install. A person clears the TPM in the firmware.

## Time

- `additionalNTPSources` only **adds** servers. The nodes get
  `50-<role>s-chrony-configuration`, which still has `pool 0.rhel.pool.ntp.org iburst`.
- A later name wins the same path. So a `MachineConfig` `99-<role>-...` replaces the
  whole file: Ignition `3.2.0`, mode `420`, `overwrite: true`.
- Clocks of physical machines that are far off break certificates (seen). The check
  `ntp-synced` of a member shows it.

## Pods and a storage network of others

Pods did not reach a Ceph manager on the storage network:
`dial tcp <address>:9283: i/o timeout` (seen). It needs `gatewayConfig` with
`routingViaHost: true` and `ipForwarding: Global`, as a manifest `Network` of
`operator.openshift.io/v1` at the install.

## A text comes back as a number or a boolean

A host name or a disk hint changes, and no error shows. The installer reads YAML 1.1:

| Written without quotes | Read as |
| --- | --- |
| `1e3`, `5E2` | `1000`, `500` |
| `0o17` | `15` |
| `0987654321`, `08` | `9.8765434e+08`, `8` |
| `12E45` | `+Inf` |
| `Y`, `y`, `n` | `true`, `true`, `false` |

A changed `serialNumber` or `wwn` finds no disk. JSON is not safe either: the reader
refuses `\u` from D800 to DFFF, and also a raw DEL, C1 control character or U+FFFE.

What works: every text in double quotes, every character outside of printable ASCII
escaped, and one above U+FFFF as `\UXXXXXXXX`.
