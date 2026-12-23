# OpenShift install vendor tools

- **Extension:** `openshift`
- **Owns:** The vendor tool and document of each effect that
  [install](install.md) has on a cluster
- **Related:** [install](install.md), [releases](releases.md),
  [operators](operators.md)

## Tools

The tools of a release are in [releases](releases.md).

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Installer inputs | `install-config.yaml`, `agent-config.yaml` and install-time manifests in the installer's `openshift/` folder | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Disk encryption | `openshift-install agent create cluster-manifests`, then `AgentClusterInstall.spec.diskEncryption` (`enableOn`, `mode: tpmv2`) in `agent-cluster-install.yaml` | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Build the boot image | `openshift-install agent create image` (`openshift-install-fips` for a FIPS cluster). It creates the work folder. | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Check the network of the nodes (OPENSHIFT-129) | `nmstatectl gc` on the controller, which the installer runs | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Read the release for the boot image (OPENSHIFT-130) | `oc adm release info` and `oc image extract`. The installer runs them for the build, Bootwright before and after it. | [OpenShift CLI administrator commands](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/cli_tools/openshift-cli-oc) |
| Present the image | The operation `boot` of the node's provider, for example Redfish virtual media or `virsh change-media` | [Redfish VirtualMedia](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json), [virsh](https://libvirt.org/manpages/virsh.html) |
| Publish the boot image, and delete it (OPENSHIFT-14, OPENSHIFT-15) | Own: a file below a random path of the artifact server (SERVICES-39), or the media path of the guest's provider | [nginx core module](https://nginx.org/en/docs/http/ngx_http_core_module.html) |
| Wait for the install | `openshift-install agent wait-for bootstrap-complete`, then `agent wait-for install-complete`, in the work folder | [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Completion and identity | `ClusterVersion` (`Available`, `status.history`, `ClusterVersion.spec.clusterID`) and `Node`, read with the administrator kubeconfig | [Updating clusters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.14/html-single/updating_clusters/index) |
| Node labels and taints | A patch of the `Node` objects through the Kubernetes API | [Nodes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html-single/nodes/index) |
| Add a worker | `oc adm node-image create`, `oc adm node-image monitor`, `oc adm certificate approve` | [Nodes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html-single/nodes/index), [Approving CSRs](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/installing_on_bare_metal/index) |
| A worker leaves | `oc adm drain`, then `oc delete node`. The offline path deletes the node without a drain. | [Nodes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html-single/nodes/index) |
| The platform `vsphere` | `platform.vsphere` of `install-config.yaml`. The installer writes from it the cloud provider configuration and the Secret `kube-system/vsphere-creds`. | [vSphere install parameters](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html/installing_on_vmware_vsphere/installation-config-parameters-vsphere) |
| Change the vCenter login of a running cluster (OPENSHIFT-49) | A replacement of the Secret `kube-system/vsphere-creds` | [Modify the vSphere configuration](https://access.redhat.com/solutions/6677901) |
| Time, kubelet, proxy, mirrors, trust | A chrony `MachineConfig`, a `KubeletConfig`, and the fields `proxy`, `imageDigestSources` and `additionalTrustBundle` of `install-config.yaml` | [Machine configuration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/machine_configuration/index), [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index) |
| Remove the cluster (OPENSHIFT-45, OPENSHIFT-46) | Own: the installer has no command for it. The `power off` and `eject` operations of each node's provider; no disk erase | [Redfish ComputerSystem](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json), [virsh](https://libvirt.org/manpages/virsh.html) |
