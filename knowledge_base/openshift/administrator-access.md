# The installer's kubeconfig changes, lasts ten years and cannot be revoked

- **Rules:** OPENSHIFT-16, OPENSHIFT-17, OPENSHIFT-19, OPENSHIFT-30,
  CLUSTERS-28
- **Source:** read in the installer's sources (not per release); the rewrite
  bound was reproduced
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/modules/containercluster_install_inspect.py`

## The file

- `agent create image` writes the ISO, `auth/kubeconfig` and
  `auth/kubeadmin-password` beside its state `.openshift_install_state.json`.
- It writes no `metadata.json`. The cluster id of `ClusterVersion` is made
  later, on the rendezvous host, so no local file can predict it.
- One cluster, named after the cluster, with the server
  `https://api.<clusterName>.<baseDomain>:6443`; one user `admin` with inline
  `client-certificate-data` and `client-key-data`; one context `admin`. Select
  by the current context or the user, not by the cluster name.
- The installer writes files 0640 and folders 0750, so both secrets are
  group-readable.

## The identity and how long it lasts

- The client certificate is `CN=system:admin, O=system:masters`, valid ten
  years, signed by the ten-year `admin-kubeconfig-signer`. Nothing found
  rotates it. Kubernetes cannot revoke a client certificate; only a change of
  the trusted CA ends it.
- `system:masters` is exempt from API priority and fairness.
- So the file is a static cluster-administrator credential. Fleets use
  short-lived ServiceAccount tokens day to day and keep it for emergencies.
- The `kubeadmin` password is a different credential, stored as a bcrypt hash.
  OAuth access tokens last 24 hours by default.
- The bootstrap authenticator reads the Secret `kube-system/kubeadmin` and
  refuses one that was created more than an hour after its namespace. So change
  the password in that Secret in place. A deleted Secret, made again, does not
  bring the account back.

## The CA that it trusts

- The bundle holds three installer signers:
  `kube-apiserver-localhost-signer`,
  `kube-apiserver-service-network-signer` and `kube-apiserver-lb-signer`. After
  the operators renew them, an old kubeconfig can lack the new signer (derived,
  not documented).
- A named serving certificate (`apiserver/cluster`
  `spec.servingCerts.namedCertificates`) rolls out a new API server revision.
  Clients must trust its CA, which the file lacks, so a reader needs another CA
  source. Never add a named certificate for `api-int`.

## The installer rewrites the file

- Each `agent wait-for install-complete` puts the `default-ingress-cert` router
  CA in front of every `certificate-authority-data` and writes the file again
  with `clientcmd.WriteToFile`. That also adds `apiVersion: v1` and
  `kind: Config`. The client certificate stays. A later run adds the router CA
  again.
- Each run adds about 3 KiB (RSA-2048). A reader that limits the file to 64 KiB
  fails at about the 19th run, for example when an operator stays unstable over
  many applies.
- So identify the file by its client certificate, never by its bytes.
- `WriteToFile` truncates before it writes, so a kill leaves any prefix. Keep
  an own copy, taken by one rename from a file that is whole and names the same
  identity, and read only that copy. A check of the shape must also prove that
  the file is all there: one once accepted a cut inside the client key.

Lessons: copy a fake of a tool's output from the tool's source or a real run,
never from what the reader expects. A reader of a file that another process
rewrites needs a copy that this process never writes.
