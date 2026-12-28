# cert-manager

Installs the cert-manager Operator for Red Hat OpenShift. The operator starts
cert-manager itself, so there is no second object to create. It delivers `certManager`.
The GitLab add-on needs it for the webhook of its operator.

| Step | Does |
| --- | --- |
| `components` | Namespace `cert-manager`, in which the operator runs cert-manager |
| `operator` | Namespace `cert-manager-operator`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRDs and the webhook |

## What must exist before

The catalog of `catalogSource` offers the package `openshift-cert-manager-operator` in
`channel`, with `startingCSV`: `oc get packagemanifest openshift-cert-manager-operator
-n openshift-marketplace -o yaml`.

There is no other cert-manager on the cluster. When the namespace `cert-manager` is there
before, the add-on changes nothing (`safety.foreign`).

An issuer is not part of it. Declare each `ClusterIssuer` in Git.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep everything running. |
| Renew | cert-manager renews the certificates that it issued. |
| Upgrade | Change `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the new plan: `oc patch installplan <name> -n cert-manager-operator --type merge -p '{"spec":{"approved":true}}'`. Until then the Subscription shows `UpgradePending`, which is normal. |
| Restore | The same content from Git. Secrets with issued certificates come back when cert-manager issues them again. |

Vendor: [cert-manager
Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/security_and_compliance/cert-manager-operator-for-red-hat-openshift).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. A removal deletes the
operator with its namespace, then the namespace `cert-manager` with cert-manager itself
and **each Secret in it, for example the key of an authority that a `ClusterIssuer`
uses**. `destroy` lists them first.

`CertManager` `cluster`, the CRDs, the webhook configurations and all issued certificates
in other namespaces stay. Delete them by hand when nothing uses them.

## Not proved yet

It ran with `cert-manager-operator.v1.19.0` on OpenShift 4.22.22 with one node, in a
virtual machine (December 2026), and issued a certificate from a self-signed issuer. These
were not tried:

- Another version of the operator, and an upgrade.
