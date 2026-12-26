# A build of IBM Storage Ceph behaves differently from the tested one

- **Rules:** CEPH-29, CEPH-43, CEPH-44, CEPH-91
- **Source:** runs of the older code lines on physical hosts and in virtual labs with
  RHEL 9, and the vendor's image contents

## Version numbers

| Package | Product | What it did |
| --- | --- | --- |
| 20.1.0-221 | 9.9.0.3 | Ran for a long time with 30 OSDs. Does not know `--automatically-accept-license`. |
| 20.2.1-324 | 9.9.1.1 | Ran. The gateway with own certificates is configured again every 30 seconds ([dashboard](dashboard-sign-on.md)). |
| 20.2.1-405 | 9.9.1.2 | Ran the whole way: three hosts, and stretch clusters with an arbiter, also on physical hosts. Without FIPS. |
| 20.2.2-349 | 9.9.2 | Has the corrections for the licence (read) and for certificates (tried alone) under FIPS. No cluster ran. |
| 20.2.1 | community | Ran on three virtual hosts with RHEL 9.8 on 2026-12-25, with S3, CephFS and removal of single objects. |
| 20.2.6 | community | Ran on three virtual hosts with RHEL 9.8 on 2026-12-25, unchanged. In FIPS mode only after one correction in the running managers ([FIPS mode](fips-mode.md)). |

`cephadm bootstrap --help` shows which options a build knows.

**Use 20.2.4 or newer, or 19.2.6 or newer.** In all earlier community releases, a
client with `mon 'allow r'` can read secrets that the monitors keep
([CVE-2026-50152](https://docs.ceph.com/en/latest/security/CVE-2026-50152/)), and
[CVE-2025-30156](https://docs.ceph.com/en/latest/security/CVE-2025-30156/) concerns the
older CephX keys. Which IBM build has the corrections was not found: ask IBM.

## Never proved by a run, in any line

- **FIPS with 9.9.1.** On a host in FIPS mode, the licence helper of the image
  `v9.9.1-25074` calls MD5 and ends with `ValueError`. So the acceptance fails, and with
  it the cluster. Its manager fails with certificates too ([FIPS mode](fips-mode.md)).
  The image `v9.9.1-27200` was not read. Try this pair first, or use 9.9.2.
- The image `v9.9.1-27200` together with the package 20.2.1-405.
- A sign-in through LDAP or STS at the object gateway against a real directory.
- The sign-on of the dashboard through a real identity provider.
- Hosts in a stretch cluster that were added without a `location` ([stretch
  clusters](stretch-clusters.md)).
- The kernel of RHCOS 4.22 with `aes256k` keys ([key types](cephx-key-types.md)).

## Images beside the daemon image

Seen as defaults in the image 9.9.1: Prometheus and node-exporter of OpenShift v4.15,
Grafana, HAProxy and keepalived v9.9.1, nginx 1.24, oauth2-proxy v7.14.0. Check a
declared name with `skopeo inspect` before the build.
