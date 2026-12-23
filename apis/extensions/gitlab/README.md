# gitlab

`gitlab` teaches Bootwright GitLab as the Git server of the platform, on a
cluster or run by others.

| Topic | Answer |
| --- | --- |
| Gives | Git servers (`GitServer`). The add-ons `gitlab` and `gitlab-services` install one. |
| Limits | Only the token of a non-administrator Owner is accepted (GIT-6). Automatic enrollment works only on a fresh installation (GITLAB-11). A new root password Secret cannot reset an initialized account (GITLAB-1). |
| Rights | `network`: it talks to the GitLab REST API over HTTPS (GIT-6). `cluster`: only `enroll` gets the login of the cluster that runs the server, for the Toolbox procedures of automatic enrollment (GITLAB-11). |
| On the controller | Nothing more. |
| From the operator | For manual enrollment, a non-administrator user that may create groups, and a temporary administrator token or an expiring Owner token (GITLAB-16). You revoke the administrator token after use (GITLAB-18). |
| After an interruption | After an uncertain write, automatic enrollment only reads back or waits for attended repair (GITLAB-13). After an uncertain `secret enroll`, you revoke any orphan token before `secret set` (GITLAB-18). |
| A removal leaves | Its projects and protection rules: Bootwright never deletes them (`gitops/git.md`). |

The rules are in `gitlab.md`.
