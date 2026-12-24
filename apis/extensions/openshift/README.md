# openshift

`openshift` teaches Bootwright Red Hat OpenShift clusters: install, release in
Git, image mirrors and operator approval.

| Topic | Answer |
| --- | --- |
| Gives | Clusters (`KubernetesCluster`), with a `ReleasePath` in Git. The gate (`Gate`) that approves the install plan of an operator. |
| Limits | 1, 3, 4 or 5 control plane nodes (OPENSHIFT-2), none added later (OPENSHIFT-38). A node cannot leave while its Machine stays declared (OPENSHIFT-44). Open vSwitch interfaces in a node's network are refused (OPENSHIFT-63). A `vsphere` cluster uses one placement (OPENSHIFT-72). The installer checks no certificate of a registry; Bootwright checks them before the build, and the files after it (OPENSHIFT-130). The login of a registry that the routes exclude is left out (OPENSHIFT-134). |
| Rights | `network`: it talks to the cluster API and checks DNS names and virtual IPs (OPENSHIFT-19, OPENSHIFT-22, OPENSHIFT-23). `cluster`: the gate also gets the login of the target cluster, to read OLM and approve plans (OPENSHIFT-119, OPENSHIFT-120). |
| On the controller | `nmstatectl` (OPENSHIFT-129), `oc`, `kubectl`, `openshift-install`, `oc-mirror`, and for FIPS `openshift-install-fips` with a controller in FIPS mode (OPENSHIFT-115). |
| From the operator | Pull secret, best with logins that can only pull (OPENSHIFT-130), and node SSH key (OPENSHIFT-12), DNS names (OPENSHIFT-22). As needed: `replay.yaml` (VERSIONS-7), for upgrades without an update service each release by digest with its signature in Git (VERSIONS-12), and for a physical worker the boot from its image within 24 to 48 hours (OPENSHIFT-131) and the confirmation of its key (OPENSHIFT-53). |
| After an interruption | A cut in `prepare`, `act`, `undo` or `join` needs no confirmation: `observe` shows what still works (OPENSHIFT-125). No new image is built once a node may have booted one (OPENSHIFT-21). An `unknown` install that continues waits in the restored work folder (OPENSHIFT-30). If no case is proved: repair access and `apply`, or `destroy` and `apply` (OPENSHIFT-33). |
| A removal leaves | Node disks are not erased; they follow `onRemoval` (OPENSHIFT-46). Content in Git is not changed. |

The rules are in `cluster.md`, `install.md`, `releases.md`, `operators.md`.
