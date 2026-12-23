# A native image pull fails at the broker

A host pulls the Ceph image through the
[pull broker](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_pull_broker.py),
which holds the registry credential and gives the vendor client one frozen
reference. The vendor client is a stock container-image client, so it
exercises paths that a one-header test does not. The failures below look alike
at the client (`EOF`, `502`, a signature error) and differ at the broker.

| Symptom at the client | Cause | Where it is handled |
| --- | --- | --- |
| Fails before any registry traffic | The client reads every file in its `--cert-dir`. A `.key` without a `.cert` fails the load. | The broker keeps its setup key outside `native-certs`, which holds only the CA and the ephemeral client pair. |
| `EOF` on the manifest request, CONNECT and mutual TLS already succeeded | The client sends one `Accept` header per manifest media type. A parser that refuses every repeated header closes the connection. | The broker accepts repeated `Accept` only, discards the values and builds its own upstream headers. Other duplicates (`Host`, framing, credentials) still refuse. |
| Blob GET fails while the manifest worked | The registry answers a blob with a redirect to a delivery host. Quay uses `302`. | The broker follows one `301`, `302`, `303`, `307` or `308` hop without credentials. |
| Signature lookaside error for a registry the broker never serves | The client reads `registries.d` from its `HOME`, then `/etc/containers`, and a lookaside answer other than 404 fails the pull. | The broker gives the client an empty `registries.d` under its private `HOME`, so the root default (no signatures) applies. |
| `502` on a blob, no reason | The broker maps a final non-200 upstream answer to a local `502`. The client discards the JSON body for non-4xx statuses. | Read the broker's bounded observation in the adapter output. It holds a request class and the integer upstream status only, never a header or a signed location. |

Do not infer authentication, rate limiting or a redirect from the client's
`502`. The broker admits only `/v2/` paths for one frozen repository and digest,
so a request outside it refuses before any connection.

A registry credential reaches the broker only through the selected Registry
([CEPH-41](../../specs/base/ceph.md#registry-licence-and-call-home)). When the
pull fails behind a proxy, see
[a pull through a proxy](ceph-pull-through-a-proxy.md).

A test that loads only the client pair, sends one `Accept` line or serves one
hop does not reproduce these. Use real certificates, a loopback broker and the
client's own argument list. [`tests/test_ceph_proxy.py`](../../tests/test_ceph_proxy.py)
shows the loopback pattern.
