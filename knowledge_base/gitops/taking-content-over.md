# After Git takes over, an Application stays `OutOfSync` or a removed field stays

- **Rules:** HANDOVER-7, HANDOVER-8, ADDONS-26, ADDONS-31, ARGOCD-25, ARGOCD-28,
  ENGINE-66, ENGINE-70, ENGINE-74
- **Source:** read in the sources and documents of Argo CD, Kubernetes and the
  operators. In December 2026 a hand-over ran on a local cluster with Kubernetes 1.35 and
  Argo CD 3.3.2 and 3.5.13, but never on OpenShift. The first real one has to prove the
  rest; the [extension](../../extensions/argocd/README.md#not-proved-yet) lists how.

## Two owners of one field

Bootwright writes an object, and later Argo CD writes the same one. With server-side
apply, each name of a field manager owns what it wrote.

- Both write the same value: both own the field, and nothing happens.
- A field is **removed** in Git: Argo CD drops it, but the first manager still owns it.
  The field stays on the object, and perhaps nobody sees it.

So both must use one name. That of Argo CD is `argocd-controller` (read in its source,
not seen). Prove it with `oc get <object> -o yaml --show-managed-fields` after a sync,
and with one field that you remove in Git.

An existing object that is the same in Git keeps its UID and gets the annotation
`argocd.argoproj.io/tracking-id`.

## It is `OutOfSync`, although nobody changed anything

| Cause | What to do |
| --- | --- |
| An operator writes defaults into `spec`: expected for `HyperConverged`, `MultiClusterHub`, `StorageCluster`, `ArgoCD`, `GitLab` | A comparison on the server (`ServerSideDiff=true`). If that is not enough, put the default into Git, or name the field in `ignoreDifferences`. |
| `32768Mi` for `32Gi`, an empty list, a number as text | Write the form that the API gives back. |
| cert-manager fills `caBundle` in a webhook | It is not in Git, so it should not count. Not tried. |
| Argo CD has another version of Helm or Kustomize | Compare what Argo CD renders, not what you render. The names of the release and the namespace must be the same: names and labels come from `.Release.Name`. |

## Order and rights

- Create the Applications without automatic sync, compare, and only then turn it on. The
  root comes last, because it brings the final form of all others.
- After that, `targetRevision` must be the branch. When the commit stays there, later
  changes do nothing.
- The UID of each object must be the one of before. Another UID means that it was
  deleted and made again.
- A read from the controller proves nothing about the cluster: name, route, authority
  and login are other ones there.

## The Git server that manages itself

GitLab runs on a cluster whose content is in this GitLab. In normal times that works.
After a wrong sync, the repository that would repair it is gone. So `selfHeal` and
`prune` are off for GitLab and all that it needs, and a copy of the repositories lies
outside of the platform.
