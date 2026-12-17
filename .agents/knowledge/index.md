# Knowledge index

These observations are reproducible from the current packages and example.
They describe offline evidence. Consult the linked contract for required
behavior and the [backlog](../../BACKLOG.md) for outstanding live checks.

| Symptom or search term | Start here |
| --- | --- |
| ACM, `multicluster-engine`, `approve`, missing Subscription in a render | [The approval target comes from an operator](acm-subscription.md) |
| Ceph dashboard `alg: none`, forged token, direct port 8443, `JwtManager.decode` | [The dashboard accepts an unsigned token](ceph-forged-dashboard-token.md) |
| FDF, `ceph-details`, `pending`, missing `details`, `unknown` after export | [A user exists but the export is missing](ceph-export.md) |
| GitLab `Running`, Owner token, Ingress, failed engine fetch | [Readiness and publication evidence](gitlab-readiness.md) |
| `shop`, Namespace, `platform-apps`, AppProject denies a kind | [The namespace belongs to another layer](delegated-namespace.md) |

Keep one durable lesson per page. Record the symptom, affected implementation,
evidence, implication and limits. Link the code and controlling specification.
Use synthetic examples and omit private operational data. Correct or retire
the page when its evidence changes.
