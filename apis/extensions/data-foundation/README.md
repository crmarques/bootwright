# data-foundation

`data-foundation` teaches Bootwright external Ceph storage and metro disaster
recovery for OpenShift, with Fusion Data Foundation.

| Topic | Answer |
| --- | --- |
| Gives | The gate (`Gate`) that verifies the vendor's script for external Ceph. The add-ons `fdf-*` use it. |
| Limits | A live script that differs from the vendor's bytes blocks the step (PACKAGES-23). Synchronous peering is only for two members of one Fleet (DATA-FOUNDATION-11). `destroy --all` is refused while the source Ceph cluster stays, until `--disposition remove` (DATA-FOUNDATION-15). |
| Rights | `cluster`: network and the login of the target cluster. The gate reads the script of the live ConfigMap and compares it with the vendor source (PACKAGES-23, DATA-FOUNDATION-3). |
| On the controller | Nothing more. |
| From the operator | An external Ceph cluster, and a vendor export for `fdf-external-import`. The ConfigMap name of the script. Optionally an `ObjectGateway` and its CA bundle (PACKAGES-54). On first use, the administration login of the source cluster is named (DATA-FOUNDATION-2). |
| After an interruption | The playbook stops on an unexpected key rotation (DATA-FOUNDATION-4). A user counts as absent only when the observer proves it, else the answer is `unknown` (PACKAGES-19). |
| A removal leaves | The RGW user `rgw-admin-ops-user` (DATA-FOUNDATION-9) and users that the run did not create (DATA-FOUNDATION-4). No cascade deletes storage or disaster recovery resources (DATA-FOUNDATION-16). |

The rules are in `data-foundation.md`.
