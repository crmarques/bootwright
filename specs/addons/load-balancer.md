# One address for the applications of several clusters

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-on `global-load-balancer`: one address that several clusters share,
  and how a name finds the cluster that has its application
- **Related:** [networks of a cluster](networks.md), [add-ons](../gitops/addons.md),
  [bindings](../gitops/bindings.md)
- **Background:** `knowledge_base/services/vrrp-keepalived.md`

## Model

An application can run on one cluster today and on another one tomorrow. Its DNS name
leads to one address that all these clusters share, and never has to change.

```
 git.example.test ─► 192.0.2.10, held by one balancer
                          │ which cluster has git.example.test?
          ┌───────────────┴───────────────┐
   ingress of apps-east             ingress of apps-west
   answers 200: gets it             answers 503: gets nothing
```

| Part | On each cluster |
| --- | --- |
| Balancer | A pod with HAProxy and keepalived, two on each cluster. Each has an address of its own in the shared network. |
| Shared address | keepalived gives it to exactly one balancer of all clusters. When that one is gone or reaches no cluster, another one takes it. |
| Applications | A list of names. Each balancer asks the ingress of every cluster for each name, every 3 seconds. |

A name goes to every cluster that has the application. So one that moves is found where
it is now, and one that runs on several of them at a time is shared out. The balancer
cannot know that only one copy may work: whoever moves it ends the old one first.

Whoever is in the shared network can take the address. So nothing else belongs there, and
no virtual machine of somebody else.

TLS goes through to the ingress of the cluster. The balancer reads only the name at the
start of the connection, and has no key.

## Rules

- **CLUSTER-ADDONS-33** A connection MUST only go to a cluster whose ingress gives an
  answer below 500 for this name, but not 404, with a certificate that is valid for it. A
  name that is not in `applications` is refused.
- **CLUSTER-ADDONS-34** Before anything is installed, the step `names` MUST prove that
  every name of `applications` stands there once and leads to the shared address and to
  nothing else, and that no address has two uses.
- **CLUSTER-ADDONS-35** The step `answers` MUST be done only when every balancer of this
  cluster is ready and the shared address answers.
- **CLUSTER-ADDONS-36** A balancer MUST give the shared address away when its HAProxy
  dies or hangs, or reaches the ingress of no cluster. Many clients alone are no reason.
  It MUST NOT take the address back from one that works.
- **CLUSTER-ADDONS-37** A balancer MUST only run on a node with the bridge, and MUST NOT
  take part before the router of the shared network has answered it there.
- **CLUSTER-ADDONS-38** After a change of `applications`, a connection MUST be able to go
  on for one hour. A configuration that HAProxy refuses changes nothing, also after a
  restart, and the pod is not ready as long as it is there.
- **CLUSTER-ADDONS-39** The pods MUST use neither the network of the node nor a port of
  it. The rights over the network of their own pod belong to their account alone.

## Kinds

- `Addon`: `addons/global-load-balancer/addon.yaml`, with its inputs
