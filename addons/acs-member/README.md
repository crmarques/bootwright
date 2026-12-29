# acs-member

Registers a cluster in the central part of Red Hat Advanced Cluster Security, and installs
the sensors that watch it. It delivers `securityMember`. Bind it to each cluster, also to
the hubs.

| Step | Does |
| --- | --- |
| `registration` | Gets a secret for one cluster and one hour from the central part, and puts it on this cluster |
| `sensors` | `SecuredCluster` `stackrox-secured-cluster-services` |
| `connected` | Waits until the central part says that the sensor of exactly this cluster is healthy |

## What must exist before

- `acs` on this cluster, with the version of the central part.
- `acs-central` on the group in `center`. `host` and `adminLogin` are the same as there.
- This cluster and the controller reach `host` at port 443.

## When it says that another cluster has the name

The central part knows clusters by their name, and this one is there with another identity.
After a cluster was rebuilt, this is the entry of the old one. Look at it first: when the old
cluster is gone for good, delete it on the page `Platform Configuration`, `Clusters`. Its
findings go with it. Then run `bootwright apply` again. To give up this add-on instead, use
`bootwright forget`.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator keeps the sensors running. They protect the cluster also while the central part is away. |
| Renew | The sensor renews its certificates by itself. |
| Central part with an empty database | Run the block `Register the cluster` of the runbook. |
| Upgrade | With `acs`, after the central part |

## Owner mark and removal

The mark is the label `bootwright.io/owner`. `SecuredCluster` has the options `Prune=false`
and `Delete=false`, so Argo CD never deletes it. `destroy` first asks the central part, then
removes the sensors with their certificates, and the entry of the cluster with its findings.
When the central part does not answer, nothing changes. When it is gone for good, delete
`SecuredCluster` by hand, and use `bootwright forget`.

`Secret/cluster-registration-secret` stays while the add-on is there, because the operator
wants to see it. After one use or one hour, it opens nothing any more. When it is lost, the
block `Register the cluster` of the runbook makes a new one.

## Not proved yet

The program ran on small Kubernetes clusters with the public build 5.0.2: a first
registration, one after an empty database and one after a late backup, a lost secret, a
second cluster with the same name, and the removal. It never ran on OpenShift.
