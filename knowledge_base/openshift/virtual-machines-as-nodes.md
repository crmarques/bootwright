# The agent ISO does not boot or join on a KubeVirt machine

- **Rules:** KUBEVIRT-10, KUBEVIRT-12, KUBEVIRT-13, KUBEVIRT-15, KUBEVIRT-16,
  KUBEVIRT-19, OPENSHIFT-70, PROVIDERS-68
- **Source:** "seen" was seen on real clusters with OpenShift Virtualization, the `406`
  on 4.22. The rest was read in the sources and documents of KubeVirt and CDI.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/kubevirt_api.py`,
  `.../module_utils/kubevirt_machine.py`

## Disks

- **Use `spec.storage`, not `spec.pvc`.** `spec.pvc` gave the mode `Filesystem` on a
  block class. Writes crawled, and the installer said
  `Writing image to disk did not sufficiently progress in the last 30m0s` (seen). A
  corrected template does not repair a disk that exists.
- A class with `WaitForFirstConsumer` needs the annotation
  `cdi.kubevirt.io/storage.bind.immediate.requested: "true"`.
- `No DataVolume is associated with the existing PVC`: an old claim outlived its volume.
  Wait until the claim is really gone (seen). `pvc-protection` holds it until its pod
  ends.
- Block volumes do not attach (`Both [name and namespace] must be specified`): the
  storage class lacks `controller-publish-secret-name` and `-namespace`. A class cannot
  be changed. Delete it and make it again (seen).
- `CDINoDefaultStorageClass`: the host cluster has no default class (seen).

## The medium

- One volume per machine. One shared volume made the machines race for it (seen).
- Upload: volume with `source.upload`, wait for `UploadReady`, then ask for an
  `UploadTokenRequest` for the claim and send the file with this token to
  `/v1beta1/upload-async` of `CDIConfig.status.uploadProxyURL` (from the sources of
  `virtctl` and CDI). An older one answers 404 there and knows only `/v1beta1/upload`. The
  authority is in `openshift-config-managed/default-ingress-cert`.
- By hand: `virtctl image-upload dv <name> --no-create --uploadproxy-url <url>`, with the
  authority in `SSL_CERT_FILE`, never `--insecure`. Bootwright does not run it, because
  the host cluster offers this program and could offer any other (KUBEVIRT-12).
- Root disk with `bootOrder: 1`, CD-ROM with 2: an empty disk falls through to the
  CD-ROM, and an installed one starts itself (seen). When one disk has an order, disks
  without one are not tried.
- A running machine keeps its CD-ROM until its next stop. A restart from inside does not
  change that.

## The definition

- `Accept: application/json` alone gives `406` at `start` and `stop`. Send
  `application/json, */*`. A stop can answer `503` for a while: try again (seen).
- `32768Mi` comes back as `32Gi` and looks like a difference (seen). Write the short
  form.
- EFI starts with `secureBoot: true`, unless you turn it off. The agent image with
  Secure Boot was never tried here.
- With `runStrategy: Manual`, a machine stays off after its node failed. Any other value
  during the install could start it again by itself.
- With `RerunOnFailure`, a guest that ended in order (`Succeeded`) stays off. That
  happens at a planned stop of its node when the machine cannot move. With `Always` it
  starts again, and HyperShift uses this for its nodes. KubeVirt accepts the change from
  `Manual` while the machine runs, without a restart. Read in the sources of KubeVirt
  1.6 and of `main`, never tried here: `syncRunStrategy` in
  `pkg/virt-controller/watch/vm/vm.go`.
- `start` answers `409` for `Always`, because the machine starts by itself. `stop`
  changes `Always` to `Halted`. A second `stop` then answers `409`, unless its grace
  period is shorter.
- No CPU model: then the default of the host cluster counts. With unlike hosts, set a
  common model there. Nobody looked at live migration between unlike hosts.

## Network

- `masquerade` hides every guest behind one address. It cannot carry node addresses,
  virtual IPs or the first member of the install.
- A guest also holds virtual IPs. A `cnv-bridge` with `macspoofchk: true` compares only the
  sending MAC ([source](https://github.com/containernetworking/plugins/blob/main/pkg/link/spoofcheck.go)),
  so it blocks only a virtual IP that has a MAC of its own. A `Localnet` network with
  `ipam.mode: Disabled` checks only the MAC, too ([secondary
  networks](secondary-networks.md)).
- KubeMacPool can report a declared MAC as outside of its range. That is only a note.

## The cluster of guests

- One slow control plane machine holds etcd at two members, and the bootstrap runs into
  its limit (seen).
- With `required` spread, three control plane machines need three hosts, also while one
  is drained. Do not drain hosts during the install.
- Several clusters of guests can install at the same time. An order between them once
  made a deadlock (seen).
- Ceph OSDs in KubeVirt guests are not supported.
