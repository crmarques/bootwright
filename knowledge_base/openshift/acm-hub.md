# An ACM hub install stalls, is refused or will not delete

- **Rules:** OPENSHIFT-147, OPENSHIFT-149
- **Source:** read in the release branches 2.15 to 2.17 of ACM and its documents.
  Nothing was run.

## Install

- Package `advanced-cluster-management`, one channel per minor version (`release-2.x`).
  The CSVs only support their own namespace; the vendor uses `open-cluster-management`.
- `olm.maxOpenShiftVersion` is 4.21 in 2.15, and 4.22 in 2.16 and 2.17. It fits the
  engine too.
- `no matches for kind "MultiClusterHub"`: the CRD is not served yet.
- The webhook refuses a second hub, an unknown component, and a `localClusterName` of 35
  or more characters. A cluster with one node needs `availabilityConfig: Basic`.
- `RequirementsNotMet` means that the OpenShift version does not fit.

## The multicluster engine

- The operator of ACM makes the Subscription `multicluster-engine` in the namespace
  `multicluster-engine`, with `Automatic` approval. So this Subscription is in no Git
  folder.
- The annotation `installer.open-cluster-management.io/mce-subscription-spec` of the
  `MultiClusterHub` holds a Subscription spec as JSON, and it wins: `channel`, `name`,
  `source`, `sourceNamespace`, `startingCSV`, `installPlanApproval`. With it the version
  is fixed and the approval is `Manual`.
- `found more than one multicluster-engine catalogSource with expected channel`: two
  catalogs with the same priority have it.
- An install from a mirror needs both packages and this annotation, else it can stop at
  the engine.

## Is it ready

`status.phase` is `Running`. The vendor speaks of 10 minutes; the add-on waits longer.
An unknown phase means "not ready", not "failed": other branches have more of them.

## For a person: removal and backup

- First remove the managed clusters other than `local-cluster`, then `DiscoveryConfig`,
  `AgentServiceConfig` and `MultiClusterObservability`. Else
  `cannot delete MultiClusterHub resource because <Name> resource(s) exist`. A removal
  can take 20 minutes.
- Leftovers disturb a new install. The vendor has a script for them.
- A backup on the storage that it protects is lost together with it.
