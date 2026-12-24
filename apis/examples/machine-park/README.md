# Machines from five sources

Nine machines in two data centers, and no cluster of their own. They come from
Redfish hosts, from hosts of a vendor that Bootwright does not ship, from a KVM
host that Bootwright installs first, from vSphere and from a KubeVirt cluster of
others. One `apply` makes them all. No Bootwright build reads these files yet.
They use the [definitions](../../README.md).

## What it shows

| Machines | Source | Shows |
| --- | --- | --- |
| `kvm-01`, `db-01` | `rack`, with `extension: redfish` | Firmware set or only proved, a root disk by WWN or by its model, a bond with VLANs. |
| `db-02`, `batch-01` | `acme`, with an extension of its own | Two systems behind one controller, an overwrite on purpose, an erase at the removal. |
| `build-01`, `build-02` | `kvm`, on `kvm-01` | A provider that waits for a machine of the same plan. |
| `app-01`, `tool-01` | `vsphere` | A clone of a template, an installer, a fixed MAC address. |
| `runner-01` | `tenant` | A virtual machine in a cluster that others run. |

## What it needs

- The hosts, the vCenter, the template, the KubeVirt cluster, and the DNS, NTP
  and proxy servers that the files name.
- A mirror with the installer image. The controller needs room for two copies of
  it for each machine that it installs.
- A second person who approves, because `environment.yaml` says
  `approval: independent`.

## Files

| Path | Holds |
| --- | --- |
| `input-files/` | What the operator writes, one object per file. |
| `input-files/providers/`, `hosts/`, `machines/` | The five sources, the four physical hosts and the nine machines. |
| `input-files/os/` | Four systems. Three of them start from one image. |
| `input-files/networks/`, `network-configs/`, `services/` | Networks, interfaces, and the services of others. The controller runs only the server for the media. |
| `input-files/secrets/` | The declarations. They hold no value. |
| `extensions/acme/` | The extension of the vendor: it `extends` `redfish` and has only its own `boot`. |
| `plan.golden` | The plan that follows from the definitions. |

## Run it

```sh
bootwright controller install
bootwright extension check --from-dir extensions/acme
bootwright extension add --from-dir extensions/acme
bootwright validate --from-dir input-files
bootwright context init --name park --from-dir input-files
bootwright context use --name park
bootwright secret set --name bmc-login
bootwright machine discover --name db-01
bootwright apply --dry-run
```

Give each other Secret without `generate` its value in the same way. Look at the
disk that `machine discover` found before you run `apply` without `--dry-run`.
