# openshift-gitops

This add-on installs the GitOps engine on an OpenShift cluster. The engine is
Red Hat OpenShift GitOps, which is Argo CD.

Bootwright applies both steps itself (`applyBy: bootwright`). They are never
in Git. Bootwright applies them before the Git server exists, and also after
the hand-off while Bootwright manages the engine. For permanent withdrawal,
follow the [operator handover checklist](../../HANDOVER.md).

## What it installs

Step `operator`:

- The namespace `openshift-gitops-operator`, with the label
  `openshift.io/cluster-monitoring: "true"`.
- An OperatorGroup for all namespaces.
- The Subscription `openshift-gitops-operator`, with manual approval.
  Bootwright approves only the first install plan, for `startingCSV`.
- The Subscription makes the instance in `openshift-gitops` cluster-scoped
  (`ARGOCD_CLUSTER_CONFIG_NAMESPACES`). It does not turn off the default
  instance of the operator (`DISABLE_DEFAULT_ARGOCD_INSTANCE`), because the
  operator then deletes the `ArgoCD` resource `openshift-gitops`, which the
  next step needs.

Step `instance` (a Helm chart):

- The namespace `openshift-gitops`.
- The `ArgoCD` resource `openshift-gitops`. The operator creates it by
  default and keeps the changes that others make to it. The step applies only
  the fields that this package needs. Bootwright checks that the namespace
  was absent before installation, waits for the selected CSV and records
  the operator-created object identities. A pre-existing installation or a
  different UID blocks configuration. It has a route for the server, login
  through OpenShift, and the admin role for `cluster-admins`. The local
  `admin` account of Argo CD is off (`disableAdmin`), so Argo CD keeps no
  default login and a person logs in only through OpenShift.
- The ConfigMap `argocd-tls-certs-cm`, which holds `gitTrustBundle` for the
  host `gitHost`. Argo CD reads the Git server's CA from it. Bootwright applies
  it on every apply, so a renewed bundle reaches the engine.
- The optional ClusterRoleBinding `openshift-gitops-application-controller-cluster-admin`.
  It gives `cluster-admin` to the application controller, on this cluster only.
- The Argo CD project `default`, which allows nothing: no source, no
  destination, no kind. Bootwright creates a root project for the administrator-controlled
  Application files and a separate child project for each repository.
  The child uses the explicit [access policy](../../specs/gitops/engine.md#gitopsbinding)
  of its binding. The controller verifies both projects before activation.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | reaches Bootwright | The catalog source of the operator in `openshift-marketplace`. |
| `channel` | values | string | yes | reaches Bootwright | The channel of the operator. |
| `startingCSV` | values | string | yes | reaches Bootwright | The CSV of the first install plan. |
| `grantClusterAdmin` | values | boolean | no | reaches Bootwright | Defaults to false. Set only for an approved platform controller. |
| `gitHost` | values | string | yes | reaches Bootwright | The DNS name of the Git server, for example `git.example.test`. |
| `gitTrustBundle` | secrets | `caBundle` | yes | reaches Bootwright | The CA bundle that signs the Git server's certificate. Only the controller-local engine step receives `ca.crt`. No Secret part enters Git. |

No input goes to Git.

## What it delivers

- The capability `gitOpsEngine`. It holds when the `ArgoCD` resource
  `openshift-gitops` has `status.server: Running` and `status.phase: Available`.
- The output `namespace`, with the fixed value `openshift-gitops`. Bootwright
  puts the Applications, the projects and the engine's Git credential there.

## What a removal leaves behind

Bootwright deletes what the steps applied, in reverse order. The add-on runs
that the engine applies are removed first.

- Deleting the namespace `openshift-gitops` deletes everything in it: the
  Applications, the projects and the credentials.
- Deleting the namespace `openshift-gitops-operator` removes the operator.
- The Argo CD CRDs stay, with any Argo CD resources in other namespaces.
- Cluster roles and the console plugin that the operator created may stay.
- Resources that the engine applied stay, unless their Application was
  deleted with Argo CD's resources finalizer.

## Limits

- One engine per cluster, always in `openshift-gitops`.
- The Git server's CA is not in `spec.tls.initialCerts` of the `ArgoCD`
  resource, because the operator reads that field only when it creates
  `argocd-tls-certs-cm`. The step writes the ConfigMap itself instead. The
  operator creates an empty ConfigMap of that name when none exists, and the
  step then fills it.
- The `ArgoCD` resource `openshift-gitops` belongs to the operator too. A
  later edit of its fields that this package sets is written back by the next
  apply.
- `gitHost` must equal the host name of the Git server's URL. The add-on does
  not check it. The controller checks the declared URL, served certificate
  and authenticated read before publishing any watched Application.
- Leave `grantClusterAdmin` off to preserve the [vendor permissions](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.21/html/multitenancy/multitenancy-support-in-gitops).
  Check effective access for each required resource. Prefer scoped roles
  when possible. The examples explicitly grant `cluster-admin`. Removing
  that grant requires reviewed retirement of the binding.
  Keep root management in a separate administrative project. Enforce each
  child project's access limits through [publication checks](../../specs/gitops/compatibility.md)
  and cluster admission policy.
- No ApplicationSet controller, no high availability, no custom resource
  limits.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The channel `gitops-1.20` and the CSV `openshift-gitops-operator.v1.20.0`
  for OpenShift 4.22 are placeholders in the example binding. Replace them
  with values that the catalog offers. The package name
  `openshift-gitops-operator` and the namespace `openshift-gitops-operator`
  come from the current product.
- The operator creates the `ArgoCD` resource `openshift-gitops` itself, and
  the `instance` step applies its fields over that resource. Check that the
  operator does not revert the fields that the step sets (`disableAdmin`,
  `rbac`, `sso`, the route). Check that the namespace and the `default`
  project of the step apply cleanly over the ones that the operator created.
  The package does not set `DISABLE_DEFAULT_ARGOCD_INSTANCE`, because the Red
  Hat documentation says that this switch deletes an existing default
  instance.
- The Subscription env `ARGOCD_CLUSTER_CONFIG_NAMESPACES=openshift-gitops`
  keeps the instance in `openshift-gitops` cluster-scoped.
- The step writes the ConfigMap `argocd-tls-certs-cm` itself, with the label
  `app.kubernetes.io/part-of: argocd` and one key per Git host. Check that the
  operator does not overwrite the data of an existing ConfigMap of that name.
  Check that Argo CD reads a changed bundle without a restart.
- `spec.disableAdmin: true` is accepted by ArgoCD v1beta1 and turns the local
  `admin` account off.
- The service account of the application controller is named
  `openshift-gitops-argocd-application-controller`. This comes from the
  current product.
- The operator creates the AppProject `default` only when it is missing, and
  does not revert the restricted spec of this package.
- The AppProject allows no kind. Its `clusterResourceWhitelist` is empty
  and its `namespaceResourceBlacklist` matches every group and kind.
- The ArgoCD status fields `status.server: Running` and `status.phase:
  Available` come from the checks of the current product.
- The CRDs `argocds.argoproj.io`, `appprojects.argoproj.io` and
  `applications.argoproj.io` are all Established by the same CSV.
- `spec.sso.provider: dex` with `dex.openShiftOAuth: true` and
  `server.route.tls.termination: reencrypt` are accepted by ArgoCD v1beta1 in
  this operator version.
