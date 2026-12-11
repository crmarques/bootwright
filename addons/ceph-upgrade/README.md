# ceph-upgrade

This add-on moves a Ceph cluster to one release. One binding is one hop:
one upgrade from the running release to the next one. Hops of one cluster
are ordered with `afterRefs`.

## What it does

The add-on has one step, `upgrade`. It runs one playbook in two parts.

1. On every Ceph host, it moves the `cephadm` and `ceph-common` packages
   to `packagesVersion`. It uses the vendor's preflight playbook of
   `cephadm-ansible`, with its upgrade switch. The packages come from the
   repository that the Ceph cluster declares (`spec.packages.repository`),
   or from the vendor's repository when it declares none. A host that has
   that version already is not touched.
2. On one Ceph host with the `_admin` label, it checks that the host
   belongs to the cluster. When every daemon runs `image` already, it
   stops there. Otherwise it runs `ceph orch upgrade start --image`, and
   waits until `ceph orch upgrade status` shows that the upgrade ended
   and every daemon runs the image. It fails when cephadm stops the
   upgrade with an error.

The playbook is safe to run again. If an upgrade to the same image is in
progress, it waits for it. If that upgrade was paused, it resumes it.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `image` | values | string | yes | reaches Bootwright | The Ceph container image of the release of this hop, as a tag or a digest. |
| `packagesVersion` | values | string | yes | reaches Bootwright | The version and release of the `cephadm` and `ceph-common` packages of that release, for example `20.2.1-405.el9cp`, without an epoch. |

The playbook also reads two facts of the target cluster: its FSID and its
declared package repository.

## What it delivers

No capability and no outputs. When the step is done, every daemon of the
cluster runs `image`, and every Ceph host has the packages at
`packagesVersion`.

## What a removal leaves behind

Everything. A hop has no undo: cephadm does not go back to an older
release. The cluster keeps the release of the hop, and the hosts keep
their packages and the repository file that the vendor's playbook wrote.
Removing the binding only drops Bootwright's record of the hop.

## Limits

- A hop to an older image fails: cephadm refuses it.
- The add-on keeps the vendor's repository definition (the origin `ibm` of
  the preflight playbook) and its signature check. A declared repository
  replaces only its base address, so it must be a copy of the vendor's
  repository.
- The add-on sets no proxy and installs no CA on the Ceph hosts. Each host
  must already reach the repository with the DNF settings and the trusted
  CAs that it has.
- The preflight playbook comes from the `cephadm-ansible` package on each
  Ceph host. It names the vendor's major release; a hop to another major
  release needs a newer `cephadm-ansible` on the hosts first.
- The cluster must reach the image registry.
- The packages of every host move before the daemons. If one host fails,
  no daemon upgrade starts.
- The whole step has a time limit of six hours.
- Only one upgrade runs on a cluster at a time. If cephadm runs an upgrade
  to another image, the step fails.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The values of the example binding `ceph-upgrade-01` are invented. The tag
  v9.9.2-27650 and the packages version 20.2.1-433.el9cp must be replaced by a
  real pair of one IBM Storage Ceph release.
- The preflight playbook is /usr/share/cephadm-ansible/cephadm-preflight.yml
  from the RPM cephadm-ansible on each Ceph host. The current product uses the
  same path. The add-on runs it on each host as `ansible-playbook
  --connection=local --inventory=localhost, --extra-vars '<json>'
  cephadm-preflight.yml` from /usr/share/cephadm-ansible. Nobody has run it
  this way against localhost. Check that its "Variables validations" and "Run
  Preflight Checks" accept an inventory with only localhost and no `admin` or
  `clients` group.
- The variable names follow cephadm-ansible 5.0.3 and 5.0.4, whose defaults
  the current product captured: ceph_defaults_ceph_origin (values rhcs, ibm,
  community, custom, shaman), ceph_defaults_upgrade_ceph_packages (the upgrade
  switch), ceph_defaults_ceph_pkgs (default [cephadm, ceph-common]),
  ceph_defaults_configure_firewalld, set_insecure_registries. The names
  without the prefix, which the IBM documentation writes (`ceph_origin=ibm
  upgrade_ceph_packages=true`), are aliases there. Check the names again for
  another cephadm-ansible version.
- The add-on puts `cephadm-<packagesVersion>` and
  `ceph-common-<packagesVersion>` into ceph_defaults_ceph_pkgs, so that dnf
  installs that exact version and not the newest. Check that the vendor's
  install task passes that list to dnf as names with state latest under the
  upgrade switch. Check that no other task (for example "Install ceph-common
  on rhel") installs plain `ceph-common` at the newest version. The final
  assert of the playbook fails the step if a package overshoots or falls
  short.
- The origin ibm writes the repository of ceph_defaults_ceph_ibm_version
  (default 9 in 5.0.4). Check this. Check also that the upgrade switch moves
  only the Ceph packages, not the infrastructure packages (podman, lvm2,
  chrony, firewalld).
- ansible-playbook must exist on each Ceph host, because cephadm-ansible
  requires ansible-core. The vendor's collections ansible.posix and
  community.general must be installed with it. Check both.
- cephadm keeps /etc/ceph/ceph.conf and the client.admin keyring on every host
  with the _admin label, so a plain `ceph` command works there. Check this.
- `ceph orch upgrade check --image <image>` prints JSON by default with the
  key needs_update, and it lists only Ceph daemons that do not run the image.
  Check this.
- `ceph orch upgrade status` prints JSON by default with the keys in_progress,
  is_paused and message. A failed upgrade shows is_paused true with a message
  that holds "Error". Check this.
- `ceph orch upgrade start --image <same image>` during an upgrade to that
  image returns success ("in progress", or "Resumed" when paused). During an
  upgrade to another image it refuses. Check both.
- `ceph_defaults_ceph_ibm_repo_baseurl` replaces the base address of the
  repository that the origin `ibm` writes. The signature key and its check
  stay as the vendor defines them. Check that a declared repository that
  copies the vendor's repository works this way, also when the hosts cannot
  reach the vendor's key address.
