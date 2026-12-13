# The namespace belongs to another layer

In the cloud-platform example, `platform/apps` contains a LimitRange for
`shop`. The [platform grant](../../examples/cloud-platform/input-files/gitops/bindings/platform.yaml)
allows only two namespaced kinds. Moving the
[Namespace](../../examples/cloud-platform/gitops-repos/governance/quotas/common/content/namespace.yaml)
into that directory would require a cluster-scoped permission.

The [application binding](../../examples/cloud-platform/input-files/addon-bindings/platform-apps.yaml)
orders the governance step first on each workload cluster. For a missing
namespace, inspect that prerequisite and the `root-platform` and
`layer-platform` projects in the
[example hand-off](../../examples/cloud-platform/README.md#example-hand-off-on-ocp-east)
before considering wider access.

Check the example offline from the repository root.

```sh
python3 -I tests/test_contracts.py PlatformContracts.test_delegated_project
```

The [fixture check](../../tests/test_contracts.py) compares the declared grant,
the example project and the selected YAML resources. Cluster admission and
the ordering of future Git changes need separate evidence under the
[engine contract](../../specs/gitops/engine.md).
