# OpenShift clusters

- **Extension:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Implements:** `KubernetesCluster`, with the features `bootsMembers`,
  `join`, `leave`, `route`, `mirror` and `replaceMember`
- **Owns:** Topology, endpoints, networking, platform, install inputs, node
  settings after the install, client and login
- **Related:** [install](install.md), [releases](releases.md),
  [operators](operators.md), core clusters (`infra/clusters.md`)
- **Background:** `knowledge_base/openshift/install-inputs.md`,
  `knowledge_base/openshift/proxy-mirrors-and-trust.md`,
  `knowledge_base/openshift/platforms-and-virtual-ips.md`,
  `knowledge_base/openshift/nodes-and-their-networks.md`,
  `knowledge_base/openshift/virtual-machines-as-nodes.md`

## Model

An OpenShift cluster is a `KubernetesCluster` with `extension: openshift`. For
one that others run (`managed: false`), only OPENSHIFT-128 and the gate of
[operators](operators.md) hold. All other rules are about a cluster that
Bootwright runs. It gives each of its Machines (`spec.os.clusterInstalled`) one
role: `controlPlane`, `worker` or `infra`. The vendor calls a member a **node**.
The core rules of every cluster are in `infra/clusters.md`. This folder holds
only what OpenShift adds.

The cluster's own updater makes each release change ([releases](releases.md)).
The implementation has no feature `replaceDisk`.

| File | Topic |
| --- | --- |
| this file | The declaration and what it becomes in the cluster |
| [install](install.md) | Vendor tools, media, install, join, leave, removal, replacement |
| [releases](releases.md) | Release in Git, replay, mirrors, client tools, FIPS installer |
| [operators](operators.md) | The gate of `openshift`: operator approval |

### Endpoints

`<zone>` is `<cluster>.<domains.clusters>`, for example
`ocp-east.clusters.example.test`.

| Endpoint | DNS name | URL |
| --- | --- | --- |
| `api` | `api.<zone>` | `https://api.<zone>:6443` |
| `apiInternal` | `api-int.<zone>` | `https://api-int.<zone>:6443` |
| `ingress` | `*.apps.<zone>` | The console: `https://console-openshift-console.apps.<zone>` |

| Source | Address (CLUSTERS-3) |
| --- | --- |
| `cluster` | A declared virtual IP that the cluster itself holds |
| `external` | A declared address of a load balancer that others run |
| `loadBalancer` | The named address of a `LoadBalancer` object |
| `node` | The address of the only node |

The fact `appsDomain` is `apps.<zone>`.

### Platforms

`baremetal`, `vsphere` and `none` are platform names of the vendor's
installer, declared in `config.platform`. `vsphere` gives the cluster its own
login to a vCenter server. The provider of the Machines supplies their
placement and the server as facts.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| The cluster | The context mark from the install-time manifest, and the recorded `ClusterVersion.spec.clusterID`, read with the administrator kubeconfig of the keyring | Each node is proved absent or has a fresh root disk (`infra/disks.md`). Or a completed removal of this cluster accounts for every node, and each kept node is still off and unchanged. |
| A published boot image | The path that Bootwright recorded when it published the image | The path holds no file. |
| A `Node` object | None of its own. It is content of an owned cluster. | The cluster does not list it. |
| The system on a node | Part of the cluster. The disk belongs to its Machine. | As for the cluster. |

Power state or a silent API alone never proves absence. An existing cluster or
a conflicting claim blocks the creation.

## Rules

### Topology

- **OPENSHIFT-1** Bootwright MUST install an OpenShift cluster only with the
  agent-based installer of its install version.
- **OPENSHIFT-2** If the cluster has a number of `controlPlane` nodes other
  than 1, 3, 4 or 5, `validate` MUST refuse it (`openshift.invalid`).
- **OPENSHIFT-3** If a cluster with one `controlPlane` node declares a
  `worker` or `infra` node, `validate` MUST refuse it (`openshift.invalid`).
- **OPENSHIFT-4** The name and the `machineRef` of an installed node are its
  identity. A change of either MUST be an explicit removal and a
  [replacement](install.md#replacement), never a change in place. The core
  checks the members themselves (CLUSTERS-1, CLUSTERS-2).
- **OPENSHIFT-38** When a `controlPlane` entry is added to `spec.nodes` of an
  installed cluster, `apply` MUST block the cluster
  (`apply.immutable-field-changed`). See DEC-77.
- **OPENSHIFT-44** If a node entry leaves `spec.nodes` of an OpenShift cluster
  while its Machine stays declared, `validate` MUST refuse the cluster
  (`openshift.invalid`). So a node never leaves and keeps its Machine
  ([a node that leaves](install.md#a-node-that-leaves)).
- **OPENSHIFT-48** For each `required` spread rule, Bootwright MUST prove that
  the nodes of that role fit on distinct hosts or sites, as asked, and verify
  the actual placement before an install or a join. It uses hardware
  identities and verified sites for physical hosts, and native scheduling
  constraints with the identities and sites of the underlying hosts for
  guests. An unsupported, unverifiable or unsatisfied rule blocks
  (`providers.host-not-ready`). A `preferred` rule permits co-location and
  reports the placement.

### Endpoints and names

- **OPENSHIFT-5** If an endpoint source does not fit the platform, as this
  table lists, `validate` MUST refuse the cluster (`openshift.invalid`).

  | Platform | Nodes | Endpoint sources accepted |
  | --- | --- | --- |
  | `baremetal`, `vsphere` | more than one | `cluster` only, and `apiInternal` has the address of `api` |
  | `none` | more than one | `external` or `loadBalancer` |
  | `none` | one | `node` or `external` |

- **OPENSHIFT-6** If a virtual IP of the `cluster` source is outside every
  machine network of the cluster, or `api` and `ingress` share an address of
  that source, `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-47** An omitted `apiInternal` MUST inherit the complete `api`
  endpoint, under its own name `api-int`. Each endpoint has one source
  (CLUSTERS-3): `cluster` and `external` give a literal address, `node` and
  `loadBalancer` none. Bootwright checks every resolved address again before
  the boot. A load balancer that got a second address needs a choice, never a
  silent new target.
- **OPENSHIFT-69** Under CLUSTERS-4, Bootwright MUST reserve the three endpoint
  names of the cluster for the cluster, and the effective FQDN of each node
  for its Machine. A managed `DNSServer` gets a record for each of them,
  `*.apps` included (SERVICES-24).

### Networking

- **OPENSHIFT-7** If the machine networks, the cluster network, the service
  network and the endpoint addresses are not of one address family,
  `validate` MUST refuse the cluster (`openshift.invalid`).
- **OPENSHIFT-77** `validate` MUST take omitted pod and service ranges from the
  defaults of the install address family for the overlap check of NETWORKS-29.
  It MUST also refuse a `hostPrefix` outside the pod prefix or the address
  width (`networks.invalid`).
- **OPENSHIFT-63** The installer builds the bridge `br-ex` on the interface of
  the default route, and OVN-Kubernetes owns the Open vSwitch of the node. So
  `validate` MUST refuse a node of this table
  (`openshift.node-network-unsupported`). A bridge on another interface is
  allowed.

  | Refused in the node's network configuration |
  | --- |
  | An `ovs-bridge`, `ovs-interface` or `ovs-port` interface |
  | An interface named `br-int` or `br-ex` |
  | A bridge that carries the interface of the install address, or has it as a port |
  | An install address that is not on the interface of the default route of its address family |
  | Default routes of that family on several interfaces |

- **OPENSHIFT-71** `validate` MUST refuse a node whose interface of the install
  address has an MTU smaller than `spec.config.ovnKubernetesConfig.mtu`
  plus 100 bytes of encapsulation (`openshift.ovn-mtu-exceeded`). An interface
  without an `mtu` takes the one of its VLAN base, else 1500.
- **OPENSHIFT-73** For an `addressPools` input (PACKAGES-53) whose pool lists
  `interfaces`, `validate` of the cluster MUST refuse with `bindings.invalid`:

  | Refused | When |
  | --- | --- |
  | `br-ex`, or an interface that carries a node's default route or install address | always |
  | Any listed interface | the cluster does not declare `config.ovnKubernetesConfig.gatewayConfig.routingViaHost: true` |
  | Any listed interface of an IPv6 pool | the cluster does not declare `ipForwarding: Global` |

- **OPENSHIFT-74** Bootwright MUST NOT read an interface name from a node, and
  MUST NOT set forwarding on an interface. The owner of the node network
  configuration does both.

### Platform

- **OPENSHIFT-75** The `config` schema of `openshift` MUST state the platforms
  of `config.platform` as exclusive alternatives. Then both views of
  `bootwright schema`, `authored` and `effective`, refuse a document that names
  two.
- **OPENSHIFT-70** When `config.platform` is not declared, Bootwright MUST take
  the first row that holds, in `validate` and in the installer inputs alike:

  | Cluster | Platform |
  | --- | --- |
  | One node, or endpoints of source `external` or `loadBalancer` | `none`: `platform: none` and no virtual IP in `install-config.yaml`, and no address is probed |
  | Every node is a machine of a vCenter server | `vsphere` |
  | Any other | `baremetal` |

- **OPENSHIFT-60** For a cluster whose effective platform is `vsphere`,
  Bootwright MUST write `platform.vsphere` into `install-config.yaml` and no
  other platform. It makes no vCenter object for it. The machine API and the
  storage driver of the cluster then use the declared placement.

  | Field | Value |
  | --- | --- |
  | `apiVIPs`, `ingressVIPs` | The virtual IPs of the source `cluster` |
  | `vcenters` | One entry: server, port and datacenter of the nodes' vCenter |
  | `failureDomains` | One: `generated-failure-domain`, region `generated-region`, zone `generated-zone`, which are the installer's own names for a single domain |
  | Its topology | Datacenter (the inventory path without the leading `/`), compute cluster, datastore, resource pool and folder of the placement. Its only network is the portgroup that carries the install network untagged. |

- **OPENSHIFT-72** `validate` MUST refuse a `vsphere` cluster whose nodes use
  more than one placement, or whose install addresses are not on one portgroup
  that carries the install network untagged
  (`openshift.platform-unsupported`). Several failure domains need region and
  zone tags that Bootwright does not prove. A tagged install network cannot
  reach a machine that the cluster creates.

### Install inputs

- **OPENSHIFT-126** If an OpenShift cluster declares no `spec.ssh`, `validate`
  MUST refuse it (`openshift.invalid`). Every node gets that key, and the
  member login uses it (OPENSHIFT-83).
- **OPENSHIFT-127** If `spec.version` of an OpenShift cluster is not
  `<major>.<minor>.<patch>`, `validate` MUST refuse it (`openshift.invalid`).
- **OPENSHIFT-9** Bootwright MUST derive the installer inputs only from the
  pinned `blueprint` commit, the install version and the versions of the
  Secrets that the cluster names.
- **OPENSHIFT-12** Bootwright MUST give the pull secret, the SSH key, the trust
  bundles, the registry logins, the proxy login and the vCenter login to the
  installer only in its input files (SECRETS-3). The frozen request names only
  the Secret. No value enters an event, a log or Git.
- **OPENSHIFT-8** Where `spec.security.diskEncryption` is declared, Bootwright
  MUST refuse a node whose Machine has no TPM 2.0 that keeps its state, before
  any change (`openshift.invalid`).
- **OPENSHIFT-11** Where `spec.security.fips.enabled` is `true`, Bootwright
  MUST set FIPS mode in the installer inputs. The installer for it is in
  [releases](releases.md#fips).
- **OPENSHIFT-58** If `spec.security.fips.enabled` is `true` and the Secret of
  `spec.ssh.keyPairRef` generates an `ed25519` key, also by
  default, `validate` MUST refuse the cluster
  (`openshift.fips-key-incompatible`). The installer refuses `ssh-ed25519` in
  FIPS mode. `rsa` and `ecdsaP256` pass.
- **OPENSHIFT-80** The key of `spec.ssh.keyPairRef` MUST count as a cluster key
  in SECRETS-9 and SECRETS-70: no Environment, Machine or other cluster has it.
  See DEC-130.
- **OPENSHIFT-57** Where `spec.ntp` selects time servers, Bootwright
  MUST pass them to the installer as additional sources, and write one chrony
  `MachineConfig` per present role into the install-time manifests:
  `99-master-bootwright-chrony`, and `99-worker-bootwright-chrony` when the
  cluster has a `worker` or `infra` node. Its `/etc/chrony.conf` names only
  the selected servers, so no node keeps the public pool.
- **OPENSHIFT-64** Where `spec.egressProfileRef` selects an external
  Proxy with `credentialsRef`, Bootwright MUST write its username and
  password, percent-encoded, into the `proxy` URLs of `install-config.yaml`
  and into the proxy settings of the image build, in private files
  (SECRETS-3). The values come from the `usernamePassword` Secret when the
  build runs. A Secret that lacks a part makes the step wait. A Proxy with
  `unverified` TLS is refused.
- **OPENSHIFT-78** The `proxy.noProxy` list MUST hold, in this order: the
  entries of the profile (`*.example.test` as `.example.test`),
  `.<cluster>.<base domain>`, and each CIDR of the machine networks. A lone `*`
  stays alone. Bootwright adds no cluster or service network, `api-int`,
  `.svc` or `.cluster.local`: the network operator of the cluster adds them.
- **OPENSHIFT-65** For a `vsphere` cluster, Bootwright MUST write the username
  and password of the `spec.config.vCenterCredentials` Secret of the nodes'
  vCenter into `platform.vsphere.vcenters`. The values come from that
  `usernamePassword` Secret when the build runs, as files lent to that build
  only. A Secret that lacks a part makes the step wait. The provider's own
  login never goes to a cluster.
- **OPENSHIFT-79** Bootwright MUST add the `trustBundleRef` of that vCenter,
  when it declares one, to the additional trust bundles of the cluster.

The boot image and the work folder then hold the vCenter login. OPENSHIFT-14
to OPENSHIFT-18 protect them. An image staged on a datastore holds that login
and the pull secret until the install ends. Until then, anyone who can browse
the datastore can read them.

### After the install

- **OPENSHIFT-34** When the install is complete, Bootwright MUST put the
  declared `labels` and `taints` on each node, once.
- **OPENSHIFT-35** Bootwright MUST give each `infra` node the label
  `node-role.kubernetes.io/infra` with the declared labels, and MUST NOT add a
  taint for that role. A value that the node entry declares for that key stays
  as declared.
- **OPENSHIFT-36** If a node already has another value for a declared label or
  taint key, Bootwright MUST NOT overwrite it and MUST block the `placement`
  step (`safety.foreign`).
- **OPENSHIFT-61** When Bootwright verifies an installed cluster, it MUST
  record these access facts (STATE-81), which the `facts` of the
  implementation list. The declared names fix the URLs. It MUST NOT record the
  password. No fact has a `fingerprint`.

  | `name` | `value` | `detail` | `secret` |
  | --- | --- | --- | --- |
  | `api`, `apiInternal`, `console` | The URL of [Endpoints](#endpoints) | | |
  | `node`, one per declared node | Its host name | `controlPlane`, `worker` or `infra` | |
  | `login` | `kubeadmin` | The produced part, `kubeadmin-password` | `KubernetesCluster/<name>`, which produced it |

After the install, the cluster operators manage node labels, time sources, the
kubelet and trust, and a GitOps owner manages only what was transferred to it
(CLUSTERS-16). The fields for these settings are `initial`,
`config.pullSecretRef` too: a new pull secret is only a note for an installed
cluster.

### Logins and trust of a running cluster

- **OPENSHIFT-49** Bootwright MUST resolve vCenter credentials by provider and
  named vCenter: exactly one entry per vCenter that a `vsphere` cluster uses,
  and no unrelated entry. While Bootwright manages the cluster, only it
  changes the vendor's existing Secret `kube-system/vsphere-creds`, and only
  in a verified `trust/rotation.md` (SECRETS-35). Before, it verifies the
  recorded cluster, vCenter and Secret identities. It verifies every consumer
  after, and keeps working access through an interruption.
- **OPENSHIFT-81** During the renewal of a CA (SECRETS-58), Bootwright MUST
  have the rollout receipt of each running OpenShift cluster that trusts it
  before a serving certificate changes.
- **OPENSHIFT-82** After `recovery reconstruct --from-git`, an OpenShift cluster
  MUST stay `unknown` until the operator stores a saved administrator
  kubeconfig with `secret set --of KubernetesCluster/<name>`. Then Bootwright
  verifies the mark and the identity before it takes the cluster back.
- **OPENSHIFT-76** A `GitOpsBinding` without `admin` MUST be refused when it
  names an OpenShift `Role`, which has its own API group, like any other RBAC
  kind (`engine.invalid`, ENGINE-46).

### A cluster that others run

- **OPENSHIFT-128** For a cluster with `managed: false`, `observe` MUST answer
  `present` only when the API has the `ClusterVersion` `version` with a
  `clusterID` (CLUSTERS-31). It reads the facts from the API itself, without a
  client program: `apiURL`, `kubernetesVersion`, and `appsDomain` from
  `ingresses.config.openshift.io/cluster`. It gives no `clients`, and asks for
  no recorded install and no owner mark.

### Sessions

- **OPENSHIFT-83** The implementation MUST give the account `core` with the
  cluster's node SSH key as the member login (ACCESS-3).
- **OPENSHIFT-85** The implementation MUST name no administration member. So
  `cluster rsh` and `cluster exec` without `--node` use the first member
  Machine by name (ACCESS-25).
- **OPENSHIFT-84** The implementation MUST list the clients `oc` and
  `kubectl`, in this order, both of the cluster's version. So
  `cluster client --name <cluster> -- <args>` runs `oc`, and `--client kubectl`
  runs `kubectl`. ACCESS-27 holds for both, so `oc login` and `oc logout` are
  refused.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The cluster and its nodes | The vendor's graceful shutdown and restart; node power with the provider's tool | The cluster renews its certificates. After a long stop, `oc adm certificate approve`. | `oc adm upgrade`, or the release folder in Git (`openshift-release`) | `cluster-backup.sh` before; the vendor's etcd restore |
| Each operator that OLM installed | OLM keeps it running | Nothing to renew | The version in Git, then `InstallPlan.spec.approved: true` | The same content from Git |
| The releases in a mirror Registry | With the Registry | Nothing to renew | `oc-mirror --v2` of the next release before the upgrade | `oc-mirror --v2` again |
| The vCenter login of a `vsphere` cluster | Nothing to start | Replace `kube-system/vsphere-creds`, then redeploy `kube-controller-manager` | Nothing to upgrade | The same |

Vendor documents: [Graceful
shutdown](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/backup_and_restore/graceful-shutdown-cluster),
[Updating
clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index),
[etcd backup and
restore](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index),
[Administrator tasks for
Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators),
[oc-mirror plugin
v2](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/about-installing-oc-mirror-v2),
[Modify the vSphere configuration](https://access.redhat.com/solutions/6677901).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `openshift.invalid` | refused | OPENSHIFT-2, OPENSHIFT-3, OPENSHIFT-5, OPENSHIFT-6, OPENSHIFT-7, OPENSHIFT-8, OPENSHIFT-44, OPENSHIFT-50, OPENSHIFT-126, OPENSHIFT-127: the topology, an endpoint, a network, the TPM for disk encryption, the channel, a node entry removed without its Machine, the node login or the version | Correct the field that the message names, then run `bootwright validate`. |
| `openshift.node-network-unsupported` | refused | OPENSHIFT-63 | Remove the Open vSwitch interfaces, the reserved names and the bridge over the install interface. Give the install address the interface of the single default route. Then run `bootwright validate`. |
| `openshift.ovn-mtu-exceeded` | refused | OPENSHIFT-71 | Set `spec.config.ovnKubernetesConfig.mtu` to at most the interface MTU minus 100, or raise the interface MTU. Then run `bootwright validate`. |
| `openshift.platform-unsupported` | refused | OPENSHIFT-72 | Put every node of the `vsphere` cluster on one placement, and its install address on the untagged network of one portgroup. Then run `bootwright validate`. |
| `openshift.fips-key-incompatible` | refused | OPENSHIFT-58 | Declare `keyType: rsa` or `ecdsaP256` on the Secret of `spec.ssh.keyPairRef`, then run `bootwright validate`. |

## Kinds

- `KubernetesCluster`
- `KubernetesCluster/implementation.yaml`: the implementation, with the
  `config` of `openshift` and its `facts`. The facts are what a playbook or
  another object can read of a cluster.
