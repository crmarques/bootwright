# Planning corpus focused inputs

Every corpus proof in `cmd/bootwright` (the reference-edge catalog, the
reference-field rule, the destroy inverse, the restore chain and the capability
contract suite) plans the planning corpus: every tracked example and every
directory here, through `lifecycle.PlanOffline`
(`planning_corpus_linux_amd64_test.go`). A focused input exists to plan what no
example needs to show an operator.

## Layout

Each directory is one input, named as the corpus reports it:

- `state/` holds desired state, read as an input directory is read.
- `corpus.yaml` declares, in closed fields:
  - `base`: a tracked example the state is read over, if any;
  - `omit`: files of the base, by path under it, left out of the input;
  - `refuses`: each diagnostic admission or the engine must refuse the input
    with, by `code` and refused subject (`kind`, `name`, `field`), or by
    `message` for a diagnostic that names no object.

An input refused other than as listed fails, a listed code with another subject
fails, and a listing the input no longer meets fails as stale. A tracked
example's listing is in `exampleRefusals`.

## Inputs

| Input | What it witnesses |
| --- | --- |
| `env-ha-shape` | The ha-reference template's shape, anonymized (`TestEnvHaShapeKeepsEveryClass` lists its classes). |
| `physical-tiebreaker-signon` | A stretched Ceph cluster on installed physical hosts with a provided tiebreaker (update, hostname, registration and time), a CephSignOn and a CephConsumer naming no object gateway, reduced from `env-ha-shape` with a tiebreaker its lifecycle key already reaches, which the removal walk applies and destroys whole. |
| `services-on-installed-machine` | Every managed service kind on a Machine Bootwright installs, behind its managed firewall. |
| `services-over-ssh` | Every managed service kind on an OS-ready Machine reached over SSH. |
| `artifact-server-through-mirror` | An ArtifactServer pulling a public image through the managed image mirror. |
| `ceph-filesystem-smb` | A CephClient and a CephSMBResource bound to a whole CephFilesystem. |
| `ceph-filesystem-nfs` | A CephNFSExport bound to a whole CephFilesystem. |
| `ceph-object-gateway-pools` | A CephObjectGateway naming its index, data and data-extra CephPools. |
| `lab-rhel+provided-update-pin` | A provided update pinned to a hosted DVD profile. |
| `lab-physical+erase` | A bare-metal OpenShift node whose root disk is erased on removal through its `eraseImageRef`, so the cluster's media and installation order after its physical erase. |
| `lab-physical+agent-preflight` | A physical Agent node whose declared Linux preflight waits for the cluster's discovery media. |
| `lab-rhel+remote-provider` | A remote libvirt provider that waits for its host's hardware claim and firewall preparation. |
| `lab-sno-installed-mirror-host+registry` | An installed image mirror and a second Registry that pulls through it and listens on a managed bridge behind a firewall grant. |
| `lab-baremetal+discovery`, `lab-baremetal+erase`, `lab-rhel+*`, `libvirt-3-nodes-ceph-object+*` | The capability contract suite's inputs, one per binding no example declares. |

`env-ha-shape` declares its Ceph root disks explicitly: a discovered root needs
a recorded inventory answer, which the corpus does not supply yet, and
`lab-baremetal+discovery` lists that refusal. It also leaves out the template's
controller tool source from the artifact catalog, which planning reads from the
controller's catalog.

The reference-edge tests also plan the disk-discovery fixtures with a synthetic
inventory so they can check dependencies unavailable in a fresh offline plan.
The same tests plan a variant of `lab-rhel` with an emulated BMC exposed through
the controller's managed firewall to check the publisher's exact port grant.

## Invented values

Every name, address and domain here is invented; none comes from an operator's
value file. `TestThePlanningCorpusHoldsNoRealLookingValue` reads every YAML
document and comment here, and every plan golden under `../plans`, line by
line. It admits addresses in the documentation, loopback and link-local ranges,
the private proxy-bypass supernets `10.0.0.0/8`, `172.16.0.0/12` and
`192.168.0.0/16` exactly, and CIDR prefixes under a `cidr`, `clusterNetwork`,
`machineNetwork` or `serviceNetwork` key within the OpenShift default networks
`10.128.0.0/14` and `172.30.0.0/16`; a host address there is refused. A name of three labels or more, or of two
whose last label is a public, country or internal (`.corp`, `.intra`, `.internal`,
`.lan`, `.local`) suffix, is a domain and must end in the
reserved `.test`, `.example`, `.invalid`, `.localhost`, `example.com`,
`example.net` or `example.org`, or be one of these reviewed public hosts:
`bootwright.io`, `docker.io`, `cp.icr.io`, `icr.io`, `quay.io`,
`registry.access.redhat.com` and `registry.redhat.io`; a Ceph service, resource
type, zone pool or NVMe-oF name is not unless it ends in a public suffix. A MAC
(colon, dash, dotted or, under a `mac` key, bare) is in the documentation block
`00:00:5e:00:53:00/24` or locally administered, a `/dev/disk/by-id/` path names
a `wwn-0x50000000000000nn` or `wwn-0x60000000000000nn` identifier or one with `EXAMPLE-`, a `serialNumber` starts with
`EXAMPLE-` or `SYNTHETIC-`, a `wwn` has the form `0x60000000000000nn`, and a
`release` skips the address check only when it is a version of at most three
parts. A new public host
needs a review and a line in `corpusReviewedHosts`.
