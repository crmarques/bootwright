# ingress-controller

Adds one more `IngressController` to the cluster: its own domain, its own address and its
own default certificate, for example for the applications of another segment. It delivers
`ingressController`.

| Step | Does |
| --- | --- |
| `credentials` | The certificate of `tls` as the Secret `<name>` in `openshift-ingress`. It never goes to Git. |
| `controller` | The `IngressController` `<name>`. The operator of the cluster then makes the pods and the Service `router-<name>` of the type `LoadBalancer`. |
| `answers` | The program `check-controller.py`: the controller is `Available`, its Service has an address of `addressPool`, and port 443 there shows exactly this certificate (CLUSTER-ADDONS-32). It changes nothing. |

It changes nothing on a node: no interface, no bond, no bridge. It also leaves the
controller with the name `default` as it is. The add-on is `repeatable`: one binding for
each controller.

## What must exist before

- A pool of the add-on `metallb` with the name `addressPool` that gives its addresses to
  this controller by itself. An `IngressController` cannot name a pool, so the pool
  selects the controller, by a label that the operator puts on the Service:

  ```yaml
  - name: guests
    networkRef: machine

    addresses:
      - 192.0.2.40/32

    serviceAllocation:
      serviceSelectors:
        - matchLabels:
            ingresscontroller.operator.openshift.io/owning-ingresscontroller: guests
  ```

  Every other pool needs `autoAssign: false` or a `serviceAllocation` too. Else MetalLB
  can take the address from there, and the step `answers` ends with an error.
- For a fixed address, let the pool hold only this one, as above, and name it in
  `address`. DNS can then name it before the controller is there.
- DNS records that lead the names below `domain` to the address.
- The computer on which Bootwright runs reaches port 443 of the address. When the segment
  is closed for it, the step `answers` waits 5 minutes, gives a note and goes on. Then
  look from inside of the segment.

## The default controller serves these routes too

A route belongs to every controller whose selectors fit it, and the one with the name
`default` has none. So it also serves the routes of this controller, on its own address.
For a segment that must stay apart, take them away from it. Look at its selector first,
because the command replaces it:

```
oc get ingresscontroller/default -n openshift-ingress-operator -o jsonpath='{.spec}'
oc patch ingresscontroller/default -n openshift-ingress-operator --type merge -p \
  '{"spec":{"routeSelector":{"matchExpressions":[{"key":"<label>","operator":"DoesNotExist"}]}}}'
```

`<label>` is a key of `routeLabels`. With `namespaceSelector` in place of
`routeSelector`, it is one of `namespaceLabels`. The routes of the cluster itself, such
as the one of the console, have no such label and stay. Bootwright never does this by
itself, because it changes the way to applications that already run. To keep it in Git,
put the object into a folder for the add-on `git-content`.

Everybody who may create a route can set its labels. So `routeLabels` alone keep nobody
out. Use `namespaceLabels` for that, which only administrators should set.

## Limits

- Nothing compares the names in the certificate of `tls` with `domain`.
- All traffic of an address goes through one node. When the nodes have their segments on
  one bond, it shares the bandwidth with the API and the storage of the cluster.
- In a segment where the nodes have no address, or for clients behind a router, the
  answers need a route back that this add-on does not make. See
  [metallb](../metallb/README.md#pools).
- The pods run on the ordinary nodes, wherever there is place.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator of the cluster keeps it running. |
| Renew the certificate | Replace `tls.crt` and `tls.key` of the Secret `<name>` in `openshift-ingress`, and keep its label. |
| Upgrade | Nothing. It goes with the cluster. |
| Change | A commit. A new `domain` also needs a new certificate and DNS records. |
| Restore | The content from Git, and the Secret from your own copy, first |

Vendor: [IngressController
API](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/operator_apis/ingresscontroller-operator-openshift-io-v1).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on the controller and its Secret. A removal
deletes the controller with its pods and its Service. Its routes stay, and the default
controller serves them, unless its selector excludes them.

## Not proved yet

This package never ran on a cluster. Only a render of the chart, a fake API and a fake
router have shown it. Look at these first:

- That MetalLB takes the pool whose `serviceSelectors` name the label of the operator
- That the router shows the certificate of `defaultCertificate` for a name without a
  route, and takes a renewed one by itself
- The command with `routeSelector` for the default controller
- That the condition `Available` waits for the address of the Service
