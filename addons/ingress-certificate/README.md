# ingress-certificate

OpenShift signs the certificate of its applications with an authority that it makes at the
installation, and nobody else knows it. This add-on gives them yours, for `*.apps.<cluster>`.
Then another cluster can use a server on this one without a change of its trust. It delivers
`trustedIngress`, which for example [metro-dr-pair](../metro-dr-pair/README.md) needs.

| Step | Does |
| --- | --- |
| `check` | Proves that the certificate is for this cluster, fits its key and leads to a root that the cluster trusts. It changes nothing on the cluster. |
| `credentials` | The certificate, the authorities between and the root, in this order, as the Secret `apps-certificate` in `openshift-ingress` |
| `use` | Names the Secret in `spec.defaultCertificate` of the ingress controller `default`, and waits until each pod has it and a name of the applications shows it (CLUSTER-ADDONS-65). |

OpenShift gives this file to its own parts and to every pod as the trust for the ingress. So
the root must be in it, as the vendor says. What the input lacks, the add-on takes from the
trust of the cluster.

Nothing of it goes to Git. The controller belongs to the cluster, and the program changes only
this one field.

## What must exist before

- The certificate, with the name `*.apps.<cluster>.<base domain>`. A Secret with `generate` can
  make it. When you give one, put the authorities between it and its root behind it.
- Its root in `trustBundleRefs` of this cluster, and of each cluster that uses its
  applications. They get it at their installation. So this must be there before.
- The controller of Bootwright reaches port 443 of the applications, and `*.apps` of the
  cluster stands in DNS.

## What it touches

The pods of the ingress start again, one after the other. After that, OpenShift does the same
with its login and its console. For some minutes:

| Touched | What to do |
| --- | --- |
| A long transfer through the ingress can break off, for example to GitLab or a registry. | Repeat it. |
| The boot medium of a virtual machine goes to its host cluster through the ingress, with the authority of that moment. When the certificate changes in between, this machine fails. | Run `bootwright apply` again. In a first build this add-on begins as soon as its cluster is there, long before the storage and the virtualization are ready. |
| Logins to the console, to Argo CD, to the monitoring and with `oc login` can fail. | Wait. The administrator login of Bootwright (`kubeconfig`) does not use the ingress. |

Do not name this binding in `dependsOn` of another one without need: its removal would then
take that one away too.

A person who gave a program the old authority of the ingress must give it the new one.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator of the cluster keeps it running. |
| Renew | Before the end date. Put the new certificate, the authorities between and the root into one file, in this order: `cat new.crt root.crt > chain.crt`. The root is the last certificate of the file that is there: `oc get secret apps-certificate -n openshift-ingress -o jsonpath='{.data.tls\.crt}' \| base64 -d`. Then `oc set data secret/apps-certificate -n openshift-ingress --from-file=tls.crt=chain.crt --from-file=tls.key=new.key`. The pods take it without a new start, and the label stays. |
| Upgrade | Nothing. It goes with the cluster. |
| Another authority | First every cluster that uses the applications must trust it. |
| Restore | The Secret from your own copy, then the field again: `oc patch ingresscontroller/default -n openshift-ingress-operator --type merge -p '{"spec":{"defaultCertificate":{"name":"apps-certificate"}}}'` |

Vendor: [Replacing the default ingress
certificate](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/security_and_compliance/configuring-certificates#replacing-default-ingress).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on the Secret. The controller has none. The
removal takes the field away when it still names this Secret, and waits until no pod has the
certificate. OpenShift then makes one of its own again, and other clusters no longer trust the
applications: a pair of [metro-dr-pair](../metro-dr-pair/README.md) no longer works. The
controller stays. When it already has the certificate of somebody else, the
add-on changes nothing (`safety.foreign`).

## Not proved yet

This never ran on OpenShift, only against a fake API and a fake router. Read in the sources of
the ingress operator of 4.22: the field, the names of its pods, and that it makes its own
certificate again when the field goes. How long logins fail was not measured.
