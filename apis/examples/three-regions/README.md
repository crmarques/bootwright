# Three regions, three fleets and products of others

One company in one environment: two data centers that protect each other, a
third one on its own, and ten small shops. No Bootwright build reads these
files yet. They use the [definitions](../../README.md). The versions, digests
and addresses are example values without a live qualification.

## What it shows

| Region | Has |
| --- | --- |
| A, sites `a1`, `a2` and `a3` | One Ceph cluster over two data centers with a tiebreaker in a third room, two large clusters, an active and a passive hub on them, Metro-DR, one address for an application that runs in one of both, and the Git server `git-a`. |
| B, site `b1` | Its own Ceph cluster, two clusters behind an appliance, one hub, the Git server `git-b`, and the names, media and image copies that the shops use too. |
| C, sites `shop-01` to `shop-10` | One cluster of one node for each shop. |

- Three `Fleet` objects: members by name, by labels and by `matchExpressions`.
- Content for all clusters, for one region, for one shop, and policies that a
  hub places on the shops.
- The hubs of region A keep their backups on the storage of region B. The hub
  of region B uses an object store outside of all three.
- Two GitOps engines: Argo CD, and Flux in the shops.

## What it needs

- The two extensions of others and the add-on `flux`, which are only here:

```sh
bootwright extension add --from-dir extensions/flux
bootwright extension add --from-dir extensions/example-adc
bootwright addon add --from-dir addons/flux
```

- A name server of others for region A, and for the names of both Git servers.
- The appliance of region B, with a login that has rights in one partition.
- An export of the storage of region A for each of its two large clusters.

## Files

| Folder | Holds |
| --- | --- |
| `input-files/common/` | The controller, the registries of the vendors, shared Secrets and the content for all clusters. |
| `input-files/region-a/`, `region-b/`, `shops/` | Each region with its machines, clusters, Git, fleet and add-ons. |
| `extensions/` | `flux`, a second engine, and `example-adc`, load balancers without a Machine. They have a descriptor and no code. |
| `addons/flux/` | What installs Flux. Its descriptor only. |
| `plan.golden` | The plan that follows from the definitions. |

A new shop is one folder with six files, and an entry in `environment.yaml` and
in `shops/provider.yaml`.

## Run it

For the first installation leave out `metro`, `register-members`,
`protect-orders` and `hub-passive-sync-a` in `region-a/add-ons/`. Add them when
the members are imported into the active hub and a backup is verified, as in
[metro-dr](../metro-dr/README.md).
