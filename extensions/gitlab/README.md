# gitlab

GitLab as the Git server of the platform. It serves `GitServer` with `extension:
gitlab`. The add-ons `gitlab-operator` and `gitlab` run the server on a cluster or a group.
This extension then makes the user, the group, the projects and the logins that the
hand-over needs. The rules are in `specs/extensions/gitlab/gitlab.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Server | A new one that an add-on installed on a cluster, with a Toolbox pod |
| Server of others | With `managed: false`, any Git server over HTTPS. Then this extension does nothing. |
| Projects | Private ones, directly in one private top-level group |
| Capture | The content of the branches. Not users, merge requests or settings. |
| Not | Subgroups, Git over SSH, users for people, sign-in with a directory, renewal of tokens |

## What it needs

- The capability `gitServer` of its add-on, with the output `namespace`.
- The login of the cluster that runs the server, for one command in the Toolbox pod.
- The server answers at `url` from the controller and from every cluster, with a
  certificate that `trustBundleRef` verifies.
- `managementTokenRef` names a Secret of the type `token` without `generate` and without
  a value. This extension fills it.
- For the pages of `bootwright runbook`: `kubectl`, `curl`, `jq` and `openssl` on the
  controller.

You can also make a user and a token yourself, for example when the Toolbox does not
work. The user is no administrator and may create groups, and the token has the scopes
`api` and `write_repository`. Store it with `bootwright secret set --name
<managementTokenRef>` before `apply`.

## Owner mark

In the description of the group and of each project, and in the note of the user
`bootwright`, which only administrators see. Tokens have fixed names and are proved by
their id.

## Without Bootwright

| Task | How |
| --- | --- |
| Sign in the first time | User `root`, with the password of the Secret in `rootPassword` of the binding: `bootwright secret reveal`. Then make users for people. |
| Close the registration of strangers | Admin area, Settings, General, Sign-up restrictions. A new GitLab can have it open. |
| Let people change content | Make them Developers of one project. They push a branch, and a Maintainer merges it. |
| Protect the engine repository | Who is a Maintainer there, or in the whole group, administers every cluster. Give this right per project. |
| Renew the token of Bootwright | Sign in as `root`, make a new token for the user `bootwright` with an own name, then `bootwright secret set`. `bootwright status` shows the end. Without it only `apply` and `capture` stop working. |
| Replace a read login | A new [deploy token](https://docs.gitlab.com/user/project/deploy_tokens/) of the project with the user name `git`, then the Secret `repository-<name>` on each cluster, then revoke the old one. |
| Upgrade | One minor version at a time: first the operator, then `chartVersion`, both in Git. [Vendor document](https://docs.gitlab.com/operator/gitlab_upgrades/) |
| Backup and restore | `backup-utility` in the Toolbox, and a copy of the Secrets of the namespace. [Vendor document](https://docs.gitlab.com/charts/backup-restore/) |
| Certificate | The Secret `gitlab-tls`. Nothing renews it. |

A copy of the branches is in `gitops-repos/` after each `bootwright capture`. Only a
backup of GitLab holds the rest.

## What `destroy` leaves

The group, the projects and the user `bootwright`, as long as the server stands. The
tokens with the name `bootwright` of this user and the deploy tokens are revoked. A
token that you gave stays. When it belongs to another user, `destroy` stops, because it
cannot see the tokens of `bootwright`: give it one of this user. When the server itself
goes, everything goes with it. `destroy` lists the repositories whose last commits are
not in `gitops-repos/`.

## Vendor tools and APIs

| Used for | Tool or API | Document |
| --- | --- | --- |
| First token | `gitlab-rails runner` in the Toolbox pod | [Create a token programmatically](https://docs.gitlab.com/user/profile/personal_access_tokens/), [Toolbox](https://docs.gitlab.com/charts/charts/gitlab/toolbox/) |
| User | `POST /users` | [Users API](https://docs.gitlab.com/api/users/) |
| Token of the user | `POST /users/:user_id/personal_access_tokens` | [User tokens API](https://docs.gitlab.com/api/user_tokens/) |
| Look at and revoke a token | `/personal_access_tokens` | [Personal access tokens API](https://docs.gitlab.com/api/personal_access_tokens/) |
| Group, project | `/groups`, `/projects` | [Groups API](https://docs.gitlab.com/api/groups/), [Projects API](https://docs.gitlab.com/api/projects/) |
| Protected branch | `/projects/:id/protected_branches` | [Protected branches API](https://docs.gitlab.com/api/protected_branches/) |
| Read login | `/projects/:id/deploy_tokens` | [Deploy tokens API](https://docs.gitlab.com/api/deploy_tokens/) |

## Not proved yet

No part of this ran on a real GitLab. The tests use a small GitLab of our own, made from
the documents of GitLab 19. Ruby never read the script for the Toolbox. One GitLab with
a Toolbox can show all of this:

- **The script.** Run it with `oc exec -i` as `create` does. It must read its standard
  input, and `GET /personal_access_tokens/self` must accept our value of 20 characters.
  Run it again with the same value: the number of tokens must stay the same. Note how
  long it takes to start.
- **`admin_mode`.** With this token, `POST /users` must work with the admin mode on and
  off.
- **A revoked token.** The answer must be 401 with the word `revoked`. `read` takes this
  as the proof that `remove` did its work. With other words it says `unknown`, and
  `destroy` does not end.
- **The user name `git`.** A push with the token of Bootwright, and deploy tokens with
  this user name in two projects at the same time.
- **The protected branch.** Declare it in an empty project, then push the first commit
  as Bootwright. It must work, and GitLab must add no other rule.
- **The default branch.** An empty project cannot get one through the API. Push a first
  branch that is not `main` and see that GitLab takes it as the default.
- **The runbook.** The tests paste it into a real shell with the same small GitLab.
  Follow the pages for one server and one project, then `bootwright status`.

An end of `oc exec` does not end the script in the pod. When a call ends in that moment,
a token of `root` can come later. It ends the next day, or the next `apply` revokes it
by its name.
