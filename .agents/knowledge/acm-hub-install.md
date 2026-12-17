# An ACM hub install stalls, is refused or will not delete

What installing the Advanced Cluster Management hub involves: the operator, the
`MultiClusterHub`, the multicluster engine it brings, readiness and removal. The
package is [`addons/acm`](../../addons/acm/README.md); the approval of the engine's
Subscription is [the approval rule](../../specs/gitops/packages.md#checks-and-approve)
and [the ACM lesson](acm-subscription.md). Facts were read in the 2.15 to 2.17 release
branches and the product documentation, and are not a support claim.

## Operator and hub

- The package is `advanced-cluster-management` in `redhat-operators`, one channel per
  minor (`release-2.x`). The documented objects are a namespace, an OperatorGroup that
  targets it and the Subscription `acm-operator-subscription`. The CSVs support
  OwnNamespace (2.17 also SingleNamespace) and suggest `open-cluster-management`. A
  namespace holds one OperatorGroup. A newer `release-5.0` branch declares another package
  name, so the package name is a field, not a constant.
- Each bundle carries `olm.maxOpenShiftVersion` (4.21 on 2.15, 4.22 on 2.16 and 2.17), so
  an installed hub blocks a later cluster minor update
  ([OLM lesson](olm-exact-install-approval.md)). The engine CSV carries it too.
- Create the `MultiClusterHub` only after its CRD is served; earlier it fails with `no
  matches for kind "MultiClusterHub"`. The documented time to `Running` is up to 10 minutes.
  The validating webhook (`failurePolicy=fail`) rejects a second hub, an unknown
  component, an invalid `availabilityConfig` and a `localClusterName` of 35 or more
  characters. Single-node OpenShift needs `availabilityConfig: Basic`.
- The annotation `installer.open-cluster-management.io/ignore-ocp-version` hides an unmet
  OpenShift floor (`RequirementsNotMet`). `pause: "true"` gives the phase `Paused`. The
  hub reads the default StorageClass (or an override annotation) and warns when several
  exist and none is default.
- A ServiceAccount with a ClusterRoleBinding gives cluster-administrator privileges to ACM
  and to users with access to its namespace.

## The multicluster engine

- The hub operator installs the engine itself: package `multicluster-engine`, Subscription
  `multicluster-engine`, namespace `multicluster-engine`, `Automatic` approval and a channel
  per hub release. It finds the catalog by the packages that carry the channel and fails
  with `found more than one multicluster-engine catalogSource with expected channel` when
  two tie at the highest priority.
- The annotation `installer.open-cluster-management.io/mce-subscription-spec` holds a JSON
  Subscription spec that the operator unmarshals whole and that always wins. It overrides
  `channel`, `name`, `source`, `sourceNamespace`, `startingCSV` and `installPlanApproval`,
  so a pinned and `Manual` engine is possible (the add-on renders it).
- A disconnected install mirrors both packages, creates a CatalogSource, redirects images
  and sets the annotation; without it the install can stall at the engine Subscription.
- The hub's finalizer deletes the engine objects it created and leaves a pre-existing engine
  or Subscription alone.

## Readiness

On 2.15 to 2.17 the hub phase is `Pending`, `Paused`, `Running`, `Installing`, `Updating`,
`Uninstalling`, `UpdatingBlocked` or `Error`. `Waiting` exists only on the 5.x line, so
treat an unknown phase as not ready, not as an error. `Running` is the signal (the
`fleetHub` capability). `Complete=True` with reason `ComponentsAvailable` means every
component is available.

## Removal

- Delete first the managed clusters other than `local-cluster`, then `DiscoveryConfig`,
  `AgentServiceConfig` and `MultiClusterObservability`. The webhook denies deletion with
  `cannot delete MultiClusterHub resource because <Name> resource(s) exist` while any
  remain. Deletion can take up to 20 minutes.
- Leftovers affect a reinstall. The vendor publishes a cleanup script (admission
  APIServices, `ClusterImageSet`s, named roles and CRDs, webhook configurations and the
  namespace). A reinstall of the same version needs no operator uninstall.
- The hub imports itself as `local-cluster`, and the operator recreates it while
  self-management is on. The webhook refuses a `localClusterName` change while a labelled
  ManagedCluster exists.
