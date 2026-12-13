# git-content

The generic add-on: "apply this folder of this repository on these clusters".

## What it installs

Nothing of its own. The package holds no `k8s/` folder and no playbook.
People keep the content in the GitOps repository of the binding, and the
engine applies it on each selected cluster.

The binding names the repository (`gitOps.repositoryRef`) and the folder in it
(`gitOps.path`). The add-on may be bound several times to one cluster, each
binding with its own folder.

Two forms are possible:

- A path alone. People's folder is applied as it is. It may hold plain YAML,
  kustomize or a Helm chart. Delegated content must fit the binding's
  namespace and resource permissions. Nested Applications and ApplicationSets are
  refused. Give each additional source its own binding.
  Bootwright creates the folder with one empty file `.gitkeep` only when it
  is missing.
- A path with `perCluster: true`. Bootwright writes its own layout under the
  path, each part only when it is missing: `metadata.yaml`,
  `common/content/` (a kustomize Component that holds nothing) and
  `clusters/<cluster>/content/` (a Kustomization that builds on it). People
  put what every cluster shares in `common/content/` and what one cluster
  needs in its own folder.

A folder applied as it is:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: platform-apps

spec:
  addon:
    name: git-content
    version: 0.1.1

  targets:
    kind: OpenShiftCluster
    selector:
      matchLabels:
        role: workload

  dependsOn:
    sameTargetRefs:
      - governance-quotas

  gitOps:
    repositoryRef: platform
    path: apps
```

Bootwright's layout under the path:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: governance-quotas

spec:
  addon:
    name: git-content
    version: 0.1.1

  targets:
    kind: OpenShiftCluster
    selector:
      matchLabels:
        role: workload

  gitOps:
    repositoryRef: governance
    path: quotas
    perCluster: true
```

For the binding `platform-apps`, the Application file on `ocp-east` is
`argocd/clusters/ocp-east/git-content-platform-apps-content.yaml`.

## Inputs

The add-on has no inputs.

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| none | | | | | The binding gives only `gitOps.repositoryRef` and `gitOps.path`, and optionally `gitOps.perCluster`. |

## What it delivers

No capability and no output. The step `content` is done when the engine has
applied the folder at the commit that holds it. A binding can use `dependsOn.sameTargetRefs` to
order another add-on after this one on the same target.

## What a removal leaves behind

A selector change reports the affected runs. It grants no removal rights.
Choose [retain, detach or remove](../../specs/lifecycle/destroy.md) explicitly.
Detaching withdraws the Application and preserves its workloads. Removal
also retires its verified, exclusively owned resources. Both preserve the
repository content for review.

## Limits

- The add-on has no service-specific `ready` check. The [engine checks](../../specs/gitops/engine.md)
  still apply. A service requiring a separate native health proof needs a
  package with that check before another step can rely on it.
- The path is checked at `validate`. It may not leave the repository, lie
  under `argocd/`, or equal or contain the path of another binding or an
  add-on folder in the same repository.
- Bootwright writes the folder once. After that, Git owns it, and Bootwright
  never changes or deletes a file that people put there.
- It takes no value, no Secret and no target fact. A resource that needs a
  secret value gets it by other means.
- It targets OpenShift clusters only.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- When an Application with Argo CD's resources finalizer is deleted, the
  engine deletes every resource that the folder applied on that cluster,
  except a resource with the sync option `Delete=false`. This holds also when
  the sync policy of the Application has `prune: false`.
- Argo CD applies a folder that holds only the empty file `.gitkeep` without
  an error, and reports the Application as synced.
- Argo CD builds a kustomize folder whose Component holds no resource
  (`common/content/` before people add files) without an error.
