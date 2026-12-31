# The agent ISO does not boot or join on a KubeVirt machine

- **Rules:** KUBEVIRT-10, KUBEVIRT-12, KUBEVIRT-13, KUBEVIRT-15, KUBEVIRT-16,
  KUBEVIRT-18, KUBEVIRT-19, OPENSHIFT-70, PROVIDERS-45, PROVIDERS-47, PROVIDERS-68
- **Source:** "seen" was seen on real clusters with OpenShift Virtualization, the `406`
  on 4.22. "Lab" was seen with the versions of OpenShift Virtualization 4.22: KubeVirt
  1.8.4 and CDI 1.65.0 on Kubernetes 1.35 with two nodes, disks on Ceph with the driver
  of Data Foundation, the router image of OpenShift 4.22. No OpenShift was there. The
  rest was read in the sources and documents of KubeVirt and CDI.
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
- The request for a token needs `Content-Type: application/json`. `oc create --raw` sends
  none, and CDI answers `415`. `oc create -f - -o json` works (lab).
- Never delete the volume of a medium, or its machine, in the foreground (`oc delete
  --cascade=foreground`) while an upload is not complete. The pod `cdi-upload-prime-...`
  then waits for its volume `...-scratch`, this waits for the pod, and nothing ever goes
  (lab). To end it, take the finalizer `foregroundDeletion` out of the pod.
- A storage pool without room gives no error: each write waits. The upload is silent and
  gives up after 20 minutes, "did not answer in time". Other machines on this pool hang
  meanwhile and go on when it has room again (lab).
- When the certificate of the router changed during an upload, the connection broke, the
  next tries met an authority that did not fit yet, and a later try sent the whole file
  again. The volume was right, byte for byte (lab).
- A running machine keeps its CD-ROM until its next stop. A restart from inside does not
  change that. It can move to another node with the CD-ROM in (lab).
- The instance as owner of the volume: when the instance ended, the host cluster deleted
  the volume (lab).
- **The volume does not go away after an install that turned the machine off.** The
  instance stays as `Succeeded` until the next start, and its pod holds all volumes
  (`pvc-protection`). Delete the instance first (lab).
- A deleted `DataVolume` goes at once, its claim only when no pod holds it. So look at the
  claim before you say that a volume is gone (lab).
- The firmware can need minutes until a guest shows something: it reads a CD-ROM in small
  pieces (lab).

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
  1.6 and of `main`: `syncRunStrategy` in `pkg/virt-controller/watch/vm/vm.go`. The change
  works while the machine runs. The machine then has the condition `RestartRequired`,
  because its CD-ROM is out of the definition. That does no harm (lab).
- `start` answers `409` for `Always`, because the machine starts by itself. `stop`
  changes `Always` to `Halted`. A second `stop` then answers `409`, unless its grace
  period is shorter.
- With `Always`, it took 9 seconds from the end of a guest to its next instance. A machine
  without a running instance is not off then. A `stop` in this time also gives `Halted`,
  and no new instance comes (lab).
- Without `terminationGracePeriodSeconds`, a guest is killed 30 seconds after a stop, also
  one that ends in order (lab). A node of a cluster needs longer.
- A process can miss its end: it got signal 15 while the firmware read the CD-ROM, and
  hung. It is seen as `Failed to terminate process ... with SIGTERM: Device or resource
  busy` in the log of the pod. Its node kills it only after
  `terminationGracePeriodSeconds` and 30 more seconds, also after a stop with
  `gracePeriod: 0`. Once in about 20 stops at this moment (lab). By hand, not tried: `oc
  delete pod virt-launcher-<machine>-... --grace-period=5`.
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
- KubeMacPool can report a declared MAC as outside of its range. That is only a note. It
  also let a second machine have the MAC of another one (lab).

## The cluster of guests

- One slow control plane machine holds etcd at two members, and the bootstrap runs into
  its limit (seen).
- With `required` spread, three control plane machines need three hosts, also while one
  is drained. Do not drain hosts during the install.
- With as many hosts as machines and `required`, a drain never ends: the machine that
  shall move waits in `Pending`, "didn't match pod anti-affinity rules" (lab). With
  `preferred` the drain ends, and two machines then stay on one host (lab).
- During a drain three machines moved in 81 seconds. Their network was gone for 0 to 10
  seconds, on a busy host (lab).
- Several clusters of guests can install at the same time. An order between them once
  made a deadlock (seen).
- Ceph OSDs in KubeVirt guests are not supported.

## A host fails

- After 50 seconds the node is `NotReady`, after 5 more minutes its pods are
  `Terminating`. The machine still counts as `Running`, and **no other node starts it**:
  nobody knows whether the old one still writes to the disk (lab, watched for 9 minutes).
- When the node came back after 2 minutes, the machine started again 1 minute later, on
  the other node. After a node that ended in order and came back, it took about 3 minutes,
  and the guest had ended in order too (lab).
- When it does not come back, the cluster must hear that the node is off: with the taint
  `node.kubernetes.io/out-of-service=nodeshutdown:NoExecute`, set by a person or by a
  fencing operator. Then the pod and the attachment of the volume go away, and the machine
  starts on another node (lab).
- All hosts off at once: each machine with `Always` started again by itself, some minutes
  after the API was back (lab).
