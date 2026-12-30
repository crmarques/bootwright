# openshift-gitops

Installs Red Hat OpenShift GitOps (Argo CD) on each cluster. It is the engine that later
applies the repositories, each on its own cluster. It delivers `gitOpsEngine` with the
output `namespace`. What goes into the engine at the hand-over is in the spec of the
extension `argocd`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `openshift-gitops-operator`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRDs |
| `instance` | Changes objects that the operator makes itself: its namespace, the `ArgoCD` `openshift-gitops` (login only through OpenShift, no local admin), the project `default` (allows nothing) and `argocd-tls-certs-cm` (the authorities of `gitHost`). With `grantClusterAdmin` also one `ClusterRoleBinding`. |

Nothing of it goes to Git: an engine that manages itself can lock itself out.

The `ArgoCD` also gets a health check for the operators of the other add-ons. They wait
for an approval before they take a newer version, and Argo CD before 3.5 calls that
`Progressing` for ever. With this check, an installed operator is `Healthy`, and the
message names the version that waits.

## `grantClusterAdmin`

Without it, Argo CD may not create operators, node networks, storage or CRDs, and most
content of the other add-ons fails with `Forbidden`. With it, **everybody who can push
to the repository with the applications of the engine is an administrator of the
cluster**. So that repository is separate, and only administrators may push to it.

## What must exist before

- The catalog of `catalogSource` offers the package `openshift-gitops-operator` in
  `channel`, with `startingCSV`.
- A working ingress: the engine is `Available` only when its route is admitted.
- No Argo CD of others in the namespace `openshift-gitops`. When one is there before the
  first step, the add-on changes nothing (`safety.foreign`).

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Log in | The link *Cluster Argo CD* of the console, as a member of `cluster-admins` |
| Renew | When the authority of the Git server changes, change its entry in `argocd-tls-certs-cm`. Until then no repository can be read. |
| Upgrade | `oc patch subscription openshift-gitops-operator -n openshift-gitops-operator --type merge -p '{"spec":{"channel":"<new>"}}'`, then approve the plan with `oc patch installplan <name> -n openshift-gitops-operator --type merge -p '{"spec":{"approved":true}}'`. The applications go on. |
| Restore | It holds no data. Install it again and create the root application again. A backup of the cluster with Velero leaves the `ArgoCD` and the project `default` out, so another hub that gets the backup keeps its own. |

After an upgrade, a cluster that is built again gets the version of the binding first.

Vendor: [OpenShift
GitOps](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object, except those that the
operator makes. `destroy` deletes these too, and before the operator: first
`GitopsService` `cluster`, from which the operator makes the others, then the `ArgoCD`
and the namespace `openshift-gitops` with every application, project and login in it.
The CRDs stay.

Without the engine, nothing applies the repositories any more, but what it applied
stays. An application of your own that has the finalizer
`resources-finalizer.argocd.argoproj.io` can hold up the namespace: delete it before.

## Not proved yet

It ran with `openshift-gitops-operator.v1.20.0` on OpenShift 4.22.22 with one node, in a
virtual machine (December 2026). These were not tried:

- Another version of the operator, and an upgrade. The examples name 1.21.3, because Red
  Hat supports 1.20 on no OpenShift 4.22.
- A cluster with several nodes.
