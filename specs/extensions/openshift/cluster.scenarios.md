# OpenShift clusters: scenarios

Rules: [OpenShift clusters](cluster.md).

### OPENSHIFT-S5 A control-plane node is added

Proves: OPENSHIFT-38.

- Given an installed `ocp-west`, and a commit that adds a `controlPlane` entry
  to `spec.nodes`
- When the operator runs `bootwright apply`
- Then `ocp-west` is blocked with `apply.immutable-field-changed`
- And the other objects continue

### OPENSHIFT-S9 Missing member and placement checks

Proves: OPENSHIFT-4, OPENSHIFT-39, OPENSHIFT-48.

- Given three control-plane guests with `required` host spread and only two
  eligible hosts
- When the operator applies the cluster
- Then Bootwright blocks it with `providers.host-not-ready` before the install
- And after the capacity is corrected, the deletion of the `Node` of a worker
  that joined before never authorizes a new join

### OPENSHIFT-S10 One source per endpoint

Proves: CLUSTERS-3, OPENSHIFT-6, OPENSHIFT-47.

- Given an API endpoint that names a load balancer address
- When the operator also gives a literal address
- Then validation refuses the ambiguous endpoint before the installation

### OPENSHIFT-S69 A conflicting DNS owner

Proves: OPENSHIFT-69.

- Given a node whose explicit FQDN equals the derived name of another node
- When the operator validates the blueprint
- Then validation names the competing declarations and refuses the installation

### OPENSHIFT-S15 A single node or a load balancer answers for the endpoints

Proves: OPENSHIFT-5, OPENSHIFT-22, OPENSHIFT-23, OPENSHIFT-47, OPENSHIFT-70.

- Given a single-node cluster with no `endpoints`, or a cluster whose endpoints
  name a load balancer address
- When the operator runs `bootwright apply`
- Then the DNS check before the boot expects the node address, or the load
  balancer address, for `api`, `api-int` and `apps`
- And no virtual IP is probed, because the installer holds none
- And the install config of a multi-node cluster behind an `external` or
  `loadBalancer` endpoint says `platform: none` with no virtual IP

### OPENSHIFT-S25 A node network the installer cannot carry

Proves: OPENSHIFT-63, OPENSHIFT-71.

- Given a cluster node whose template has a bridge over its install interface,
  or whose default route is on another interface than its install address, or
  two default routes of one family
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.node-network-unsupported` and names
  `spec.nodes[n].machineRef`
- And a bridge over another interface passes
- And `spec.config.ovnKubernetesConfig.mtu` above the MTU of the install
  interface minus 100 refuses with `openshift.ovn-mtu-exceeded`

### OPENSHIFT-S20 A cluster of vSphere machines

Proves: OPENSHIFT-12, OPENSHIFT-60, OPENSHIFT-65, OPENSHIFT-70.

- Given a multi-node cluster whose nodes are all machines of one vCenter
  placement, whose endpoints use `cluster` virtual IPs, and whose
  `spec.config.vCenterCredentials` names the vCenter login of the cluster
- When the operator runs `bootwright validate`, with or without
  `spec.config.platform.vsphere`
- Then validation passes
- When Bootwright builds the install image
- Then `install-config.yaml` holds `platform.vsphere` with both virtual IPs,
  the vCenter and its datacenter, and one failure domain with the topology of
  the placement and the install portgroup
- And no install config renders the cluster as `baremetal`
- And the frozen request, the events and the logs name the login Secret of the
  cluster and hold neither its user name nor its password

### OPENSHIFT-S27 A vSphere cluster across placements

Proves: OPENSHIFT-60, OPENSHIFT-72.

- Given a `vsphere` cluster whose control-plane nodes use two placements, or
  whose install address is on a tagged network of its portgroup
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.platform-unsupported` and names the
  node
- And no installer runs

### OPENSHIFT-S17 Nodes use only the selected time servers

Proves: OPENSHIFT-57.

- Given a cluster that selects one `NTPServer` in `spec.ntp`
- When the install inputs are built
- Then the manifests hold a chrony `MachineConfig` for each role present, which
  names only that server
- And a cluster of control-plane nodes only has no worker `MachineConfig`

### OPENSHIFT-S79 A cluster without a node login or a full version

Proves: OPENSHIFT-126, OPENSHIFT-127.

- Given an OpenShift cluster without `spec.ssh`, or with `version: "4.22"`
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.invalid` and names the field

### OPENSHIFT-S18 A FIPS cluster with an Ed25519 node key

Proves: OPENSHIFT-58.

- Given a cluster with `spec.security.fips.enabled: true` whose Secret of
  `spec.ssh.keyPairRef` generates the default key type
- When the operator runs `bootwright validate`
- Then validation refuses with `openshift.fips-key-incompatible` and names the
  field
- And no installer runs

### OPENSHIFT-S26 An authenticated installation proxy

Proves: OPENSHIFT-12, OPENSHIFT-64, OPENSHIFT-78.

- Given a cluster whose `EgressProfile` selects an external Proxy with a
  `usernamePassword` credential and the bypass `*.corp.example.test`
- When Bootwright builds the install image
- Then `install-config.yaml` carries the proxy URLs with the credential and the
  bypass `.corp.example.test`, the cluster domain and the machine networks
- And the frozen request, the events and the logs hold neither the user name
  nor the password

### OPENSHIFT-S16 An infra node installed with the cluster

Proves: OPENSHIFT-34, OPENSHIFT-35.

- Given a cluster whose `spec.nodes` holds an `infra` node with no `labels`
- When the install completes
- Then the node carries `node-role.kubernetes.io/infra` with an empty value and
  no taint

### OPENSHIFT-S11 A vCenter credential changes

Proves: OPENSHIFT-49.

- Given a running `vsphere` cluster with recorded vCenter and Secret identities
- When the credential changes and the UID of the Secret differs
- Then Bootwright refuses the write and keeps the existing credential

### OPENSHIFT-S72 Reaching a built OpenShift cluster

Proves: OPENSHIFT-61, STATE-81, STATE-82.

- Given `ocp-east` is built and verified
- When the operator runs
  `bootwright get --kind KubernetesCluster --name ocp-east --detailed`
- Then the block lists the `api`, `apiInternal` and `console` URLs, each node
  with its role, and the `kubeadmin` login with the object that holds its
  password
- And no value of a password, key or token appears in the output
