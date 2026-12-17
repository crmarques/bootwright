# The installer's kubeconfig changes under the identity check

`openshift-install agent create image` writes the ISO, `auth/kubeconfig` and
`auth/kubeadmin-password` beside its asset state `.openshift_install_state.json`.
It writes no `metadata.json`, and the cluster id in `ClusterVersion` is generated
later on the rendezvous host, so no local file can predict it. An install block
that read `clusterID` from `metadata.json` recorded an empty identity, and in-tree
fakes that supplied the file hid it. The identity is a domain-separated digest of
the kubeconfig's administrator client certificate
([OPENSHIFT-30](../../specs/base/openshift.md#an-install-with-an-unknown-outcome),
[`containercluster_install_inspect.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/modules/containercluster_install_inspect.py)).

The file does not stay as the image build wrote it.

- Each `agent wait-for install-complete` prepends the `default-ingress-cert` router
  CA to every cluster's `certificate-authority-data` and rewrites the file with
  `clientcmd.WriteToFile`, which also adds `apiVersion: v1` and `kind: Config`. The
  client certificate is unchanged, and vendored client-go omits empty
  `preferences`. A later run prepends the router CA again. So the identity hashes the
  client certificate alone, and the shape check admits the two typed lines.
- The growth is bounded. The reader reads at most 64 KiB (`MAX_KUBECONFIG`), and
  each run adds the base64 of the router bundle (about 3 KiB with RSA-2048
  certificates). In a reproduction the file passed 64 KiB at the 19th rewrite, so a
  cluster whose operator stays unstable across repeated applies can reach it. A
  claim that a value survives a rewrite must hold against every bound the reader
  applies, not only against the shape.
- `WriteToFile` truncates before it writes, so a kill leaves any prefix. The install
  block therefore keeps its own copy beside the installer's file, taken in one rename
  from a file that is whole, within the bound and names the identity the copy
  already names, and every read uses that copy. A shape check must also prove the
  file is all there: an old check accepted a prefix cut inside the client key.

Lessons: a fake of a native tool's output must be copied from the tool's source or
an observed run, never from what the consumer expects to read; a copy taken
downstream of a hazard protects its consumers, not the reads that happen before it
exists; and a reader of a file another process rewrites in place must read a copy
that process never writes.
