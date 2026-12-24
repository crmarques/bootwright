# Two storage clusters in two cities

This example builds storage without any Kubernetes. The cluster `porto` uses
the community edition of Ceph, and `lyon` uses IBM Storage Ceph. Servers,
hypervisors and programs of others use `porto`. Some of its images are copied
to `lyon`. No Bootwright build reads these files yet. They use the
[definitions](../../README.md).

It has at least one object of each storage kind and of each type of a
`StorageResource`: pools with copies and with erasure coding, placement by
disk class, a file system, S3, block images, NFS, SMB, NVMe over TCP, clients
with a key, and a replication.

## What it needs

- Nine physical servers with Redfish. Two more servers in Porto that the server
  team installed. They run a monitor and the entry points, and no disk of Ceph:
  Bootwright must install each host with such a disk.
- The controller in Porto. It also runs the registry with the copies of the
  Ceph images, and serves the install files.
- The site mirror `mirror.example.com` with the packages of RHEL and Ceph. Add
  the package `cephadm-ansible`, which the Ceph project publishes only as
  source. The authority of the mirror must be trusted by the installed hosts.
- For Lyon a Satellite, a web proxy and the entitlement key of IBM.
- The keys that verify the packages, in the two folders of the controller that
  TRUST-42 names.
- DNS records that others make: the hosts, `s3.porto.storage.example.com` with
  its wildcard, and `dashboard.porto.storage.example.com`.
- A client for the dashboard at the identity provider of the staff.
- A route between the two cities for the replication.

## Files

| Folder in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The two sites and the domains. |
| `infra/` | Servers, machines, networks, operating systems, and the services that both clusters use. |
| `clusters/porto/` | The cluster `porto`, and one folder for each kind of storage in it. |
| `clusters/lyon/` | The cluster `lyon` and its pools. |
| `clusters/porto-to-lyon.yaml` | The replication. |
| `secrets/` | Every Secret, without a value. |

`plan.golden` is the plan that is derived from the definitions.

## What waits for a correction of the specs

The definitions accept all files. By the rules of today, three parts cannot be
built: the NVMe service needs its pool before the pool can exist, the plan does
not order the SMB objects, and the replication gets no login for `lyon`.

## Run it

```sh
bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name storage --from-dir input-files
bootwright context use --name storage
bootwright secret generate
bootwright apply --dry-run
```
