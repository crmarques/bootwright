# rhel

`rhel` teaches Bootwright Red Hat Enterprise Linux: installs, registration,
updates and settings of the running system.

| Topic | Answer |
| --- | --- |
| Gives | Operating systems (`MachineOS`), with the features `inventoryMedium`, `inventoryReport` and `report`. |
| Limits | The installer takes only an `http` Proxy with no login (RHEL-7). PCRs 4, 8 and 9 are refused for disk unlock (OS-44). Under FIPS, no Ed25519 keys (RHEL-54). `rhel-update` refuses a downgrade or major change (OS-61). |
| Rights | `machine`: network and root on the machine, to prove, finish and unregister it. `root`: root on the controller, only for `prepare` and `inventoryMedium`: `mkksiso` mounts file systems (RHEL-25). |
| On the controller | `lorax`, `xorriso`; for inventory media also `squashfs-tools`, `e2fsprogs`, `binutils`, `dracut` (RHEL-25). |
| From the operator | A RHEL boot medium (RHEL-1). To register, organization and activation key, and a Satellite's CA if used (OS-29). Its content view must not be newer than `version`, unless `config.updates.policy` is `latest` (RHEL-57). For a move, three Secrets (OS-67). |
| After an interruption | A cut while a medium is built needs no confirmation (RHEL-55). An interrupted move resumes from its receipt (RHEL-50). Uncertain update results need your review (OS-62). A module still running blocks a new one (OS-68, RHEL-45). |
| A removal leaves | Day-2 host settings (no `undo`) and the earlier server's CA files (RHEL-52). Only the recorded registration is given back (RHEL-31). |

The rules are in `install.md`, `updates.md`.
