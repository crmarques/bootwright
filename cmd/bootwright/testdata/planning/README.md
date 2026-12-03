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
| `env-ha-shape` | The environment-ha template's shape, anonymized (`TestEnvHaShapeKeepsEveryClass` lists its classes). |
| `services-on-installed-machine` | Every managed service kind on a Machine Bootwright installs, behind its managed firewall. |
| `services-over-ssh` | Every managed service kind on an OS-ready Machine reached over SSH. |
| `artifact-server-through-mirror` | An ArtifactServer pulling a public image through the managed image mirror. |
| `ceph-filesystem-smb` | A CephClient and a CephSMBResource bound to a whole CephFilesystem. |
| `ceph-filesystem-nfs` | A CephNFSExport bound to a whole CephFilesystem. |
| `lab-rhel+provided-update-pin` | A provided update pinned to a hosted DVD profile. |
| `lab-baremetal+discovery`, `lab-baremetal+erase`, `lab-rhel+*`, `libvirt-3-nodes-ceph-object+*` | The capability contract suite's inputs, one per binding no example declares. |

`env-ha-shape` declares its Ceph root disks explicitly: a discovered root needs
a recorded inventory answer, which the corpus does not supply yet, and
`lab-baremetal+discovery` lists that refusal. It also leaves out the template's
controller tool source from the artifact catalog, which planning reads from the
controller's catalog.

## Invented values

Every name, address and domain here is invented; none comes from an operator's
value file. `TestThePlanningCorpusHoldsNoRealLookingValue` admits only
addresses in the documentation, private, loopback and link-local ranges, domains
under the reserved `.test`, `.example`, `.invalid` and `.localhost` names, and
these reviewed public hosts: `bootwright.io`, `cp.icr.io`, `icr.io`, `quay.io`,
`registry.access.redhat.com` and `registry.redhat.io`. A new public host needs
a review and a line in `corpusReviewedHosts`.
