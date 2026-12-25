# The Ceph packages refuse to install on a real host

- **Rules:** CEPH-29, CEPH-28, CEPH-43
- **Source:** seen on RHEL 9 hosts with IBM Storage Ceph 9, except where marked
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_packages.py`

| Symptom | Cause | What to do |
| --- | --- | --- |
| The `cephadm` transaction is refused in `%pretrans` | The script of the package refuses unless `ACCEPT_EULA` is set. The licence package keeps its acceptance only for `yes` or `y`, not for `1`. To install the licence package first does not help. | `ACCEPT_EULA=yes` in the environment of this one `dnf` run, and only when the licence is accepted |
| `dnf` cannot verify the signature | A new RHEL host has no key of IBM. For a local package file, `dnf` takes no key at all. | A repository file with `gpgcheck=1` and `gpgkey=` |
| The version is not found | The public table of IBM shortens versions: `5.0.2-1` is `5.0.2-1.el9cp`. The epoch differs between packages (2 for `cephadm`, 1 for `cephadm-ansible`), and a wrong one finds nothing. | The full version and release, without the epoch |
| Packages of RHEL are missing | The repository of IBM has no BaseOS or AppStream. | The repositories of RHEL must work first. |
| `dnf` wants to lower a version | The host was updated from a newer source than the declared one. | One source for the system. Never lower a version. |
| The fetch of the vendor's `.repo` file times out | A proxy answers slowly. | Write the repository file yourself. |
| OSDs with a TPM do not work after a small install | `tpm2-tss` is only a weak dependency. `%packages --exclude-weakdeps` leaves it out (read, not seen). | Install `tpm2-tss` where OSDs use `tpm2: true`. |

## What is needed, and what is not

- The repository of IBM is public. The entitlement key is only for the image registry
  `cp.icr.io`. It is no RHEL entitlement.
- `podman`, `lvm2`, `chrony`, `python3`, and `cryptsetup` for encrypted OSDs.
  `cephadm-ansible` is not needed: its preparation installs packages without a version.
- Only the bootstrap host needs the `cephadm` package. The manager puts its own copy on
  each host, below `/var/lib/ceph/<fsid>/cephadm.<sha256>`. With the package on every
  host the removal is easier, because it runs on each host.
- `ceph-common` is not needed: `cephadm shell -- ceph ...` has the client.
- Packages with daemons (`ceph-mon`, `ceph-osd`, `ceph-mgr`, `ceph-mds`, `ceph-radosgw`)
  must be absent.
- Upstream Ceph: `cephadm add-repo` turns on EPEL. Write the repository file yourself.
  The repositories of CentOS Stream conflict on `openssl-fips-provider`.

## The account `cephadm`

The package creates the user `cephadm`, and its removal runs `userdel -r cephadm`. Do
not use this name for an account of your own, and leave the package on a host that you
keep.
