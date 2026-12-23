# An OLM install approves the wrong plan, or never moves

- **Rules:** PACKAGES-11, PACKAGES-12, VERSIONS-15, VERSIONS-25, OPENSHIFT-121,
  OPENSHIFT-132
- **Source:** read in upstream OLM and the OpenShift documentation; downstream
  branches can differ
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_engine.py`,
  `internal/providers/olm.go`

## What `startingCSV` pins

- `startingCSV` with `installPlanApproval: Manual` pins only the first install.
  The resolver applies it only while `status.installedCSV` is empty.
- A CSV that the channel lacks gives `ResolutionFailed` (`no operators found
  with name <csv> in channel ...`).
- Later candidates replace or skip-range from the installed CSV. So a newer
  channel head makes another plan in `RequiresApproval`, and the Subscription
  shows `UpgradePending` while the catalog is ahead.
- The resolver chooses the dependencies of a plan. They are not pinned.
- If one Subscription of a namespace is `Manual`, every InstallPlan there is
  `Manual`. Two operators in one namespace cannot have their own policies.
- Approval is one boolean for the whole plan. Before `spec.approved: true`,
  read `spec.clusterServiceVersionNames` (every CSV, added dependencies too),
  `status.bundleLookups[].identifier` and `catalogSourceRef`. An inline bundle
  has steps and no lookup, and proves nothing.

## Operators that create or approve Subscriptions

- The ACM hub operator creates the `multicluster-engine` Subscription
  ([ACM hub](acm-hub.md)). Before an approval on a Subscription that another
  operator made, check every field that it takes from its parent, the catalog
  of the plan, and the creation time against the parent's.
- `odf-operator` reads the ConfigMap `pkgs-config`, creates `odf-dependencies`
  itself and approves any `Manual` plan of its namespace that lists a
  configured CSV. So it is a second approver of later plans.

## Reading the install

- `installedCSV` equals `currentCSV` only when no upgrade waits. Readiness and a
  pending upgrade are separate facts.
- An `AllNamespaces` operator has a copied CSV in every namespace. Read the one
  in its own namespace.
- `ResolutionFailed`: wrong channel, `startingCSV` or catalog.
  `BundleUnpackFailed`: an image pull; the unpack Job is in the namespace of the
  CatalogSource.
- `ResolutionFailed` is also transient. OLM resolves a namespace against every
  catalog, so one that starts or stopped answering fails Subscriptions that
  never use it. The message names it (`failed to list bundles ... i/o
  timeout`) while `CatalogSourcesUnhealthy` reads `False`. A new catalog can
  take minutes. Read the message before you change the pin.
- One OperatorGroup per namespace. With two, the plan makes no CSV and reports
  `attenuated service account query failed`.
- A catalog serves when `status.connectionState.lastObservedState` is `READY`.

## Upgrade chains

- `bundleLookups[].replaces` of a new plan names the CSV that it really
  replaces, whether the catalog got there by `replaces`, `skips` or a skip
  range.
- Each plan gets a generation one above the highest of the namespace, and an
  owner reference to every Subscription. So ownership does not say which
  Subscription a plan is for.
- OLM keeps five plans per namespace and collects the lowest generations first,
  approved or not (`maxInstallPlanCount` in the catalog operator).
  Replaced CSVs do not survive. A chain whose link was collected cannot be
  proved.

## Catalogs

- The default sources serve index images tagged with the cluster minor, and the
  tag moves. The same declaration can resolve other channel heads on another
  day. A custom source named by digest keeps the catalog constant.
- A custom source without `priority` gets 0 and wins over `redhat-operators`
  at -100. A package in two catalogs needs `source` on the Subscription, and
  `oc get packagemanifest` needs the selector `catalog=<source>`.
- The marketplace operator reverts edits of a default source. Disable the
  default first. A Subscription that names a disabled source fails resolution.
- The CSV annotation `olm.properties` with `olm.maxOpenShiftVersion` blocks a
  cluster update past that minor until the operator is replaced.
