# acm

This add-on installs Red Hat Advanced Cluster Management (ACM) on an
OpenShift cluster, and makes that cluster the hub of a fleet.

It has two steps:

- `operator`: the namespace `open-cluster-management`, its OperatorGroup and
  the Subscription `acm-operator-subscription` of the package
  `advanced-cluster-management`, with manual approval. Bootwright approves
  the first install plan only.
- `hub`: the `MultiClusterHub` `multiclusterhub`. The ACM operator then
  creates the Subscription `multicluster-engine` in the namespace
  `multicluster-engine`, with manual approval and the engine's channel and
  CSV from the inputs. Bootwright approves its first install plan only.

## Inputs

| Name | Group | Type | Required | Where | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | goes to Git | The catalog source of both operators, in `openshift-marketplace`. |
| `channel` | values | string | yes | goes to Git | The channel of the ACM operator. |
| `startingCSV` | values | string | yes | goes to Git | The ACM CSV of the first install plan. |
| `engineChannel` | values | string | yes | goes to Git | The channel of the multicluster engine. |
| `engineStartingCSV` | values | string | yes | goes to Git | The engine CSV of the first install plan. |
| `clusterBackup` | values | boolean | no | goes to Git | Enable the vendor backup component on each participating hub. Configure OADP separately with `acm-backup-storage`. |
| `availabilityConfig` | values | string | no | goes to Git | `High` or `Basic`. Absent: ACM uses `High`. Use `Basic` on a single-node cluster. |

## Delivers

- The capability `fleetHub`. It holds when the `MultiClusterHub` has the
  phase `Running`.
- No outputs.

## Removal

Removing the binding changes nothing; `apply` reports the run and the
`destroy` command. `destroy` deletes the step Applications with the resources
finalizer, hub first: the engine deletes the `MultiClusterHub` (ACM
uninstalls), then the Subscription, the OperatorGroup and the namespace
`open-cluster-management`. The CRDs of ACM and of the multicluster engine
stay. The Subscription `multicluster-engine` and its namespace are created by
the ACM operator, not by Git, so the engine does not delete them; what stays
in that namespace depends on how ACM uninstalls its engine. Resources that
people added on the hub, such as a `MultiClusterObservability`, a
`DiscoveryConfig` or an `AgentServiceConfig`, block the deletion of the
`MultiClusterHub`. Remove them first.

## Limits

- The add-on imports no member cluster. The hub manages only itself (as
  `local-cluster`). People import members, or a later add-on does.
- It configures no disaster recovery and no backup of the hub.
- Later upgrades of both operators are not approved by Bootwright.
- Both operators come from the same catalog source.
- On a single-node cluster, set `availabilityConfig: Basic`. The add-on does
  not check this.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The channel and CSV names that fit OpenShift 4.22 are not confirmed. The
  values in the example binding (ACM release-2.16 /
  advanced-cluster-management.v2.16.0, engine stable-2.11 /
  multicluster-engine.v2.11.0) are placeholders. Replace them with channels
  and CSVs that the catalog offers.
- The annotation installer.open-cluster-management.io/mce-subscription-spec
  makes the ACM operator create the Subscription "multicluster-engine" in the
  namespace "multicluster-engine", with installPlanApproval Manual and the
  given startingCSV. The current product relies on this. It is not checked
  against the vendor's documentation.
- The MultiClusterHub status.phase "Running" is the readiness value, and the
  CRD name is multiclusterhubs.operator.open-cluster-management.io. Both come
  from the current product and are not checked on a cluster.
- The availabilityConfig values are "High" and "Basic". When the field is
  absent, ACM uses "High". Check both points against the vendor's
  documentation.
- What stays in the namespace `multicluster-engine` after the
  `MultiClusterHub` is deleted is not known. Check it against the ACM
  uninstall documentation.
