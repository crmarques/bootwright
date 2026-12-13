# From direct delivery to GitOps

Use one cluster from the [multi-site blueprint](../cloud-platform/input-files).
Keep the Environment, services, physical machines, networks, Ceph and
workload clusters. Omit the virtual hubs, KubeVirt providers, Git and fleet
declarations, Git credentials and all bindings except machine tuning and
the Ceph upgrade. The [offline test](../../api/v1alpha1/orchestration_test.go)
assembles and validates both snapshots.

1. Add [direct](direct) to that input tree. Review the cluster-wide grant
   for this operator and verify the catalog, image identities and rendered
   resources. Request `AddonBinding/cert-manager`. Bootwright applies the
   package on `ocp-east` and records identities and readiness. Future
   updates need reviewed blueprint changes and explicit apply.
2. For a later transfer replace the direct example files with [transfer](transfer).
   The same binding, package, target and inputs now select a GitOps layer.
   Provide an existing protected project, a verified CA and three separate
   credentials through the keyring. The engine gets read access to that
   project alone. Check that unauthorized routing changes are refused.
3. Compare the candidate against the last verified direct render. Freeze
   further direct writes before adoption. Verify the same live identities,
   child revision, readiness and root tracking before recording transfer.
   Interrupt the operation at each transition and resume its pinned work.
   A failed Git fetch must never reinstate direct ownership.
4. Review a layer-only change. Verify convergence with Bootwright offline
   and refresh the independent recovery point.

These are alternative input sets. Including both declares the same binding
twice. The fixtures exercise the API contract. Proving adoption and recovery
requires the [live rehearsal](../../PLAN.md#provisioning-acceptance).
