# ceph

`ceph` teaches Bootwright Ceph storage clusters built with cephadm from
upstream, and the storage objects in them.

| Topic | Answer |
| --- | --- |
| Gives | Storage clusters (`StorageCluster`) and the objects in them (`StorageObject`): each native storage kind, and `StorageResource` with the types `client`, `nfsExport`, `nvmeofSubsystem`, `placementPolicy`, `rbdImage`, `replication`, `smbResource`, `subvolume`. |
| Limits | At least three hosts, except a one-host test profile (CEPH-1, CEPH-110). Removing a cluster clears every OSD disk, whatever its `onRemoval` (CEPH-67). Some changes of a built cluster block it (CEPH-52, CEPH-96). A declared OSD disk with other data blocks the cluster and is not cleared (CEPH-39). A dashboard sign-on needs firewalld on the `mgr` hosts (CEPH-173), and refuses a daemon image whose gateway template it does not know (CEPH-171, CEPH-172). |
| Rights | `members`: network and root on the cluster's machines, to install packages and bootstrap (CEPH-29, CEPH-30) and to run `ceph`, `rbd` and `radosgw-admin` (CEPH-RESOURCES-21). `network`: to copy images into a private registry (CEPH-167). |
| On the controller | `skopeo`, only when it fills a private registry (CEPH-167). |
| From the operator | A package repository (CEPH-29). Package keys under `/etc/bootwright/trust/rpm/` (TRUST-42). Secrets for logins (CEPH-46). |
| After an interruption | A bootstrap with no outcome resumes under the same FSID (CEPH-73). If it cannot, the cluster is blocked and `destroy` is the way out, with data loss (CEPH-74). A removal continues only with the same approved inventory (CEPH-160). |
| A removal leaves | The Machines. A withdrawn replication leaves pools and images (CEPH-RESOURCES-56). A replication with a lost peer is not withdrawn: you remove the mirror state (CEPH-RESOURCES-57). |

The rules are in `cluster.md`, `build.md`, `access.md`, `changes.md`,
`resources.md`, `resource-changes.md`.
