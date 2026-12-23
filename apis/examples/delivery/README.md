# From direct delivery to GitOps

This example installs one add-on, cert-manager, on one cluster: first directly,
later through Git. It uses part of the `cloud-platform` example. No Bootwright
build reads these files yet. They use the [definitions](../../README.md).

It has two complete input sets. Use one at a time: both declare the binding
`cert-manager`.

| Folder | Holds |
| --- | --- |
| `input-files/` | Direct delivery. The file `direct/cert-manager.yaml` asks for it. |
| [`../delivery-transfer/input-files/`](../delivery-transfer/README.md) | The same platform part, delivered through Git. |

Both keep the environment, services, physical machines, networks, Ceph and the
workload clusters. They leave out the virtual hubs, the KubeVirt providers, the
Git, GitOps and fleet declarations, the Git Secrets, the GitLab buckets, and
all bindings except `ceph-tuning` and `ceph-upgrade-01`.

## What it needs

- Everything that the platform part needs.
- A review of the administrator grant of the binding, and of the catalog,
  images and rendered resources of the add-on.
- A trusted source for each vendor tool that the preview names:
  `bootwright controller trust approve` or `catalog artifact add`.

## Run it

```sh
bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright apply --kind AddonBinding --name cert-manager --dry-run
```

The preview refuses while a Secret that it needs has no value, and names it.
Set each one with `bootwright secret set --name <name>`. A Secret with
several parts takes them all in one command, with `--part <part>
--from-file <file>` for each. Then preview again, and run the last command
without `--dry-run`. Later changes need a reviewed blueprint change and
another `apply`. `plan.golden` is derived from the definitions for the whole
folder.
