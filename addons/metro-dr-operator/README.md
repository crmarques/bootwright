# metro-dr-operator

Installs on a hub of Advanced Cluster Management (ACM) the operators for Metro-DR of Data
Foundation: the Multicluster Orchestrator, and the DR Hub Operator, which it brings with it.
It delivers `metroDrHub`. Bind it to **each** hub: when one is lost, the other one restores
a backup, and for that it must know the kinds in it. The add-on
[metro-dr-pair](../metro-dr-pair/README.md) then uses them on the active hub.

| Step | Does |
| --- | --- |
| `operator` | The Subscription `odf-multicluster-orchestrator` in the namespace `openshift-operators` |
| `approve` | Approves the install plan when it holds exactly `startingCSV` and `hubOperatorCSV`. Then it waits until both operators run and their kinds are there. |

On each member of a pair, the DR Hub Operator later installs one more operator by itself, in
the namespace `openshift-dr-system`. It has the channel and the catalog source of the hub.

## What must exist before

- The add-on [acm](../acm/README.md), and an [Argo CD](../openshift-gitops/README.md)
- The catalog source, on the hub and on both members with **the same name**. With IBM Fusion
  Data Foundation, [fdf-external-ceph](../fdf-external-ceph/README.md) brings
  `isf-data-foundation-catalog` to each cluster. Name its binding in `dependsOn`.
- No other operator in `openshift-operators` that waits for an approval. The cluster puts all
  of them into one install plan, and this add-on refuses such a plan.

`oc get packagemanifest odf-multicluster-orchestrator odr-hub-operator -n
openshift-marketplace` shows the channels, and `-o yaml` the versions. Take both versions
from the same release.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Kubernetes keeps both operators running. Workloads need them only for a move. |
| Upgrade | Together with Data Foundation on both members, in the order of the vendor. Change `channel` and `startingCSV` in the folder of **each** hub in Git, then approve the new plan in `openshift-operators`. |
| Restore | The content again. The operators keep nothing of their own. |

Vendor: [Metro-DR of
IBM](https://www.ibm.com/docs/en/fusion-software/2.13.0?topic=foundation-requirements-enabling-metro-dr).

## Owner mark and removal

The mark is the label `bootwright.io/owner`. The removal takes only the Subscription. The
namespace belongs to OpenShift, so **both operators go on**. End them by hand, else a later
installation finds them and gets no install plan:

```sh
oc get csv,subscription -n openshift-operators
oc delete subscription <the one of odr-hub-operator> -n openshift-operators
oc delete csv <the two versions> -n openshift-operators
```

Do it only after the pair is gone. Without its operators, nothing of a pair can be deleted.

## Not proved yet

This never ran on OpenShift. That the namespace must be this one, and that the operator
brings exactly one more, was read in the sources and the catalog of release 4.22. The version
names of the IBM catalog in the example were not looked up.
