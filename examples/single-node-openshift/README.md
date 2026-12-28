# OpenShift on one host

One physical host becomes a complete OpenShift cluster. Bootwright installs it with
three add-ons, writes their content into your Git server, and leaves. From then on Argo
CD, a program on the cluster, applies what is in Git. This moment is the **hand-over**.

```
 before    Bootwright ──────────────► cluster `west`
                                      Argo CD, cert-manager, MetalLB

 hand-over Bootwright ──► your Git server

 after     you ─ commit ─► your Git server ◄── reads ── Argo CD ──► cluster `west`
```

| Object | What it is |
| --- | --- |
| `KubernetesCluster/west` | OpenShift 4.22.22 on `node-01` (203.0.113.21) |
| `gitops-engine` | Argo CD |
| `cert-manager` | Makes and renews certificates for applications |
| `load-balancer` | MetalLB: gives a service an address from 203.0.113.30 to 203.0.113.39 |
| `GitServer/company-git` | Your Git server. `managed: false` says that others run it. |

## What you must have

- A **controller**: the host on which you run Bootwright. It has Fedora or
  RHEL 9, the address `192.0.2.10`, the port 8443 free, and about 5 GB of free disk.
- One host, switched off, with a hardware controller that speaks Redfish. It has at least
  8 CPU threads, 18 GB of memory and a disk of 120 GB, and more for your applications:
  OpenShift alone asks for 14 GB. **All its disks lose their data.**
- A way from the controller to the hardware controller, and from that and the host to
  the controller.
- DNS names, before the build: `api.west.example.test`, `api-int.west.example.test` and
  `*.apps.west.example.test`. All three go to the host, 203.0.113.21.
- A way from the host to the registries of Red Hat and to your Git server, and a time
  server.
- Two projects on your Git server, `platform/engine` and `platform/cluster-west`. They
  exist and are empty, also without a `README`. Two logins: one that can read them, and
  one that can write.
- A pull secret from Red Hat.
- The key with which Red Hat signs its releases, in
  `/etc/bootwright/keys/openshift.asc`. Compare its fingerprint with the page of Red
  Hat.

## Change before you use it

| Where | What |
| --- | --- |
| All files | Names, addresses, MAC addresses. `example.test` is no real domain. The host has a network of its own here, 203.0.113.0/24, and the rest is in 192.0.2.0/24. One network for all is fine too. |
| `infra/network-configs/one-port.yaml` | The name of the network port, `eno1`. It is also in `infra/hosts/` and `infra/machines/`. |
| `infra/machines/west/machine-01.yaml` | Serial number and size of the system disk. `bootwright machine inspect` shows the disks. |
| `git/` | The address of your Git server and the two projects |
| `addon-bindings/gitops-engine.yaml` | `gitHost`: the name of the Git server again |
| `addon-bindings/load-balancer.yaml` | Addresses that nothing else uses |
| `infra/providers/hardware.yaml` | `verification: unverified` means: the host does not check from whom it gets its boot medium. The medium holds secrets, so use a network that nobody else can reach. Remove the block `config` when your hardware can check it. |

OpenShift uses 10.128.0.0/14 and 172.30.0.0/16 inside the cluster. When your network
uses one of these ranges, declare others in `networks.pods` and
`networks.services` of the cluster.

## Build it

Copy this folder to a place of your own and make it a Git repository. Bootwright reads
what you committed.

```
cp -r single-node-openshift ~/west
git -C ~/west init
git -C ~/west add .
git -C ~/west commit -m "First input"

bootwright controller install
bootwright validate --repository ~/west
bootwright context init --name west --repository ~/west
bootwright context use --name west
```

Give the values that only you know. A command without `--from-file` asks for the value.

```
bootwright secret set --name openshift-pull-secret --from-file pull-secret.json
bootwright secret set --name bmc-credentials
bootwright secret set --name bmc-ca-bundle --from-file bmc-ca.crt
bootwright secret set --name git-read
bootwright secret set --name git-write
bootwright secret set --name git-ca-bundle --from-file git-ca.crt
bootwright secret list
```

Look at the plan, then build. `plan` changes nothing. `apply` asks before it starts.

```
bootwright plan
bootwright apply
bootwright status
bootwright export --to west.backup
```

When a part fails, correct the cause and run `apply` again. Finished parts stay.

In a virtual machine, OpenShift took 32 to 41 minutes, and the add-ons with the hand-over
5 minutes more. A slow line makes both longer: the cluster fetches 11 GB, and then three
catalogs of operators with 600 MB before the first add-on begins.

## After the hand-over

- **Change something:** commit it in `platform/cluster-west`. There is one folder for
  each add-on. For example, add addresses to MetalLB. Argo CD applies it some minutes
  later.
- **Do not change it on the cluster.** Argo CD sets it back.
- **Update an operator:** the README of the add-on says how: `bootwright addon show
  --name cert-manager`.
- **Update OpenShift:** with the tools of OpenShift.
- **Bootwright only reads now.** `bootwright capture` brings the input files up to date
  with the real cluster.
- Keep the file of `export`, its passphrase and your input repository at another place.
  With them, a new controller can go on.

This example ran on a virtual machine behind a stand-in for a hardware controller, never
on a physical host. There, a change in Git reached the cluster while the controller was
off, and the platform was built again after the cluster and the Git server were lost.
