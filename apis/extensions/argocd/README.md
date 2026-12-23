# argocd

`argocd` teaches Bootwright Argo CD as the GitOps engine of a cluster, installed
with OpenShift GitOps.

| Topic | Answer |
| --- | --- |
| Gives | GitOps engines (`GitOpsEngine`). The add-on `openshift-gitops` installs one. |
| Limits | A nested `Application` or an `ApplicationSet` in other content is refused (ARGOCD-9). All use of the built-in project `default` is denied (ARGOCD-3). An engine upgrade needs the acceptance of its exact plan (ARGOCD-4). A `gitOps.path` under `argocd/` is refused (ARGOCD-6). |
| Rights | `cluster`: network and the login of the cluster of the engine, for example to read the live `Application` objects and to check the operator's namespace (ARGOCD-2). |
| On the controller | Nothing more. |
| From the operator | Nothing. Optionally `grantClusterAdmin: true` (ARGOCD-1). |
| After an interruption | Nothing of its own: once the stop of the last attempt is admitted (SAFETY-56), the step is observed, then continued or blocked (PLAN-26). |
| A removal leaves | Resources of an Application withdrawn without `cascade` (ARGOCD-17), and resources with `Delete=false`, which are reported (ARGOCD-19). No cascade deletes an `Application` or `ApplicationSet` (ARGOCD-20). |

The rules are in `argocd.md`.
