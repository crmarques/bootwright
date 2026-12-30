# OpenShift install

- **Extension:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Implements:** `KubernetesCluster`
- **Owns:** What becomes of a `KubernetesCluster` with this extension: the tools, the
  input of the installer, the boot image, the waits, the proof at the end, `reads`
- **Related:** `infra/clusters.md`, `infra/machines.md`, `infra/networks.md`,
  `core/calls.md`, [operators](operators.md)
- **Background:** `knowledge_base/openshift/install-inputs.md`,
  `knowledge_base/openshift/install-waits.md`,
  `knowledge_base/openshift/platforms-and-virtual-ips.md`,
  `knowledge_base/openshift/nodes-and-their-networks.md`,
  `knowledge_base/openshift/proxy-mirrors-and-trust.md`

## Model

The **agent-based installer** of the vendor makes one boot image for all members. Each
member starts from it. The first control plane member, the **rendezvous host**, runs a
service that checks the others and installs them. Nothing outside the members is needed,
so the same way works for physical and for virtual members.

| Operation | What it does here |
| --- | --- |
| `validate` | The rules of [the declaration](#the-declaration) |
| `media` | Writes the installer input into an empty folder, builds the image, gives the logins and the state of the installer |
| `wait` | Runs `agent wait-for bootstrap-complete` and then `agent wait-for install-complete` |
| `create` | Sets the update channel and OPENSHIFT-158. Then the proof of OPENSHIFT-27. |
| `read` | `ClusterVersion`, nodes and the mark, and the fields of [capture](#capture) |
| `remove` | Shuts the members down (OPENSHIFT-155). An OpenShift cluster registers nothing elsewhere. |

| Name | Address |
| --- | --- |
| `api.<cluster>.<domains.clusters>`, `api-int.<cluster>.<domains.clusters>` | `endpoints.api` |
| Every name below `apps.<cluster>.<domains.clusters>` | `endpoints.ingress` |

`apiURL` is `https://api.<cluster>.<domains.clusters>:6443`, and `appsDomain` is
`apps.<cluster>.<domains.clusters>`.

### What the installer gets

| Field of `install-config.yaml` | Value |
| --- | --- |
| `metadata.name`, `baseDomain` | The name of the cluster, and `domains.clusters` |
| `controlPlane.replicas`, `compute[0].replicas` | The number of members with each role, also when it is 0 |
| `platform` | OPENSHIFT-70 |
| `networking` | `networkType: OVNKubernetes`, the subnets of `networks.machineRefs`, `networks.pods` and `networks.services` |
| `fips` | `security.fips.enabled` |
| `pullSecret`, `sshKey` | `config.pullSecretRef`, and the public part of `ssh.keyPairRef` |
| `additionalTrustBundle` | `trustBundleRefs`, with the authorities of the registries and of the proxy |
| `additionalTrustBundlePolicy` | `Always`, else pods get the authorities only on a cluster with a proxy |
| `imageDigestSources` | One entry per source of `registries` that has `mirrors` |
| `proxy` | The profile of `egressProfileRef` |

| Field of `agent-config.yaml` | Value |
| --- | --- |
| `rendezvousIP` | The install address of the first `controlPlane` member by name |
| `additionalNTPSources` | The servers of `ntp` |
| `hosts[]` | Per member: its host name, its role `master` or `worker`, each NIC with its permanent MAC address, its network configuration, and OPENSHIFT-86 |

| Manifest in `openshift/` | When |
| --- | --- |
| ConfigMap `kube-system/bootwright-owner` with the owner mark | always |
| `MachineConfig` `99-master-bootwright-chrony`, `99-worker-bootwright-chrony` | `ntp` is declared |
| `Network` (`operator.openshift.io/v1`) `cluster` with `mtu` and `gatewayConfig` | `config.ovnKubernetesConfig` is declared |
| One `KubeletConfig` per role with `autoSizingReserved: true` | `config.kubelet` asks for it |

## Rules

### The declaration

Each of these is refused by `validate` with `input.invalid`.

- **OPENSHIFT-127** `version` MUST be `<major>.<minor>.<patch>`.
- **OPENSHIFT-2** A cluster MUST have 1, 3, 4 or 5 members with `controlPlane`.
- **OPENSHIFT-3** A cluster with one `controlPlane` member MUST have no `worker`.
- **OPENSHIFT-126** `ssh` MUST be declared. Without it nobody can look into a node whose
  install failed.
- **OPENSHIFT-58** With FIPS, the key of `ssh.keyPairRef` MUST NOT be of the type
  `ed25519`: the installer refuses it.
- **OPENSHIFT-8** With `security.diskEncryption`, every member MUST be a physical
  machine. The installer proves the TPM 2.0 of each member before it writes a disk.
- **OPENSHIFT-7** The networks of the members, the pods and the services, and the
  endpoints MUST be of one address family.
- **OPENSHIFT-156** The network of a member MUST NOT begin with `192.0.2.` or `2001:db8:`.
  The installer takes these examples of documents, and then the first member refuses them
  without an end.
- **OPENSHIFT-59** When a source of `registries` with `mirrors` covers
  `openshift-release-dev/ocp-release` of `quay.io`, the same or another one MUST cover
  `openshift-release-dev/ocp-v4.0-art-dev` there.
- **OPENSHIFT-63** The network configuration of a member MUST NOT have an interface of
  Open vSwitch, one named `br-ex` or `br-int`, or a bridge that holds the install
  address or has its interface as a port. The installer builds `br-ex` there. A bridge
  on another interface is allowed.
- **OPENSHIFT-71** The interface with the install address MUST have an MTU of at least
  `config.ovnKubernetesConfig.mtu` plus 100.

### Tools

- **OPENSHIFT-1** A cluster MUST be installed with the agent-based installer and the
  `oc` of exactly its `version`, downloaded and verified as `tools` says.
- **OPENSHIFT-10** Before it writes any input, `media` MUST ask the installer for its
  version. Another one than `version` ends the call
  (`openshift.installer-version-mismatch`).
- **OPENSHIFT-115** A cluster with FIPS MUST be built with `openshift-install-fips`, on
  a controller whose kernel is in FIPS mode (`openshift.controller-not-fips`).
  Bootwright never uses the setting of the installer that skips this check.
- **OPENSHIFT-137** The installer MUST find this `oc` first in `PATH`. When its log says
  that it took the base image from the internet instead of the release, `media` fails.

### Installer input

- **OPENSHIFT-138** The input MUST be made as the tables above say, with every text in
  double quotes. A field of the input that no table names is refused, never dropped.
- **OPENSHIFT-70** The platform MUST follow from the number of members.

  | Members | `platform` |
  | --- | --- |
  | 1 | `none`, without virtual IPs |
  | More | `baremetal`, also for virtual machines, with `apiVIPs` and `ingressVIPs` from `endpoints` and `provisioningNetwork: Disabled` |

- **OPENSHIFT-86** The root disk MUST be given with `rootDeviceHints`.

  | Member | Hint |
  | --- | --- |
  | Physical, the WWN is of the NAA type 6 (a volume of a RAID controller) | `wwn` alone: the serial number that the installer reads can differ |
  | Physical, any other | `serialNumber` and `wwn`, as far as they are declared |
  | Virtual | None: it has one disk |

- **OPENSHIFT-57** The chrony file of each role MUST name only the servers of `ntp`, so
  that no node keeps the public servers.
- **OPENSHIFT-64** The login of a proxy MUST be percent-encoded in its URL. The image
  build on the controller uses the same proxy.
- **OPENSHIFT-78** `noProxy` MUST hold the entries of the profile,
  `.<cluster>.<domains.clusters>` and the networks of the members. The cluster adds its
  own networks itself.
- **OPENSHIFT-139** A line end at the end of a password in the pull secret MUST be
  removed. Registries answer such a login with an error that names no cause.
- **OPENSHIFT-140** With `security.diskEncryption`, `media` MUST run
  `agent create cluster-manifests`, set `spec.diskEncryption` with `enableOn: all` and
  `mode: tpmv2` in `cluster-manifests/agent-cluster-install.yaml`, and only then build
  the image.

### Before the first boot

- **OPENSHIFT-22** The names of CLUSTERS-5 MUST be `api`, `api-int` and one name below
  `apps`, asked through the resolver of the system.
- **OPENSHIFT-16** `media` MUST give `kubeconfig`, `kubeadmin-password` and
  `installer-state` as outputs before the first member starts. `installer-state` holds
  the state file and the `auth` folder of the installer. Only with it the running
  members can be reached.

### The waits

- **OPENSHIFT-30** `wait` MUST work in its own folder, filled from `installer-state`,
  and MUST give the kubeconfig as the installer completed it. Each `wait-for` writes
  that file again, so it is compared by its client certificate, never by its bytes.
- **OPENSHIFT-141** The installer ends each of its waits after a fixed time, but the
  members go on. So `wait` MUST start the same command again after 30 seconds, until its
  budget is used, when the message is of the first group below. One of the second group
  is looked for first and ends the wait at once.

  | Group | Messages |
  | --- | --- |
  | Only time | `bootstrap process timed out`, `failed to progress after all hosts available`, `failed to prepare cluster installation`, `failed to initialize the cluster`, `timed out waiting for the condition` |
  | Final | `has hosts in error`, `updated status from ... to error` |

  | Budget | Time |
  | --- | --- |
  | `agent create image` | 60 minutes |
  | Until the bootstrap is complete | 90 minutes |
  | Until the install is complete | 90 minutes |

- **OPENSHIFT-28** A failed wait MUST end with the message of the installer, each member
  that it names, and the check that this member did not pass
  (`openshift.install-failed`).

### Complete

- **OPENSHIFT-27** The cluster MUST count as complete only when every row holds. The API
  still restarts after the install, so `create` asks every 15 seconds for 10 minutes.

  | What | Proof |
  | --- | --- |
  | Release | `ClusterVersion` is `Available`, and its newest history entry is `Completed` at `version` |
  | Members | Every declared member is a node with its role and is `Ready`, and there is no other node |
  | Operators | No cluster operator is `Degraded` or not `Available` |
  | Mark | The ConfigMap of the manifests holds the mark of this context |

- **OPENSHIFT-142** For a cluster that Bootwright installs, `clusterID` MUST be `spec.clusterID` of the `ClusterVersion`.
- **OPENSHIFT-158** Without this rule, everybody with the role `admin` or `edit` in one
  namespace can create the objects of every operator there, and some operators then act
  for them with rights on the whole cluster. So `create` MUST set
  `spec.features.roleAggregation.disable: true` in `OLMConfig` `cluster`. A release that
  does not know this field drops it. Then a note MUST say so and name the advisory of the
  vendor, and the install goes on. Later, the setting belongs to the operator of the
  platform: `read` does not compare it.

### Removal

- **OPENSHIFT-155** `remove` MUST shut down each declared member that is a `Ready` node,
  from inside, as the vendor describes it for a whole cluster: `oc debug node/<node>`
  with `chroot /host shutdown`, with a delay that lets every node get the command before
  the API goes. It returns when this delay is over, so that the wait of MACHINES-113
  begins there. A member that is no node any more, or does not answer, gets nothing, and
  a note names it: others can use this machine now. A node that the input does not
  declare stays on, and a note names it too.

### Capture

- **OPENSHIFT-143** `read` MUST give the real values of these fields. The installer has no
  field for `config.channel`, so `wait` MUST set it before it gives `clusterID`. As long as
  the record has no `clusterID`, `wait` did not end. Then the channel counts as declared,
  because BUILD-19 runs `create` again, which sets it too.

  | Field | Read from |
  | --- | --- |
  | `version` | The newest completed history entry of `ClusterVersion` |
  | `config.channel` | `spec.channel` of `ClusterVersion` |
  | `nodes[].fqdn`, `nodes[].role` | The nodes |
  | `endpoints.api.address`, `endpoints.ingress.address` | `Infrastructure` `cluster`, for more than one member |
  | `networks.pods`, `networks.services` | `Network.config.openshift.io` `cluster` |
  | `config.ovnKubernetesConfig` | `Network.operator.openshift.io` `cluster` |
  | `config.kubelet.autoSizingReserved` | The `KubeletConfig` objects |

### Clusters that others run

- **OPENSHIFT-128** A cluster with `managed: false` MUST count as OpenShift only when
  its API has the `ClusterVersion` `version` with a `clusterID`. `appsDomain` then comes
  from `Ingress.config.openshift.io` `cluster`.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `openshift.installer-version-mismatch` | OPENSHIFT-10 | Remove the named file from the download cache, then run `apply` again. |
| `openshift.controller-not-fips` | OPENSHIFT-115 | Use a controller that was installed in FIPS mode, or declare the cluster without FIPS. |
| `openshift.install-failed` | OPENSHIFT-28, OPENSHIFT-137, or a budget is used | Repair the member or the network that the message names, then run `apply` again. It starts the install from the beginning, or only repeats the last step when the cluster is complete by then. |

## Kinds

- `KubernetesCluster`
- `KubernetesCluster/implementation.yaml`: tools, outputs, `reads` and `config`
