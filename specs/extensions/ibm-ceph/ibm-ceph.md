# IBM Storage Ceph

- **Extension:** `ibm-ceph`
- **Implements:** `StorageCluster`, `StorageObject`; extends `ceph`
- **Owns:** What IBM Storage Ceph has beside upstream Ceph
- **Related:** the specs of `ceph`, `infra/clusters.md`
- **Background:** `knowledge_base/ceph/licence-and-call-home.md`,
  `knowledge_base/ceph/packages.md`

## Model

`ibm-ceph` builds IBM Storage Ceph. It `extends` `ceph` in both interfaces
(INTERFACES-12) and has no operation of its own, so the code and the rules of
`ceph` serve its clusters and their storage objects. The specs of `ceph` hold
for both. They also hold the rules that speak only of a cluster of `ibm-ceph`:
CEPH-43 for the licence and CEPH-44 for Call Home.

| | `ceph` | `ibm-ceph` |
| --- | --- | --- |
| Product | The upstream Ceph release | IBM Storage Ceph |
| `config.license.accept` | Does not exist | Required. Only `true` builds the cluster (CEPH-43). |
| `config.callHome` | Does not exist | `disabled`, the default, or `enabled` (CEPH-44) |
| Images | The community images | IBM's, from its registry |
| Packages | No entitlement | From IBM's repository, with IBM's entitlement |

`spec.registry` and `config.packageRepository` say where the images and the
packages come from. Both are fields of every Ceph cluster: a cluster of
`ibm-ceph` uses them for IBM's sources.

### Vendor tools

These are the effects that a cluster of `ceph` does not have. The specs of
`ceph` list all others.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Accept the licence (CEPH-43) | The vendor's licence package `ibm-storage-ceph-license` and its documented acceptance. | [IBM quick installation](https://www.ibm.com/docs/en/storage-ceph/8.0.0?topic=installing-quick-installation-steps) |
| Turn Call Home off at the bootstrap (CEPH-44) | The controls of the selected release. | [Disabling Call Home](https://www.ibm.com/docs/en/storage-ceph/8.1.0?topic=interface-disabling-call-home) |

## Without Bootwright

Nothing stays running.

That is, nothing beside what a cluster of `ceph` leaves running. The licence
package starts nothing, and the vendor's reporting, where `config.callHome` is
`enabled`, is a part of the running cluster. The part `Without Bootwright` of
`cluster.md` in the specs of `ceph` says how that cluster lives without
Bootwright.
