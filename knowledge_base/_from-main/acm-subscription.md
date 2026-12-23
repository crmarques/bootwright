# The approval target comes from an operator

The [ACM hub step](../../addons/acm/addon.yaml) names the
`multicluster-engine` Subscription in `approve`. Its
[chart](../../addons/acm/k8s/hub/templates/multiclusterhub.yaml) renders
a `MultiClusterHub`. Reproduce this from the repository root using synthetic
values.

```sh
helm template hub addons/acm/k8s/hub \
  --set-string catalogSource=example,engineChannel=demo,engineStartingCSV=example.v1
```

The single resource contains the `mce-subscription-spec` annotation. Its JSON
carries the catalog, channel, `Manual` approval and starting CSV. A search
for `kind: Subscription` in this render alone misses that relationship.

Compare those values with the approval inputs when reviewing a chart change.
The [live approval checks](../../specs/gitops/packages.md#checks-and-approve)
still need the operator-created Subscription and InstallPlan. The render
leaves [operator behavior on the selected release](../../addons/acm/README.md#not-verified)
unverified.
