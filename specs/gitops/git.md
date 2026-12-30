# Repositories

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** `GitServer` and `GitRepository`: the folders of a repository, who writes
  them, names, the logins, the push
- **Related:** [add-ons](addons.md), [bindings](bindings.md), [engine](engine.md),
  [hand-over](../lifecycle/handover.md), [capture](../lifecycle/capture.md),
  [copies](../lifecycle/copies.md)

## Model

A **platform repository** holds the content that the engines apply. The input repository
has a folder for each one, `gitops-repos/<GitRepository>/`. Before the hand-over this
folder is the source. After it, the branch on the server is, and `capture` copies it
back.

There are two sorts:

| Sort | Holds | Named by |
| --- | --- | --- |
| Content repository | What the clusters run | `gitOps.repositoryRef` of bindings |
| Engine repository | One file per application, for the [engine](engine.md) | `GitOpsEngine.spec.repositoryRef` |

### The folders

```
gitops-repos/<content repository>/
  <add-on>/common/<step>/               for all clusters
  <add-on>/clusters/<cluster>/<step>/   for one cluster
  <path>/                               content of the operator
gitops-repos/<engine repository>/
  clusters/<cluster>/<application>.yaml
```

| Folder | First written by | Who changes it later |
| --- | --- | --- |
| `<add-on>/` | Bootwright, from the add-on and the binding, when it is missing | People, in the repository |
| `<path>/` | The operator, before the first `apply` | People |
| `clusters/` of the engine repository | Bootwright, when a file is missing | Administrators |
| Any other file, such as a `README.md` | The operator | People |

### Names

| Add-on | Folder | Name of the application |
| --- | --- | --- |
| Normal | `<add-on>/` | `<add-on>-<step>` |
| `repeatable` | `<add-on>-<binding>/` | `<add-on>-<binding>-<step>` |
| Content of the operator | `<path>/` | `<binding>` |

### Content of the operator

A binding of an add-on with `source: repository` gives a folder of the operator to the
engine. Each selected cluster applies `<path>/`, or with `perCluster` the folder
`<path>/clusters/<cluster>/`. It holds plain YAML files, a `kustomization.yaml` or a
`Chart.yaml`. It can use other folders of its repository.

### The logins

| Login | Can | Used by | On a managed server | With `managed: false` |
| --- | --- | --- | --- | --- |
| Management | Make projects and logins, push | Bootwright | `create` of the extension makes it. It fills the Secret of `managementTokenRef`. | none |
| Write | Push | Bootwright | the management login | `writeCredentialsRef` |
| Read | Read one repository | The engines | `project` makes one per repository | `readCredentialsRef`, one for all |

## Rules

### The server

- **GIT-4** The binding of `addonBindingRef` MUST select exactly one
  `KubernetesCluster` or [`ClusterGroup`](groups.md), and its add-on delivers `gitServer` with the output `namespace`,
  where the server runs. Else `validate` refuses (`git.invalid`).
- **GIT-85** The address of a repository MUST be `<url of the server>/<project>.git`,
  over HTTPS only. It never holds a login. A login of the type `token` is the password
  of the user `git`.
- **GIT-86** With `managed: false`, Bootwright MUST change nothing but the branch.
  Before the first push it proves with Git alone that one login reads and the other one
  can push. A project that is missing fails the unit (`git.refused`).
- **GIT-87** On a managed server each project MUST be private. Its branch MUST refuse a
  forced push, a deletion, and a push of everyone who is not a maintainer. A read login
  can read one project and do nothing else.

### The folders

- **GIT-32** A step folder, a cluster folder or an engine file that exists in
  `gitops-repos/` MUST be taken as it is, as a whole. Bootwright generates only what is
  missing, and writes it to the server, not into the input repository. Only `capture`
  writes there.
- **GIT-88** `validate` MUST refuse a folder in `gitops-repos/` without a
  `GitRepository` of that name, and two `GitRepository` objects with the same server and
  project (`git.invalid`).
- **GIT-40** `validate` MUST refuse a `path` that is not relative, leaves the
  repository, does not exist, or equals, contains or lies in the `path` or the add-on
  folder of another binding (`git.invalid`).
- **GIT-37** A name of an application MUST be a DNS label of at most 53 characters, and
  be used once per cluster. `validate` refuses any other (`git.invalid`). Bootwright
  never shortens a name.
- **GIT-89** Before `apply` builds or connects a run whose repository was pushed before, it
  MUST compare the branch with the commits of the record. It refuses the run
  (`git.behind`) in these cases, because the input no longer says what the platform has:

  - Somebody else moved the branch, or the copy has a commit that the input lacks
    (COPIES-9).
  - The branch is older than the [copy](../lifecycle/copies.md), as after a restore of the
    server. A person decides which of both is right. The message has the command for each
    way, with the proxy that the push needs.
  - The run is built, and its folder in `gitops-repos/` has another value than its binding
    (CAPTURE-10). When the input lacks this folder, that of the branch counts. The message
    names both ways: `capture` takes the value of the folder, or the operator corrects Git
    before that. Before the first push to the repository, the operator deletes the folder
    instead, and it is made again with the value of the binding. A value that `capture`
    cannot write is a note.

  When the server does not answer or has no branch, the copy takes the place of the branch,
  with a note.

### The push

- **GIT-90** The first commit MUST hold the whole folder `gitops-repos/<name>/` of the
  input commit and the generated folders of every run that names this repository. An
  engine repository gets no generated file here ([engine](engine.md#rules)). Without any
  file the commit is empty.
- **GIT-91** Before a push, Bootwright MUST look at the branch, and do as this table
  says:

  | The branch | Bootwright |
  | --- | --- |
  | holds exactly the files that it would push | pushes nothing, and takes this commit |
  | was pushed or captured by this context before | adds one commit with the missing folders of new runs, and changes no file that is there. Without such a folder it takes the last commit |
  | does not exist, but the record has a push | does the same on top of the copy |
  | the same, and there is no copy | refuses (`git.refused`), and names `forget` for this repository. Then the next `apply` makes the whole content again |
  | the repository has no record, and the branch does not exist or is its copy | pushes the first commit, on top of the copy when there is one (COPIES-10) |
  | is older than the copy, or goes on from the copy of a repository without a record | refuses (`git.behind`) |
  | anything else | refuses (`handover.not-empty`) |

  An engine that is only connected refuses a repository without its branch in the same way.
- **GIT-92** Bootwright MUST push only a commit that follows the present one of the
  branch. When the branch moved meanwhile, it fetches, looks again and repeats, at most
  three times.
- **GIT-93** Author and committer of a commit MUST be `Bootwright` with the address
  `bootwright@<host of the server>`, and its date that of the input commit. The message
  names the context, the input commit and the runs. So the same push, done again, gives
  the same commit.
- **GIT-94** After the push, Bootwright MUST read the branch with the read login that
  the engines get. The unit is `done` only when this gives the pushed commit. The record
  has address and commit.
- **GIT-95** A `GitRepository` MUST run again in each `apply` in which a finished run
  that names it is not handed over yet. A run whose cluster gives no answer stays out of
  the push, with a note. The others go on, and the next `apply` pushes it.

### Git itself

- **GIT-96** Bootwright MUST run `git` without the configuration of an account or of the
  system, without hooks, questions or redirects, and with the proxy of NETWORKS-42. It
  gives a login through a helper program that reads the private file, never in an
  address or an argument.

### Removal

- **GIT-97** `destroy` MUST NOT delete a project. Before the question, and again before it
  removes the login of a repository, it fetches the copy once more. When a Git server goes
  and the copy of one of its repositories could not move, this repository is listed as
  something that is lost ([consent](../lifecycle/safety.md#consent)). A server of others
  stays, so nothing is listed for it. When all members of a group go, its server can go
  with the first of them. So from then on, the copy from before that counts, and one that
  cannot move any more MUST NOT stop the removal of the others.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `git.invalid` | Each rule above that names it | Correct the named field or folder. |
| `git.behind` | GIT-89, GIT-91, COPIES-8 | Run `bootwright capture`, then `apply` again. When the server is older than the copy, the message shows two ways. When the copy is right, push it with your own login. When the server is right, delete the copy, then run `capture`. |
| `git.refused` | The server refused a login, a read or a push. The message has its words. | Check the project, the right of the named login and the rules of the branch. |
