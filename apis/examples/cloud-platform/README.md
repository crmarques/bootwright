# Cloud platform

A whole platform in two data centers: a storage cluster that spans both, two
physical clusters, two virtual hubs on them, a Git server and the content that
Git takes over. Other examples build on this one. Values are documentation
values, and no file holds a secret.

| Folder | Holds |
| --- | --- |
| `input-files/` | What the operator writes: the repository `blueprint`. 135 files, 166 objects. |
| `gitops-repos/` | The five repositories that Git and its engine own after the hand-over. |
| `plan.golden` | The plan that follows from the definitions. |

The 18 bindings use 16 different add-ons. Others run the names, the time, the
proxies and the registries: those objects say `managed: false`.
