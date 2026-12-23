# Ceph cluster build: scenarios

Rules: [Ceph cluster build](build.md).

`ceph-stretch` is a `StorageCluster` of `ibm-ceph` with seven Ceph hosts:
three at each of two data sites and the tiebreaker `ceph-dc3-arbiter`. Its
bootstrap host is `ceph-dc1-01`.

### CEPH-S1 First build of a stretched cluster

Proves: CEPH-23, CEPH-25, CEPH-27, CEPH-30, CEPH-32, CEPH-40.

- Given `ceph-stretch`, and its seven Machines `done`
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright records a new FSID and prepares the seven Ceph hosts in
  parallel
- And it bootstraps on `ceph-dc1-01`, writes the owner mark, adds the Ceph
  hosts, applies the core services and enables stretch mode
- And it records the cluster `done` when the health is `HEALTH_OK`

### CEPH-S2 A Ceph host that holds another cluster

Proves: CEPH-26.

- Given `ceph-dc2-03` holds `/var/lib/ceph/<fsid>` of another FSID
- When the operator runs `bootwright apply`
- Then `ceph-stretch` is blocked with `safety.foreign`, and nothing on
  `ceph-dc2-03` changes

### CEPH-S9 A declared OSD disk holds other data

Proves: CEPH-37, CEPH-39.

- Given a declared OSD disk of `ceph-dc2-03` holds an LVM volume that is not of
  the recorded FSID
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright records an intent that names the Machine and the disk, and
  proves the identity of both
- And it blocks the cluster with `ceph.disk-not-empty` and does not clear the
  disk

### CEPH-S11 The bootstrap is interrupted before the owner mark

Proves: CEPH-25, CEPH-32, CEPH-73, CEPH-74.

- Given the controller stopped after `cephadm bootstrap` created the cluster,
  with its FSID and request recorded and no owner mark
- When the operator runs `bootwright apply` again
- Then the cluster is not `foreign`, and Bootwright resumes under the recorded
  FSID
- And it writes the owner mark before any other step of the cluster acts
- Given instead that the cluster carries an owner mark of another context
- Then Bootwright reports `safety.foreign` and changes nothing on the cluster
- Given instead that no Ceph host answers with the recorded FSID and the
  bootstrap cannot resume
- Then Bootwright blocks the cluster with `safety.unknown-state` and starts no
  second bootstrap

### CEPH-S12 An encrypted OSD on a host without cryptsetup

Proves: CEPH-79.

- Given a Ceph host whose root disk is not encrypted, so the operating system
  lacks `cryptsetup`, and an `osd` service with `encrypted: true` placed on
  it
- When the operator runs `bootwright apply`
- Then the package step of the host installs `cryptsetup` from the same sources
  as `cephadm`, and the OSD is created encrypted
- Given instead a host that no encrypted OSD is placed on
- Then Bootwright installs no `cryptsetup` on it

### CEPH-S17 A provided Ceph host with its own name

Proves: CEPH-33, CEPH-84, CEPH-122.

- Given the tiebreaker is a `provided` Machine whose system reports
  `arbiter.dc3.example.test`, and its host entry declares that `hostname`
- When the operator runs `bootwright validate` and `bootwright apply`
- Then a service may place it by that name or by its Machine name, the cephadm
  specification lists `arbiter.dc3.example.test`, and Bootwright adds the host
  under that name
- Given instead that the system reports another name
- Then the step of the cluster refuses the host with `hostname-mismatch` before
  it is added
- Given instead a `hostname` on a Machine that Bootwright installs
- Then `bootwright validate` refuses the cluster with `ceph.invalid`

### CEPH-S21 A Ceph host with no Satellite

Proves: CEPH-93, CEPH-118, CEPH-120, CEPH-169.

- Given Ceph hosts that a `MachineOS` installs from the media, registers to no
  Satellite and gives `repositories.configure` entries for a `BaseOS` and an
  `AppStream` tree that the operator hosts
- When the operator runs `bootwright apply`
- Then each host installs `cephadm` and its dependencies from those two
  repositories and the Ceph repository, after the supplied keys verify every
  package
- And on a host whose RPM keyring was empty, DNF takes the supplied keys from
  the repository definition, checks each package again and installs it
- Given instead a `MachineOS` whose `config.subscription` declares a
  `satellite`
- Then the content of the Satellite is the platform source
- Given instead a `MachineOS` with neither a Satellite nor both repositories,
  even if the host registers to Red Hat's hosted service
- Then `bootwright validate` refuses the cluster with `ceph.invalid` and names
  the `MachineOS`

### CEPH-S32 A lab cluster on virtual machines

Proves: CEPH-105, CEPH-106, CEPH-107, CEPH-108, CEPH-123.

- Given three `install` Machines that their provider creates, whose machine
  profile declares two data disks with `config.media: ssd`, and an `osd`
  service whose paths are `/dev/sdb` and `/dev/sdc`
- When the operator runs `bootwright validate`
- Then the cluster validates, and its declared OSD capacity is the `sizeGiB` of
  the two disks
- When the operator runs `bootwright apply` after the three Machines are `done`
- Then each host request names `/dev/sdb` and `/dev/sdc` with the serials that
  the provider gave the disks and is not physical, and the host proves each
  serial at its path before cephadm receives the SCSI name of the disk
- And the apply lists one `data-loss` effect per OSD disk that names the
  Machine and its serial
- When the operator later runs `bootwright destroy`
- Then the cluster is removed on its running guests before any Machine

### CEPH-S42 Images from a vendor registry

Proves: CEPH-41, CEPH-45, CEPH-117.

- Given an external Registry `ceph-vendor` at `https://cp.icr.io` with the IBM
  entitlement, no managed Registry, and a cluster of `ibm-ceph` whose
  `spec.registry` names `ceph-vendor` with no mirror
- When the operator runs `bootwright apply`
- Then the plan has no step for the Registry
- And the Ceph hosts log in to `cp.icr.io` with the IBM entitlement and pull the
  daemon and auxiliary images from it, through the egress profile of the
  cluster

### CEPH-S66 The registry login of a Ceph host

Proves: CEPH-168, CEPH-176.

- Given a cluster whose Registry asks for a login
- When the operator runs `bootwright apply`
- Then each Ceph host holds the login in `/etc/ceph/podman-auth.json`, which
  only root can read, before its first pull
- And no process on a Ceph host has the password as an argument, and no log of
  the cluster holds it
- And `ceph config-key ls` shows no `mgr/cephadm/registry_credentials`
- When the operator stores a new login and runs `bootwright apply`
- Then each Ceph host holds the new one
- When the operator destroys the cluster
- Then no Ceph host holds a login
- And the same holds when the removal was cut after the purge of a host and ran
  again, and when the build had stopped before the bootstrap

### CEPH-S64 Images of IBM through a private registry

Proves: CEPH-167, CEPH-41, SERVICES-50, SERVICES-66.

- Given a managed Registry `image-mirror`, the external Registry `ceph-vendor`
  at `https://cp.icr.io`, and a cluster of `ibm-ceph` whose `spec.registry`
  names `ceph-vendor`, `NeverContactSource` and the mirror `image-mirror`
- When the operator runs `bootwright apply`
- Then the plan fills `image-mirror` before the first step on a Ceph host
- And it holds the daemon image and every declared auxiliary image under the
  path and with the digest that they have at `cp.icr.io`
- And no Ceph host opens a connection to `cp.icr.io`
- And a second `apply` copies nothing

### TRUST-S11 The Ceph package keys are missing

Proves: TRUST-42.

- Given `/etc/bootwright/trust/rpm/platform` on the controller holds no `.asc`
  file
- When the operator runs `bootwright apply` and the plan installs
  `ceph-stretch`
- Then Bootwright blocks the step of the cluster with
  `compatibility.source-unknown`
- And no Ceph host gets a package or a key
