# gitea

`gitea` teaches Bootwright Gitea as a small Git server on a cluster.

| Topic | Answer |
| --- | --- |
| Gives | Git servers (`GitServer`). The add-on `gitea` installs one. |
| Limits | The account of `managementTokenRef` must be a site administrator, else it is refused (GIT-62). It must be a dedicated one, on a dedicated instance (GITEA-1). |
| Rights | `network`: it talks to the Gitea API (GIT-62). |
| On the controller | Nothing more. |
| From the operator | A dedicated site administrator on a dedicated instance, with its login in `managementTokenRef` (GITEA-1, GIT-62). |
| After an interruption | Nothing of its own: once the stop of the last attempt is admitted (SAFETY-56), the step is observed, then continued or blocked (PLAN-26). |
| A removal leaves | Its projects and protection rules: Bootwright never deletes them (`gitops/git.md`). |

The rules are in `gitea.md`.
