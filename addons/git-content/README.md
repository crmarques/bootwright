# git-content

Gives a folder of a platform repository to the engine of each selected cluster. The
folder is written by people, for example quotas, policies or applications. The add-on
itself has no content, and Bootwright applies nothing. One cluster can have many
bindings of it. Content for the active one of two hubs, such as policies, goes to their
[group](../../specs/gitops/groups.md#a-pair-of-which-one-is-active). Then it follows the
active hub.

```yaml
spec:
  addon: git-content

  targets:
    kind: KubernetesCluster
    names:
      - west

  gitOps:
    repositoryRef: governance
    path: quotas
```

| Field | Says |
| --- | --- |
| `gitOps.path` | The folder in `gitops-repos/<repository>/`. It must exist, but it may hold only a `README.md` at first. |
| `gitOps.perCluster` | Each cluster gets `<path>/clusters/<cluster>/` instead. |

The folder holds YAML files, a `kustomization.yaml` or a `Chart.yaml`. Never put a
Secret there.

## What must exist before

A `GitOpsEngine` on each selected cluster, and the right of the repository for the kinds
in the folder (`GitRepository.spec.access`).

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The engine applies the folder. |
| Change | A commit. With automatic sync it is live some minutes later. |
| Renew, upgrade | Nothing |
| Restore | From Git |

Whether the engine also deletes what leaves the folder is set in
`GitRepository.spec.sync`.

## Owner mark and removal

Nothing carries a mark of Bootwright: these objects belong to the repository. After the
hand-over, remove the file of the application in the repository of the engine.

## Not proved yet

This package never ran on a cluster.
