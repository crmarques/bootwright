# A Ceph pull fails or hangs on a host that reaches the registry only through a proxy

Two failures share this cause: a pull path that dials the registry directly on
a host whose only route out is an HTTP proxy.

| Symptom | Path that went direct | Fix |
| --- | --- | --- |
| `image-pull` refuses within seconds with `pinging container registry ...: EOF` | The [broker](ceph-image-pull-broker.md) dialed the registry itself and closed the vendor client's connection on an upstream `OSError`. | The cluster's registry login carries the proxy as `registryProxy` (set in [`ceph_job.go`](../../internal/providers/ceph_job.go)). The broker sends every upstream connection through one CONNECT tunnel and names the target and route in its cause. |
| The cluster step ends `native-timeout` after enrollment, and the bootstrap host's `/var/log/ceph/cephadm.log` repeats `cephadm --image <digest> pull` with `i/o timeout` | The manager pulls through its own SSH session, not the broker, so `registryProxy` never reached it. | A `containers.conf.d` drop-in gives podman the proxy for engine pulls and sets `http_proxy = false`, so the proxy variables do not leak into containers. |

Two podman facts make the drop-in safe. An engine variable whose name the
process already defines is skipped, so a broker pull's own `HTTPS_PROXY`,
`HTTP_PROXY` and empty `NO_PROXY` stand. While `[containers] http_proxy` is
true, podman copies its own proxy variables into every container, so the
drop-in sets it false. The drop-in is written by
[`ceph_native_registry.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_registry.py).

Checks, in order:

1. Read the adapter output for `broker could not connect`. That text names
   `spec.registryProxy` as the missing input.
2. Read `cephadm.log` on the bootstrap host for repeated `pull` lines.
3. Confirm the selected EgressProfile names the proxy and that its `noProxy`
   does not cover the registry ([CEPH-45](../../specs/base/ceph.md#registry-licence-and-call-home)).

Host package acquisition has its own route, and the controller's image
resolution keeps the controller's, so only the guest pull fails in the
no-proxy case. Proof of a fix needs a host that really lacks a direct route;
a controller with direct egress hides both failures.
