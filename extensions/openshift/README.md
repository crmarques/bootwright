# openshift

Red Hat OpenShift clusters on physical and virtual machines, installed with the
agent-based installer. It serves `KubernetesCluster` with `extension: openshift`, and
has one program for add-ons that install an operator. The rules are in
`specs/extensions/openshift/`.

## What it supports

| Topic | Answer |
| --- | --- |
| Members | One control plane member alone, or 3, 4 or 5 with any number of workers |
| Machines | Physical ones, and virtual ones of a provider that takes a boot image |
| Virtual IPs | The cluster holds both itself. A load balancer of others is not supported. |
| FIPS | At the install only. The controller must run in FIPS mode too. |
| Disk encryption | TPM 2.0 of physical members, for the root disk |
| Operators | `programs/approve-install-plan.py` approves the first version, and no later one |
| Who may use operators | Administrators of the cluster, and whom you name ([below](#who-may-create-the-objects-of-an-operator)) |
| Capture | Release, channel, members, addresses, pod and service networks, OVN and kubelet settings |
| Not | New members, updates, a change of the network, release copies into a mirror, other platforms such as vSphere |

## What it needs

- On the controller: the packages `nmstate` and `iputils`, and for each cluster that is
  built at the same time, room for about three boot images of 1.5 GB each. With FIPS, a
  controller that was installed in FIPS mode.
- The key with which Red Hat signs the lists of its programs, in
  `/etc/bootwright/keys/openshift.asc`. RHEL has it in the package `redhat-release`. The
  first key that the first command shows must be the "release key 2" with the fingerprint
  `567E 347A D004 4ADE 55BA 8A5F 199E 2F91 FD43 1D51`, as on
  [the page of Red Hat](https://access.redhat.com/security/team/key). Then copy the file
  as `root`:

  ```
  gpg --show-keys --with-fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release
  install -D -o root -g root -m 0644 /etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release /etc/bootwright/keys/openshift.asc
  ```

  A file with more than one key is accepted. That of RHEL 10 also has a newer kind of
  key, and `gpg` can end there with an error about an unknown version. It does no harm.
- DNS records for `api.<cluster>.<domain>`, `api-int.<cluster>.<domain>` and
  `*.apps.<cluster>.<domain>`, before the build.
- Two free addresses for the virtual IPs.
- A pull secret with every registry that the cluster will ever use, also for the images
  of operators, for example `cp.icr.io`. A missing login shows only much later, as
  `ErrImagePull`.
- In `trustBundleRefs`, each private authority that pods will need, for example that of
  an object gateway. After a later change, each node is not ready for a short time. An older
  release restarted each one.
- With mirrors in `registries`: the signatures of the images too, as the tag
  `sha256-<digest>.sig` beside each image of the release. Without them, a member refuses
  the images and tries again without an end.
- For storage from an external Ceph cluster: `config.ovnKubernetesConfig.gatewayConfig`
  with `routingViaHost: true` and `ipForwarding: Global`. Without them pods do not reach
  the storage network over an interface of the node.

The installer reads the registries without a check of their certificate, and no setting
changes that. The content is safe, because it asks for images by digest. But somebody on
the network path could read the login. So use logins that can only pull.

## After a failure

`bootwright apply` starts a failed install from the beginning, with a new image. But
first it reads the cluster. The installer on the members needs neither Bootwright nor
its controller. So when only the command ended, for example with a lost session, wait an
hour and run `apply` then. It finds the finished cluster and goes on.

| Message | Usual cause |
| --- | --- |
| `Waiting for all hosts to be ready` | One member did not start from the image, or has another network than declared. |
| A member in `error` after an hour in `Joined` | It gets the images too slowly. |
| `Waiting for bootkube` for more than 10 minutes | The first member cannot start its bootstrap. `journalctl -u bootkube.service` on it names the cause. |
| `Writing image to disk: 100%`, and then nothing for 10 minutes | It started from its disk and gets no images. Read `journalctl -u machine-config-daemon-pull.service` on it. |
| The installer refuses the TPM | It is off, or holds old keys. A person clears it in the firmware. |

To look into a member: `ssh core@<address>` with the key of `ssh.keyPairRef`, then
`journalctl -u agent.service` or, later, `journalctl -u kubelet.service`.

## Who may create the objects of an operator

By default, OLM lets everybody with the role `admin` or `edit` in one namespace create the
objects of every operator there. Some operators then act for them with rights on the whole
cluster ([RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022)).
Bootwright turns this off right after the install, in `OLMConfig/cluster`. The vendor lists
[the releases that can do it](https://access.redhat.com/kb/7151111). None of them does it by
itself. With an older release, `apply` says in a note that it is still on.

Afterwards the roles `admin`, `edit` and `view` neither change nor show these objects. An
operator can still bring such rights itself, as cert-manager does with `cert-manager-edit`.
Put exceptions into Git:

| For | How |
| --- | --- |
| One team, one namespace | A `RoleBinding` there to the ClusterRole `<plural>.<group>-<version>-admin` that OLM keeps for each kind, for example `argocds.argoproj.io-v1beta1-admin`. The one with `-view` only reads, and the one with `-edit` cannot read. |
| Every `admin` and `edit`, one kind | An entry with `group` and `kind` in `spec.features.roleAggregation.enableAPIs` of `OLMConfig/cluster` |
| A program without `cluster-admin`, such as another Argo CD or the agent of ACM | A `ClusterRoleBinding` to the same ClusterRoles |

A cluster with `managed: false`, and one that was installed with an older release, stays as
it is, also after an update. Look who needs these rights, then turn them off there yourself:

```
oc patch olmconfig cluster --type merge -p '{"spec":{"features":{"roleAggregation":{"disable":true}}}}'
```

It takes no right that was given in another way, and changes nothing that was created before.
All of this was tried on OpenShift 4.22.26, with Argo CD, MetalLB and cert-manager, except
the `ClusterRoleBinding` for a program.

## Owner mark

The ConfigMap `kube-system/bootwright-owner`. It is part of the install, so it also
proves that the cluster behind the address is the one of this install. Do not delete it.

## Without Bootwright

Nothing of Bootwright runs in the cluster. These documents of the vendor say how to go
on.

| Task | How |
| --- | --- |
| Log in | `bootwright secret reveal` gives the kubeconfig and the password of `kubeadmin`. The kubeconfig is valid for ten years and cannot be revoked. Keep it as a last way in, and set up an identity provider for people. |
| Stop and start | [Graceful shutdown](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/backup_and_restore/graceful-shutdown-cluster). After a stop of weeks, `oc get csr` and `oc adm certificate approve`. |
| Renew certificates | The cluster does it itself. |
| Update | [`oc adm upgrade`](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index), or `ClusterVersion` in Git. Then `bootwright capture` brings the new release into the input. |
| Update an operator | Change `channel` and `startingCSV` in Git, then approve the plan: `oc patch installplan <name> -n <namespace> --type merge -p '{"spec":{"approved":true}}'`. [Vendor document](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators) |
| Back up and restore | [`cluster-backup.sh` and the restore of etcd](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index). Copy the result to another machine. |
| Add or replace a member | [`oc adm node-image create`](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html-single/nodes/index). Then declare it in the input. |

## What `destroy` leaves

`destroy` shuts each member down from inside, when the cluster still shows it as a ready
node. A member that is no ready node, and a node that is not declared, stay as they are,
and the log names them: somebody else can use this machine now. Look at it first. When
the members went off in part and the API no longer answers, run `destroy` again.

Then the members are off and without a medium. **The disks of physical members keep everything**:
the system, its keys, and on a control plane member the database with all Secrets of the
cluster. Nothing clears them, because the system no longer answers. Disk encryption does
not help on the machine itself: its TPM opens the disk at each start.

So do not start such a machine from its disk. It takes its old addresses again, and two
of three control plane members can bring the old cluster back, with its virtual addresses.
Check too what the hardware controller does after a power failure: the machine must stay
off. Install it again or clear its disks before somebody else uses it.

What the cluster made elsewhere stays there, for example its volumes and users on an
external Ceph cluster.

## Vendor tools and APIs

| Effect | Tool or resource | Document |
| --- | --- | --- |
| Input of the installer | `install-config.yaml`, `agent-config.yaml`, manifests in `openshift/` | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Disk encryption | `openshift-install agent create cluster-manifests`, `AgentClusterInstall.spec.diskEncryption` | The same |
| Boot image | `openshift-install agent create image`, which calls `oc` and `nmstatectl` | The same |
| Waits | `openshift-install agent wait-for bootstrap-complete` and `install-complete` | The same |
| FIPS | `openshift-install-fips` | [Support for FIPS cryptography](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/installation_overview/installing-fips) |
| Time, kubelet | `MachineConfig`, `KubeletConfig` | [Machine configuration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/machine_configuration/index) |
| Proof and channel | `ClusterVersion`, `Node`, `ClusterOperator` | [Updating clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index) |
| Shutdown of the members | `oc debug node/<node> -- chroot /host shutdown -h 2` | [Graceful shutdown](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/backup_and_restore/graceful-shutdown-cluster) |
| Operators | `Subscription`, `InstallPlan`, `ClusterServiceVersion` | [OLM Subscription](https://olm.operatorframework.io/docs/concepts/crds/subscription/) |
| Rights on operators | `OLMConfig`, `spec.features.roleAggregation` | [How to turn off the aggregation](https://access.redhat.com/kb/7151111) |

## Not proved yet

- The platform `baremetal` with virtual IPs on KubeVirt guests. Build one such cluster
  first, before all others.
- Disk encryption on three physical members. It ran with one member and an emulated TPM.
- The boot image with Secure Boot on virtual machines.
- An install on physical hosts, and one with more than one member. In December 2026
  OpenShift 4.22.22 was installed several times on one host, a virtual machine behind a
  stand-in for its hardware controller, through a mirror. It took 32 to 41 minutes. It was
  also interrupted and started again, removed, and built again after its disk was lost.
  4.22.26 was installed there once. `apply` was killed while the cluster installed itself,
  and the next one completed it.
- The question to the service on the first control plane member which check a member did
  not pass. The path, the token and the answer come from the sources of the installer.
- The shutdown of several members by `destroy`. One member alone was off 3 minutes after
  its notice of 2 minutes. Bootwright waits 5.
- The runbook for a cluster with several members, with FIPS or with disk encryption. For
  one virtual machine, an agent that only knew the pages followed it to the end (December
  2026). It needed help twice, and those pages are corrected. `capture --check` then found
  no difference to the input.
- One boot image under several names in the artifact server.
- The approval program with an operator that needs several CSVs in one plan.
- `ovnKubernetesConfig` and `kubelet` as manifests of the install together with FIPS.
