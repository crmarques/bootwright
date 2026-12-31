# An ACM hub install stalls, is refused or will not delete

- **Rules:** OPENSHIFT-147, OPENSHIFT-149
- **Source:** read in the release branches 2.15 to 2.17 of ACM and its documents.
  Of all this, only the backup was run, on two small clusters without the hub itself.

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

## A cluster joins or leaves

The add-on is [`acm-member`](../../addons/acm-member/README.md). Seen with the hub, the
import controller and the agent of ACM on three small clusters:

- The hub makes the Secret `<name>-import` about one second after the `ManagedCluster`.
- `cluster namespace "<name>" is terminating`: the cluster has just left. Wait, the hub
  still deletes its namespace.
- The `ManifestWork`s of the agent belong to the `ManagedCluster`. Delete it with the
  propagation `Background`, like `oc delete`. With `Foreground`, the orders go before the
  agent has signed off.
- Without a `KlusterletAddonConfig` in the namespace of the cluster on the hub, [no
  add-on](https://github.com/stolostron/rhacm-docs/blob/2.17_prod/add-ons/klusterlet_managed.adoc)
  works on the cluster. A policy then selects it, and nobody there carries it out. The hub
  makes the object by itself when the `ManagedCluster` has the annotation
  `agent.open-cluster-management.io/create-with-default-klusterletaddonconfig: "true"`
  ([source](https://github.com/stolostron/klusterlet-addon-controller/blob/release-2.17/pkg/controller/managedcluster/managed_cluster_controller.go)).
- `Klusterlet` stays with the finalizer `klusterlet-cleanup`, and the namespace
  `open-cluster-management-agent` is gone: its operator went first. It happens when a cluster
  leaves right after it joined. [The
  vendor](https://github.com/stolostron/rhacm-docs/blob/2.17_prod/clusters/cluster_lifecycle/remove_managed_cluster_remaining.adoc)
  takes the finalizer away by hand, and the add-on does the same.
- The CRD `klusterlets.operator.open-cluster-management.io` goes after the agent. What is
  applied to it meanwhile is taken, and then goes with it.
- A hub that was off still says `Joined` and `Available` for some minutes, also about a
  cluster that works for another hub now. Look at the login of the agent: the Secret
  `hub-kubeconfig-secret` names its hub.
- A cluster that is off when it leaves: the hub gives up after 5 minutes, and the agent
  stays. Then `oc delete klusterlet klusterlet` on the cluster.

## Backup

The add-ons are [`acm-backup-storage`](../../addons/acm-backup-storage/README.md) and
[`acm-backup-schedule`](../../addons/acm-backup-schedule/README.md).

- The component `cluster-backup` is off by default. With it, ACM makes the namespace
  `open-cluster-management-backup` and the Subscription
  `redhat-oadp-operator-subscription`, with `Automatic` approval. The annotation
  `installer.open-cluster-management.io/oadp-subscription-spec` wins, like the one of the
  engine, but only when it is there before the component.
- The hub is `Running` only when OADP runs. So its plan must be approved first.
- `managedserviceaccount` is on by default in the engine. The guide of ACM still says how to
  turn it on.
- `caCertRef` of a backup location exists since OADP 1.6.2, and 1.6 is the version for
  OpenShift 4.22. An older one takes only the certificate itself, as text.
- OADP leaves the `spec` of a `DataProtectionApplication` as it is. It writes only its
  `status`.
- OADP writes `region` into the login Secret when it does not find it there.
- `BackupSchedule` is `FailedValidation` while no location is available, a restore works, or
  `managedserviceaccount` is missing. It looks again by itself. `BackupCollision` is final.
- Velero looks at its schedules once a minute, so a backup can start one minute late. It
  shows the backups of a bucket on every cluster that uses it, also after about a minute.
- A kind that is installed later is in the backups after 5 to 10 minutes: ACM and Velero
  each renew their lists every 5 minutes.
- A finished `Restore` never works again, and `latest` also takes a backup that is
  `PartiallyFailed`. A left-over one can hold the removal of ACM back.
- `latest` takes the newest backup of each part by itself. While a new set comes in, a restore
  can mix two sets (seen).
- What has the label `cluster.open-cluster-management.io/backup: cluster-activation` comes with
  the managed clusters. With `skip` for the resources in the same `Restore`, it came with ACM
  2.16, and not with 2.17 (both seen). A `Restore` of Velero with this label [brings
  it](../operations/metro-dr.md#restore-a-hub-in-two-steps).
- The backup `acm-validation-policy-schedule` lives one interval and 5 minutes. When it has
  expired, the next one is overdue.
