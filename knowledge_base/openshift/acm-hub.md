# An ACM hub install stalls, is refused or will not delete

- **Rules:** ACM-1, ACM-3, ACM-7
- **Source:** read in the ACM 2.15 to 2.17 release branches and the product
  documentation; not a support claim

## Operator and hub

- The package is `advanced-cluster-management` in `redhat-operators`, one
  channel per minor (`release-2.x`). The documented objects are a namespace, an
  OperatorGroup that targets it and the Subscription
  `acm-operator-subscription`.
- The CSVs support OwnNamespace (2.17 also SingleNamespace) and suggest
  `open-cluster-management`. A newer `release-5.0` branch has another package
  name, so do not fix the name in code.
- Each bundle has `olm.maxOpenShiftVersion` (4.21 on 2.15, 4.22 on 2.16 and
  2.17), and so has the engine. An installed hub blocks a later cluster minor
  update.
- Create the `MultiClusterHub` only after its CRD is served, or it fails with
  `no matches for kind "MultiClusterHub"`. `Running` takes up to 10 minutes.
- The webhook (`failurePolicy=fail`) rejects a second hub, an unknown
  component, an invalid `availabilityConfig` and a `localClusterName` of 35 or
  more characters. Single-node OpenShift needs `availabilityConfig: Basic`.
- `installer.open-cluster-management.io/ignore-ocp-version` hides an unmet
  OpenShift floor (`RequirementsNotMet`). `pause: "true"` gives the phase
  `Paused`.
- The hub reads the default StorageClass (or an override annotation) and warns
  when several exist and none is default.
- A ServiceAccount with a ClusterRoleBinding gives cluster-administrator rights
  to ACM and to users with access to its namespace.

## The multicluster engine comes from the hub operator

- The hub operator creates the Subscription `multicluster-engine` in the
  namespace `multicluster-engine`, with `Automatic` approval and a channel per
  hub release. So this Subscription is in no chart and no Git folder.
- It finds the catalog by the packages that carry the channel, and fails with
  `found more than one multicluster-engine catalogSource with expected channel`
  when two tie at the highest priority.
- The annotation
  `installer.open-cluster-management.io/mce-subscription-spec` of the
  `MultiClusterHub` holds a JSON Subscription spec that always wins. It
  overrides `channel`, `name`, `source`, `sourceNamespace`, `startingCSV` and
  `installPlanApproval`. This is how to pin the engine and make it `Manual`.
- A disconnected install mirrors both packages, creates a CatalogSource,
  redirects images and sets the annotation. Without it the install can stall at
  the engine Subscription.
- The hub's finalizer deletes the engine objects that it created and leaves an
  engine or Subscription that existed before.

## Readiness

- On 2.15 to 2.17 the hub phase is `Pending`, `Paused`, `Running`,
  `Installing`, `Updating`, `Uninstalling`, `UpdatingBlocked` or `Error`.
  `Waiting` exists only on 5.x, so read an unknown phase as not ready, not as
  an error.
- `Running` is the signal. `Complete=True` with `ComponentsAvailable` means that
  every component is available.

## Removal

- First delete the managed clusters other than `local-cluster`, then
  `DiscoveryConfig`, `AgentServiceConfig` and `MultiClusterObservability`. The
  webhook denies `cannot delete MultiClusterHub resource because <Name>
  resource(s) exist` while any remain. Deletion can take 20 minutes.
- Leftovers affect a new install. The vendor has a cleanup script (admission
  APIServices, `ClusterImageSet`s, named roles and CRDs, webhooks, the
  namespace). The same version installs again without removing the operator.
- The hub imports itself as `local-cluster`, and the operator creates it again
  while self-management is on. The webhook refuses a change of
  `localClusterName` while a labelled ManagedCluster exists.

## Backups

A backup bucket on the storage system that it protects shares its failure
domain: the loss of that system takes the backups too.
