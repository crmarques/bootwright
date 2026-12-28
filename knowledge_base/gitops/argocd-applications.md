# Argo CD fails a sync, or fights another tool over an object

- **Rules:** ARGOCD-12, ARGOCD-22, ENGINE-23, ENGINE-60, ENGINE-73, ENGINE-75, ENGINE-76
- **Source:** read in the documents of Argo CD and Red Hat and in the sources of the
  operator. Nothing was run by us.

## Errors and what they mean

| Message or state | Cause | What to do |
| --- | --- | --- |
| `the server could not find the requested resource` | The kind is not known yet when the dry run comes. | `SkipDryRunOnMissingResource=true` on the object, or let the sync try again |
| `Forbidden` | The default instance is not administrator of the cluster. | [Rights of the instance](openshift-gitops.md) |
| `x509` in the repo server | The authority of the Git server is missing in `argocd-tls-certs-cm`. The key is the host name without a port. The repo server sees a change after some time. | Add it there |
| `Unknown` | The repository cannot be read: the server is down, or the login ended. Nothing is deleted. | Look at the condition `ComparisonError` |
| `SharedResourceWarning` | Two Applications have the same object, and both write it. | One object, one Application. `FailOnSharedResource=true` makes it an error. |
| Two repository logins fit | For `repo-creds`, the longest prefix wins. | One Secret of the type `repository` per address |

## Sync

- Automatic sync deletes nothing, takes nothing back and tries one commit once, unless
  you say `prune`, `selfHeal` and `retry`.
- With `prune: true`, a file that is missing deletes its object. A namespace takes
  everything in it along, also virtual machines and volumes. Use `Prune=false` and
  `Delete=false` there.
- Health checks exist for a Subscription and a CRD, not for a CSV or an InstallPlan. So
  sync waves do not wait for the CRDs of an operator.
- Before Argo CD 3.5, a Subscription with `Manual` is `Progressing` for as long as a newer
  version waits for its approval, so for ever, and with it each Application that has one
  (seen with 3.3.2). From 3.5.0 on it is healthy when a CSV is installed. For older ones,
  the add-on `openshift-gitops` gives its own check in `spec.resourceHealthChecks`.
- Hooks (`helm.sh/hook`, `argocd.argoproj.io/hook`) are handled in another way than
  normal objects, while `helm template` prints them as normal ones.
- `ignoreDifferences` only hides a difference. A sync still writes the field, unless
  `RespectIgnoreDifferences=true`.

## Who may do what

- **Who may push to the repository of the root administers the cluster.** A Git server
  protects a branch, not a path. So the files of the Applications have an own repository
  (DEC-249).
- An `Application` belongs in the namespace of Argo CD. Never allow a namespace that
  users control (`sourceNamespaces`) in a project with many rights.
- The API drops empty lists. So "no source is allowed" in the project `default` comes
  back as a missing field.
- Without the finalizer `resources-finalizer.argocd.argoproj.io`, deleting an
  Application leaves its objects. With it, all of them go.
