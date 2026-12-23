# Cluster networks

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** Node networks, secondary and user-defined networks, network
  policies, address pools, and the other add-ons that belong to no extension
- **Related:** [load-balancer](load-balancer.md),
  [packages](../gitops/packages.md), [playbooks](../gitops/playbooks.md),
  [bindings](../gitops/bindings.md), [retirement](../lifecycle/retirement.md)
- **Background:** `knowledge_base/openshift/secondary-networks.md`,
  `knowledge_base/openshift/metallb.md`

## Model

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `nmstate` | KubernetesCluster (openshift) | | `nmstate` | Install the operator and its instance. |
| `node-networks` | KubernetesCluster (openshift) | `nmstate` | `nodeNetworks` | Configure OVN bridge mappings and dedicated uplinks using NMState, and revert them on removal (PACKAGES-57). |
| `secondary-networks` | KubernetesCluster (openshift) | | `secondaryNetworks` | Publish Localnet secondary networks through OVN-Kubernetes. |
| `guest-bridge` | KubernetesCluster (openshift) | `virtualization` | `guestBridge` | Publish an installation-time Linux bridge to a dedicated KubeVirt namespace. |
| `user-defined-networks` | KubernetesCluster (openshift) | | `userDefinedNetworks` | Publish isolated OVN Layer2 or Layer3 networks to selected namespaces. |
| `network-policies` | KubernetesCluster | | | Apply native primary and secondary network policies. |
| `metallb` | KubernetesCluster (openshift) | | `loadBalancer` | Install the operator, instance and layer-2 address pools, each limited to the interfaces it names. |
| `cert-manager` | KubernetesCluster (openshift) | | `certManager` | Install the certificate manager. |
| `openshift-virtualization` | KubernetesCluster (openshift) | | `virtualization` | Install the operator and the virtualization instance. |
| `git-content` | KubernetesCluster, repeatable | | | Apply a selected repository folder. |

`global-load-balancer` is in [load-balancer](load-balancer.md).

| Native object | Proof | What absent means |
| --- | --- | --- |
| A `NodeNetworkConfigurationPolicy` of `node-networks` | The annotation `bootwright.io/owner` that the `policies` step sets from `bw.addonRun.id`, and the `uid` that the step's outputs record. | No object with the recorded `uid` exists. An object of the same name with another `uid` is not the package's. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install NMState | OLM `Subscription` and the `NMState` instance | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking) |
| Configure node networks | `NodeNetworkConfigurationPolicy` | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking) |
| Mark the node policies (CLUSTER-ADDONS-6) | The annotation `bootwright.io/owner`, by a patch through the Kubernetes API | [Kubernetes API reference](https://kubernetes.io/docs/reference/kubernetes-api/) |
| Observe node networks | `NodeNetworkConfigurationEnactment` and `NodeNetworkState` | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking) |
| Revert and remove node networks (PACKAGES-57) | JSON patch of the policy to `state: absent`, then its deletion | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking) |
| Publish secondary and user-defined networks | `ClusterUserDefinedNetwork` | [Multiple networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/multiple_networks/index) |
| Publish a guest bridge | `NetworkAttachmentDefinition` with the `bridge` CNI | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking) |
| Apply network policies | `NetworkPolicy`, `MultiNetworkPolicy` | [Network policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/), [Multiple networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/multiple_networks/index) |
| Install MetalLB and its pools | OLM `Subscription`, `MetalLB`, `IPAddressPool`, `L2Advertisement` | [MetalLB](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/ingress_and_load_balancing/load-balancing-with-metallb) |
| Install cert-manager | OLM `Subscription` | [cert-manager Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/security_and_compliance/cert-manager-operator-for-red-hat-openshift) |
| Install virtualization | OLM `Subscription` and `HyperConverged` | [Installing virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/virtualization/installing) |
| Apply a repository folder (`git-content`) | An Argo CD `Application` on the folder | [Declarative setup](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/) |
| Remove networks and operators | The vendor's removal procedure: no cascade deletes the kinds of CLUSTER-ADDONS-10 | [Virtualization networking](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/networking), [Multiple networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/multiple_networks/index) |

## Rules

### Delivery of networks

- **PACKAGES-40** Bootwright MUST ship network configuration as independent
  add-ons (DEC-74): `node-networks` for NMState, `secondary-networks` for
  Localnet, `guest-bridge` for an existing Linux bridge,
  `user-defined-networks` for isolated OVN Layer2 or Layer3 networks, and
  `network-policies` on a separate governance route.
- **CLUSTER-ADDONS-1** The network add-ons MUST reserve primary network
  selection at namespace creation, require explicit opt-in labels, restrict
  their assignment to platform administrators, and verify enforcement on each
  attachment before they admit traffic.
- **PACKAGES-48** The network add-ons MUST separate node policy enactment from
  namespace publication, limit the initial policy rollout to one node at a
  time, and never capture and move a live host address while the cluster
  applies a policy.
- **CLUSTER-ADDONS-2** A shared storage uplink MUST use an installation-time
  bridge or a separate VM path. The default route stays on the machine network.
- **CLUSTER-ADDONS-3** The network add-ons MUST verify node state, network
  readiness, storage source addresses and guest connectivity independently, and
  refuse overlapping bridge ownership.
- **CLUSTER-ADDONS-4** A network add-on MUST apply an explicit absent state
  only after live consumers are drained (DESTROY-50). For
  `node-networks` that is the `undo` of PACKAGES-57.
- **CLUSTER-ADDONS-5** An operator SHOULD validate node policy enactments,
  endpoint isolation, live migration of virtual machines and storage
  reachability before a rollout of an additional cluster network grows, and
  select its namespaces administratively.

### Marking node policies

- **CLUSTER-ADDONS-6** The `policies` step of `node-networks` MUST follow
  `bridges` and revert it (PACKAGES-56). It reads, by each name of the
  `bridges` input, the `NodeNetworkConfigurationPolicy` with the label
  `app.kubernetes.io/part-of: node-networks`, sets the annotation
  `bootwright.io/owner` to `bw.addonRun.id` where it is missing, and refuses a
  missing policy or one whose annotation names another run.
- **CLUSTER-ADDONS-7** The output `policies` MUST record per policy the `uid`,
  the localnet names of its OVN bridge mappings, each bridge it creates with
  its ports, the nodes of its enactments, and the revert: its own desired state
  with every interface it adds and every bridge mapping set to `state: absent`.
  The revert comes from the live policy at that apply. A later Git change never
  changes it.

### Removing node networks

- **PACKAGES-57** `node-networks` MUST mark and freeze its policies in the
  `policies` step. On `destroy --disposition remove`, after `bridges` is
  withdrawn, its `undo` MUST act in the order of this table.

  | Order | The `undo` |
  | --- | --- |
  | a | Refuses while a consumer uses a recorded policy. A consumer is a `ClusterUserDefinedNetwork` or `NetworkAttachmentDefinition` of a recorded localnet, an unfinished pod whose `k8s.v1.cni.cncf.io/network-status` names such an attachment, or a `NodeNetworkState` that reports a port on a recorded bridge that the policy did not add. A read that fails refuses too. The refusal names each consumer by kind, namespace and name. |
  | b | Replaces the desired state of each policy with its revert, by a JSON patch whose first operations test the recorded `uid` and the annotation. Then it waits until every enactment (label `nmstate.io/policy`) reports `Available` at the generation of the patch, and each recorded node has such an enactment or no longer exists. An enactment that reports `Failing` or `Aborted` at that generation stops the `undo` before any deletion. |
  | c | Deletes each reverted policy with `preconditions.uid` set to the recorded `uid`, so an object recreated under the same name is never deleted. |
  | d | Never patches or deletes a policy without the run's annotation or with another `uid`. Such a policy counts as gone for the run and stays. |

- **CLUSTER-ADDONS-8** The observer of `policies` MUST answer as this table
  states. A read that fails gives `unknown:<check>`.

  | Recorded outputs | Live | Answer |
  | --- | --- | --- |
  | Present | Every recorded policy is live with its `uid` and annotation. | `present` |
  | Present | No recorded policy is. | `absent` |
  | Present | Some are. | `partial` |
  | Absent | No policy carries the annotation. | `absent` |
  | Absent | A policy does. | `partial` |

### Address pools

- **CLUSTER-ADDONS-9** `metallb` MUST limit the layer-2 advertisement of a pool
  to the `interfaces` that the pool lists. A pool that lists none advertises on
  every interface. The cluster checks a listed interface (`br-ex`,
  `routingViaHost`, `ipForwarding`), and PACKAGES-59 the rest.

### Removal

- **CLUSTER-ADDONS-10** The extension `openshift` MUST list the kinds of this
  table in `protectedResources`, so that no cascade deletes node networking,
  network attachments or user-defined networks (DESTROY-64). They are detached
  and removed with the vendor procedure, or reverted by the run's own `undo`.

  | Group | Kinds |
  | --- | --- |
  | `nmstate.io` | `NodeNetworkConfigurationPolicy` |
  | `k8s.cni.cncf.io` | `NetworkAttachmentDefinition` |
  | `k8s.ovn.org` | `UserDefinedNetwork`, `ClusterUserDefinedNetwork` |

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The operators NMState, MetalLB, cert-manager and virtualization | OLM keeps them running | Nothing to renew | The channel in Git, then `InstallPlan.spec.approved: true` | The same content from Git |
| Node networks (`NodeNetworkConfigurationPolicy`) | NMState applies them; `state: absent` takes one back | Nothing to renew | With NMState | From Git |
| Secondary and user-defined networks, attachments, policies and address pools | The cluster keeps them | Nothing to renew | Nothing to upgrade | From Git |
| The global load balancer ([load-balancer](load-balancer.md)) | `oc rollout restart` of its `DaemonSet`; removal through Git | Nothing to renew: HAProxy forwards the TLS stream | New image digests in the GitOps values (CLUSTER-ADDONS-19) | From Git |
| The folder of `git-content` (`Application`) | `argocd app sync` | Nothing to renew | Commits to Git | From Git |

Vendor documents: [Administrator tasks for
Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators),
[argocd app
sync](https://argo-cd.readthedocs.io/en/stable/user-guide/commands/argocd_app_sync/).
