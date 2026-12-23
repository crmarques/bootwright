# The first Ceph package call refuses before it solves

The host package phase (`cephadm`, `ceph-common`, the licence package, their
dependencies) installs from a frozen repository and a platform source
([CEPH-29, CEPH-43 and CEPH-93](../../specs/base/ceph.md#build)). These
vendor and platform facts each refused only on a real host.

| Symptom | Cause | Where it is handled |
| --- | --- | --- |
| `native-refusal:packages` within seconds, no `decision.json` written | Every `createrepo` comps file opens with a `<!DOCTYPE comps PUBLIC ...>` prolog. A metadata scan that refuses any `<!DOCTYPE` rejects every Red Hat tree. | [`ceph_package_sources.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_package_sources.py) admits that one prolog in comps members only. Internal subsets, `<!ENTITY`, other forms and `repomd.xml` still refuse. Bootwright never parses comps; the guest package manager does. |
| The `cephadm` transaction refuses, or the licence file disappears | The `cephadm` RPM's pre-transaction script refuses unless `ACCEPT_EULA` is nonempty. The licence RPM keeps its acceptance file only when `ACCEPT_EULA` equals `yes` or `y`, and `1` does not count. Listing the licence package first does not help, since pre-transaction hooks run before installation. | [`ceph_packages.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_packages.py) sets `ACCEPT_EULA=yes` for the transaction only, and only when `spec.vendor.license.accept` is true (CEPH-43). A false value refuses before any package or marker. |
| Every platform dependency fails its signature check on a fresh guest | The installer disables `gpgcheck` and imports no key, so the RPM database holds no vendor key, and DNF checks a local package with `rpmkeys --checksig`. | The packages phase imports every declared key of each signer role. RPM reports an already present key as success. The `platform` signer must hold the release key that signs BaseOS and AppStream. |
| The inherited crypto-policy proof refuses a hard link count | The crypto-policies package hard-links each `opensshserver.txt` into `back-ends/`. | The proof records each file's signed link count (`FILENLINKS`) and requires the installed count to equal it ([`ceph_crypto_policy.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_crypto_policy.py)). |
| `ImportError` in `scope_checks` before any repository access | A helper bundle for the package-only isolated loader omitted a module that scope validation imports. The isolated loader has no ambient collection path. | The transport and the closed loader carry the same complete source closure. Test under `python -I` and call the real validation. |
| `cephadm-ansible` is not found | DNF reads the full coordinate and does not append a missing release suffix such as `.el9cp` to `5.0.3-1`. | `spec.orchestration.preflightPackageVersion` requires the exact version-release ([field table](../../specs/base/ceph.md#cephcluster)). |

Further facts:

- The vendor's RPM URLs are public and need no registry key. The registry
  entitlement key authenticates the image registry only; do not infer a RHEL
  entitlement from it.
- `ceph-common` pulls many OS libraries. The vendor repository supplies a few
  adjuncts but is not a BaseOS or AppStream replacement, so solve the whole
  closure against the guest's RPM database and the platform source
  ([CEPH-93](../../specs/base/ceph.md#build)). That source is the install profile's
  `BaseOS` and `AppStream` repositories, or the Satellite content where the
  Entitlement declares one, so no Satellite is required.
- The `cephadm` RPM creates the `cephadm` system user, and its uninstall script
  runs `userdel -r cephadm`. Removing the package from a retained host is not a
  harmless cleanup.
- A guest refusal names the site that refused
  (`native-refusal:packages@ceph_package_sources.metadata_member:<line>`).
  Read the site before changing credentials or sources.
