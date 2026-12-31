# One application moves by itself with Metro-DR

- **Rules:** METRO-DR-10, METRO-DR-12
- **Source:** the four objects of the add-on
  [metro-dr-placement](../../addons/metro-dr-placement/README.md), with other names. A test
  compares them.
- **Seen in a lab:** only a group, with the same four objects. Nobody ran one application by
  itself yet.

A [group](../../specs/gitops/groups.md) moves as a whole, with its one namespace of volumes. An
application that has to move alone needs no group and no Bootwright: a person writes four
objects for it, in a folder that the active hub reads, for example with
[git-content](../../addons/git-content/README.md). The [pair](../../addons/metro-dr-pair/README.md)
must exist. Here the application has the name `orders`, and its volumes are in the namespace
`web-shop`:

```yaml
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: root-orders
  namespace: openshift-gitops

spec:
  sourceRepos:
    - https://git.example.test/web-shop/orders.git

  destinations:
    - server: https://kubernetes.default.svc
      namespace: web-shop

  clusterResourceWhitelist:
    - group: ""
      kind: Namespace
---
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: orders
  namespace: openshift-gitops

spec:
  generators:
    - clusterDecisionResource:
        configMapRef: acm-placement
        requeueAfterSeconds: 30

        labelSelector:
          matchLabels:
            cluster.open-cluster-management.io/placement: orders

  syncPolicy:
    preserveResourcesOnDeletion: false

  template:
    metadata:
      name: root-orders-{{name}}

      labels:
        apps.open-cluster-management.io/pull-to-ocm-managed-cluster: "true"
        velero.io/exclude-from-backup: "true"

      annotations:
        apps.open-cluster-management.io/ocm-managed-cluster: "{{name}}"
        argocd.argoproj.io/compare-options: ServerSideDiff=true
        argocd.argoproj.io/skip-reconcile: "true"

    spec:
      project: root-orders

      source:
        repoURL: https://git.example.test/web-shop/orders.git
        path: deploy
        targetRevision: main

      destination:
        server: "{{server}}"
        namespace: web-shop

      syncPolicy:
        automated:
          selfHeal: true
          prune: false

        syncOptions:
          - ServerSideApply=true
          - FailOnSharedResource=true

        retry:
          limit: -1
          refresh: true

          backoff:
            duration: 30s
            factor: 2
            maxDuration: 10m
---
apiVersion: cluster.open-cluster-management.io/v1beta1
kind: Placement
metadata:
  name: orders
  namespace: openshift-gitops

  annotations:
    cluster.open-cluster-management.io/experimental-scheduling-disable: "true"

spec:
  clusterSets:
    - global

  numberOfClusters: 1

  tolerations:
    - key: cluster.open-cluster-management.io/unreachable
      operator: Exists

    - key: cluster.open-cluster-management.io/unavailable
      operator: Exists
---
apiVersion: ramendr.openshift.io/v1alpha1
kind: DRPlacementControl
metadata:
  name: orders
  namespace: openshift-gitops

  annotations:
    drplacementcontrol.ramendr.openshift.io/app-namespace: web-shop

spec:
  drPolicyRef:
    apiVersion: ramendr.openshift.io/v1alpha1
    kind: DRPolicy
    name: metro-dr

  placementRef:
    apiVersion: cluster.open-cluster-management.io/v1beta1
    kind: Placement
    name: orders
    namespace: openshift-gitops

  pvcSelector: {}
```

The content in `deploy` needs all that [this
table](../../addons/metro-dr-placement/README.md#what-must-exist-before) says. The hub gives the
finalizer to this application. When it brings applications of its own, each of them needs the
finalizer in Git. The namespace is a file there too, and a move leaves it alone:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: web-shop

  annotations:
    argocd.argoproj.io/sync-options: Delete=false
```

When the repository needs a login, the Argo CD of each member has to have it. A new
application starts nowhere until a person says where, once:

```sh
oc patch drplacementcontrol orders -n openshift-gitops --type merge \
  -p '{"spec":{"preferredCluster":"<member>"}}'
```

The program of the add-on proves its protection too, because the project has the name
`root-orders`. Each file is a login with the rights of an administrator. It prints what is
missing, and nothing when a move loses nothing. For an application that runs already on one
member, it also says where:

```sh
python3 -I addons/metro-dr-placement/programs/protection.py orders web-shop \
  hub.kubeconfig <member>=first.kubeconfig <other member>=second.kubeconfig
```

A move, a loss and a restored hub are the same as for a group: [move
it](../../addons/metro-dr-placement/README.md#move-the-group), [one site is
lost](metro-dr.md#one-site-is-lost), [where it is](metro-dr.md#where-a-group-is). Bootwright
does not look at it. So run the program above before each planned move.
