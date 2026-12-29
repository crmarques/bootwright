# An OLM install approves the wrong plan, or never moves

- **Rules:** OPENSHIFT-144, OPENSHIFT-145, OPENSHIFT-147, OPENSHIFT-149, OPENSHIFT-150,
  OPENSHIFT-151, OPENSHIFT-158
- **Source:** read in the upstream sources of OLM and the documents of OpenShift; "seen"
  was seen on clusters
- **Code on main-v3:** `internal/providers/olm.go`

## What `startingCSV` fixes

- Only the first install. As soon as a newer version is in the channel, a second plan
  waits, and the Subscription shows `UpgradePending`. That is normal. Never use
  `AtLatestKnown` as "ready".
- Dependencies of a plan are chosen by OLM. `spec.clusterServiceVersionNames` lists all
  of them.
- `no operators found with name <csv> in channel ...`: the catalog moved on. Its tags
  move; a digest does not.
- One `Manual` Subscription makes every plan of its namespace manual. So each operator
  gets its own namespace.
- A plan has an owner reference to every Subscription of the namespace. So the owner
  does not say whose plan it is; `status.installPlanRef` of the Subscription does.

## When nothing moves

| Seen | Cause | What to do |
| --- | --- | --- |
| `ResolutionFailed` with `error using catalogsource` for 5 minutes and more, also because of a catalog that you do not use (seen) | OLM asks every catalog for each namespace. The images of the three catalogs of 4.22 have 600 MB together and come straight from the registry, by tag. | Look at the pods in `openshift-marketplace`. On a slow line, wait. |
| `ResolutionFailed` with another text | It often goes away by itself. | Wait up to 15 minutes, and only then look for a mistake. |
| No CSV, `attenuated service account query failed` | Two OperatorGroups in one namespace | Exactly one |
| `BundleUnpackFailed` | An image cannot be pulled. The Job is in the namespace of the CatalogSource. | Login or mirror |
| The pod of an own `CatalogSource` is refused (seen) | Pod security | `grpcPodConfig.securityContextConfig: restricted`, then wait for `lastObservedState: READY` |
| The CSV is `Succeeded`, but the kind is unknown (seen) | The API is a moment later. | Wait for the condition `Established` of the CRD |
| The other catalog wins | A source without `priority` has 0, those of Red Hat have -100. | A lower number such as `-110`, and always `source` in the Subscription |

An operator for all namespaces has a copied CSV in each one. Read the one in its own
namespace.

## Operators that act as a second person

- ACM creates the Subscription `multicluster-engine` in another namespace. It needs its
  own approval ([ACM](acm-hub.md)).
- `odf-operator` creates more Subscriptions and **approves plans in its namespace
  itself**. So nobody can demand that no other approver is there.

## Who may create the objects of an operator

Read in the source of release 4.22 and in
[RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022), and seen
on OpenShift 4.22.26 with one node (December 2026).

- For each kind of an operator, OLM makes the ClusterRoles `<plural>.<group>-<version>-admin`,
  `-edit`, `-view` and `-crdview`. Labels add them to the roles `admin`, `edit` and `view`.
  With `roleAggregation.disable: true` they stay and lose these labels, except `-crdview`.
  The one with `-edit` has no `get`, `list` or `watch`; only `-admin` has every verb.
- The setting is off in every release 4.x and 5.0, also on a new cluster: the release creates
  `OLMConfig/cluster` without a `spec`, and never writes it again. One sentence of the bulletin
  says something else.
- No condition says that it is in effect. Look at the labels of these ClusterRoles. A change
  in either direction was in effect 45 seconds later, the first look.
- An operator that brings roles of its own with such labels, such as cert-manager with
  `cert-manager-edit`, still gives rights to `edit`.
- An Argo CD without `cluster-admin` can lose its rights on these objects. So can the agent of
  ACM, whose account has the role `admin` on each cluster of a hub.

## After the install, for a person

- `olm.maxOpenShiftVersion` in the CSV stops an update of the cluster to a later minor
  version until the operator is replaced.
- OLM keeps five plans per namespace and deletes the oldest first.
- The marketplace operator takes back changes of a default catalog. Turn that catalog
  off first.
- Deleting an operator leaves its CRDs and custom resources.
