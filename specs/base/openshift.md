# OpenShift clusters

- **Area:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Owns:** `OpenShiftCluster` agent-based installation, readiness, worker membership
  and removal
- **Related:** [machines](machines.md), [networks](networks.md),
  [versions](../gitops/versions.md), [engine](../gitops/engine.md)

## Model

Each node assigns a role to a [Machine](machines.md) with `spec.os.clusterInstalled`.
Install `spec.release.version` unless `--release-rebuild direct` selects
the version in the release folder at the [pinned commit](../gitops/versions.md).

| Step | What it does |
| --- | --- |
| `media` | Writes the installer inputs, builds the agent image, keeps the produced values, publishes the image privately. |
| `checks` | Proves that the DNS names and the virtual IPs are ready for this cluster. |
| `install` | Presents the image to each node, boots the nodes, waits for completion, ejects the media. |
| `placement` | Puts the declared node labels and taints on the nodes, once. |
| `join` | Adds one declared worker to a running cluster. |
| `leave` | Drains and deletes the node of a worker Machine that `destroy` removes. |

Complete the first four steps in order and any [release replay](../gitops/versions.md) before add-ons.

The [full cluster declaration](../../examples/cloud-platform/input-files/clusters/ocp-east/cluster.yaml)
also sets security, kubelet and registry options.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: OpenShiftCluster
metadata:
  name: ocp-east

  labels:
    role: workload
    location: east

spec:
  release:
    version: "4.22.22"
    channel: stable-4.22

  install:
    endpoints:
      api:
        address: 192.0.2.74

      ingress:
        address: 192.0.2.75

    agent:
      redfishVirtualMedia:
        artifactServer:
          serverRef: artifact-server
          endpointRef: ip-https

    pullSecretRef: openshift-pull-secret

    nodeSSH:
      keyPairRef: ocp-east-cluster-admin-ssh-key

  networking:
    machineNetworkRefs:
      - machine-east

    clusterNetwork:
      - cidr: 198.18.0.0/17
        hostPrefix: 23

    serviceNetwork:
      - 198.19.0.0/20

  nodes:
    - name: master-1
      role: controlPlane
      machineRef: ocp-east-01

    - name: master-2
      role: controlPlane
      machineRef: ocp-east-02

    - name: master-3
      role: controlPlane
      machineRef: ocp-east-03
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Installer inputs | `install-config.yaml`, `agent-config.yaml` and install-time manifests in the installer's `openshift/` folder. |
| Disk encryption input | `openshift-install agent create cluster-manifests`, then `spec.diskEncryption` (`enableOn`, `mode: tpmv2`) in `agent-cluster-install.yaml`. |
| Build the boot image | `openshift-install agent create image` (`openshift-install-fips` for a FIPS cluster). It creates the installer's work folder. |
| Wait for the install | `openshift-install agent wait-for bootstrap-complete`, then `agent wait-for install-complete`, in the installer's work folder. They report a failed host validation or a failed install. |
| Present the image | The provider's media path: Redfish virtual media, a file of the libvirt media pool inserted with `virsh change-media`, `virtctl image-upload`, a vSphere datastore upload ([providers](providers.md)). |
| Release facts | `oc adm release info`. |
| Completion and identity | `ClusterVersion` (`Available`, `status.history`, `spec.clusterID`) and `Node`, read with the administrator kubeconfig. |
| Node labels and taints | A patch of the `Node` objects through the Kubernetes API. |
| Add a worker | `oc adm node-image create`, `oc adm node-image monitor`, `oc adm certificate approve`. |
| A worker leaves | `oc adm drain`, then `oc delete node`; the offline path deletes the node without a drain. |
| The vSphere platform of a cluster | `platform.vsphere` of `install-config.yaml`: `apiVIPs`, `ingressVIPs`, `vcenters` and `failureDomains`. The installer writes the cloud provider configuration from it. |
| The vCenter login of a cluster | The `vsphere-creds` Secret in `kube-system`, which the installer writes from `platform.vsphere.vcenters`. |
| Time, kubelet, proxy, mirrors, trust | A chrony `MachineConfig`, a `KubeletConfig`, and the `proxy`, `imageDigestSources` and `additionalTrustBundle` fields of `install-config.yaml`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| The cluster | Verify the context mark from the install-time manifest and the recorded cluster ID of `ClusterVersion` with the administrator kubeconfig from the keyring. | Each node is proven absent or has a [fresh root disk](machines.md), or a completed removal of this cluster accounts for every node and each retained node is still off and unchanged. |
| A published boot image | The path that Bootwright recorded when it published the image. | The path holds no file. |
| A `Node` object | None of its own. It is content of an owned cluster. | The cluster does not list it. |
| The system on a node | Part of the cluster. The disk belongs to its Machine ([machines](machines.md)). | As for the cluster. |

Power state or a silent API alone never establishes absence. An existing
cluster or a conflicting claim blocks creation. Recovery also requires
the [state checks](../lifecycle/state.md) for former writers.

## Rules

### Input

- **OPENSHIFT-1** Bootwright MUST install an `OpenShiftCluster` only with the
  agent-based installer of its install version.
- **OPENSHIFT-50** Bootwright MUST reject a standard `stable`, `fast`,
  `candidate` or `eus` channel that targets an earlier minor release than
  the selected version. Apply this check to installation, rendered targets
  and replay hops. A matching or later channel still needs [release
  verification](../gitops/versions.md). Custom channels require the same
  vendor review.
- **OPENSHIFT-2** If the cluster has a number of `controlPlane` nodes other
  than 1, 3, 4 or 5, `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-3** If a cluster with one `controlPlane` node declares a
  `worker` or `infra` node, `validate` MUST refuse the cluster
  (`openshift.invalid`).
- **OPENSHIFT-4** `validate` MUST require every node to reference a
  `clusterInstalled` Machine and every such Machine to belong to exactly one
  cluster (`openshift.invalid`). Node names and Machine references must be
  unique in the cluster. A change to either identity requires explicit
  retirement and replacement.
- **OPENSHIFT-5** If an endpoint source does not fit the platform, as the
  table below lists, `validate` MUST refuse the cluster (`openshift.invalid`).

| Platform | Nodes | Endpoint sources accepted |
| --- | --- | --- |
| `baremetal`, `vsphere` | more than one | `installer` only, and `apiInternal` has the address of `api`. |
| `none` | more than one | `external` or `loadBalancer`. |
| `none` | one | `node` or `external`. |

- **OPENSHIFT-6** If a virtual IP of the `installer` source is outside every
  machine network of the cluster, or `api` and `ingress` share an address,
  `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-47** Each endpoint MUST have a single address source.
  `installer` and `external` require a literal address. `node` uses the
  only node's address and `loadBalancer` resolves the referenced named
  address. For those two sources refuse a literal override. An omitted
  `apiInternal` inherits the complete `api` endpoint. Its DNS name remains
  `api-int`. Validate all resolved addresses before boot. If a formerly
  unique load balancer address becomes ambiguous, require an explicit
  selection and refuse silent retargeting (`openshift.invalid`). The
  resolved address, not the authored field, goes into the DNS records, the
  [pre-boot checks](#before-the-first-boot) and the installer inputs.
- **OPENSHIFT-48** For each required spread rule Bootwright MUST prove that
  the nodes of that role fit on distinct hosts or at distinct declared
  sites, as requested. Enforce and verify actual placement before allowing
  install or join. For physical hosts use hardware identities and verified
  site assignments. For guests use native scheduling constraints and the
  underlying host identities and sites. Block when unsupported, unverifiable
  or unsatisfied (`providers.host-not-ready`). A preferred rule permits
  co-location and reports the resulting placement.
- **OPENSHIFT-7** If the machine networks, the cluster network, the service
  network and the endpoint addresses are not of one address family,
  `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-8** Where `spec.security.diskEncryption` is declared, Bootwright
  MUST refuse a node whose Machine has no TPM 2.0 that keeps its state, before
  any change (`openshift.invalid`).
- **OPENSHIFT-63** The agent installer builds the node's `br-ex` bridge on the
  interface that holds its default route, and OVN-Kubernetes owns the Open
  vSwitch of the node. `validate` MUST therefore refuse a node whose
  [MachineNetworkConfig](machines.md) declares an `ovs-bridge`, `ovs-interface`
  or `ovs-port` interface, an interface named `br-int` or `br-ex`, or a bridge
  that carries the interface of the install address or has it as a port
  (`openshift.node-network-unsupported`). A bridge on another interface is
  allowed. `validate` MUST also refuse a node whose install address is not on
  the interface that holds the default route of its address family, or that has
  default routes of that family on several interfaces
  (`openshift.node-network-unsupported`). It MUST refuse a node whose
  interface of the install address has an MTU smaller than
  `spec.networking.ovnKubernetesConfig.mtu` plus 100 bytes of encapsulation
  (`openshift.ovn-mtu-exceeded`). An interface without an `mtu` takes its VLAN
  base's, else 1500.

An overlap of the cluster or service network with a declared Network is
refused as [networks](networks.md) states. The platform defaults from the
nodes and endpoints: `none` for one node, or when the endpoints use
`external` or `loadBalancer`; `vsphere` when every node is a vSphere machine;
and `baremetal` otherwise. `validate` and the installer inputs apply this
default alike: a cluster of `none` platform gets `platform: none` and no
virtual IP in `install-config.yaml`, and Bootwright probes no address.

- **OPENSHIFT-60** For a cluster whose effective platform is `vsphere`,
  declared or defaulted from its nodes, Bootwright MUST write
  `platform.vsphere` into `install-config.yaml` and no other platform. It
  holds the `installer` virtual IPs as `apiVIPs` and `ingressVIPs`, one
  `vcenters` entry with the server, the port and the datacenter of the nodes'
  vCenter, and one failure domain. That domain takes the installer's own
  names for a single domain: `generated-failure-domain`, region
  `generated-region` and zone `generated-zone`. Its topology names the
  placement's datacenter (its inventory path without the leading `/`),
  compute cluster, datastore, resource pool and folder, and as its only
  network the portgroup that carries the install network untagged. The
  machine API and the vSphere storage driver of the cluster then use the
  declared placement. Bootwright
  makes no vCenter object for the platform. `validate` MUST refuse a
  vSphere cluster whose nodes use more than one placement, or whose install
  addresses are not on one portgroup that carries the install network
  untagged (`openshift.platform-unsupported`). Several failure domains need
  region and zone tags in vCenter that Bootwright does not prove, and a
  tagged install network cannot reach a machine that the cluster creates.

### Install inputs and secrets

- **OPENSHIFT-9** Bootwright MUST derive the installer inputs only from the
  pinned `blueprint` commit, the install version and the versions of the
  Secrets that the cluster names.
- **OPENSHIFT-10** If the installer for the cluster reports another version
  than the install version, Bootwright MUST refuse before any change
  (`openshift.installer-version-mismatch`).
- **OPENSHIFT-11** Where `spec.security.fips.enabled` is `true`, Bootwright
  MUST set FIPS mode in the installer inputs.
- **OPENSHIFT-58** If `spec.security.fips.enabled` is `true` and the Secret
  of `spec.install.nodeSSH.keyPairRef` generates an `ed25519` key, or leaves
  the key type to its `ed25519` default, `validate` MUST refuse the cluster
  (`openshift.fips-key-incompatible`). The installer refuses `ssh-ed25519`
  in FIPS mode; use `rsa` or `ecdsaP256`.
- **OPENSHIFT-12** Bootwright MUST give the pull secret, the SSH key, the
  trust bundles, the registry logins and the vCenter login to the installer
  only in its input files, as [SECRETS-3](../trust/secrets.md) states.
- **OPENSHIFT-13** Bootwright MUST resolve `spec.install.registries.sources`
  through Registry objects. Render ordered mirrors and their source policy
  into the installer's `imageDigestSources`. A source without mirrors is a
  direct route and adds no entry ([SERVICES-69](services.md)); a cluster whose
  sources are all direct gets no `imageDigestSources` and no image mirror set.
  Scope credentials and CA bundles to their declared endpoints. Keep the
  release pull secret separate.
- **OPENSHIFT-56** The pinned installer MUST decide whether Bootwright
  writes the `sourcePolicy` field of `imageDigestSources`. When a route
  needs `NeverContactSource`, ask that installer offline whether it lists
  the field, and keep the answer in memory for the digest of its artifact.
  If the installer cannot answer, or answers in a form that cannot be read,
  refuse before any change. If it does not list the field, refuse the
  cluster before any change (`openshift.source-policy-unsupported`). A
  cluster whose routes all allow the origin needs no such answer and gets no
  `sourcePolicy` field. No release version decides this.
- **OPENSHIFT-57** Where `spec.install.ntp` selects time servers, Bootwright
  MUST pass them to the installer as additional sources and MUST write one
  chrony `MachineConfig` (`99-master-bootwright-chrony`, and
  `99-worker-bootwright-chrony` when the cluster has a `worker` or `infra`
  node) into the install-time manifests. Its `/etc/chrony.conf` names only
  the selected servers, so no node keeps the public pool.
- **OPENSHIFT-59** If `spec.install.registries.sources` routes the release
  repository `quay.io/openshift-release-dev/ocp-release` itself, a route
  MUST also cover the component repository
  `quay.io/openshift-release-dev/ocp-v4.0-art-dev`, or one route MUST cover
  both through their common prefix; otherwise `validate` MUST refuse the
  cluster (`openshift.release-components-unmapped`). Validation uses this
  documented pair because the release metadata needs the network.
- **OPENSHIFT-64** Where `spec.install.egressProfileRef` selects an external
  Proxy with `credentialsRef`, Bootwright MUST write its username and
  password, percent-encoded, into the `proxy` URLs of `install-config.yaml`
  and into the proxy variables of the image build. The values come from the
  `usernamePassword` Secret when the build runs. Bootwright MUST keep them out
  of every frozen request, event, log and Git content, and MUST wait for a
  Secret that lacks either part. The `proxy.noProxy` list holds the profile's
  entries (`*.example.test` as `.example.test`), then
  `.<cluster>.<base domain>`, then each CIDR of the machine networks. A lone
  `*` stays alone. The cluster network operator adds the cluster and service
  networks, `api-int`, `.svc` and `.cluster.local` itself, so Bootwright adds
  none of them. A proxy whose TLS is `unverified` stays refused.
- **OPENSHIFT-65** For a `vsphere` cluster, Bootwright MUST write the
  username and password of the `spec.access.vCenterCredentials` Secret of
  the nodes' vCenter into `platform.vsphere.vcenters` of
  `install-config.yaml`. The values come from that `usernamePassword` Secret
  when the build runs, as files lent to that build only. Bootwright MUST
  keep them out of every frozen request, event, log and Git content, and
  MUST wait for a Secret that lacks either part. The frozen request names
  only the Secret. Bootwright MUST add the vCenter's `trustBundleRef`, when
  it declares one, to the additional trust bundles of the cluster. The
  provider's own vCenter login never goes to a cluster. The boot image and
  the installer's work folder then hold the login, so the image is private
  content (OPENSHIFT-14, OPENSHIFT-15) and the work folder is kept only in
  the keyring and in a private temporary folder (OPENSHIFT-17,
  OPENSHIFT-18). The image staged on the vCenter datastore holds the login
  until the install ends, as it holds the pull secret, so anyone who can
  browse that datastore can read it until then.
- **OPENSHIFT-14** Bootwright MUST protect every install or `join` image
  as private content. For the install of a node with a
  [BMC](machines.md#trust-of-the-bmc), Bootwright MUST require verified HTTPS
  and a random, private path on the selected artifact server, and MUST prove
  media trust before publication. For the install of a guest, it MUST use
  only the authenticated private media path of its [provider](providers.md).
  A `join` image of a physical node goes to no artifact server and no
  provider media path: Bootwright keeps it as OPENSHIFT-52 states, for
  delivery through a trusted console.
- **OPENSHIFT-15** When the `install` step ends, or when the cluster is
  removed, Bootwright MUST delete the published boot image. When the `join`
  step ends, Bootwright MUST delete the staged image of OPENSHIFT-52.
  The install step ends when it completes or when the installer reports a
  failed install (OPENSHIFT-28). Bootwright ejects the image from each node
  before it deletes the image. An `unknown` install keeps its image for the
  resume of OPENSHIFT-30 and OPENSHIFT-31.

The boot image holds the pull secret and the SSH public key, so it is private
on every provider. [SECRETS-1](../trust/secrets.md) covers the rest.

### Identity and produced values

- **OPENSHIFT-16** Bootwright MUST store the administrator kubeconfig and the
  `kubeadmin` password in the keyring, as produced values of the cluster,
  before the first node boots. It MUST accept only a kubeconfig with one
  cluster whose server is the declared API URL and whose authority is
  embedded, one user with an embedded token or client certificate and one
  context naming both. `apiVersion: v1` and `kind: Config` MAY be absent
  together, because the Agent installer writes them only once it waits for
  the installation; one without the other, or any other value, refuses.
- **OPENSHIFT-17** Bootwright MUST store the installer's work folder (its
  state file and its `auth` folder) in the keyring, as the produced value
  `installer-state` of the cluster, before the first node can boot.
  Preserve later checkpoints before advancing the installation.
- **OPENSHIFT-18** When a step needs the installer's work folder, Bootwright
  MUST restore it into a private temporary folder and MUST remove that folder
  when the step ends.
- **OPENSHIFT-19** Bootwright MUST use the administrator kubeconfig from the
  keyring as its identity on the cluster.
- **OPENSHIFT-20** When a cluster answers with another cluster id than the
  recorded one, or its owner mark does not hold, Bootwright MUST report the
  cluster as `foreign` (`safety.foreign`).
- **OPENSHIFT-21** Once a node may have booted the image of an install,
  Bootwright MUST NOT build that image or its installer inputs again for that
  install.

Waiting for an install and resuming one need the work folder. A new image
would carry a new identity, so the first image's nodes could not be reached.

### Before the first boot

- **OPENSHIFT-22** If `api`, `api-int` and one name under `*.apps` of the
  cluster do not resolve only to the declared addresses, Bootwright MUST block
  the cluster before its first node boots (`openshift.dns-not-ready`).
- **OPENSHIFT-23** If a host answers on a virtual IP of the `installer`
  source, Bootwright MUST block the cluster before its first node boots
  (`safety.foreign`). Bootwright MUST NOT probe an address of another source,
  and MUST skip the DNS check of a name that has no address.

The names are `<name>.<cluster>.<clusters domain>` of
[environment](../api/environment.md), for example
`api.ocp-east.clusters.example.test`.

### The install

- **OPENSHIFT-24** Bootwright MUST boot the nodes of one cluster in parallel.
- **OPENSHIFT-62** Bootwright MUST derive the time limits of an install from
  the declared nodes. Nodes boot in rounds of the boot width that the run is
  lent, which concurrent operations can reduce. The reviewed installation
  pins a width of 4. The boot budget is the number of rounds, which is the
  node count over the width rounded up, times the longest boot
  allowance of the [provider](providers.md) arms of the nodes, plus one
  allowance for the readiness waits. A physical server needs more per round
  than a guest. The limit of the whole step is the sum of the three phase
  budgets, one margin per round for the controller calls of each node, and a
  fixed margin. No version of the installer or of OpenShift changes a limit.
  A reduced boot width adds rounds to the budget and the limit of that run,
  and never changes the reviewed installation.
- **OPENSHIFT-25** Bootwright MUST keep the image presented to each node
  until the install is complete.
- **OPENSHIFT-26** When the install is complete, Bootwright MUST eject the
  media and set each node to boot from its disk.
- **OPENSHIFT-27** Bootwright MUST record the `install` step `done` only when
  `ClusterVersion` is `Available`, its newest history entry is `Completed` at
  the install version, and every declared node is `Ready`.
- **OPENSHIFT-28** If the installer reports a failed host validation or a
  failed install, Bootwright MUST record the `install` step `failed` with the
  installer's message and the node that it names (`apply.step-failed`).
- **OPENSHIFT-29** When Bootwright observes an install whose record is
  `done`, it MUST answer `present` when the ownership proof holds and
  `ClusterVersion` is `Available`, whatever version the cluster runs.

After a failure, the operator fixes what the message names. When a node
already booted the image, the way out is
`destroy --kind OpenShiftCluster --name <cluster>`, then `apply`.

Two nodes that share a BMC or a media slot wait for each other
([plan](../lifecycle/plan.md)). The install writes the disk of each node: a
`data-loss` effect. On a physical node it is the disk that the Machine names
by serial number or WWN, after the check of [SAFETY-6](../lifecycle/safety.md).
For a VM allocated by this plan, [creation approval](../lifecycle/safety.md#identities-first-learned-during-execution)
binds the pending disk identity to the approved creation request.

### An install with an unknown outcome

- **OPENSHIFT-30** When an `install` step is `unknown` and the cluster
  answers with the recorded identity, Bootwright MUST wait again for
  completion with the installer and MUST NOT boot a node that runs.
  Bootwright MUST recognize the installer's kubeconfig by its client
  certificate, client key and API server, not by its bytes: each
  `agent wait-for` rewrites the file and its trust bundle and keeps the
  client.
- **OPENSHIFT-31** When an `install` step is `unknown`, no endpoint answers,
  and every node that runs shows only this install's image, Bootwright MUST
  boot each declared node that is off from that same image before it waits
  again for completion.
- **OPENSHIFT-32** When an `install` step is `unknown`, and Bootwright proves
  that no node ever booted the image and that no media is presented,
  Bootwright MUST treat the install as `absent`.
- **OPENSHIFT-33** In every other case of an `unknown` install, Bootwright
  MUST block only that cluster with a diagnostic that names two ways out:
  repair the access and apply again, or
  `destroy --kind OpenShiftCluster --name <cluster>` and then `apply`
  (`safety.unknown-state`).
- **OPENSHIFT-67** When an `install` step is `unknown` and its attempt saved
  no kubeconfig and no boot intent, no node received the image, because the
  boot intent is saved before any node can. The observation computes no
  install inputs: it reports the approved pin that the record holds, and the
  restart's action computes the inputs again and refuses when they differ
  from that pin. The work folder must agree. A receipt that names other
  install inputs than the approved ones MUST block the cluster
  (`safety.identity-mismatch`). A receipt that is present but cannot be read
  whole, or the installation's boot mark or an insert record in the work
  folder, means a node may hold the image: Bootwright MUST block the cluster
  (`safety.unknown-state`) and change nothing. With nothing of the attempt
  published, Bootwright MUST answer `partial` with the continuation
  `restart`, which builds the media again under the same approval and boots
  the nodes as a first attempt does, after the new review of their disks.
  With media published, it MUST block the cluster (`safety.unknown-state`),
  say that no node was booted and give
  `destroy --kind OpenShiftCluster --name <cluster>` as its next command,
  which takes the media back.

### After the install

- **OPENSHIFT-34** When the install is complete, Bootwright MUST put the
  declared `labels` and `taints` on each node, once.
- **OPENSHIFT-35** Bootwright MUST give each `infra` node the label
  `node-role.kubernetes.io/infra`, and MUST NOT add a taint for that role.
  The install places it with the declared labels. A value that the node
  entry declares for that key stays as declared.
- **OPENSHIFT-36** If a node already has another value for a declared label
  or taint key, Bootwright MUST NOT overwrite it and MUST block the
  `placement` step (`safety.foreign`).
- **OPENSHIFT-37** After the install, Bootwright MUST NOT change the
  cluster's settings through its API, except in the steps of this file, the
  transitions in a verified [ReleasePath](../gitops/versions.md) during
  replay, add-on runs and [hand-off](../gitops/engine.md).

- **OPENSHIFT-61** When Bootwright verifies an installed cluster, it MUST
  record the access facts of [state](../lifecycle/state.md#access-facts) for
  the `api`, `apiInternal` and `console` URLs, which the declared cluster
  name and cluster domain fix at the native names (`https://api.<zone>:6443`,
  `https://api-int.<zone>:6443`, `https://console-openshift-console.apps.<zone>`),
  for each node of the declaration with its role, and for the `kubeadmin`
  login with the object that holds its `kubeadmin-password`. It MUST NOT
  record the password.

After installation the cluster operators manage node labels, time sources,
the kubelet and trust. A GitOps owner manages only the content transferred
to it. The corresponding installation fields are `initial`.

- **OPENSHIFT-49** Bootwright MUST resolve vCenter credentials by provider
  and named vCenter. Require exactly one entry per vCenter used by a vSphere
  cluster and reject unrelated entries. Verify the recorded cluster, vCenter
  and vendor Secret identities before an authorized credential change.
  Bootwright alone rotates the existing `kube-system/vsphere-creds` Secret
  via the vendor interface under [rotation](../trust/secrets.md#rotation).
  Verify every consumer and preserve working access through interruption.

### A change after the install

- **OPENSHIFT-38** When a `controlPlane` entry is added to the `spec.nodes` of
  an installed cluster, `apply` MUST block the cluster
  (`apply.immutable-field-changed`).

A change of an `immutable` field blocks the cluster
([objects](../api/objects.md)). The way out is
`destroy --kind OpenShiftCluster --name <cluster>`, then `apply`.
Changing the initial `spec.release.version` or `spec.release.channel` never
upgrades a running cluster. If the input version differs from the Git
target, even a preview requires an explicit [rebuild choice](../gitops/versions.md).
For an installed cluster the choice acknowledges the difference only.

### Multi-disk vSphere guests

Use the recorded root VMDK UUID as the Agent Installer `wwn` hint with
`disk.EnableUUID` enabled. Require a distinct, full NAA identifier for
each backing. Block an ambiguous disk set before generating boot media.
Verify the full WWN in the guest during platform qualification.

### Libvirt guests

- **OPENSHIFT-66** For a node on a libvirt Machine, Bootwright MUST push the
  boot image into the provider's media pool and present it through the
  libvirt media path of [machines](machines.md) (MACHINES-70,
  MACHINES-71), and MUST give the node the root-device hint
  `deviceName: /dev/vda`. A libvirt profile may declare data disks, and
  without the hint the installer chooses the root by its own rule.

A libvirt node is a guest of the controller (MACHINES-72). Its boot
allowance is the libvirt arm of the provider (OPENSHIFT-62). An install on
libvirt guests proves the guest path only, never a bare-metal node.

### Adding a worker

- **OPENSHIFT-39** When a new `worker` or `infra` node of an installed
  cluster has no `Node`, `apply` MUST verify that the Machine is new and
  its disk is fresh before starting a vendor node-image `join`. A missing
  `Node` for a known member alone never proves a fresh Machine. Observe
  any previous join and require verified replacement or removal evidence
  before a new attempt (`safety.unknown-state`). For a physical `join`,
  Bootwright MUST also act as `Review of a physical join` states.
- **OPENSHIFT-40** During `join`, Bootwright MUST approve a certificate
  request only after binding its key and requester to the verified Machine
  and current join attempt. Check the signer, subject, usages and any
  alternative names against the expected role and node addresses.
  A matching node name alone is insufficient.
- **OPENSHIFT-41** Bootwright MUST leave unrelated or unproved certificate
  requests pending and report them (`openshift.request-not-approved`).
- **OPENSHIFT-42** When a `join` step is done, Bootwright MUST put the node's
  declared labels and taints on it, under the rules of the `placement` step.

#### Review of a physical join

- **OPENSHIFT-51** Before it admits a new worker, Bootwright MUST recompute
  the identity of the installed cluster and keep the record of the
  installation and the record of each added member separate. A changed
  control plane, a reused Machine, a missing member or a replacement Node
  MUST block the `join` step.
- **OPENSHIFT-52** For a physical `join`, Bootwright MUST stage the output of
  `oc adm node-image create` on the controller only under
  `/dev/shm/bootwright-join-<attempt>`, keep that directory private, and
  remove it before it approves the serving CSR. The attempt is the SHA-256 of
  the JSON array of the owner ID, the step ID and the original creator
  operation ID. Bootwright MUST NOT generate a second image for a retry of the
  same attempt, and a `join` MUST NOT run the initial cluster installer.

The operator delivers the private image once through a trusted console and
checks the approved Machine and disk before the boot (OPENSHIFT-14).

- **OPENSHIFT-53** Before it approves a client or serving CSR of a `join`,
  Bootwright MUST require one evidence file for that CSR at
  `/etc/bootwright/joins/<owner-id>/<attempt>-<role>.json` that meets
  [Protected evidence files](../lifecycle/safety.md#protected-evidence-files)
  and the field table below. `expires` MUST NOT be later than 15 minutes after
  `checked`. If the file is missing, expired or does not match, Bootwright
  MUST leave the CSR pending and block the `join` step
  (`openshift.join-evidence-invalid`). The file is a root attestation that the
  key and the boot evidence came from the trusted console independently of
  the CSR. Bootwright does not enforce that independence.

| Field | Required value |
| --- | --- |
| `context` | The `<context-id>` of the context that runs the `join`. |
| `attempt` | The attempt of OPENSHIFT-52. |
| `clusterID` | The recorded cluster ID. |
| `machineIdentity` | The recorded identity of the verified Machine. |
| `hostname` | The host name of the node. |
| `imageSHA256` | The SHA-256 of the staged image. |
| `role` | `client` or `serving`, equal to the `<role>` of the file name. |
| `name` | The name of the CSR. |
| `uid` | The UID of the CSR. |
| `requester` | The requester of the CSR. |
| `keySHA256` | The SHA-256 of the DER SubjectPublicKeyInfo of the key, read from the console. |
| `mediaRemoved` | `true`, after the image was ejected and its directory removed. Only in the `serving` file. |
| `checked` | The time of the checks, in RFC 3339. |
| `expires` | The end of the validity, in RFC 3339. |

- **OPENSHIFT-54** Bootwright MUST verify the CSR signature, requester,
  signer, usages, node subject and network names, and MUST update only the
  approval subresource of that CSR, with UID and resource version
  preconditions. After a lost reply, Bootwright MUST read the same CSR again.
- **OPENSHIFT-55** After an approval, Bootwright MUST check the issued leaf
  certificate against the approved key, the node identity, the role, the
  addresses and the validity window. It MUST require a Ready node with the
  expected machine UUID and address before it applies placement, and MUST
  record each verified approval and the resulting node UID.

### A node that leaves

- **OPENSHIFT-43** If the drain of a leave step fails, Bootwright MUST NOT
  delete the node and MUST NOT remove the Machine (`apply.step-failed`).
  A failed drain or lost connection alone cannot authorize the
  [offline path](../lifecycle/destroy.md). It requires proof of identity,
  isolation, permanent loss, native safety checks and approval of data loss.
- **OPENSHIFT-44** If a node entry leaves `spec.nodes` while its Machine stays
  declared, `validate` MUST refuse the cluster (`openshift.invalid`).
  See DEC-98.

Only `destroy` of the Machine removes a node. OPENSHIFT-44 directs the
operator to remove both declarations in one `blueprint` commit and run
`destroy --undeclared --kind Machine --name <m>`. A `controlPlane` Machine
cannot leave alone (`destroy.in-use`).

### Removing a cluster

- **OPENSHIFT-45** When `destroy` removes a cluster, Bootwright MUST power off
  every node Machine, eject its media and delete the published image.
  An install that never recorded a cluster (`unknown` or `failed`) has no
  workload to review: `destroy` then needs no review file of
  [DESTROY-48](../lifecycle/destroy.md#cluster-retirement-review), not even
  an empty one, and no extra flag. The acceptance id and the proof that the
  nodes stopped stay required. It powers
  off the Machines that the install recorded at its boot, ejects their
  media, deletes the image and the installer's work folder, proves them
  absent and records the cluster `removed`. An install whose completion
  Bootwright verified before its cleanup ended is not such an install: run
  `apply` to finish it first (`safety.unknown-state`).
- **OPENSHIFT-46** Bootwright MUST NOT erase the disk of a node when it
  removes a cluster.
- **OPENSHIFT-68** When the attempt of an install that never recorded a
  cluster saved no boot intent, no node received its image (OPENSHIFT-67).
  Its removal MUST then read and change no node Machine: it needs no Linux
  inventory, no BMC, no provider of a node and no secret, and it powers no
  node off or on, ejects nothing and erases nothing. It deletes the published
  image and the installer's work folder at the places that the context and
  the recorded commit fix, only when the work folder's receipt names the
  approved install inputs, or no receipt is there because the attempt
  stopped before it wrote one (`safety.identity-mismatch`), and proves them
  absent. The approved inputs are the pin that the record holds: the removal
  computes none. A receipt that is present but cannot be read whole refuses
  (`safety.unknown-state`). A boot mark or an insert record in the work
  folder, which the installation writes only while it boots its nodes, means
  that a node may hold the image although no boot intent names it: the
  removal MUST then refuse before it deletes anything
  (`safety.unknown-state`), and name the way out: power off the node Machines
  and eject their virtual media, then review
  `forget --name OpenShiftCluster/<cluster> --dry-run`. A deletion or an
  eject whose play does not prove its result refuses with
  `safety.unknown-state`. When the attempt saved a boot intent, the removal
  acts on the Machines and root disks that the boot intent recorded, and it
  needs no fresh Linux inventory either ([DESTROY-59](../lifecycle/destroy.md)).

The disk follows the `onRemoval` of its Machine ([machines](machines.md)).
The produced values go with the cluster's record
([secrets](../trust/secrets.md)). The removal changes nothing in Git, so the
next `apply` installs the cluster again and finds the same content.

### Sensitive effects

| Effect | Class |
| --- | --- |
| The install on the disk of a node | `data-loss` |
| A `join` step on the disk of a node | `data-loss` |
| The removal of a cluster | `data-loss` |

[safety](../lifecycle/safety.md) defines the classes.

- **OPENSHIFT-69** Bootwright MUST reserve each effective node FQDN for its
  Machine and reserve cluster endpoints and object gateways for their own
  services. Reject conflicting owners before installation. Multiple addresses
  for one owner and aliases of the same machine are permitted.

## Scenarios

### OPENSHIFT-S69 A conflicting DNS owner

Proves: OPENSHIFT-69.

- Given a node whose explicit FQDN equals another node's derived name
- When the operator validates the blueprint
- Then validation identifies the competing declarations and refuses installation

### OPENSHIFT-S1 The install of a bare-metal cluster

Proves: OPENSHIFT-1, OPENSHIFT-11, OPENSHIFT-16, OPENSHIFT-22, OPENSHIFT-23, OPENSHIFT-27, OPENSHIFT-34.

- Given `ocp-east` with three physical nodes, declared as in the example
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright builds the image with the installer of 4.22.22, in FIPS mode
- And it stores the administrator kubeconfig before the first boot
- And it proves the DNS names and the free virtual IPs before the boot
- And it records the install `done` only when `ClusterVersion` is `Completed` at 4.22.22
- And it then puts the node labels and taints on the nodes

### OPENSHIFT-S2 The controller stops in the middle of an install

Proves: OPENSHIFT-21, OPENSHIFT-30, OPENSHIFT-18.

- Given an install of `hub-east` whose step is `unknown` after a controller restart
- When the operator runs `bootwright apply` again
- Then Bootwright reads the cluster with the stored kubeconfig, and the cluster id matches
- And it restores the installer's work folder from the keyring into a temporary folder
- And it waits for completion again, without a new image and without a boot

### OPENSHIFT-S3 A virtual IP is already in use

Proves: OPENSHIFT-23.

- Given another host answers on `192.0.2.74`
- When the operator runs `bootwright apply`
- Then `ocp-east` is blocked with `safety.foreign` before any node boots
- And `ocp-west` and `ceph-stretch` continue

### OPENSHIFT-S4 A worker joins a running cluster

Proves: OPENSHIFT-39, OPENSHIFT-40, OPENSHIFT-41, OPENSHIFT-42.

- Given a running `hub-east`, and a new node `worker-04` with a declared Machine
- When the operator runs `bootwright apply`
- Then Bootwright adds the node with `oc adm node-image create`
- And it approves only verified requests from that Machine, leaving an
  unrelated request claiming the same node name pending
- And it puts the declared labels on `worker-04`

### OPENSHIFT-S5 A control-plane node is added

Proves: OPENSHIFT-38.

- Given an installed `ocp-west`, and a commit that adds a `controlPlane` entry to `spec.nodes`
- When the operator runs `bootwright apply`
- Then `ocp-west` is blocked with `apply.immutable-field-changed`
- And the other objects continue

### OPENSHIFT-S6 Another cluster answers

Proves: OPENSHIFT-20.

- Given `ocp-east` is recorded, and its API answers with another cluster id
- When the operator runs `bootwright apply`
- Then Bootwright reports `ocp-east` as `foreign` and changes nothing on it

### OPENSHIFT-S7 The removal of a cluster

Proves: OPENSHIFT-45, OPENSHIFT-46.

- Given an installed `hub-west`
- When the operator runs `bootwright destroy --kind OpenShiftCluster --name hub-west` and types the acceptance id
- Then Bootwright removes the add-on runs of `hub-west` first
- And it powers off the six node Machines and ejects their media
- And it erases no disk

### OPENSHIFT-S8 The drain of a leaving worker fails

Proves: OPENSHIFT-43.

- Given a running `hub-east`, and a pod on `worker-03` that blocks its eviction
- When the operator runs `bootwright destroy --kind Machine --name hub-east-worker-03`
- Then the drain of `worker-03` with `oc adm drain` fails
- And Bootwright reports `apply.step-failed` with the drain's message
- And it deletes no node and does not remove the Machine

### OPENSHIFT-S9 Missing member and placement checks

Proves: OPENSHIFT-4, OPENSHIFT-39, OPENSHIFT-48.

- Given three control-plane VMs with required host spread and only two eligible hosts
- When the operator applies the cluster
- Then Bootwright blocks before installing it
- And after correcting capacity, deletion of a previously joined worker's Node alone never authorizes a new join

### OPENSHIFT-S10 One source per endpoint

Proves: OPENSHIFT-6, OPENSHIFT-47.

- Given an API endpoint referencing a load balancer address
- When the operator also supplies an address literal
- Then validation refuses the ambiguous endpoint before installation

### OPENSHIFT-S11 A vCenter credential changes

Proves: OPENSHIFT-49.

- Given a running vSphere cluster with recorded vCenter and Secret identities
- When the credential changes and the Secret UID differs
- Then Bootwright refuses the write and preserves the existing credential

### OPENSHIFT-S12 An outdated update channel

Proves: OPENSHIFT-50.

- Given a cluster at `4.22.22` with channel `stable-4.18`
- When the operator validates the blueprint
- Then Bootwright refuses the earlier minor channel before installation

### OPENSHIFT-S13 A join without valid evidence

Proves: OPENSHIFT-14, OPENSHIFT-52, OPENSHIFT-53.

- Given a running `hub-east` and a new physical worker whose `join` image was staged
- When the client CSR arrives and its evidence file is expired or its `keySHA256` differs from the key of the CSR
- Then Bootwright leaves the CSR pending and blocks the `join` step with `openshift.join-evidence-invalid`
- And it has published the image to no artifact server and generated no second image
- When the evidence file is replaced and the serving CSR arrives while the staged directory still exists
- Then Bootwright approves nothing until it removed the directory

### OPENSHIFT-S14 An isolated mirror and an installer without the source policy

Proves: OPENSHIFT-13, OPENSHIFT-56, SERVICES-62.

- Given a cluster whose image source names `NeverContactSource` and one mirror
- When the pinned installer lists `sourcePolicy` under `installconfig.imageDigestSources`
- Then the install inputs carry `sourcePolicy: NeverContactSource` for that source
- When the pinned installer does not list the field
- Then Bootwright refuses with `openshift.source-policy-unsupported` before any change
- When the pinned installer cannot describe the field at all
- Then Bootwright refuses before any change
- And a cluster whose sources all allow the origin installs without the field

### OPENSHIFT-S15 A single node or a load balancer answers for the endpoints

Proves: OPENSHIFT-5, OPENSHIFT-22, OPENSHIFT-23, OPENSHIFT-47.

- Given a single-node cluster with no `endpoints`, or a cluster whose endpoints name a load balancer address
- When the operator runs `bootwright apply`
- Then the pre-boot DNS check expects the node address, or the load balancer address, for `api`, `api-int` and `apps`
- And no virtual IP is probed, because the installer holds none
- And the install config of a multi-node cluster behind an `external` or `loadBalancer` endpoint says `platform: none` with no virtual IP

### OPENSHIFT-S16 An infra node installed with the cluster

Proves: OPENSHIFT-34, OPENSHIFT-35.

- Given a cluster whose `spec.nodes` holds an `infra` node with no `labels`
- When the install completes
- Then the node carries `node-role.kubernetes.io/infra` with an empty value and no taint

### OPENSHIFT-S17 Nodes use only the selected time servers

Proves: OPENSHIFT-57.

- Given a cluster that selects one `NTPServer` in `spec.install.ntp`
- When the install inputs are built
- Then the manifests hold a chrony `MachineConfig` for each role present, naming only that server
- And a cluster of control-plane nodes only has no worker `MachineConfig`

### OPENSHIFT-S18 A FIPS cluster with an Ed25519 node key

Proves: OPENSHIFT-58.

- Given a cluster with `spec.security.fips.enabled: true` whose `nodeSSH` Secret generates the default key type
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.fips-key-incompatible` and names the field
- And no installer runs

### OPENSHIFT-S19 A mirror of the release repository without its components

Proves: OPENSHIFT-59.

- Given a cluster whose only image source routes `quay.io/openshift-release-dev/ocp-release` to a mirror
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.release-components-unmapped`
- And a source for `quay.io/openshift-release-dev`, or a second source for `ocp-v4.0-art-dev`, passes

### OPENSHIFT-S20 A cluster of vSphere machines

Proves: OPENSHIFT-60, OPENSHIFT-65.

- Given a multi-node cluster whose nodes are all vSphere machines of one placement, whose endpoints use `installer` virtual IPs, and whose `spec.access.vCenterCredentials` names the vCenter login of the cluster
- When the operator runs `bootwright validate`, with or without `platform.vsphere`
- Then validation passes
- When Bootwright builds the install image
- Then `install-config.yaml` holds `platform.vsphere` with both virtual IPs, the vCenter and its datacenter, and one failure domain with the placement's topology and the install portgroup
- And no install config renders the cluster as `baremetal`
- And the frozen request, the events and the logs name the cluster's login Secret and hold neither its user name nor its password

### OPENSHIFT-S27 A vSphere cluster across placements

Proves: OPENSHIFT-60.

- Given a vSphere cluster whose control-plane nodes use two placements, or whose install address is on a tagged network of its portgroup
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.platform-unsupported` and names the node
- And no installer runs

### OPENSHIFT-S21 The removal of an interrupted install

Proves: OPENSHIFT-15, OPENSHIFT-33, OPENSHIFT-45, OPENSHIFT-46.

- Given an install of `hub-west` that stays `unknown` after the controller stopped, with its image published and inserted on two powered nodes
- And the operator has proved that the earlier worker stopped
- When the operator runs `bootwright destroy --kind OpenShiftCluster --name hub-west` and types the acceptance id
- Then Bootwright powers off the two nodes that the install recorded at its boot
- And it ejects this install's media from each node
- And it deletes the published image and the installer's work folder, and proves both absent
- And it records `OpenShiftCluster/hub-west` `removed` and erases no disk
- And the next `apply` installs `hub-west` again

### OPENSHIFT-S29 The removal of an install that never booted a node

Proves: OPENSHIFT-45, OPENSHIFT-46, OPENSHIFT-67, OPENSHIFT-68.

- Given an install of the bare-metal `ocp-east` that published its image and
  failed before it saved the cluster access, so its attempt saved no boot
  intent, and the RAM-only Linux inventory of its three Machines expired
- When the operator runs `bootwright destroy --name
  OpenShiftCluster/ocp-east --dry-run`
- Then the preview plans the removal of `ocp-east` and reads none of its
  Machines: no BMC call, no inventory boot and no disk effect
- When the operator types the acceptance id
- Then Bootwright deletes the published image and the work folder, proves
  both absent, records `OpenShiftCluster/ocp-east` `removed`, and powers no
  node off or on
- And a work folder whose receipt names other install inputs blocks the
  removal with `safety.identity-mismatch`
- And a work folder with a receipt that cannot be read whole, or with the
  installation's boot mark or an insert record, blocks the removal with
  `safety.unknown-state`, deletes nothing and names `forget --name
  OpenShiftCluster/ocp-east --dry-run` after the nodes are powered off and
  their media ejected
- And `apply` blocks the same work folder with the same codes instead of
  starting the install again
- And the same holds for `hub-east`, whose nodes are KubeVirt machines: the
  removal reads no VM and no host cluster
- And an install that saved a boot intent is removed with the root disks the
  boot intent recorded, without a fresh Linux inventory

### OPENSHIFT-S22 The installer reports a failed install

Proves: OPENSHIFT-15, OPENSHIFT-33, OPENSHIFT-45.

- Given an install of `hub-west` whose nodes booted its image
- When `agent wait-for` reports a host in error
- Then Bootwright ejects the image from each node and deletes the published image
- And the next `apply` blocks `hub-west` and names the way out of OPENSHIFT-33
- And `destroy --kind OpenShiftCluster --name hub-west` then asks for the acceptance id and no review file, powers off the nodes after it proves the workers stopped, and records the cluster `removed`

### OPENSHIFT-S23 The installer rewrote its kubeconfig before an interruption

Proves: OPENSHIFT-30.

- Given an install of `hub-east` that the controller lost after the completion wait rewrote `auth/kubeconfig`
- When the operator runs `bootwright apply` again
- Then Bootwright finds the same client certificate, key and API server as in the stored kubeconfig
- And it resumes the install
- When the work folder holds a kubeconfig with another client certificate
- Then Bootwright blocks `hub-east` with `safety.unknown-state`

### OPENSHIFT-S24 A physical cluster larger than one boot round

Proves: OPENSHIFT-62.

- Given clusters of 3, 6 and 12 bare-metal nodes, and a cluster of 6 KubeVirt nodes
- When Bootwright plans and runs the install
- Then the boot budget covers 1, 2 and 3 rounds of the physical allowance, and the 6 guests need less than the 6 servers
- And a run that borrows a width of 2 for the 6 servers gets 3 rounds and a longer limit
- And the step ceiling of the plan is never below the limit of that run

### OPENSHIFT-S25 A node network the installer cannot carry

Proves: OPENSHIFT-63.

- Given a cluster node whose template has a bridge over its install interface, or whose default route is on another interface than its install address, or two default routes of one family
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.node-network-unsupported` and names `spec.nodes[n].machineRef`
- And a bridge over another interface passes
- And `spec.networking.ovnKubernetesConfig.mtu` above the install interface MTU minus 100 refuses with `openshift.ovn-mtu-exceeded`

### OPENSHIFT-S26 An authenticated installation proxy

Proves: OPENSHIFT-64.

- Given a cluster whose EgressProfile selects an external Proxy with a `usernamePassword` credential and the bypass `*.corp.example.test`
- When Bootwright builds the install image
- Then `install-config.yaml` carries the credentialed proxy URLs and the bypass `.corp.example.test`, the cluster domain and the machine networks
- And the frozen request, the events and the logs hold neither the user name nor the password

### OPENSHIFT-S28 A single-node cluster on a libvirt guest with a data disk

Proves: OPENSHIFT-62, OPENSHIFT-66, MACHINES-70.

- Given a `clusterInstalled` libvirt Machine on the controller whose profile
  declares a data disk
- When Bootwright builds the install
- Then the node's root-device hint is `deviceName: /dev/vda`
- And the node's image is pushed into the provider's media pool, not
  fetched from an artifact server
- And the boot budget takes the libvirt arm's allowance

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `openshift.node-network-unsupported` | refused | OPENSHIFT-63 | Remove the Open vSwitch interfaces, the reserved names and the bridge over the install interface from the template, and give the install address the interface of the single default route. Then run `bootwright validate`. |
| `openshift.ovn-mtu-exceeded` | refused | OPENSHIFT-63 | Set `spec.networking.ovnKubernetesConfig.mtu` to at most the interface MTU minus 100, or raise the interface MTU. Then run `bootwright validate`. |
| `openshift.invalid` | refused | An `OpenShiftCluster` breaks a rule of this file: topology, nodes, endpoints, networks, a TPM for disk encryption, or a node entry removed without its Machine (OPENSHIFT-2, OPENSHIFT-3, OPENSHIFT-4, OPENSHIFT-5, OPENSHIFT-6, OPENSHIFT-7, OPENSHIFT-8, OPENSHIFT-44, OPENSHIFT-47, OPENSHIFT-50). | Correct the field that the message names, then run `bootwright validate`. |
| `openshift.fips-key-incompatible` | refused | OPENSHIFT-58 | Declare `keyType: rsa` or `ecdsaP256` on the Secret of `spec.install.nodeSSH.keyPairRef`, then run `bootwright validate`. |
| `openshift.release-components-unmapped` | refused | OPENSHIFT-59 | Add a source for `ocp-v4.0-art-dev` with the same mirrors, or route the common prefix `openshift-release-dev`. Then run `bootwright validate`. |
| `openshift.platform-unsupported` | refused | OPENSHIFT-60 | Put every node of the vSphere cluster on one placement, and its install address on the untagged network of one portgroup. Then run `bootwright validate`. |
| `openshift.installer-version-mismatch` | refused | OPENSHIFT-10 | Add the installer of the install version to the catalog, or repair its declared source. Then run the command again. |
| `openshift.source-policy-unsupported` | refused | OPENSHIFT-56 | Pin an installer that lists `sourcePolicy` for `imageDigestSources`, or allow the origin in the image source. Then run the command again. |
| `openshift.dns-not-ready` | blocked | OPENSHIFT-22 | Make the DNS names answer with the declared addresses only. Then run `bootwright apply`. |
| `openshift.request-not-approved` | note | OPENSHIFT-41 | Verify the requester, key and node identity. Leave any unproved request pending. |
| `openshift.join-evidence-invalid` | blocked | OPENSHIFT-53 | Write a new evidence file for the CSR from the trusted console, with the fields of the table, then run `bootwright apply`. The CSR stays pending until then. |

## Fields

### OpenShiftCluster

Each cluster declares its release, nodes, endpoints, networks and install
inputs. A field is `immutable` unless the table says otherwise. Key nodes by
name, taints by key and effect, and vCenter access by provider and vCenter.
Reordering these entries changes no identity.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.release.version` | string | yes | | initial | The release of an install (`major.minor.patch`), unless `--release-rebuild direct` takes the version from Git ([versions](../gitops/versions.md)). |
| `spec.release.channel` | string | no | `stable-<major>.<minor>` | initial | The update channel that the install sets. |
| `spec.install.platform.baremetal.provisioningNetwork` | string | no | `disabled` | | `disabled`, `managed` or `unmanaged`. The `baremetal` block selects the platform `baremetal`. |
| `spec.install.platform.vsphere` | object | no | | | Empty. Selects vSphere. The vCenter, the topology and the network come from the nodes' MachineProvider (OPENSHIFT-60). |
| `spec.access.vCenterCredentials[].providerRef` | string | yes | | immutable | The nodes' `MachineProvider`. |
| `spec.access.vCenterCredentials[].vCenterRef` | string | yes | | immutable | One of its named `vsphere.vcenters`. |
| `spec.access.vCenterCredentials[].credentialsRef` | string | yes | | live | A `usernamePassword` Secret that the cluster uses for that vCenter. The install writes it into `install-config.yaml` (OPENSHIFT-65). A new version is written to the cluster's vSphere credentials Secret the vendor's way. |
| `spec.install.platform.none` | object | no | | | Empty. Selects the platform `none`. At most one platform block is set. Without one, the platform defaults from the nodes and endpoints. |
| `spec.install.endpoints.<slot>.address` | string | for `installer`, `external` | `apiInternal` inherits `api` when omitted | | The IP address of the slot `api`, `apiInternal` or `ingress`. |
| `spec.install.endpoints.<slot>.source.type` | string | no | `installer`; `node` for one node; `apiInternal` inherits `api` when omitted | | `installer`, `external`, `loadBalancer` or `node`. |
| `spec.install.endpoints.<slot>.source.loadBalancerRef` | string | with `loadBalancer` | | | The `LoadBalancer` that gives the address. |
| `spec.install.endpoints.<slot>.source.bindAddressRef` | string | with a `LoadBalancer` that has several addresses | the only address | | The `name` of one `bindAddresses` entry of that `LoadBalancer`. |
| `spec.install.agent.redfishVirtualMedia.artifactServer.serverRef` | string | when a BMC fetches media | | initial | The `ArtifactServer` that serves the boot image. |
| `spec.install.agent.redfishVirtualMedia.artifactServer.endpointRef` | string | no | the only endpoint | initial | The HTTPS endpoint of that server. |
| `spec.install.pullSecretRef` | string | yes | | initial | A `dockerConfigJson` Secret. |
| `spec.install.nodeSSH.keyPairRef` | string | yes | | initial | An `sshKeyPair` Secret. Its public part goes to every node. |
| `spec.install.additionalTrustBundleRefs` | string[] | no | `[]` | initial | `caBundle` Secrets that the cluster trusts. |
| `spec.install.additionalTrustBundlePolicy` | string | no | the installer's | initial | `Always` or `Proxyonly`. Needs a trust bundle. |
| `spec.install.egressProfileRef` | string | no | direct | initial | Select one EgressProfile. Null suppresses inheritance. |
| `spec.install.ntp[].serverRef` | string | yes, in the entry | | initial | An `NTPServer` that the nodes use. When `spec.install.ntp` is absent, the OS default stays. |
| `spec.install.ntp[].endpointRef` | string | with a managed NTPServer that has several endpoints | | initial | One endpoint of that `NTPServer` ([services](services.md)). |
| `spec.install.registries.sources[].registryRef` | string | yes | | initial | Canonical Registry. |
| `spec.install.registries.sources[].endpointRef` | string | no | | initial | Managed endpoint. |
| `spec.install.registries.sources[].repositoryPrefix` | string | no | | initial | Relative repository prefix. |
| `spec.install.registries.sources[].sourcePolicy` | string | no | | initial | `AllowContactingSource` or `NeverContactSource`. |
| `spec.install.registries.sources[].mirrors[].registryRef` | string | yes | | initial | Ordered mirror Registry. |
| `spec.install.registries.sources[].mirrors[].endpointRef` | string | no | | initial | Managed mirror endpoint. |
| `spec.install.registries.sources[].mirrors[].repositoryPrefix` | string | no | | initial | Relative destination prefix. |
| `spec.networking.machineNetworkRefs` | string[] | no | the Networks of the nodes' install addresses | | The `Network` objects of the machine network. |
| `spec.networking.clusterNetwork[].cidr` | string | no | `10.128.0.0/14` (IPv6 `fd01::/48`) | | The pod network. |
| `spec.networking.clusterNetwork[].hostPrefix` | integer | no | `23` (IPv6 `64`) | | The prefix of each node's part. |
| `spec.networking.serviceNetwork` | string[] | no | `172.30.0.0/16` (IPv6 `fd02::/112`) | | The service network. |
| `spec.networking.ovnKubernetesConfig.mtu` | integer | no | the installer's | | The MTU of the pod network. |
| `spec.networking.ovnKubernetesConfig.gatewayConfig.routingViaHost` | boolean | no | `false` | | Route egress through the host. |
| `spec.networking.ovnKubernetesConfig.gatewayConfig.ipForwarding` | string | no | `Restricted` | | `Restricted` or `Global`. |
| `spec.security.fips.enabled` | boolean | no | `false` | | Install in FIPS mode. |
| `spec.security.diskEncryption.unlock.tpm2` | object | with encryption | | | Empty. TPM 2.0 unlocks the disk. |
| `spec.security.diskEncryption.roles` | string[] | no | every role | | `controlPlane`, `worker`, `infra`. |
| `spec.kubelet.autoSizingReserved` | boolean | no | `false` | initial | Size each node's system reservation from its capacity. |
| `spec.placement.spread[].role` | string | yes | | initial | `controlPlane`, `worker` or `infra`. Each role and domain pair is unique. |
| `spec.placement.spread[].across` | string | yes | | initial | `host` or `site`. One member of this role per domain. |
| `spec.placement.spread[].enforcement` | string | no | `preferred` | initial | `preferred` or `required`. Affects new placements only. |
| `spec.nodes[].name` | string | yes | | | A DNS label, unique in the cluster. |
| `spec.nodes[].fqdn` | string | no | `<name>.<cluster>.<clusters domain>` | | The node's host name. |
| `spec.nodes[].role` | string | yes | | | `controlPlane`, `worker` or `infra`. |
| `spec.nodes[].machineRef` | string | yes | | | The `Machine` of the node. |
| `spec.nodes[].labels` | map | no | | initial | Kubernetes labels for the node. |
| `spec.nodes[].taints[].key` | string | yes | | initial | Kubernetes taint key. |
| `spec.nodes[].taints[].effect` | string | yes | | initial | `NoSchedule`, `PreferNoSchedule` or `NoExecute`. The key and effect pair must be unique on this node. |
| `spec.nodes[].taints[].value` | string | no | empty | initial | Kubernetes label value for the taint. |

Adding a `worker` or `infra` entry to `spec.nodes` is `live` (OPENSHIFT-39). Adding a `controlPlane` entry is `immutable` (OPENSHIFT-38). An entry leaves only in the commit that removes its Machine (OPENSHIFT-44).
