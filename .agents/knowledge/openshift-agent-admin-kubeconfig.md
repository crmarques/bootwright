# The administrator kubeconfig is long-lived and its CA changes

What the agent installer's `auth/kubeconfig` is, how long it lives, which
authority it trusts and which user it names. Handling is owned by
[secrets](../../specs/trust/secrets.md) and
[the OpenShift spec](../../specs/base/openshift.md#identity-and-produced-values);
how the file changes in the work area is in
[the work area page](openshift-agent-work-area.md). Facts are read from the
installer's sources, not per release.

## The file

- The agent flow writes `auth/kubeconfig` and `auth/kubeadmin-password` from its own
  admin client asset. The cluster name and base domain come from the agent
  ClusterDeployment.
- It holds one cluster whose server is `https://api.<clusterName>.<baseDomain>:6443`,
  one user `admin` with inline `client-certificate-data` and `client-key-data` (no
  token, no file path) and one context `admin`. The cluster entry is named after
  the cluster, not `admin`, so select by the current context or the user.
- The installer writes asset files 0640 and directories 0750, so both secrets are
  group-readable.

## The identity and how long it lasts

- The client certificate is `CN=system:admin, O=system:masters`, valid ten years and
  signed by the ten-year `admin-kubeconfig-signer`. Nothing found rotates it.
  Kubernetes has no client-certificate revocation, and the only invalidation is
  replacing the trusted CA. Operators who run fleets use short-lived service account
  tokens for routine access and keep this file for emergencies.
- `system:masters` is exempt from API priority and fairness upstream.
- The `kubeadmin` password is stored as a bcrypt hash, and OAuth access tokens last 24
  hours by default. The console login and this certificate kubeconfig are different
  credentials. The upstream bootstrap authenticator reads the existing `kube-system/kubeadmin`
  Secret and refuses one created more than an hour after its namespace, so a rotation
  updates that Secret in place (with uid and `resourceVersion` tests) and recreating a
  deleted one cannot restore the bootstrap account. The `cluster update-admin-creds`
  command no longer exists ([commands](../../specs/cli/commands.md)).

So the file is a static, ten-year, unrevocable, group-readable cluster-administrator
credential. That is why a dependent block is given a lent copy and keeps none
([OPENSHIFT-30](../../specs/base/openshift.md#an-install-with-an-unknown-outcome)
reads its identity from the client certificate).

## The authority it trusts

- The embedded bundle is three installer signers: `kube-apiserver-localhost-signer`,
  `kube-apiserver-service-network-signer` and `kube-apiserver-lb-signer`. After the
  operators refresh them, the static data in an old kubeconfig may lack the new signer
  (derived, not documented).
- The external API certificate chains to the load-balancer signer until it is
  replaced. A named serving certificate (`apiserver/cluster`
  `spec.servingCerts.namedCertificates`) rolls out a new API server revision and
  clients must trust the CA that issued it, which the embedded bundle lacks. A reader
  through this file needs a configurable CA source for such a cluster. Never add a named
  certificate for `api-int`.
- After `agent wait-for install-complete` the installer also prepends the router CA
  to each cluster's `certificate-authority-data`.
