# Argo CD fails a sync, or fights another tool over an object

- **Rules:** ARGOCD-9, ARGOCD-12, ARGOCD-14, ARGOCD-16
- **Source:** Argo CD and Red Hat documentation and the operator's sources,
  read for the code of main

## Applications, finalizers and projects

- An `Application` belongs in the Argo CD namespace, unless `sourceNamespaces`
  allows others, on the instance and on the AppProject. Never add a namespace
  that users control to a privileged project.
- Without the finalizer `resources-finalizer.argocd.argoproj.io`, deleting an
  Application does not delete its resources.
- "App of Apps is an admin-only tool": whoever can push to the parent repository
  can create Applications in any project. A Git server protects a branch as a
  whole, and path rules are often a paid feature, so the files of the parent need
  a repository of their own (DEC-249).

## Repository access and trust

- A repository credential is a Secret in the Argo CD namespace with the label
  `argocd.argoproj.io/secret-type: repository` (`repo-creds` for a template; the
  longest prefix wins).
- A custom CA for HTTPS goes in `argocd-tls-certs-cm`, keyed by host, and SSH
  host keys in `argocd-ssh-known-hosts-cm`.
- The operator creates an empty `argocd-tls-certs-cm` when none exists, so
  something else has to fill it.

## Sync behaviour

- Automated sync does not prune, self-heal or allow an empty result by default.
- A custom resource whose CRD is not in the same sync fails the dry run (`the
  server could not find the requested resource`) unless
  `SkipDryRunOnMissingResource=true`.
- Argo CD has a health check for a Subscription (`AtLatestKnown`, or
  `UpgradePending` under `Manual` with an installed CSV), but none for a
  ClusterServiceVersion or InstallPlan. So sync-wave order over a Subscription
  does not wait for the operator's CRDs.

## Sharing objects with another writer

- Argo CD applies every manifest in the Git path, even if another Application
  applied it. `FailOnSharedResource=true` makes it fail instead.
- An identical existing object is adopted.
- A namespace that `CreateNamespace=true` made is normally not tracked.
- To stop Argo CD fighting another tool: `Prune=false`, `Delete=false`,
  `ignoreDifferences` (with `RespectIgnoreDifferences=true`, effective only on
  an existing object) and `IgnoreExtraneous`.
