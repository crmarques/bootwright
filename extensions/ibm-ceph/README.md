# ibm-ceph

IBM Storage Ceph clusters and the objects in them. It extends `ceph`:
`extensions/ceph/README.md` holds for it too, and this file says only what differs. The
rules are in `specs/extensions/ibm-ceph/ibm-ceph.md`.

## What it supports

Everything of `ceph`, with the packages and images of IBM, and two more fields:

| Field | Means |
| --- | --- |
| `config.license.accept` | You read the licence of IBM Storage Ceph and accept it. Without `true`, nothing is built. |
| `config.callHome` | `enabled`: the cluster reports to IBM. Default: `disabled`. |

## What it needs

- The login of the registry of IBM (`https://cp.icr.io`): the user is `cp`, the password
  is your entitlement key. Name it in `credentialsRef` of the Registry.
- A build that knows the options `--automatically-accept-license` and
  `--disable-ibm-call-home` of `cephadm bootstrap`. 20.2.1-405 (9.9.1.2) and 20.2.2-349
  (9.9.2) know them, 20.1.0-221 (9.9.0.3) does not. The help of the command does not
  show the second one.
- `config.auxiliaryImages` with the names of IBM for your release, with a tag or a
  digest. `cephadm list-images` shows them, as `extensions/ceph/README.md` says. In
  9.9.1 and 9.9.2, `nginx` has the tag `latest` there, so it needs its digest.
- For Call Home, a way from the members with a manager to IBM, direct or through the
  proxy of the bootstrap Machine.

Without `config.packageRepository`, the packages come from
`https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64`, checked with
`https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/RPM-GPG-KEY-IBM-CEPH`. That is
release 9 on RHEL 9. For another one, declare the field.

## Owner mark

As with `ceph`.

## Without Bootwright

As with `ceph`, and:

| Task | How |
| --- | --- |
| Accept the licence of a new release | After an update, `ceph orch accept-license --image <image>`. Then look for its entry: `ceph config-key ls` shows `mgr/cephadm/<version>_license_<hash>`. |
| Install a package by hand | `ACCEPT_EULA=yes dnf install cephadm-<version>`, when you accept the licence |
| Turn Call Home off | First `ceph mgr module disable call_home_agent`, then `ceph orch deny call-home-enabled`. In the other order the command hangs. |
| Another proxy for Call Home | `ceph config set mgr mgr/call_home_agent/proxy <url>` |
| `CHA_ERROR_SENDING_REPORT` in the health | The cluster cannot reach IBM. Open the way, or turn Call Home off. The data is not affected. |

## What `destroy` leaves

As with `ceph`, and the package with the licence.

## Vendor tools and APIs

| Used for | Tool | Document |
| --- | --- | --- |
| Install, licence | `cephadm`, `ceph orch accept-license` | [IBM Storage Ceph](https://www.ibm.com/docs/en/storage-ceph) |
| Reports to IBM | The manager module `call_home_agent` | [Disabling Call Home](https://www.ibm.com/docs/en/storage-ceph/8.1.0?topic=interface-disabling-call-home) |

## Not proved yet

What `extensions/ceph/README.md` lists, and:

- **Release 9.9.2**, which `examples/cloud-platform` uses: image
  `ceph-9-rhel10:v9.9.2-26947`, package `20.2.2-349.el9cp`. The builds that ran were
  9.9.1. Try this pair before anything else, with three members.
- **FIPS**, with any release. The manager of the image `v9.9.1-25074` fails there: when
  it stores the acceptance of the licence, and with certificates (CEPH-208). The image
  `v9.9.2-26947` has both corrections, but nobody built a cluster with it in FIPS mode.
  `v9.9.1-27200` was not read. [How to look](../../knowledge_base/ceph/fips-mode.md)
  into another image.
- The auxiliary images of `examples/cloud-platform`, together with this release. Check
  each with `skopeo inspect`.
- A certificate of your own on the `mgmt-gateway` with 9.9.2. Build 20.2.1-324
  configured the gateway again every 30 seconds without end. Build 20.2.1-405 did not.
- Call Home turned on, also through a proxy.
- Data Foundation 4.21 cannot read `aes256k` keys. 4.22.4 and later can.
