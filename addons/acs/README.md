# acs

Installs the operator of Red Hat Advanced Cluster Security (ACS). It delivers
`securityOperator`. The operator does nothing alone: `acs-central` and `acs-member` build
the central part and the sensors with it.

| Step | Does |
| --- | --- |
| `guard` | A policy: who may write the objects of the operator |
| `operator` | Namespaces `rhacs-operator` and `stackrox`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for both CRDs |

## What must exist before

- The catalog of `catalogSource` offers the package `rhacs-operator` in `channel`, with
  `startingCSV`.
- One version for all: give each cluster of one central part the same `startingCSV`.
- `oc get centrals,securedclusters -A` shows nothing, or says that it does not know them. OLM
  leaves these kinds when an operator goes, and the policy only looks at what comes after it.

## Who may create a central part or sensors

OLM gives everybody with the role `admin` or `edit` in any namespace the right to create the
objects of an operator. This operator does what they say with rights on the whole cluster
([RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022)). So this
add-on does what [the vendor says](https://access.redhat.com/solutions/7151037):

- The policy `rhacs-require-cluster-privileges` lets only somebody write them who may list
  all Secrets and update all Deployments of the cluster. An Argo CD that has no
  `grantClusterAdmin` needs these two rights too.
- `IGNORE_UNSAFE_RBAC` in the Subscription turns off the check of the operator. Without this,
  version 5.0.2 refuses every new object, also one of an administrator.

Never remove the policy while the other one is set. The extension `openshift` turns these
rights off for all operators when it installs a cluster, if the release can do it.
The policy also protects a cluster of others, and one with an older release.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | It renews the certificates of the central part by itself. |
| Upgrade | First on the cluster with the central part, then on the others: change `channel` and `startingCSV` in Git, then approve the plan: `oc patch installplan <name> -n rhacs-operator --type merge -p '{"spec":{"approved":true}}'`. |
| Restore | The same content from Git |

Vendor: [Installing on
OpenShift](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_security_for_kubernetes/5.0/html/installing/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The namespace `stackrox` goes
with this add-on, so remove `acs-member` and `acs-central` first. `destroy` does it in this
order.

## Not proved yet

This package never ran on OpenShift. Its channel and CSV come from the source of the vendor.
The policy was tried on small Kubernetes clusters with the public build 5.0.2 of the
operator: it stopped a project editor, and the operator then built what it had refused.
`OLMConfig` and the order of the removal were not tried.
