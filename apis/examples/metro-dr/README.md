# Metro-DR rehearsal for OpenShift 4.22 and Fusion Data Foundation 4.22

This example adds Metro disaster recovery to the `cloud-platform` example. It
is for a fresh, disposable installation only. Do not apply it over independent
pools or over an application that is already protected. The versions and
digests are example values without a live qualification. No Bootwright build
reads these files yet. They use the [definitions](../../README.md).

## What it needs

- Everything that `cloud-platform` needs.
- A backup store outside both sites, with one credential for each hub.
- One export of the external storage for each workload site.
- Confirmation from the vendors that the releases of Fusion, Data Foundation,
  Storage Ceph, OpenShift, Virtualization, ACM, GitOps and OADP work together,
  and which parts of Metro recovery are only a preview.

## Files

`input-files/` is complete: the platform and all stages. It is the platform
without `addon-bindings/cluster-management.yaml`,
`addon-bindings/data-foundation.yaml` and the two pools
`fdf-ocp-east-rbd.yaml` and `fdf-ocp-west-rbd.yaml`, plus these folders.

| Folder | Holds |
| --- | --- |
| `storage/` | One stretched pool `metro-rbd`, external storage on the workload clusters and on the hubs, and their Secrets. |
| `hubs/` | ACM with backup, the DR hub operators, one backup schedule and the backup store of each hub. |
| `policy/` | The repository `recovery`, its GitOps binding, the registration of the members and one DR policy. |
| `protect/` | The protection of the application placement `orders`. |
| `passive/` | A passive copy on the second hub. It is a preview. |

`plan.golden` is the plan that follows from the definitions, with all stages.

## Run it

Copy `input-files/` to a new private folder. For the first installation, leave
out `policy/`, `protect/` and `passive/`. Start with empty layer repositories.

```sh
bootwright validate --from-dir <your folder>
```

Add one stage at a time, each as a reviewed change of the blueprint, and only
when the one before is healthy.

1. Storage and hubs. Verify the stretched pool, quorum, the latency between
   the data sites and the arbiter before you import the exports. Verify that a
   backup completes and can be restored.
2. `policy/`. First import the members, verify their names and check that both
   storage clusters are ready and trust each other.
3. `protect/`, which needs `policy/`. The application owner creates the
   placement. Set its values here to match. Verify protection and data before
   a drill.
4. `passive/`. Only after the old hub is isolated and a backup is verified. A
   restore includes Secrets.

Do not keep a failover or a relocation as desired state. Measure recovery time
and backup age in drills before you rely on either.

The support notes of the vendors, the checks between the stages and the drills
are in the [knowledge base](../../../knowledge_base/operations/metro-dr.md).
