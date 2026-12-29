# acm-member

Joins a cluster to a hub of Advanced Cluster Management (ACM), which then shows and
manages it. Bind it to each cluster that is no hub, and name the
[group](../../specs/gitops/groups.md) of the hubs as `hub`: the cluster joins the primary.
A single hub is a group of one. It delivers `fleetMember`.

| Step | Does |
| --- | --- |
| `join` | The program `join.py` makes the `ManagedCluster` on the hub, takes the content that the hub makes for this cluster, applies it here, and waits until the hub says that the cluster is accepted, joined and available. |

The hub never gets a login of this cluster. An agent runs here and asks the hub to join.
The content for this agent holds a login of the hub and its pull secret, so it goes straight
from the one API to the other.

**The hub rules this cluster.** Its administrators can change anything here through the
agent. And the administrators of this cluster can read the pull secret of the hub.

`labels` are labels of the cluster on the hub, for example for the placements of your
policies. They are set once, when the cluster joins. Change them on the hub later.

The hub turns policies, applications and search on for the cluster: an annotation of the
`ManagedCluster` lets it make a `KlusterletAddonConfig` when there is none. To turn one off,
set `enabled: false` in it. When you delete it, the hub makes it again.

## What must exist before

- The add-on `acm` on each hub of the group
- The nodes of this cluster reach the API of each hub at its name, port 6443. The hubs do
  not need a way to this cluster.
- The nodes can pull the images of the hub's version of ACM. A mirror here needs the same
  images as the one of the hub.
- No agent of another hub on this cluster, and none that joined under another name. Else the
  add-on changes nothing (`safety.foreign`).
- The hubs give out the address of their API that OpenShift has. One of its own, in
  `hubKubeAPIServerConfig` of a `KlusterletConfig`, is not supported.

## Without Bootwright

Nothing of this is in Git: the `ManagedCluster` lives on the hub and is in its backup, and
the agent belongs to the hub.

| Task | How |
| --- | --- |
| Start | Kubernetes keeps the agent running. |
| Look | On the hub: `oc get managedclusters`. Here: `oc get klusterlet klusterlet -o yaml`. |
| Renew | The agent renews its login by itself. After a long time without the hub it has none that works: [join again](#join-again-by-hand). |
| Upgrade | The hub upgrades the agent with itself. |
| Change labels | On the hub: `oc label managedcluster <name> role=workload` |
| Backup | It is in the backup of the hub. |
| Restore | [Another hub took over](#another-hub-took-over) |

### Join again by hand

This also moves the cluster to this hub from another one. The content holds secrets, so it
goes from the one `oc` to the other:

```sh
for part in crds import; do
  oc --kubeconfig <of the hub> get secret <name>-import -n <name> -o jsonpath="{.data.$part\.yaml}" |
    base64 -d | oc --kubeconfig <of the cluster> apply --server-side --force-conflicts -f -
done
```

When it says `no matches for kind "Klusterlet"`, the cluster has just learned this kind:
run it again. Run it again too when the cluster stays with an old hub that still works: the
agent then writes the login of that hub back.

### Another hub took over

**The active hub is lost.** After the
[restore](../acm-backup-schedule/README.md#the-active-hub-is-lost), ACM moves the clusters
over by itself. When one stays `Pending Import`, join it by hand as above.

Bootwright does not move it: it cannot know that a hub that does not answer is lost for
good. It stops with `safety.foreign` until the cluster works for the new hub.

There was no backup, so the new hub does not know the cluster: delete the Secrets
`bootstrap-hub-kubeconfig` and `hub-kubeconfig-secret` in the namespace
`open-cluster-management-agent` of this cluster, then run `bootwright apply`.

**Both hubs work**, and `primaryRef` names the other one now: `bootwright apply` moves the
cluster. The new hub needs each `ManifestWork` that people and products made on the old one
for this cluster. While one is missing, `apply` waits and names it. It compares the names
only, and leaves out the add-ons of ACM: turn on at the new hub what you turned on at the
old one. Afterwards take the cluster away on the old hub:
`oc delete managedcluster <name>`. That takes some minutes, and it stays with the new one.

In each case, what the old hub brought is deleted after
[one hour](../../knowledge_base/operations/metro-dr.md#traps), except the objects that the
new hub brings too.

## Owner mark and removal

The `ManagedCluster` has the label `bootwright.io/owner`. The objects of the agent have
none, because the hub changes them.

`bootwright destroy` of this add-on detaches the cluster: the hub deletes **all that it
brought here**, then the agent goes. While the hub has more work on this cluster than the
agent, its add-ons and its backup, for example the protection of volumes, the removal stops
and names it. Some CRDs and cluster roles of the agent stay.

When the whole cluster goes, nothing is detached. The hub shows it as `Unknown` until
somebody deletes it there: `oc delete managedcluster <name>`.

After more than ten joins of one cluster in an hour, the agent asks no more, and its log
says `too many CSRs created already on the hub`. Kubernetes clears them after an hour.

## Not proved yet

The program and its page ran on three small Kubernetes clusters, with the hub, the import
controller and the agent of ACM in their public builds:

- A cluster joined and left ten times in a row, by the program and by the page. A join took
  5 to 8 seconds, and to leave took 21 to 68.
- `primaryRef` named the other hub while both worked: the program waited for the
  `ManifestWork` that only the old one had, then moved the cluster. Ten moves in a row ended
  well. The first ones took 28 to 90 seconds, the later ones up to 5 minutes: each move
  starts the agent again, and Kubernetes lets it wait longer each time.
- The active hub was turned off, and the other one got a copy of the `ManagedCluster`, as a
  restore brings it. The cluster worked for it 58 seconds after the commands above. What the
  lost hub had brought was still there, because the new one had the same `ManifestWork`.
- An agent that lost its operator while it was leaving, and an old hub that came back and
  still called the cluster its own: both were seen there, and the program ends both.

There was no real ACM in it: nothing there makes the `KlusterletAddonConfig`, no add-on of
ACM ran on the cluster, and no cluster moved over by itself. It never ran on OpenShift.
