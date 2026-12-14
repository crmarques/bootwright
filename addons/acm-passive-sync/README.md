# acm-passive-sync

Restore passive management state without activating managed clusters.

Opt in only on an isolated passive hub with `mode: passive` and a
positive interval in minutes or hours. Verify the source, restore scope
and first completed backup before admitting the binding. A restore
includes credentials and may restore application resources. Prevent
restored writers from reaching members or publishing changes. Establish
that isolation independently of ACM. Require `cleanupBeforeRestore: None`
for Metro-DR. A stopped sync or a completed activation needs investigation.

Suspend this GitOps child before attended activation. Do not reapply a
stale Restore after takeover. The Metro-DR hub recovery workflow is
Technology Preview. Rehearse in a disposable environment.
