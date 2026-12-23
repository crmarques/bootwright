# ibm-ceph

`ibm-ceph` teaches Bootwright IBM Storage Ceph clusters. It extends `ceph`.

| Topic | Answer |
| --- | --- |
| Gives | The same as `ceph`, with the images and packages of IBM. It requires the extension `ceph`. |
| Limits | At least three hosts, except a one-host test profile (CEPH-1, CEPH-110). Removing a cluster clears every OSD disk, whatever its `onRemoval` (CEPH-67). Some changes of a built cluster block it (CEPH-52, CEPH-96). A declared OSD disk with other data blocks the cluster and is not cleared (CEPH-39). |
| Rights | None of its own. Each operation is one of `ceph` and keeps its rights (INTERFACES-12). |
| On the controller | `skopeo`, only when it fills a private registry (CEPH-167). |
| From the operator | The acceptance of the licence (CEPH-43), and the login of the vendor's image registry. The rest is as for `ceph`. |
| After an interruption | A bootstrap with no outcome resumes under the same FSID (CEPH-73). If it cannot, the cluster is blocked and `destroy` is the way out, with data loss (CEPH-74). A removal continues only with the same approved inventory (CEPH-160). |
| A removal leaves | The Machines. A withdrawn replication leaves pools and images (CEPH-RESOURCES-56). A replication with a lost peer is not withdrawn: you remove the mirror state (CEPH-RESOURCES-57). |

The rules are in `ibm-ceph.md` and in the specs of `ceph`.
