# Cloud platform

A whole platform in two data centers. When one of them is lost, the storage goes on at
the other one. It is the largest example. Start with
[ceph-three-hosts](../ceph-three-hosts/README.md) or
[single-node-openshift](../single-node-openshift/README.md) to learn the tool.

```
            dc1                               dc2                      dc3
 ┌─────────────────────────┐      ┌─────────────────────────┐
 │ hub-east    6 VMs       │      │ hub-west    6 VMs       │
 │   ACM                   │      │   ACM                   │
 │ ocp-east    3 hosts     │      │ ocp-west    3 hosts     │
 │   GitLab                │      │   can take GitLab over  │
 ├─────────────────────────┤      ├─────────────────────────┤    ┌─────────┐
 │ Ceph        3 hosts     │◄────►│ Ceph        3 hosts     │◄──►│ arbiter │
 └─────────────────────────┘ copy └─────────────────────────┘    └─────────┘
```

| Part | What it is |
| --- | --- |
| `ceph-stretch` | IBM Storage Ceph: disks for the clusters, shared files, and S3 at `https://rgw-default.ceph-stretch.clusters.example.test` |
| `ocp-east`, `ocp-west` | OpenShift on physical hosts. They run applications and the virtual machines of the hubs. |
| `hub-east`, `hub-west` | OpenShift on virtual machines, with Advanced Cluster Management (ACM). `hub-east` is the active one and makes a backup each hour into the S3 of Ceph. When it is lost, a person restores it on `hub-west` ([how](../../addons/acm-backup-schedule/README.md#the-active-hub-is-lost)). The repository `management` has `selfHeal: false`: sync an application there by hand when its object is gone. |
| GitLab | On `ocp-east`, at `https://git.example.test`. It holds the content of all clusters. Its volumes and buckets are in Ceph, at both sites. So `ocp-west`, which has its operator and Secrets already, can go on with them. |
| Advanced Cluster Security (ACS) | Its central part is on the active hub, at `https://security.example.test`. Sensors on all four clusters report to it. After the loss of `hub-east`, lead this name to `hub-west` ([what comes back](../../addons/acs-central/README.md#after-the-loss-of-a-hub)). |
| Service mesh | Over `ocp-east` and `ocp-west`. An application joins it by [labels](../../addons/service-mesh/README.md#how-a-workload-joins), and then finds the others on both clusters. |
| Metro-DR | The active hub knows `ocp-east` and `ocp-west` as a [pair](../../addons/metro-dr-pair/README.md), and [places GitLab](../../addons/metro-dr-placement/README.md) on one of them, together with every other workload of the group `production`. A person asks there for [a move](../../addons/metro-dr-placement/README.md#move-the-group). When one cluster is lost, a person first cuts it off from the storage there. `hub-east` runs on `ocp-east` and would cut itself off: [first make `hub-west` active](#when-site-1-is-lost). |
| Argo CD | On each cluster. It applies what is in GitLab. |

`input-files/` describes all this. `gitops-repos/` holds only what a person wrote:
quotas, one policy, limits for a namespace. Bootwright writes all other content there.

## What you must have

- The hosts of the picture, switched off. Each has a hardware controller with Redfish
  that the controller of Bootwright reaches, and that reaches port 8443 of it.
- On the Ceph hosts: blank disks, and TPM 2.0 turned on in the firmware. The physical
  OpenShift hosts **lose the data of all their disks**.
- The arbiter: a small installed RHEL 9 machine at a third place, with an encrypted
  system disk. Its monitor holds the keys of all Ceph disks as readable text.
- DNS names, before the build: each machine, `api`, `api-int` and `*.apps` of each
  cluster, `*.partners` of `ocp-east` and `ocp-west`, the S3 address, the Ceph dashboard
  (`ceph-mgmt.ceph-stretch.clusters.example.test`), `security.example.test`, which leads to
  `*.apps` of `hub-east`, and `git.example.test` and `shop.example.test`, which lead to the
  shared address 192.0.2.18. `*.mesh.example.test` leads there too.
- No certificates: Bootwright makes an authority, `internal-ca`, and signs all of them with it,
  also those for `*.apps` of `ocp-east` and `ocp-west`. Every cluster trusts it from its
  installation on. To take an authority of your own, put it into `internal-ca-bundle` and give
  the certificates yourself, **before the build**. Users trust neither by themselves: give
  them the authority.
- A place for the controller outside of both sites. After the loss of a site, its copies of
  the repositories bring GitLab back.
- Your own time servers, web proxy, LDAP, sign-on (OIDC) and Red Hat Satellite.
- Subscriptions of Red Hat and IBM.
- The key with which Red Hat signs its releases, in
  `/etc/bootwright/keys/openshift.asc`.

## Change before you use it

| Where | What |
| --- | --- |
| All files | Names, addresses, VLANs, MAC addresses. `example.test` is no real domain. |
| `infra/machines/ceph-stretch/` | Serial number, WWN and size of each disk. Repeat the WWNs in `clusters/ceph-stretch/cluster.yaml`. `bootwright machine inspect` shows them. |
| `infra/machines/ceph-stretch/machine-07.yaml` | `hostKey` of the arbiter. The one here is invented. |
| `infra/os/rhel-ceph-node.yaml` | The boot image, and its `sha256`. The zeros are invented. |
| `clusters/ceph-stretch/cluster.yaml` | `license` and `callHome` are your answers to IBM. Read the licence. |
| `infra/providers/` | `verification: unverified` means: the host does not check from whom it gets its boot medium. The medium holds secrets, so keep this network closed. Remove the block `config` when your hardware can check it. |
| `addon-bindings/` | Versions, the address ranges of `load-balancer`, the domain and address in `ingress-partners`, and all of `global-load-balancer`. The digests there are invented. |

The physical OpenShift hosts have one bond with four VLANs: the cluster, Ceph, the
network `applications` for virtual machines, and `shared-address` for the balancers. All
of them share its bandwidth. A busy application can slow down the storage and the API of
the cluster, and nothing here limits it.

`ingress-partners` gives each workload cluster a second ingress controller, for routes
with the label `exposure: partners`. The default controller serves them too, until you
exclude them there ([how](../../addons/ingress-controller/README.md)).

`global-load-balancer` gives both workload clusters one address together. A name in its
list finds the application on whichever of them it runs, also after a move or when a
site is lost. The network `shared-address` must reach both sites as one layer-2 network
([more](../../addons/global-load-balancer/README.md)). Names below `mesh.example.test` need no
list. They go to a [gateway of the service
mesh](../../addons/service-mesh/README.md#how-users-reach-an-application) on each cluster,
which you add to `gitops-repos/`. Until it is there, they do not answer.

**FIPS is off.** IBM Ceph 9.9.1 probably does not start with FIPS: a program for its
licence fails, and its manager with the certificate of the dashboard. So this example
uses 9.9.2, where both are fixed. But nobody has tried 9.9.2 with FIPS yet. To try it,
set `security.fips.enabled: true` in the `MachineOS`, the `StorageCluster` and each
`KubernetesCluster`, and `keyType: rsa` in each Secret of the type `sshKeyPair`. The
controller must run in FIPS mode too, and there an Ed25519 host key does not work: take
the ECDSA or RSA one of the arbiter.

## Build it

Copy this folder to a place of your own and make it a Git repository. Bootwright reads
what you committed.

```
bootwright controller install
bootwright validate --repository ~/platform
bootwright context init --name platform --repository ~/platform
bootwright context use --name platform

bootwright secret list
bootwright secret set --name satellite-ca-bundle --from-file satellite-ca.crt
bootwright secret generate
bootwright secret reveal --name ceph-login-key --part ssh-publickey

bootwright plan
bootwright apply
bootwright export --to platform.backup
```

`secret list` shows what is missing. Part 1 of `secrets/platform.yaml` says what each
value is. Put the public key of `ceph-login-key` on the arbiter, for an account
`bootwright` that may use `sudo` without a password.

When a part fails, correct the cause and run `apply` again. Finished parts stay.

| Part | Time |
| --- | --- |
| Ceph disks | 14 to 16 minutes for 30 disks on 6 hosts. Here are 12. |
| One OpenShift cluster | 60 to 90 minutes on lab hardware. The hubs start when their host cluster has its storage. |
| The rest | Not measured |

## After the hand-over

At its end, `apply` pushes the content to GitLab, and Argo CD takes over. From then on:

- A change is a commit in GitLab. Bootwright only reads.
- `ocp-east` and `ocp-west` are in ACM, with the label `role: workload`. The policy selects
  clusters by this label.
- `bootwright capture` brings the input files up to date with the platform.
- Keep the file of `export`, its passphrase and your input repository at another place.
  With them, a new controller can go on.

## When site 1 is lost

| Part | What happens |
| --- | --- |
| Storage | Goes on at site 2, together with the arbiter |
| GitLab | Stops, and nothing of it is lost. `ocp-west` and `hub-west` go on as they are. No change reaches them until GitLab is back. |
| The active hub | Stops. Its last backup is up to an hour old. |
| Applications | One that runs on both clusters goes on at `ocp-west`. One that ran only on `ocp-east` stops. |

A person does this, in this order. [One site is
lost](../../knowledge_base/operations/metro-dr.md#one-site-is-lost) says more about each step.
Nobody has followed the whole order yet.

1. **Turn the machines of `ocp-east` off** through their hardware controllers, also when they
   look dead. They would start a second GitLab on the same volumes, and that destroys them.
2. Make `hub-west` the active hub, [in two
   steps](../../knowledge_base/operations/metro-dr.md#restore-a-hub-in-two-steps). `hub-east`
   runs on `ocp-east`: a fence from there would stop it in the middle.
3. On `hub-west`, cut `ocp-east` off from the storage, wait for that, and move the group:

   ```sh
   oc patch drcluster ocp-east --type merge -p '{"spec":{"clusterFence":"Fenced"}}' &&
     oc wait drcluster/ocp-east --for jsonpath='{.status.phase}'=Fenced --timeout 15m &&
     oc patch drplacementcontrol production -n openshift-gitops --type merge \
       -p '{"spec":{"preferredCluster":"ocp-east","action":"Failover","failoverCluster":"ocp-west"}}'
   ```

   When the wait takes more than a minute, wake the hub every 30 seconds from a second
   terminal: `oc annotate drcluster ocp-east --overwrite "look=$(date +%s)"`.
4. [Start GitLab](../../addons/gitlab/README.md#when-a-hub-moves-it) on `ocp-west` from the copy
   on the controller. It needs no Git server. The name `git.example.test` finds it there by
   itself.
5. Drop the records of the lost clusters. `ocp-east` goes with its machines, and `hub-east`
   with `ocp-east`. The Ceph hosts of site 1 stay: they come back with their data.

   ```
   bootwright forget --name Machine/ocp-east-01,Machine/ocp-east-02,Machine/ocp-east-03
   ```

6. Name `ocp-west` and `hub-west` in `primaryRef` of both groups, and run `bootwright capture`
   and `bootwright apply`. This `apply` also builds the two lost clusters again. As long as
   site 1 is dead, that part fails, and the rest goes on.
7. When site 1 is back, erase the old system disks of `ocp-east`. Only then [lift the
   fence](../../addons/metro-dr-pair/README.md#end-a-fence), and run `apply` again. Then the
   object store of `ocp-east` is new and empty: when `bootwright capture --check` names a
   volume without a copy, [write the copies
   again](../../addons/metro-dr-placement/README.md#the-copies-are-gone). When it names none and
   one more backup of the hub has ended, the hub can move GitLab back.

## Not proved

The versions of Ceph ran together in a test, but without an arbiter. The sign-on, LDAP,
the add-ons, GitLab and the hand-over never ran in this form: the whole platform was only
built, lost and built again against stand-ins of the products
([simulation](../../scripts/simulation/README.md)). They do not know yet how a hub places a
group (`production-placement`). That [ran in a
lab](../../addons/metro-dr-placement/README.md#not-proved-yet), with small stand-ins for
GitLab. Try it with spare machines first.
