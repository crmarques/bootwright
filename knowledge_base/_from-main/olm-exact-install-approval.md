# An OLM install approves the wrong plan, or never moves

What an OLM v0 Subscription pin fixes, how InstallPlan approval works, and
which native behaviors move an install afterward. The rules are
[checks and approve](../../specs/gitops/packages.md#checks-and-approve) and
[PACKAGES-S2](../../specs/gitops/packages.md#packages-s2-only-the-first-install-plan-is-approved);
the code is
[`cluster_objects_engine.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_engine.py)
and [`olm.go`](../../internal/providers/olm.go). Read in upstream OLM and the
OpenShift documentation; downstream branches may differ.

## What the pin fixes

- `startingCSV` with `installPlanApproval: Manual` pins only the first install.
  The resolver applies `startingCSV` only while `status.installedCSV` is empty.
  A CSV missing from the channel reports `ResolutionFailed` (`no operators found
  with name <csv> in channel ...`). Afterward candidates are the CSVs that replace
  or skip-range from the installed one, so a newer channel head creates another
  plan that waits in `RequiresApproval`, and the Subscription shows
  `UpgradePending` for as long as the catalog is ahead.
- Dependencies in the same plan are chosen by the resolver, not pinned.
- If any Subscription in a namespace is `Manual`, every InstallPlan generated
  there is `Manual`, so two operators in one namespace cannot hold independent
  policies.
- Approval is one boolean for the whole plan. `spec.clusterServiceVersionNames`
  lists every CSV the plan installs, including added dependencies, so read it
  before setting `spec.approved: true`. Inspect the plan's
  `status.bundleLookups[].identifier` and `catalogSourceRef` too; an inline bundle
  yields steps and no lookup, and proves nothing.

## An operator that creates or approves another's Subscription

- ACM's hub operator creates the `multicluster-engine` Subscription with
  `Automatic` approval and overrides `channel`, `name`, `source`,
  `sourceNamespace`, `startingCSV` and `installPlanApproval` from its
  `mce-subscription-spec` annotation ([the ACM lesson](acm-subscription.md)).
  A gate that approves a plan on a Subscription it did not create checks every
  field the annotation sets, the Subscription's creation time against its
  creator's, and the plan's catalog reference, never only approval and
  `startingCSV`.
- `odf-operator` reads a `pkgs-config` ConfigMap, creates `odf-dependencies`
  itself and approves any `Manual` plan in its namespace that lists a configured
  CSV, so for later plans an add-on is not the sole approver
  ([Data Foundation](data-foundation-external-ceph.md)).

## Reading the install

- `installedCSV` equals `currentCSV` only when no upgrade is pending. Readiness and
  a pending upgrade are separate facts.
- An `AllNamespaces` operator gets a copied CSV in every namespace, so a proof
  names the CSV in the operator's own namespace.
- `ResolutionFailed` is a wrong channel, `startingCSV` or catalog. `BundleUnpackFailed`
  is an image pull, and the unpack Job lives in the CatalogSource's namespace.
- `ResolutionFailed` is also transient: OLM resolves a namespace against every
  catalog, so one catalog that is still starting or has stopped answering fails
  Subscriptions that never use it, naming that catalog (`failed to list bundles
  ... i/o timeout`) while `CatalogSourcesUnhealthy` reads `False`. A new catalog
  can take minutes to settle. Read the message before changing the pin.
- One OperatorGroup per namespace. With two, the plan creates no CSV and reports
  `attenuated service account query failed`.
- `CatalogSource.status.connectionState.lastObservedState` is `READY` when the
  catalog serves.

## Upgrade chains

A new plan's `bundleLookups[].replaces` names the CSV actually replaced. Each plan
gets a generation one above the namespace's highest and an owner reference to every
Subscription, so ownership does not say which Subscription a plan is for. OLM
keeps five plans per namespace and collects lowest generations first, so a chain
whose link was collected cannot be proved. Replaced CSVs do not survive, so the
plans are the only record.

## Catalogs

- Default sources serve index images tagged with the cluster minor, and the tag
  moves at a cluster upgrade. Two runs of one declaration on different dates can
  resolve different channel heads. A custom source named by digest holds the
  catalog constant.
- A custom source without `priority` gets 0 and outranks `redhat-operators` at
  -100. The same package from two catalogs needs `source` on the Subscription
  and a `catalog=<source>` selector on `oc get packagemanifest`.
- The marketplace operator reverts edits to a default source. Disable the default
  first, and a Subscription that names a disabled source fails resolution.
- A CSV annotation `olm.properties` with `olm.maxOpenShiftVersion` blocks a cluster
  update past that minor until the operator is replaced.
