# GitLab

- **Area:** `gitlab` (rules `GITLAB-n`, codes `gitlab.*`)
- **Owns:** GitLab on one cluster or on a group of them: the add-ons `gitlab-operator`
  and `gitlab`. `GitServer` with GitLab: the first token, the user and the group of
  Bootwright, projects, branches and tokens
- **Related:** `specs/gitops/git.md`, `specs/gitops/groups.md`, `specs/trust/secrets.md`,
  `specs/lifecycle/handover.md`
- **Background:** `knowledge_base/gitops/gitlab-operator.md`,
  `knowledge_base/gitops/gitlab-dependencies.md`

## Model

The add-on `gitlab` runs the server. The extension makes what the hand-over needs
there. After the first token it uses only the REST API, below `<url>/api/v4`.

### Where the server runs

GitLab runs on one cluster, or on one member of a [group](../../gitops/groups.md). All
engines read this server, also those that would start it again on another member. So what
moves needs no Git server to come up there.

| Part | Where | When GitLab moves |
| --- | --- | --- |
| The operator, its CRD, the namespace `gitlab-system` | Each member, from `gitlab-operator` | stays |
| The Secrets of `gitlab` | Each member, with the same values | stay |
| PostgreSQL, Redis, GitLab, and one volume for each | The primary, from `gitlab` | moves |
| The buckets and the address of the name | Outside of the clusters | stay |

| Thing in GitLab | Name | Made by |
| --- | --- | --- |
| User, no administrator, may create groups | `bootwright` | `create` |
| Its personal access token, scopes `api` and `write_repository`, 365 days | `bootwright` | `create`. It fills the Secret of `managementTokenRef`. |
| Private top-level group | `namespace` of the `GitServer` | `create` |
| Private project | `project` of the `GitRepository` | `project` |
| Protected branch | `branch` of the `GitRepository` | `project` |
| Deploy token of one project, scope `read_repository`, no end | `bootwright-read`, user name `git` | `project`. It is the read login of the engines. |

Nothing renews a token. The one with an end is only for Bootwright: the platform does
not need it. 365 days is the longest that GitLab allows by default. The read logins have
no end, because an engine without a login gets no change any more.

### The first token

A new GitLab gives no token for a password. So `create` makes the first one with the
administration tool of the vendor, in the Toolbox pod of the server:

| # | Step | With |
| --- | --- | --- |
| 1 | Make a random value of 20 characters and save it | |
| 2 | Give it to the user `root` as a personal token that ends the next day, scopes `api` and `admin_mode` | `gitlab-rails runner` in the Toolbox |
| 3 | Make the user `bootwright` | `POST /users` as `root` |
| 4 | Make its token and save it | `POST /users/:id/personal_access_tokens` as `root` |
| 5 | Revoke the token of step 2, and see that it is refused | `DELETE /personal_access_tokens/self` |
| 6 | Make the group | `POST /groups` as `bootwright` |

### Answers of `read`

| Object | `present` | `absent` |
| --- | --- | --- |
| `GitServer` | The server answers, the stored token is active and has its scopes, and the group has our mark | No token is stored, GitLab says that the stored one was revoked, or the group does not exist |
| `GitRepository` | The project has our mark, is private, its branch is protected as declared, and the stored read login reads it | The API says that the project does not exist, with a token that sees the group |

## Rules

### The server

- **GITLAB-34** All that moves MUST be content of one step, in the namespace of the
  operator, which works in no other one. The namespace, the operator and the CRD belong to
  `gitlab-operator`, so that each member has them before. The claim of each volume is a part
  of it, and comes before what uses the volume: where one shall arrive, nobody else makes an
  empty one.
- **GITLAB-35** This content and the Secrets MUST be enough to start the server, applied
  together, without a Git server and without Bootwright: with empty volumes, and with those
  that another member used. A part that has to wait for another one MUST go on trying for
  hours. A volume can come late after a loss. A first start that was cut MUST begin again by
  itself, and until its end nothing may answer in the network.
- **GITLAB-36** Each pod with a volume MUST run as a user with a fixed number. OpenShift
  else takes a number from the range of the namespace, which differs on each cluster.
- **GITLAB-37** The keys that encrypt the database MUST be the same on each member. They
  come from the Secret of the input `encryptionKey`, so that they are the same after the
  loss of everything. Keys that a member has already count more, those of the primary first.
  The step MUST stop before it writes over a key that only another member has, or that has
  another value there: what it encrypted would be lost. A Secret without all keys stops it
  too. It names members and fields, and no value. A member that does not answer is no member
  without keys.
- **GITLAB-38** Before anything is created, `gitlab` MUST prove what else shows only after
  an hour: `host` leads to the input `address`, or without it to the ingress of the
  primary; each certificate names its server or user, fits its key and is signed by
  `trustBundle`; each bucket takes an object and gives it back.

### Input

- **GITLAB-21** `validate` MUST refuse (`gitlab.invalid`) a `url` with a path, a
  `project` that is not `<namespace>/<name>`, and a value input `host` of the binding
  that differs from the host of `url`.

### Create

- **GITLAB-23** When the Secret of `managementTokenRef` has a value, `create` MUST use
  it and skip the first token. When GitLab refuses it, `create` fails (`gitlab.token`)
  and makes no other one. So an operator can also give a token of an own user.
- **GITLAB-24** The script for the Toolbox MUST be fixed text without a value. The value
  of the token goes to its standard input. When a token with this value exists, the
  script changes nothing. It prints only whether it worked.
- **GITLAB-25** The token of `root` MUST be revoked before `create` ends, also when a
  later step fails. When that was not possible, the message says so, and that it ends
  the next day.
- **GITLAB-26** The user `bootwright` MUST be no administrator, have a random password
  that nobody knows, and have the mark in its `note`. One without the mark is
  `safety.foreign`.
- **GITLAB-27** GitLab shows a token only once. Bootwright MUST save it before its next
  request. When a token of that name exists and its value is not in the keyring, it is
  revoked by its id, and a new one is made.
- **GITLAB-28** The group MUST be private and have the mark in its description. A group
  or a user name that exists without it is `safety.foreign`.

### Project

- **GITLAB-29** A project MUST be made empty, private, and with the mark in its
  description. The first push makes the declared branch its default one. One that
  exists without the mark is `safety.foreign`.
- **GITLAB-30** Before the first push, the branch MUST be protected: push and merge only
  for maintainers (level 40), no forced push. When another protection is there,
  `project` replaces it.
- **GITLAB-31** The read login MUST be a deploy token of this one project, with only
  `read_repository`. Bootwright proves it by reading the repository with it.

### Requests

- **GITLAB-32** Bootwright MUST take "does not exist" only from status 404 of a request
  whose token sees the parent. After a request that got no answer, it looks whether the
  change is there before it sends the request again.

### Remove

- **GITLAB-33** `remove` of a `GitRepository` MUST revoke its deploy token, and `remove`
  of the `GitServer` each token that Bootwright made for its user, also when the operator
  gave another one since. The projects, the group and the user stay, and the report names
  them.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `gitlab.invalid` | GITLAB-21 | Correct the named field. |
| `gitlab.token` | GITLAB-23 | Make a new token of that user in GitLab, scopes `api` and `write_repository`, and store it with `secret set`. |
| `gitlab.toolbox` | The Toolbox pod is missing, or its script failed or took longer than 10 minutes | Look at the pod with the label `app=toolbox`. Or make a user and a token by hand, and store the token with `secret set`. |
