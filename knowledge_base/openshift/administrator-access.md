# The installer's kubeconfig changes, lasts ten years and cannot be revoked

- **Rules:** OPENSHIFT-16, OPENSHIFT-30, CLUSTERS-28
- **Source:** read in the sources of the installer; the growth of the file was tried;
  "seen" was seen on clusters

## The file changes

- `agent create image` writes `auth/kubeconfig`, `auth/kubeadmin-password` and
  `.openshift_install_state.json`. In 4.22 this first kubeconfig has no `apiVersion` and
  no `kind`. A strict reader refused it (seen).
- Each `agent wait-for install-complete` writes the file again: it adds `apiVersion: v1`
  and `kind: Config`, and puts the authority of the router in front, about 3 KiB per
  run. So compare it by its client certificate, never by its bytes.
- The installer empties the file before it writes. A stop in that moment leaves a half
  file. Read only an own copy.
- The files have the mode 0640. Set 0600.
- There is no `metadata.json`. The id of the cluster is made later, on the first member.
- Save both files **before the first start**, and again at the end, also when the
  cluster is found finished. One older line skipped the copy in that case: a healthy
  cluster had no kubeconfig, and the next advice was a new install with a loss of data
  (seen).

## What it can do

- The client certificate is `CN=system:admin, O=system:masters` and is valid for ten
  years. Kubernetes cannot revoke it. Only another authority of the cluster ends it.
- So keep it as a last way in. Give people an identity provider, and programs a token of
  a service account that ends.
- The password of `kubeadmin` is something else. Its Secret `kube-system/kubeadmin`
  counts only when it is not older than one hour after its namespace. A deleted one that
  is made again does not count: change it in place.

## The authority in the file

- After some time the cluster renews the authorities that it names. An old file can then
  lack the new one (concluded, not seen).
- With an own certificate for the API (`servingCerts.namedCertificates`), the file lacks
  its authority. Never add one for `api-int`.
