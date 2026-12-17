# Lab cases

Each directory is one case for a live rehearsal on a single libvirt host. A
case turns into an input directory for this host with `render.sh`; the
[rehearsal contract](../specs/lifecycle/rehearsal.md) states what the render
refuses and what the tests prove. The [examples](../examples/cloud-platform/README.md)
stay static; a case is a Helm template that needs `helm` and `ip`.

```text
labs/<case>/
  values.yaml    the case's default input
  templates/     the input as Helm templates, one object per file
  kits.txt       the shared kits of _base/ that the case takes, one per line
```

A kit is a directory of `_base/` laid out like `templates/`. It never shares a
path with the case's own template.

## Render and check

```sh
labs/render.sh lab-rhel --set security.fips=true --out-dir ~/lab-renders/lab-rhel-fips
bin/bootwright validate --from-dir ~/lab-renders/lab-rhel-fips
```

`--values FILE` and `--set KEY=VALUE` override `values.yaml` in order. The
output defaults to `~/lab-renders/<case>`. A render replaces an empty
directory or an earlier render, and never anything inside the repository.
`host.address: auto` takes the source address of this host's default route; set
the address to render without one. Keep the render, which names this host and
its addresses, out of Git.

Before an apply, add the media that the case names with `catalog artifact add`,
set the Secrets that the case leaves for you with `secret set` and replace the
documentation addresses of `values.yaml` that this host cannot use: the guest
network, the upstream resolver and time server.

## Cases

| Case | Guests | CPUs | Memory (GiB) | Disk (GiB) | Status today |
| --- | --- | --- | --- | --- | --- |
| `lab-rhel` | 1 | 3 | 6 | 50 | Renders, validates and plans. |
| `lab-sno` | 1 | 9 | 18 | 130 | Renders, validates and plans. |
| `lab-3-nodes-ceph` | 3 | 13 | 26 | 220 | Renders, validates and plans. Each OSD is a virtual SSD at `/dev/sdb` onward, proved by the serial its domain gives it ([ceph](../specs/base/ceph.md), CEPH-105). |

The figures are what the guests and the provider's reserve need; the installer
media and the published install images need more.

## Journeys

Each case has a runbook that takes it from a clean host to a clean host:
prepare, render, apply, verify from a client, drills, destroy, host cleanup and
record. The [journey guide](journey.md) holds what the three share: the
conventions, the capacity check, the host preparation, the evidence and the
cleanup.

| Case | Runbook |
| --- | --- |
| `lab-rhel` | [lab-rhel/runbook.md](lab-rhel/runbook.md) |
| `lab-sno` | [lab-sno/runbook.md](lab-sno/runbook.md) |
| `lab-3-nodes-ceph` | [lab-3-nodes-ceph/runbook.md](lab-3-nodes-ceph/runbook.md), with the client scripts in [checks](lab-3-nodes-ceph/checks) |

`journey_test.go` holds every `bootwright` and `labs/render.sh` line of the
runbooks to the command tree, and every name they use to the render
([REHEARSAL-8](../specs/lifecycle/rehearsal.md)). No runbook has passed on a
live host yet.

### lab-rhel

One RHEL guest on a NAT network with managed DNS, time, proxy and artifact
servers on the controller. Switches: `security.fips`, `security.tpm2`,
`registration.enabled` with `registration.updateWithinRelease`,
`proxy.enabled` and `ipv6`. Registration reads the Secrets `rhsm-org` and
`rhsm-key`.

### lab-sno

A single-node OpenShift cluster on one guest. Switches: `security.fips`,
`security.tpm2`, `proxy.enabled`, `ipv6`, and the direct add-ons
`addons.nmstate` and `addons.metallb`, each with its channel and exact CSV
under `addons.subscriptions`. Set the Secret `openshift-pull-secret`.

### lab-3-nodes-ceph

Three guests with one virtual SSD each and a Ceph cluster over them. Switches
`ceph.services.block`, `file`, `object`, `nfs`, `smb`, `observability` and
`nvmeof`; `recovery.enabled` adds an unrelated guest for disk observation;
`security.fips`, `proxy.enabled` and `registration.enabled`. The platform
packages come from the BaseOS and AppStream repositories of `rhel.repositories`.
Set the Secret `ceph-registry-credentials`.

## Two contexts on one host

Give the second context its own `name`, `host.bridge`, `host.cidr`,
`host.gateway`, `host.ports.*` and guest addresses, and set `dns.shared` and
`ntp.shared` to the address of the first context's resolver and time server so
that it declares them as external. Two contexts that keep the defaults claim
the same ports, bridge and prefix, and `apply` refuses the second.

## Not ported yet

`lab-network-variants`, `lab-5-nodes-ceph-networks`,
`lab-6-nodes-ceph-network-matrix`, `lab-5-nodes-ceph-stretch`,
`lab-3-nodes-ocp`, `lab-3-nodes-ocp-features`, `lab-3-nodes-ocp-hub`,
`lab-sno-fips-controller`, `lab-sno-ceph-df`, `lab-6-nodes-ocp-ceph-df`,
`lab-sno-single-ceph-fdf` and `lab-3-nodes-ceph-host-variants`. Some need a
capability that the current build lacks: a release mirror or a Data
Foundation object class. Single-host Ceph exists
(`spec.topology.singleHostDefaults`, CEPH-110 to CEPH-112). The others are not rewritten in the current
kinds yet.
