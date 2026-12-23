# Two machines on an existing vSphere

This lab clones two RHEL virtual machines from a template, with static
addresses. It needs no installation medium and no artifact server. No
Bootwright build reads these files yet. They use the
[definitions](../../../../README.md).

## What it needs

- A vCenter, its login and its certificate authority.
- An existing datacenter, compute cluster, resource pool, datastore, folder and
  portgroup.
- A RHEL 9.8 template with exactly one root disk, no snapshot, and cloud-init
  that reads VMware guestinfo.

The machines are not registered and get no updates.

## Files

| File | Holds |
| --- | --- |
| `environment.yaml` | The domain, and the key pair of the lifecycle login. |
| `provider.yaml` | The vCenter, the placement, one network attachment and one size. |
| `network.yaml`, `network-config.yaml` | The subnet, and the interface and default route of a machine. |
| `os.yaml` | The clone of the template. |
| `machine-01.yaml`, `machine-02.yaml` | The two machines. |
| `secrets.yaml` | The three Secret declarations. They hold no values. |
| `plan.golden` | The plan that is derived from the definitions. |

## Run it

Replace the names, paths and addresses with your own. Run these in this folder.

```sh
bootwright controller install
bootwright validate --from-dir .
bootwright context init --name lab --from-dir .
bootwright context use --name lab
bootwright secret set --name vcenter \
  --part username --from-file <file> --part password --from-file <file>
bootwright secret set --name vcenter-ca --part ca.crt --from-file <file>
bootwright secret generate
bootwright apply --kind Machine --name app-01,app-02 --dry-run
```

Each `<file>` holds one value, and only you can read it. After you review the
preview, run the last command without `--dry-run`.
