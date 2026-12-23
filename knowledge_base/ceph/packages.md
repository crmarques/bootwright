# The Ceph packages refuse to install on a real host

- **Rules:** CEPH-29, CEPH-43, CEPH-93, CEPH-118, CEPH-120, CEPH-169
- **Source:** IBM Storage Ceph and RHEL behaviour, each seen on a real host
  with the code on main
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_packages.py`, `ceph_package_sources.py`, `ceph_crypto_policy.py`)

| Symptom | Cause | What to do |
| --- | --- | --- |
| A metadata scan refuses every Red Hat tree | Every `createrepo` comps file opens with a `<!DOCTYPE comps PUBLIC ...>` prolog. | Admit that one prolog in comps files only. Keep refusing internal subsets, `<!ENTITY` and any DOCTYPE in `repomd.xml`. |
| The `cephadm` transaction refuses, or the licence file disappears | The `cephadm` RPM's pre-transaction script refuses unless `ACCEPT_EULA` is nonempty. The licence RPM keeps its acceptance file only when it is `yes` or `y` (`1` does not count). Installing the licence package first does not help: pre-transaction hooks run before installation. | Set `ACCEPT_EULA=yes` for that transaction only, and only when the licence is accepted. |
| Every platform dependency fails its signature check on a fresh guest | The guest's RPM database held no vendor key (the install had `gpgcheck` off), and DNF checks a local package with `rpmkeys --checksig`. | By default DNF does not check local packages at all; with `localpkg_gpgcheck=1` it takes no key for them. It takes one only for a package of a repository whose `gpgkey` names it: install from a repository definition (CEPH-169). The `platform` signer must be the release key that signs BaseOS and AppStream. |
| `cephadm-ansible` is not found | DNF reads the full coordinate and adds no missing release suffix such as `.el9cp` to `5.0.3-1`. | Declare the exact version-release. |

Further facts:

- The vendor's RPM URLs are public and need no registry key. The registry
  entitlement key authenticates the image registry only. It is no RHEL
  entitlement.
- `ceph-common` pulls many OS libraries. The vendor repository has a few
  adjuncts but does not replace BaseOS or AppStream. Solve the whole closure
  against the guest's RPM database and the platform source. No Satellite is
  needed for that.
- The `cephadm` RPM creates the `cephadm` system user, and its uninstall
  script runs `userdel -r cephadm`. Removing the package from a kept host is
  not a harmless cleanup.
- The crypto-policies package hard-links each `opensshserver.txt` into
  `back-ends/`. A file check that expects one link fails; compare with the
  signed link count (`FILENLINKS`).
- When a guest refuses, read where it refused before changing credentials or
  sources.
