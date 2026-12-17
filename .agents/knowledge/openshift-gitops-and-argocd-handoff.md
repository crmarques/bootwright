# The GitOps engine is not ready, is not allowed or fights another tool

What installing OpenShift GitOps creates, when its default Argo CD instance is ready,
what that instance may do and what Argo CD does to the objects it is pointed at. The
package is [`addons/openshift-gitops`](../../addons/openshift-gitops/README.md); the
hand-off is owned by [the engine spec](../../specs/gitops/engine.md#gitopsbinding).
Facts were read in the product documentation and the operator's sources.

## Install and default instance

- The package is `openshift-gitops-operator` in `redhat-operators`; the recommended
  namespace is `openshift-gitops-operator` with an OperatorGroup with no
  `targetNamespaces`. The channels are `latest` and `gitops-<x.y>`; `stable` was removed in
  OpenShift 4.13 although an ACM sample still shows it. The upstream repository bundle is
  not the product bundle.
- At startup the operator creates the cluster-scoped `GitopsService` `cluster` if absent.
  Reconciling it creates the namespace `openshift-gitops` and `ArgoCD/openshift-gitops`. An
  existing `ArgoCD` has only nil resource requests and node placement filled; other edits
  persist.
- `DISABLE_DEFAULT_ARGOCD_INSTANCE=true` in the Subscription deletes
  `ArgoCD/openshift-gitops` if it exists, so the add-on does not set it. The cluster-scoped
  mode is `ARGOCD_CLUSTER_CONFIG_NAMESPACES`.
- The default RBAC is `role:admin` for `system:cluster-admins` and `cluster-admins`, and
  the tracking method is `annotation`. The `admin` user's password is in `<instance>-cluster`
  key `admin.password` (the add-on turns the local account off).

## Readiness

`ArgoCD.status.phase` is `Pending`, `Available`, `Failed` or `Unknown`. `Available` needs the
application controller, Redis, repo server, server and SSO each running or disabled; the
ApplicationSet controller is not counted. With a Route enabled (the OpenShift default) the
phase also stays `Pending` until the Route is admitted with a host, so an unadmitted Route on a
broken ingress controller reads as an Argo CD timeout. Report `status.host` and the Route
condition apart from component statuses. The capability `gitOpsEngine` holds on
`status.server: Running` and `phase: Available`.

## What the default instance may do

The instance is admin in its own namespace with cluster-wide read, and the cluster-scoped
instance adds `*` on a list of groups (`operators.coreos.com`, `config.openshift.io`,
`rbac.authorization.k8s.io`, `storage.k8s.io` and others) and on namespaces, persistent
volumes and config maps. It has no `apiextensions.k8s.io` and no group such as `metallb.io`
or `nmstate.io`, so an Application that creates a CRD or such a resource fails with
Forbidden until the namespace carries `argocd.argoproj.io/managed-by`, `CONTROLLER_CLUSTER_ROLE`
is set or a ClusterRole is bound to the application controller ServiceAccount (the add-on's
optional `grantClusterAdmin`).

## What Argo CD does with the objects it points at

- An `Application` belongs in the Argo CD namespace unless `sourceNamespaces` allows
  others, on the instance and the AppProject both. A user-controlled namespace is never added
  to a privileged project. Without the finalizer `resources-finalizer.argocd.argoproj.io`,
  deleting an Application does not delete its resources.
- A repository credential is a Secret in the Argo CD namespace labelled
  `argocd.argoproj.io/secret-type: repository` (`repo-creds` for a template, the longest
  prefix winning). A custom CA for HTTPS goes in `argocd-tls-certs-cm` keyed by host, and SSH
  host keys in `argocd-ssh-known-hosts-cm`. The operator creates an empty
  `argocd-tls-certs-cm` when none exists, so a step fills it itself.
- Automated sync does not prune, self-heal or allow empty by default. A custom resource
  whose CRD is not in the same sync fails the dry run (`the server could not find the
  requested resource`) unless `SkipDryRunOnMissingResource=true`. Argo CD ships health
  checks for a Subscription (`AtLatestKnown`, or `UpgradePending` under `Manual` with an
  installed CSV) but none for a ClusterServiceVersion or InstallPlan, so sync-wave order over
  a Subscription does not wait for the operator's CRDs.
- Argo CD applies every manifest in the Git path even if another Application applied it
  (`FailOnSharedResource=true` fails instead), and an identical existing object is adopted.
  A namespace made by `CreateNamespace=true` is normally not tracked. To stop it fighting
  another tool use `Prune=false`, `Delete=false`, `ignoreDifferences` (with
  `RespectIgnoreDifferences=true`, effective only on an existing object) and
  `IgnoreExtraneous`.
- "App of Apps is an admin-only tool": whoever can push to the parent repository can create
  Applications in any project.

## Removal

Delete the Argo CD instances (`oc delete gitopsservice cluster -n openshift-gitops`) and then
the operator. Uninstalling only the operator leaves the instances, and an Application that
still holds the cascade finalizer cannot finish deleting after the controller is gone. The
namespace deletion removes the Applications, projects and credentials in it, and the CRDs stay.
