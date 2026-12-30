# Two clusters of one service mesh do not reach each other

- **Rules:** CLUSTER-ADDONS-58 to CLUSTER-ADDONS-63, SECRETS-120
- **Source:** Istio 1.31.5 and the operator of OpenShift Service Mesh 3.5, ambient mode with a
  control plane on each cluster. Run on two small Kubernetes clusters with the public builds.
  Never on OpenShift.

## Symptoms

The client only gets a closed connection, or a `503` of its own proxy. The reason is in the
log of `ztunnel` on the node of the client.

| Seen there | Cause | Do |
| --- | --- | --- |
| `no healthy upstream`, only for the other cluster | The Service lacks `istio.io/global: "true"` on one of the two clusters, has no ready pod there, or does not exist where the client is | Label it on both. Where no pod runs, create it without `selector`. |
| `http status: 401 Unauthorized`, and on the node of the server `allow policies exist, but none allowed` | No rule on the cluster of the server names this service account and this port | Write the same `AuthorizationPolicy` on every cluster. Each one looks only at its own. |
| Everything is ready, and nothing gets through | The state that the vendor reports says nothing about the way between the clusters | Ask with real traffic. |
| `Multi root is disabled, updating new ROOT-CA not supported`, in the log of `istiod` | `cacerts` got an authority of another root | Go back to the root of the mesh. |
| Requests go to a cluster that is off | The control plane keeps what it knew | Delete `istio-remote-secret-<cluster>`. It then forgets that cluster at once. |
| Pods get not ready as soon as their namespace joins | OVN-Kubernetes without `routingViaHost: true`: the look of the node does not reach the proxy (read, not seen) | Set it when the cluster is installed. |

## How it works

- **Authority.** Istio reads `Secret/cacerts` in `istio-system` when it starts, also in the
  form of `kubernetes.io/tls` with `tls.crt`, `tls.key` and `ca.crt`
  (`pilot/pkg/bootstrap/istio_ca.go`). Without it, it makes an authority of its own, which no
  other cluster trusts. It takes a renewed one of the same root while it runs, about a minute
  after the Secret changed: `Istiod has detected the newly added intermediate CA`.
- **Login of the other cluster.** `Secret/istio-remote-secret-<cluster>` with the label
  `istio/multiCluster: "true"`, the annotation `networking.istio.io/cluster` and one key,
  the name of the cluster. Its value is a kubeconfig. The control plane reads the API of the
  other cluster directly, not through the gateway.
- **Account for it.** The operator makes `istio-reader-service-account` with its role. The
  role is enough. It can read Secrets, so who has this login can read the Secrets there.
- **Token.** A `Secret` of type `kubernetes.io/service-account-token` lasts until somebody
  deletes it. `istioctl create-remote-secret` uses the same.
- **Names.** A Service with the same name and namespace on both clusters is one Service for
  the mesh. All clusters need the same `meshID` and trust domain, and each one its own
  `clusterName` and `network`.
- **A gateway for users** (class `istio`) also reaches the copies on the other cluster, but
  only with `AMBIENT_ENABLE_MULTI_NETWORK_INGRESS: "true"`. Istio has it off, and the steps of
  Red Hat for 3.5 set it. All of this point is read in the source, not seen.
  - It answers 404 for a name without a route. Without a copy that runs, it answers 503. When
    it does not reach the cluster of the copy, it first tries three times, up to 10 seconds
    each.
  - `/healthz/ready` at port 15021 says only that the proxy runs and once got a
    configuration. It stays good when the certificate is missing and nobody answers at 443. So
    ask for a TLS connection instead.
- **OpenShift's own Istio** starts only for a `GatewayClass` of its own controller. It lives
  beside this one.
- **A look of the node that asks the other cluster.** The proof of Bootwright uses a pod whose
  own readiness is the answer of the other cluster. So nobody has to enter a pod, and the
  image of the gateway is enough.
- **No answer is no refusal.** The proxy of a node closes the connection in both cases, and
  the client sees the same `503`. So the same pod must get another answer at the same time.
