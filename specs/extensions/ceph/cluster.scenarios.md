# Ceph clusters: scenarios

Rules: [Ceph clusters](cluster.md).

`ceph-stretch` is a `StorageCluster` of `ibm-ceph` with two data sites and a
tiebreaker.

### CEPH-S7 A service is referenced by its native key

Proves: CEPH-14, CEPH-70, CEPH-71, CEPH-116.

- Given the entry `ingress.rgw.default` selects `rgw.default` and takes a
  serving certificate from a Secret
- When the operator changes the order of `services` and previews the plan
- Then no service changes
- When a service is renamed without a change of its references, two services
  resolve to the same key, or a Secret targets `/spec/backend_service`
- Then validation refuses the cluster before any credential is read

### CEPH-S13 A service places hosts in a form that cephadm accepts but Bootwright does not

Proves: CEPH-4, CEPH-5, CEPH-10, CEPH-15, CEPH-115.

- Given a cluster none of whose Machines declares a `siteRef`, and a service
  that places `hosts` by their full names
- When the operator runs `bootwright validate` and `bootwright apply`
- Then both accept the service, and the cephadm specification lists the same
  host names
- Given instead that a service places `host_pattern`, `hosts` as `hostname`
  objects, no placement, or a host that is no Ceph host of the cluster
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and the
  field path, and nothing runs on a Ceph host
- Given instead a service of type `smb`, `iscsi` or `cephfs-mirror`
- Then `bootwright validate` refuses it with `ceph.invalid`
- Given instead that the install address of a Ceph host lies outside every
  Network of `networks.publicRefs`, although another address of it lies inside
- Then `bootwright validate` refuses the host with `ceph.invalid`

### CEPH-S15 A declared CephX key type

Proves: CEPH-81, CEPH-82, CEPH-124.

- Given `spec.config.cephx.keyType: aes256k`
- When the operator runs `bootwright apply`
- Then the cluster request carries the key type, and Bootwright records the
  cluster `done` only after every native auth key proves type 2 with a 32-byte
  secret
- Given instead that a key of another type exists
- Then the step of the cluster fails with the reason `cephx-policy`, the
  cluster stays owned and the cipher policy of the monitors is unchanged
- Given instead a key type other than `aes256k`
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S16 An auxiliary image that a disconnected site cannot pull

Proves: CEPH-83, CEPH-117.

- Given a cluster of `ibm-ceph` that places a `grafana` service and an
  `ingress` service, and whose `spec.registry` declares a mirror or
  `NeverContactSource`
- When `spec.config.auxiliaryImages` lacks `grafana`, `haproxy` or `keepalived`
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and names
  the missing image, and nothing runs on a Ceph host
- Given instead that the source pulls straight from the vendor registry
- Then `bootwright validate` accepts the cluster without those images
- Given instead an entry `loki` that no service of the cluster needs
- Then `bootwright validate` refuses it with `ceph.invalid`

### CEPH-S44 A cluster of the upstream release

Proves: CEPH-43, CEPH-117.

- Given a cluster of `ceph` that places a `grafana` service, with a canonical
  Registry other than `cp.icr.io` and no mirror
- When `spec.config.auxiliaryImages` lacks `grafana`
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and names
  the missing image
- When the operator declares the image and runs `bootwright apply`
- Then Bootwright asks for no licence and accepts none on any Ceph host

### CEPH-S18 A small lab sets its pool and memory defaults

Proves: CEPH-85, CEPH-86, CEPH-125.

- Given `spec.config.options.global` with both pool defaults `"2"`, and
  `spec.config.options.osd` with autotuning `"false"` and a target of
  `"4294967296"`
- When the operator runs `bootwright apply`
- Then the bootstrap configuration carries the four options, and the cluster is
  `done` only after the configuration database and each running OSD show them
- Given instead an option of `spec.config.options` that the table does not
  list, or a target below 2 GiB
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S19 A stretch cluster that cannot survive the loss of a site

Proves: CEPH-87, CEPH-88, CEPH-89, CEPH-90.

- Given a stretch cluster whose `mgr` service places hosts at one data site only
- When the operator runs `bootwright validate`
- Then the cluster is refused with `ceph.invalid`, and so is a `count` of 2 over
  two hosts at each site
- Given instead an `nfs` or `nvmeof` service, one `rgw` ingress that places
  hosts at one site, or two ingress services for one `rgw` service
- Then each is refused with `ceph.invalid`
- Given instead that the OSD data disks of one data site declare a smaller
  total `sizeBytes`
- Then the cluster is refused with `ceph.invalid` before any host changes

### CEPH-S67 The hosts of a stretch cluster have full names

Proves: CEPH-23, CEPH-174, CEPH-175.

- Given a stretch cluster whose hosts report names like
  `ceph-dc1-01.example.test`
- When the operator runs `bootwright apply`
- Then the CRUSH map holds each OSD in a bucket like `ceph-dc1-01`, under the
  site of its host, before stretch mode is on
- Given instead that an OSD lies under no site, or that the weights of the sites
  differ
- Then the step fails with `stretch-weight`, and stretch mode stays off
- Given instead an installed host `node-01`, and a `provided` tiebreaker with
  the `hostname` `node-01.dc3.example.test`
- When the operator runs `bootwright validate`
- Then the cluster is refused with `ceph.invalid`, which names both hosts

### CEPH-S33 An OSD on a disk that a virtual machine cannot prove

Proves: CEPH-105, CEPH-106, CEPH-114.

- Given a Ceph host on a virtual Machine whose `osd` service names `/dev/vdb`, a
  disk of the profile without `config.media`
- When the operator runs `bootwright validate`
- Then it refuses with `ceph.invalid` and names the disk
- Given instead an `osd` service on a provider that gives a data disk no
  identity before the machine exists, or a Ceph host on a provider that has no
  data disks
- Then `validate` refuses with `ceph.invalid` and names the provider
- Given instead a physical Ceph host with the receipts of its `BareMetalHost`,
  root disk and host key
- Then its host request is physical and carries the hardware proof of those
  receipts, and a receipt of another identity is refused

### CEPH-S40 A one-host Ceph cluster for a lab

Proves: CEPH-1, CEPH-110, CEPH-111, CEPH-112, CEPH-126.

- Given a Ceph cluster with `spec.config.singleHostDefaults: true`, one host
  that is the bootstrap host, and `osd` services that select two data disks of
  that host
- When the operator runs `bootwright apply`
- Then the bootstrap passes `--single-host-defaults`, and the cluster is `done`
  only after the configuration database shows the four options of CEPH-126
- And a replicated `StoragePool` without `size` has a size of 2
- Given instead a second host, a `stretch` declaration, only one selected data
  disk, or a pool with a placement policy or erasure coding
- Then `bootwright validate` refuses the cluster or the pool with `ceph.invalid`

### CEPH-S41 Private monitoring fields

Proves: CEPH-13.

- Given a Grafana initial password or nested SNMP credentials in a service
- When the operator validates the blueprint
- Then validation refuses the service without printing the supplied value

### NETWORKS-S7 A Ceph cluster network that overlaps its public network

Proves: NETWORKS-28.

- Given `ceph-stretch` with `networks.publicRefs` that name `ceph-public`
  (`198.51.100.0/24`) and `networks.privateRefs` that name `ceph-cluster`
- And `ceph-cluster` changed to `198.51.100.128/25`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `ceph.invalid`
- And the message names `ceph-stretch`, `ceph-cluster` and `ceph-public`

### CEPH-S63 A cluster without a first administrator

Proves: CEPH-166.

- Given a `StorageCluster` with `extension: ibm-ceph` and without
  `spec.adminRef`, `spec.ssh` or `spec.registry`
- When the operator runs `bootwright validate`
- Then validation refuses with `ceph.invalid` and names the missing field
- And no host is installed
