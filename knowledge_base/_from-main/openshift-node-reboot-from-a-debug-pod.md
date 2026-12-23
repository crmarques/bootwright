# A node reboots again and again after a debug-pod reboot

`oc debug node/<node> -- chroot /host systemctl reboot` reboots the node before
the debug pod's container exits, so the kubelet never records its end. After the
reboot the kubelet finds the pod still bound to the node with no terminated
container, starts it again, and the node reboots again. In one run a node booted
twelve times in 43 minutes, and it stopped only when the pod reached
`ContainerStatusUnknown`. A wait on the node's `bootID` looks hung through the loop,
and `journalctl --list-boots` on the node shows it.

Use `oc debug node/<node> -- chroot /host shutdown -r +1`. The command returns at
once, the pod completes and the node reboots a minute later. After a loop, delete the
leftover debug pod. A rebooting action that Bootwright runs on a node is owned by
[cluster maintenance](../../specs/lifecycle/maintenance.md); this page applies to any
runbook or add-on playbook that reboots a node through `oc debug`.
