# OpenShift GitOps stays `Pending` or answers `Forbidden`

- **Rules:** ARGOCD-24, ENGINE-64, CONTROLLER-90
- **Source:** documents of Red Hat and the sources of the operator. Nothing was run by
  us.

What Argo CD then does with objects: [Applications and
projects](argocd-applications.md).

## Install and default instance

- The package is `openshift-gitops-operator` in `redhat-operators`. The recommended
  namespace is `openshift-gitops-operator`, with an OperatorGroup without
  `targetNamespaces`.
- The channels are `latest` and `gitops-<x.y>`. `stable` was removed in OpenShift 4.13,
  although an ACM sample still shows it. The upstream repository bundle is not the
  product bundle.
- The release notes of Red Hat list these versions inside the operator. Helm and
  Kustomize of Bootwright follow them (CONTROLLER-90), because the hand-over compares
  what both sides render.

  | Operator | Argo CD | Helm | Kustomize |
  | --- | --- | --- | --- |
  | 1.20.0 | 3.3.2 | 3.19.4 | 5.8.1 |
  | 1.21.0 | 3.4.3 | 3.19.4 | 5.8.1 |
  | 1.21.3 | 3.4.5 | 3.19.4 | 5.8.1 |
  | 1.21.4 | 3.4.7 | 3.19.5 | 5.8.1 |

- The catalog of an OpenShift also offers channels that Red Hat does not support there.
  1.20 is in the catalog of 4.22, but its support ended on 2026-12-15 and never named
  4.22. 1.21 names it. The [life
  cycle](https://access.redhat.com/support/policy/updates/openshift_operators) counts.

- At startup the operator creates the cluster-scoped `GitopsService` `cluster` if it is
  absent. Reconciling it creates the namespace `openshift-gitops` and
  `ArgoCD/openshift-gitops`.
- On an existing `ArgoCD` the operator fills only nil resource requests and node
  placement. Other edits persist.
- `DISABLE_DEFAULT_ARGOCD_INSTANCE=true` in the Subscription deletes an existing
  `ArgoCD/openshift-gitops`. The add-on uses that instance, so it must not set this
  variable.
- `ARGOCD_CLUSTER_CONFIG_NAMESPACES` lists the namespaces whose instances are
  cluster-scoped.
- The default RBAC is `role:admin` for `system:cluster-admins` and `cluster-admins`, and
  the tracking method is `annotation`.
- The `admin` password is in `<instance>-cluster`, key `admin.password`.
  `spec.disableAdmin: true` turns this local account off, as the add-on does.

## Readiness

- `ArgoCD.status.phase` is `Pending`, `Available`, `Failed` or `Unknown`. `Available`
  needs the application controller, Redis, repo server, server and SSO each running or
  disabled. The ApplicationSet controller is not counted.
- With a Route enabled (the OpenShift default) the phase stays `Pending` until the Route
  is admitted with a host. So an unadmitted Route on a broken ingress controller looks
  like an Argo CD timeout.
- Look at `status.host` and the Route condition apart from the component statuses.

## What the default instance may do

- It is admin in its own namespace, with cluster-wide read.
- The cluster-scoped instance adds `*` on a list of groups (`operators.coreos.com`,
  `config.openshift.io`, `rbac.authorization.k8s.io`, `storage.k8s.io` and others) and
  on namespaces, persistent volumes and config maps.
- It has no `apiextensions.k8s.io` and no group such as `metallb.io` or `nmstate.io`. An
  Application that creates a CRD or such a resource fails with `Forbidden`.
- Ways out: the namespace label `argocd.argoproj.io/managed-by`,
  `CONTROLLER_CLUSTER_ROLE`, or a ClusterRole bound to the application controller
  ServiceAccount (the add-on input `grantClusterAdmin`).

## Removal

Delete the Argo CD instances (`oc delete gitopsservice cluster -n openshift-gitops`),
then the operator. Uninstalling only the operator leaves the instances, and an
Application that still has the cascade finalizer cannot finish deleting when the
controller is gone. Deleting the namespace removes its Applications, projects and
credentials. The CRDs stay.
