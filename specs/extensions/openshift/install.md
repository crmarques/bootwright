# OpenShift install and nodes

- **Extension:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Implements:** the operations `prepare`, `act`, `observe`, `undo`, `join`,
  `leave` and `replaceMember` of `KubernetesCluster`
- **Owns:** Vendor tools, boot image and work folder, the install and its
  interruption, a node that joins, leaves or is replaced, removal
- **Related:** [cluster](cluster.md), [releases](releases.md),
  core clusters (`infra/clusters.md`), `infra/disks.md`,
  `lifecycle/evidence.md`
- **Background:** `knowledge_base/openshift/install-waits.md`,
  `knowledge_base/openshift/administrator-access.md`,
  `knowledge_base/openshift/nodes-and-their-networks.md`,
  `knowledge_base/openshift/virtual-machines-as-nodes.md`

## Model

| Step | What it does |
| --- | --- |
| `media` | Proves the registries (OPENSHIFT-130), writes the installer inputs, builds the agent image, keeps the produced values, publishes the image privately. |
| `checks` | Proves that the DNS names and the virtual IPs are ready for this cluster. |
| `install` | Presents the image to each node, boots the nodes, waits for completion, ejects the media. |
| `placement` | Puts the declared node labels and taints on the nodes, once. |
| `join` | Adds one declared worker to a running cluster. |
| `leave` | Drains and deletes the node of a worker Machine that `destroy` removes. |

The first four steps run in this order. Then any
[replay](releases.md#replay) runs, and then the add-ons.

The **work folder** is the folder of the installer: its state file and its
`auth` folder. Waiting for an install and resuming one need it.
Between two calls it exists only as the produced value `installer-state`
(OPENSHIFT-17). A new image
would carry a new identity, so nodes that run the first image could not be
reached.

A **boot intent** is the record of the nodes and root disks that Bootwright
saves before any node can boot. An **insert record** is the insertion receipt
of MACHINES-78 for one node. In the work folder, a **receipt** names the
install inputs, and a **boot mark** says that the install began to boot its
nodes.

### Vendor tools

The tool and vendor document of each effect are in
[vendor tools](vendor-tools.md).

The sensitive effects of a node and of the cluster are in the core tables
(SAFETY-25). The install and a `join` write the
disk of a node: each is `data-loss`.

## Rules

### Boot image and produced values

- **OPENSHIFT-14** Every install and `join` image holds the pull secret, so
  Bootwright MUST treat it as private content (SERVICES-39, SERVICES-64):

  | Image | Path |
  | --- | --- |
  | Install of a node whose hardware controller fetches the medium | A random private path on the selected artifact server, over verified HTTPS. The trust of the medium is proved before the publication. |
  | Install of a guest | Only the authenticated private media path of its provider |
  | `join` of a physical node | No artifact server and no provider path (`startedBy: operator`). Only the private file of OPENSHIFT-52, for delivery through a trusted console. |

- **OPENSHIFT-15** When the `install` step ends or the cluster is removed,
  Bootwright MUST delete the published image, after the eject from each node
  (CLUSTERS-8). A step ends when it completes or when the installer reports a
  failed install. OPENSHIFT-124 is for the image of a physical `join`.
- **OPENSHIFT-16** Bootwright MUST store the produced values `kubeconfig` and
  `kubeadmin-password` before the first node boots (CLUSTERS-10). Beside
  CLUSTERS-28, the server of the kubeconfig MUST be the declared API URL.
  `apiVersion: v1` and `kind: Config` MAY be absent together, because the
  installer writes them only once it waits for the install. One without the
  other, or another value, is refused.
- **OPENSHIFT-17** Bootwright MUST store the work folder as the produced value
  `installer-state` before the first node can boot. It keeps each later
  checkpoint before the install goes on (`outputs` of a `prepared` record).
- **OPENSHIFT-18** When a step needs the work folder, Bootwright MUST restore
  it into a private temporary folder, and remove that folder when the step
  ends.
- **OPENSHIFT-19** Bootwright MUST use the administrator kubeconfig of the
  keyring as its identity on the cluster.
- **OPENSHIFT-21** Once a node may have booted the image of an install,
  Bootwright MUST NOT run `agent create` again for that install (CLUSTERS-13).

- **OPENSHIFT-129** The implementation MUST declare the host package `nmstate`
  with `/usr/bin/nmstatectl` for `prepare`. The installer runs this program on
  the controller to check the network of each node, and stops without it. So the
  controller's own version decides which network settings pass.

### Root disk of a node

- **OPENSHIFT-86** For a root disk with `onInstall: overwrite`, Bootwright MUST
  make the installer prove it again through `rootDeviceHints` with the WWN and
  the serial number. For a logical volume (an NAA type 6 WWN) that the Linux
  report bound to that serial number, the WWN alone is the hint.
- **OPENSHIFT-87** The installer formats other bootable disks. So before an
  install onto an overwrite root from a Linux report, every fixed, whole,
  writable, visible local SCSI or NVMe disk that Linux shows MUST be the root
  disk or a declared data disk. Otherwise Bootwright refuses
  (`machines.disk-ambiguous`) and advises to declare the disk or to remove it.
- **OPENSHIFT-88** When the proof of a Machine is missing, Bootwright MUST name
  that Machine and show no raw answer of its hardware controller.
- **OPENSHIFT-66** For a node on a guest whose provider takes the medium as a
  file, Bootwright MUST push the boot image through that provider. Where the
  provider gives no WWN for the root disk, it MUST give the root-device hint
  `deviceName` with the `path` that the provider gives, for example
  `/dev/vda`. The guest may have data disks, and without a hint the installer
  chooses the root by its own rule.
- **OPENSHIFT-89** For a guest whose provider records a UUID per virtual disk
  and shows it as WWN, Bootwright MUST use the one of the root disk as the
  hint `wwn`. Each disk needs a distinct, full NAA identifier. An ambiguous
  set blocks before the medium is built (`machines.disk-ambiguous`).
  [hardware] The full WWN is verified in the guest when the platform is
  qualified.

An install on guests proves the guest path only, never a physical node.

### Before the first boot

- **OPENSHIFT-22** If `api`, `api-int` and one name under `*.apps` do not
  resolve only to the resolved addresses, Bootwright MUST block the cluster
  before its first node boots (`openshift.dns-not-ready`). It skips a name
  that has no address.
- **OPENSHIFT-23** If a host answers on a virtual IP of the `installer`
  source, Bootwright MUST block the cluster before its first node boots
  (`safety.foreign`). It MUST NOT probe an address of another source.

### The install

- **OPENSHIFT-62** Nodes boot in rounds of the boot width that the run is lent.
  The reviewed installation pins a width of 4. Bootwright MUST derive the time
  limits from the declared nodes, as this table states. A smaller width, lent
  while other operations run, adds rounds to the budget and the limit of that
  run, and never changes the reviewed installation. No version of the
  installer or of OpenShift changes a limit.

  | Value | Computed as |
  | --- | --- |
  | Rounds | The node count over the width, rounded up |
  | Boot budget | The rounds times the longest boot allowance of the nodes' providers, plus one allowance for the readiness waits |
  | Limit of the step | The sum of the three phase budgets, one margin per round for the controller calls of each node, and a fixed margin |

- **OPENSHIFT-27** Bootwright MUST record the `install` step `done` only when
  `ClusterVersion` is `Available`, its newest history entry is `Completed` at
  the install version, and every declared node is `Ready` (CLUSTERS-11).
- **OPENSHIFT-28** If `agent wait-for` reports a failed host validation or a
  failed install, Bootwright MUST record the `install` step `failed` with the
  installer's message and the node that it names (`apply.step-failed`).

A physical server needs a longer boot allowance than a guest. Two nodes that
share a hardware controller or a media slot wait for each other.

### An install with an unknown outcome

CLUSTERS-12 gives the cases. These rules add what OpenShift needs.

- **OPENSHIFT-30** When an `unknown` install continues, Bootwright MUST wait
  with `agent wait-for` in the restored work folder and boot no node that runs.
  It MUST recognize the installer's kubeconfig by its client certificate,
  client key and API server, not by its bytes: each `agent wait-for` rewrites
  the file and its trust bundle, and keeps the client.
- **OPENSHIFT-125** After a cut in `prepare`, `act`, `undo` or `join`, only the
  installer on the nodes, the updater of the cluster and the pod of `oc adm
  node-image create` can still work. So these operations are in `provesStop`
  (SAFETY-67). `observe` MUST read each of the three that the attempt may have
  started, as its records show (OPENSHIFT-67, OPENSHIFT-68), and answer
  `unknown` when it cannot read one, or while that pod runs. A node that its
  provider reports off (`power` of the member) runs no installer.
- **OPENSHIFT-33** Where Bootwright can prove no case, the two ways out that it
  names MUST be: repair the access and run `apply` again, or
  `destroy --kind KubernetesCluster --name <cluster>` and then `apply`
  (`safety.unknown-state`).
- **OPENSHIFT-67** When the attempt of an `unknown` install saved no kubeconfig
  and no boot intent, no node received the image. Bootwright MUST then take
  the first row of this table that holds, on `apply`:

  | The attempt left | Bootwright |
  | --- | --- |
  | A receipt that names other install inputs than the approved ones | Blocks the cluster (`openshift.install-inputs-mismatch`) and changes nothing. |
  | A receipt that cannot be read whole, a boot mark or an insert record: a node may hold the image | Blocks the cluster (`openshift.install-may-have-booted`) and changes nothing. |
  | Published media | Blocks the cluster (`openshift.install-media-left`), says that no node was booted, and gives `destroy --kind KubernetesCluster --name <cluster>` as next command. |
  | Nothing published | Answers `partial` with the continuation `restart`. |

- **OPENSHIFT-90** The observation of OPENSHIFT-67 MUST compute no install
  inputs: the approved inputs are the pin that the record holds. `restart`
  starts from the beginning (APPLY-7, `restarts`). `operation resume` computes
  the inputs again and refuses when they differ from that pin
  (`openshift.install-inputs-mismatch`). `apply` takes the newest inputs,
  under a new approval when they differ. Either builds the media again and
  boots the nodes like a first attempt, after a new review of their disks.

### A node that joins

- **OPENSHIFT-39** When a new `worker` or `infra` node of an installed cluster
  has no `Node`, `apply` MUST prove the Machine new and its disk fresh
  (CLUSTERS-18) before it starts a `join` with the vendor's node image. It
  first observes any earlier join. A new attempt needs verified evidence of
  its replacement or removal (`safety.unknown-state`).
- **OPENSHIFT-123** New nodes MUST join one cluster one after the other: the
  implementation lists `join` in `exclusive`. See DEC-175.
- **OPENSHIFT-40** Bootwright MUST approve a certificate request (CSR) of a
  `join` only after it bound its key and requester to the verified Machine and
  to the current attempt (CLUSTERS-19).
- **OPENSHIFT-41** Bootwright MUST leave unrelated or unproved requests pending
  and report them (`openshift.request-not-approved`).
- **OPENSHIFT-54** Bootwright MUST verify the CSR's signature, requester,
  signer, usages, node subject and alternative names against the expected role
  and node addresses. It MUST update only the approval subresource of that
  CSR, with preconditions on UID and resource version. After a lost reply, it
  reads the same CSR again.
- **OPENSHIFT-55** After an approval, Bootwright MUST check the issued leaf
  certificate against the approved key, the node identity, the role, the
  addresses and the validity window. It MUST require a Ready node with the
  expected machine UUID and address before it applies placement, and record
  each verified approval and the UID of the node.
- **OPENSHIFT-42** When a `join` is done, Bootwright MUST put the declared
  labels and taints on the node, under OPENSHIFT-34 to OPENSHIFT-36.

### Review of a physical join

- **OPENSHIFT-51** Before it admits a new worker, Bootwright MUST compute the
  identity of the installed cluster again, and keep the record of the
  installation apart from the record of each added member. A changed control
  plane, a reused Machine, a missing member or a replacement Node MUST block
  the `join` step (`safety.unknown-state`).
- **OPENSHIFT-52** For a physical `join`, Bootwright MUST keep the image that
  `prepare` made with `oc adm node-image create` only as a private file of the
  step (DATAFLOW-5), and show its path. `<attempt>` is the SHA-256 of the JSON
  array of the context id, the step id and the id of the operation that first
  created it. A retry of the attempt MUST NOT generate a second image while the
  first one works (OPENSHIFT-131). Until the client CSR is approved, it uses the
  one that stayed (ARCHITECTURE-14), and blocks when that is gone
  (`safety.unknown-state`). After that approval it needs no image. A `join` MUST
  NOT run the initial cluster installer.
- **OPENSHIFT-131** The image of a physical `join` holds a token of the cluster
  and works only as long as that token: 24 to 48 hours. Bootwright MUST record
  the end with the image and show it beside its path. The end is the claim `exp`
  of `agentAuthToken` in the Secret `openshift-config/agent-auth-token`:

  | The claim | Shown as end | The image no longer works |
  | --- | --- | --- |
  | Was read | Its time | After that time, also when the Secret holds a newer token by then |
  | Cannot be read | 24 hours after the image was made | 48 hours after the image was made |

- **OPENSHIFT-133** When `apply` finds that the image of a physical `join` no
  longer works, and no client CSR of the Machine, it MUST replace the image
  within the same attempt. It records the replacement first, proves the old file
  gone, then makes, records and shows a new one. After a cut, a repeat goes on
  with a recorded replacement and does not block for the missing file
  (OPENSHIFT-52). By then the token in the old image has expired, so no node can
  start its join from it.
- **OPENSHIFT-124** When a physical `join` has approved the client CSR, it MUST
  release that image (DATAFLOW-5). It approves the serving CSR only when the
  file is gone. While the client CSR waits for its confirmation (OPENSHIFT-53),
  `observe` answers `partial`: so the step is `waiting` and never `failed`, the
  image stays, and the next `apply` goes on with the same attempt
  (OPENSHIFT-125).
- **OPENSHIFT-53** Before it approves the client CSR of a physical `join`,
  Bootwright MUST ask for the confirmation `node-key-seen`
  (`lifecycle/consent.md`): the recorded cluster id, the identity
  of the verified Machine, the host name, the CSR and the SHA-256 of its DER
  SubjectPublicKeyInfo. The operator compares the digest with the one on the
  trusted console of that machine. Another CSR or key needs a new confirmation.
  The serving CSR needs none: it MUST come from the node whose client
  certificate Bootwright approved, for the same Machine, after the image was
  ejected and its file is gone (OPENSHIFT-124).

The operator delivers the private image once through a trusted console, and
checks the approved Machine and disk before the boot.

### A node that leaves

- **OPENSHIFT-43** If `oc adm drain` of a `leave` step fails, Bootwright MUST
  NOT delete the node or remove the Machine (`apply.step-failed`,
  CLUSTERS-21). The offline path needs every condition of DESTROY-12. Removing
  the `Node` object never proves that the Machine was erased.
- **OPENSHIFT-92** If a selected Machine is a control-plane node of a cluster
  that is not selected, Bootwright MUST refuse the command (`destroy.in-use`,
  DESTROY-11).

Only `destroy` of the Machine removes a node. For a node that the declaration
no longer needs, remove the node entry and its Machine in one `blueprint`
commit, then run `destroy --undeclared --kind Machine --name <machine>`.

### Replacement

```console
bootwright maintenance replace member --kind KubernetesCluster --name compute --from worker-a --to worker-b --dry-run
```

- **OPENSHIFT-93** Bootwright MUST accept only these replacement cases of an
  OpenShift cluster (MAINTENANCE-18):

  | Case | Vendor procedure | Completion evidence |
  | --- | --- | --- |
  | Physical worker or infra node, also a failed boot disk | Check local volumes, virtual machines, disruption budgets and capacity. Drain, or prove isolation. Join through the node-image flow of the running cluster. | New hardware, CSR keys, Node UID, pool convergence, placement and workloads. The old membership is retired explicitly. |
  | Control-plane server or system disk | Keep the fixed membership (DEC-77). Use the [etcd procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index) of the running release, for a single loss with quorum. | Independent verification of the new member. Loss of quorum enters disaster recovery. |

- **OPENSHIFT-94** In a replacement, the identity of a member MUST be its Node
  UID (MAINTENANCE-11, MAINTENANCE-13). For the release (MAINTENANCE-4),
  Bootwright MUST verify the cluster id, the completed payload and the current
  configuration of the machine pools.

### Removal of the cluster

- **OPENSHIFT-45** When `destroy` removes a cluster, Bootwright MUST power off
  every node Machine, eject its media and delete the published image
  (CLUSTERS-22).
- **OPENSHIFT-46** Bootwright MUST NOT erase the disk of a node when it removes
  a cluster. The disk follows `onRemoval` of its Machine.
- **OPENSHIFT-91** An install that never recorded a cluster (`unknown` or
  `failed`) needs no confirmation of DESTROY-48 and no extra flag. The
  acceptance id and an admitted stop of its attempt (SAFETY-56) stay required
  (DEC-129). When its attempt saved a boot intent, the removal MUST act on the
  Machines and root disks of that intent, without a fresh Linux inventory
  (DESTROY-59). It also deletes the work folder, proves image and folder
  absent, and records the cluster `removed`.
- **OPENSHIFT-95** An install whose completion Bootwright verified before its
  cleanup ended is an installed cluster, not an install of OPENSHIFT-91.
  `destroy` MUST treat it like one (DESTROY-48), and also delete the image and
  the work folder that the cleanup left.
- **OPENSHIFT-68** When the attempt of OPENSHIFT-91 saved no boot intent, no
  node received the image. The removal MUST then read and change no node
  Machine: no inventory, no hardware controller, no provider, no secret, no
  power change, no eject, no erase. It computes no install inputs. It takes the
  first row that holds:

  | The attempt left | The removal |
  | --- | --- |
  | A receipt that names other install inputs than the recorded pin | Refuses (`openshift.install-inputs-mismatch`) and deletes nothing. |
  | A receipt that cannot be read whole, a boot mark or an insert record | Refuses (`openshift.install-may-have-booted`) and deletes nothing. |
  | A receipt that names the approved inputs, or none because the attempt stopped before it wrote one | Deletes the image and the work folder at the places that the context and the recorded commit fix, and proves both absent. |

A deletion or an eject that does not prove its result refuses with
`safety.unknown-state`.
The produced values go with the record of the cluster. The removal changes
nothing in Git, so the next `apply` installs the cluster again from the same
content.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `openshift.dns-not-ready` | blocked | OPENSHIFT-22 | Make the DNS names answer with the resolved addresses only. Then run `bootwright apply`. |
| `openshift.install-inputs-mismatch` | blocked | OPENSHIFT-67, OPENSHIFT-68, OPENSHIFT-90 | Check the work folder that the message names: it belongs to another install, or the inputs changed since the approval. When no node of it is needed, preview `bootwright forget --kind KubernetesCluster --name <cluster> --dry-run`. |
| `openshift.install-may-have-booted` | blocked | OPENSHIFT-67, OPENSHIFT-68 | Power off the node Machines of the cluster and eject their virtual media. Then review `bootwright forget --name KubernetesCluster/<cluster> --dry-run`, which the message names. |
| `openshift.install-media-left` | blocked | OPENSHIFT-67 | No node was booted. Run `bootwright destroy --kind KubernetesCluster --name <cluster>`, which takes the media back, then `bootwright apply`. |
| `openshift.request-not-approved` | note | OPENSHIFT-41 | Verify the requester, key and node identity. Leave any unproved request pending. |
