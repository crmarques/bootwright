# Clusters in every shape, on a site without the internet

This example shows five Kubernetes clusters of one site and the add-ons on them.
All images come from one private registry. No Bootwright build reads these files
yet. They use the [definitions](../../README.md).

| Cluster | Shape | Who gives the address of its API |
| --- | --- | --- |
| `edge` | One physical node, platform `none` | The node |
| `compact` | Three virtual machines on vSphere that do everything | The cluster |
| `core` | Nine physical hosts: control plane, infra nodes and workers | The cluster |
| `tenant` | Five virtual machines on `core` | A load balancer of this input |
| `partner` | Others built it and run it. It gets network policies, and nothing else. | |

## What it needs

- Ten hosts with a Redfish controller, a vCenter, three RHEL hosts beside the
  controller, and an external Ceph with the export of its administrator.
- A Git server that others run, with five empty projects, a login to write, and
  one to read for each cluster and repository. Its branches are protected, and
  only administrators change `cluster-base`, `platform` and the two engine
  projects.
- A proxy that lets the controller reach the registries of the vendors, two DNS
  servers and two time servers. Create the names of the clusters and of
  `git.example.com` there yourself.
- In `mirror`, the images that Bootwright does not copy: those of the operators,
  the catalog of the operators, `site/haproxy` and `site/keepalived`. Copy them
  as the user `mirror-writer`, after `mirror` runs.
- On each cluster, a catalog source with the name `mirror-redhat-operators`.
  Create it after the install, and turn off the default ones. No shipped add-on
  does it.
- The manifests of the teams, in the folders that `add-ons/namespaces.yaml` and
  `add-ons/applications.yaml` name.

So one `apply` does not build all of this from nothing. It stops where an image
or a catalog is missing, and goes on when you repeat it.

## Files

| Folder in `input-files/` | Holds |
| --- | --- |
| `services/`, `networks/`, `providers/`, `machines/` | What the clusters stand on. |
| `clusters/` | One folder per cluster, with its machines. |
| `git/` | The Git server, the repositories, two engines, and one route per cluster and repository. |
| `add-ons/` | The bindings. Most choose their clusters by label. |
| `secrets/` | Every Secret, without a value. |

`plan.golden` is the plan that is derived from the definitions.

## Run it

```sh
bootwright validate --from-dir input-files
bootwright context init --name shapes --from-dir input-files
bootwright context use --name shapes
bootwright secret generate
bootwright apply --kind Registry --name mirror --dry-run
bootwright apply --dry-run
```
