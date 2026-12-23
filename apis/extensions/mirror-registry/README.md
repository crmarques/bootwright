# mirror-registry

`mirror-registry` teaches Bootwright the mirror registry for Red Hat OpenShift:
a small Quay that Red Hat's own installer sets up on a machine.

| Topic | Answer |
| --- | --- |
| Gives | Image registries (`Registry`), with the feature `fill`. It requires the extension `host-services`. |
| Limits | It has not run on a real machine yet (`knowledge_base/services/mirror-registry.md`). Red Hat supports it only for the images that install a disconnected OpenShift. IBM names no registry that it supports, so images of IBM work there without such a promise. One endpoint, `bindAddress: 0.0.0.0` and a port from 1024 (MIRROR-REGISTRY-2). Two passwords of at least 8 characters (MIRROR-REGISTRY-5). The writer could still write outside of a fill, and only Bootwright holds that login (MIRROR-REGISTRY-10). |
| Rights | `host`: it needs network and root on the Machine that `machineRef` names, to make the account of the registry, to set one SELinux boolean and to open the firewall (MIRROR-REGISTRY-1, MIRROR-REGISTRY-3, HOST-SERVICES-5). |
| On the controller | The installer `mirror-registry` in the catalog, from Red Hat's download page (CONTROLLER-39). A missing `podman` is installed on the Machine of the service (SERVICES-4). |
| From the operator | An OpenShift subscription, the logins of a writer and of a reader, and a server certificate (SERVICES-33). Room for the images in `/home` of the Machine. |
| After an interruption | A first start that was cut deletes the account and starts again (MIRROR-REGISTRY-6). A cut upgrade is repeated, never taken back (MIRROR-REGISTRY-9). |
| A removal leaves | Installed packages (SERVICES-4) and the SELinux boolean `container_manage_cgroup`. The account, the images and the logins go. |

The rules are in `mirror-registry.md`, and those for the firewall in
`host-services.md` of the extension `host-services`.
