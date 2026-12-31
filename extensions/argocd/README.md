# argocd

Argo CD as the GitOps engine of a cluster. It serves `GitOpsEngine` with `extension:
argocd`. The add-on `openshift-gitops` installs Argo CD. This extension gives it
repositories, limits and applications at the hand-over. The rules are in
`specs/extensions/argocd/argocd.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Clusters | One Argo CD per cluster, which changes only its own cluster |
| Git | HTTPS, with one read login per repository |
| Content | Plain YAML, Kustomize and Helm, without a chart from another repository |
| Limits | `access` of a `GitRepository`: everything, or listed kinds in listed namespaces |
| Capture | The content of the repositories, not the settings of Argo CD |
| Groups | The root of a `ClusterGroup` on its primary, or one that a hub [places](#a-group-that-a-hub-places) |
| Not | One Argo CD for several clusters, an `ApplicationSet` of its own, hooks and waves, Git over SSH, users and roles of Argo CD |

## What it needs

- Argo CD with the custom resources `Application` and `AppProject`, in the namespace
  that its add-on delivers. It must know `retry.refresh` and `ServerSideDiff`.
- For a repository with `access.admin: true`, an application controller that administers
  the cluster. In the add-on `openshift-gitops` this is `grantClusterAdmin: true`.
- The authority of the Git server in the ConfigMap `argocd-tls-certs-cm`. The add-on
  places it from `gitHost` and `gitTrustBundle`.
- The cluster reaches the Git server by its name, without a proxy that asks for a login.
- For the pages of `bootwright runbook`: `kubectl` and `jq` on the controller.

## Owner mark

The label `bootwright.io/owner` on the projects, the repository Secrets, the root and
the held Applications. When the root takes an Application over, the label goes away.
Then the annotation `argocd.argoproj.io/tracking-id`, which names the root, shows whose
it is.

The primary of a `ClusterGroup` has a second root, `root-<group>-<cluster>`, for the
add-ons of the group. It and its project, `root-<group>`, carry the mark of the group, so
that Bootwright knows them on another member too. By this project it also knows a root that
a backup brought with the name of the first member.

An object of the content carries the same annotation with the name of its Application.
Only a CRD never gets it. There the writer `argocd-controller` in its managed fields
shows that an Argo CD applied it.

## Engine files from Git

The files `clusters/<cluster>/*.yaml` of the engine repository are the source of truth,
also for a cluster that is built again. Those of a group are in `clusters/<group>/`, for
its own root. A name can only be in one of the two folders of a cluster. A root reads no
other ending and no folder below. The `README.md` there keeps the folder in Git when it
has no application. `apply` holds and compares each file before the root sees it. A file
may differ from the one of Bootwright only in these fields:

- `selfHeal` and `prune` of `syncPolicy.automated`
- `syncPolicy.retry`
- `ignoreDifferences`. The comparison does not use it.

Every other field, such as `operation`, `sources`, a label or another sync option, ends
the hand-over at the comparison (`handover.differs`). The same holds for
`kustomization.yaml`, `.argocd-source.yaml` and `.argocd-source-<root>.yaml` in this
folder. Argo CD obeys the last two.

An application that only Git has, because people added it later, can also leave
`automated` out. The hand-over waits only until Argo CD can read it. When it is not in
sync or not healthy, `apply` says so at its end.

A volume claim that no pod uses keeps its Application `Progressing`. Then `activate`
waits until its time limit. Leave such a claim out, or give it a pod.

An object that is on the cluster before Argo CD applied it is a difference too, also
when it has the same content. Name it in `gitOps.existing` of the binding when your
content may take it over. An object that carries the mark of its Application counts as
it is now.

## A group that a hub places

An add-on on a hub can bring the root of a group to a member and move it later (the field
`placesRootOf` of its step). Then this extension writes neither this root nor its project.
At the hand-over it waits for the root, and compares its fields with those that it would
give one itself. Until then, Argo CD has no login for the engine files, so a root that
came early changes nothing.

Each engine file of such a group has the finalizer
`resources-finalizer.argocd.argoproj.io`. When the hub takes the root off a member, the
applications and their content go with it, and only then the hub starts them on the other
member. So never delete one of these applications on a member, or anything that it applied:
its volumes would go too, and with a hub that protects them, also their copies.

The files of a group that was there before the hub do not have it yet. In a clone of the
engine repository, this puts it into each file that lacks it:

```shell
grep -L resources-finalizer.argocd.argoproj.io clusters/<group>/*.yaml |
  xargs -r sed -i 's/^spec:$/\x20\x20finalizers:\n\x20\x20\x20\x20- resources-finalizer.argocd.argoproj.io\n\nspec:/'
```

And this takes it out again, for the day when the hub lets go of the group:

```shell
sed -i -e '/^ *finalizers:$/d' -e '/^ *- resources-finalizer.argocd.argoproj.io$/d' clusters/<group>/*.yaml
```

A `\x20` is a space. Both fit the files that Bootwright wrote. Read the difference before the commit.

## Without Bootwright

After the hand-over a change is a commit. `<ns>` is the namespace of Argo CD.

| Task | How |
| --- | --- |
| See what is wrong | `oc get applications -n <ns>`, then `oc describe application <name> -n <ns>`, or the web console of Argo CD |
| Change content | A commit in the content repository. The folder is `source.path` of the Application. |
| Change something by hand for some time | Set `selfHeal: false` in the engine file, in Git. A change of the Application on the cluster is taken back by the root. |
| Turn the automatic sync off | Remove `automated` from the engine file, in Git |
| Add an application | A new file in `clusters/<cluster>/` of the engine repository, like the others there, with the same label |
| Remove an application, keep its objects | When its engine file has a finalizer, take that out in Git first, and wait until the Application has none. Delete the engine file in Git, then `oc delete application <name> -n <ns>` |
| Remove its objects too | Before that, add the finalizer `resources-finalizer.argocd.argoproj.io` to the Application. All its objects go, also volumes. Only a CRD stays: delete it by hand. |
| Remove a CRD that Git no longer has | By hand. `prune` never deletes one. All objects of its kind go with it. |
| Give Argo CD a new read login | Change `password` in the Secret `repository-<name>` |
| New authority of the Git server | Add it to `argocd-tls-certs-cm`, before the server gets the new certificate |
| Change what a repository may do | The `AppProject` `content-<name>`. It is not in Git, because it grants a right. |
| Upgrade Argo CD | It is not in Git either. Change `channel` of the Subscription `openshift-gitops-operator`, then approve its install plan. |
| Backup and restore | `argocd admin export` and `argocd admin import`. The content comes again from Git. A backup of the cluster with Velero leaves out what this extension makes: see below. |

The engine repository administers every cluster. Give the right to change it only to
administrators of the clusters.

When the Git server is down, the Applications show `Unknown`. The clusters go on, and
nothing is deleted.

## A backup that another cluster gets

Red Hat Advanced Cluster Management backs its hub up with Velero, and a second hub
restores that. The root of the first hub would then apply the content of the first hub
on the second one. So everything that this extension makes has the label
`velero.io/exclude-from-backup: "true"`, also each engine file.

Only the root of a group and its project have the label
`cluster.open-cluster-management.io/backup: cluster-activation` in place of it. The
second hub gets them with the part of the backup that makes it the active one, and then
applies the content of the group. Every member has the projects and the Secrets of the
content repositories already.

An engine file that you write yourself needs `velero.io/exclude-from-backup: "true"` too,
also in the folder of a group: there the root brings it to the second hub.

This is for a group that no hub places. When the first hub comes back after the second one
has taken over, it still has the root, and would apply the content a second time. So keep
it away from the network of the other clusters until these are gone, the root first,
because it makes the others again:

| Task | How |
| --- | --- |
| Delete the root of the group | `oc delete application root-<group>-<cluster> -n <ns>`, with the cluster that had it first, then `oc delete appproject root-<group> -n <ns>` |
| Delete its Applications | One for each file in `clusters/<group>/` of the engine repository: `oc delete application <name> -n <ns>` |

What they applied stays, because no Application has a finalizer: take that away with the
tools of its vendor. As long as both hubs have something of the group, `capture` names
both (`groups.primary`), and `apply` stops the group when something that names it has
work.

## What `destroy` leaves

All objects that the Applications applied, the repositories, and Argo CD itself, which
belongs to its add-on. The roots, the Applications, the projects and the repository
Secrets go.

## Vendor tools and APIs

| Used for | Resource | Document |
| --- | --- | --- |
| Applications, root | `Application` | [Declarative setup](https://argo-cd.readthedocs.io/en/stable/operator-manual/declarative-setup/) |
| Limits | `AppProject` | [Projects](https://argo-cd.readthedocs.io/en/stable/user-guide/projects/) |
| Read login | `Secret` with the label `argocd.argoproj.io/secret-type: repository` | [Declarative setup](https://argo-cd.readthedocs.io/en/stable/operator-manual/declarative-setup/) |
| Sync, retry | `syncPolicy` | [Automated sync](https://argo-cd.readthedocs.io/en/stable/user-guide/auto_sync/), [Sync options](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-options/) |
| Comparison | `status` of the Application, `ServerSideDiff` | [Diff strategies](https://argo-cd.readthedocs.io/en/stable/user-guide/diff-strategies/), [Diffing](https://argo-cd.readthedocs.io/en/stable/user-guide/diffing/) |
| Removal | Deletion without the finalizer | [App deletion](https://argo-cd.readthedocs.io/en/stable/user-guide/app_deletion/) |

## Not proved yet

The hand-over ran on a local cluster with Kubernetes 1.35 and Argo CD 3.3.2 and 3.5.13
(December 2026): the held form, the takeover with the same UIDs, the root and which
files it reads, the limits, the missing rights, a Git server that is away, cuts at any
point, everything in sync at once, a cluster from Git alone, and `retry.refresh`. The
pages of `bootwright runbook` reached the same end there with 3.3.2, pasted by a program
and not by a person, also after a wrong login and after a shell that was killed. These
need the products themselves:

- Another OpenShift GitOps than 1.20.0, which has Argo CD 3.3.2. With that one the whole
  hand-over ran on OpenShift 4.22.22 in a virtual machine, by `apply` and by the pages of
  the runbook. An Argo CD that does not know
  `retry.refresh` refuses the engine file.
- That objects of operators that fill in fields stay `Synced`: `HyperConverged`,
  `MultiClusterHub`, `StorageCluster`, `GitLab`. `MetalLB` does.
- GitLab as the Git server. The local cluster had Gitea.
- The root of a group, and a backup that brings it to another hub. Only a fake of two
  clusters had it so far.
- A cluster with several API servers, where one of them serves a new CRD later.
- Helm 3.19.4 on the controller. The local proof rendered with 4.2.2. Argo CD 3.3.2
  gives a chart only `v1.35` as `.Capabilities.KubeVersion.Version`, without the last
  number. A chart that uses this number is a difference.
