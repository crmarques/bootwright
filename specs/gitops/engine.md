# Engine

- **Area:** `engine` (rules `ENGINE-n`, codes `engine.*`)
- **Owns:** `GitOpsEngine`: the applications of a cluster, their limits and logins, how
  an engine takes content over, and how it keeps it
- **Related:** [repositories](git.md), [add-ons](addons.md),
  [hand-over](../lifecycle/handover.md), [calls](../core/calls.md)

## Model

Each cluster has an **engine** of its own. It reads repositories and applies them to
this cluster only. An add-on installs it, and Bootwright gives it its work once, at the
[hand-over](../lifecycle/handover.md).

| Word | Meaning |
| --- | --- |
| application | What the engine applies from one folder: one `k8s` step, or one folder of the operator. |
| engine file | The file in the engine repository that defines one application: `clusters/<cluster>/<application>.yaml`. |
| root | The one application of a cluster that applies its engine files. |
| limits | What the applications of one repository may change on the cluster. |
| read login | The login with which the engine reads one repository. |
| held | An application that only compares. It cannot change anything. |

```
 engine repository                     content repositories
 clusters/west/*.yaml                  <add-on>/clusters/west/<step>/
        │                                      │
        ▼                                      ▼
 root ──defines──► applications ──apply──► objects of the cluster `west`
```

What a [cluster group](groups.md) has only once lies in a folder of its own, and the engine
of one member has a second root for it.

In Git: the engine files. Outside of Git, only on the cluster: the engine, the root, the
limits and the read logins. They grant rights, so only an administrator of the cluster
changes them.

### The hand-over of one cluster

| | Who | What |
| --- | --- | --- |
| 1 | core | Collects the applications, also those that only Git has (ENGINE-78). The engine file comes from the branch of the engine repository when it is there, else from `render`. |
| 2 | `create` | Places the read logins of the content and the limits, then the applications, held at the last commit of the branch. Waits until the engine has read each one. |
| 3 | `compare` | Names each difference between what the engine would apply and what Bootwright applied. |
| 4 | core | Pushes the missing engine files of this cluster. |
| 5 | `activate` | Places the read login of the engine repository and creates the root. It gives each application its final form: the branch and the automatic sync. Waits until all are in sync and healthy. |
| 6 | core | Runs the `ready` checks again, compares the UIDs, and writes `handedOver`. |

### What the operations get

| Input | Members |
| --- | --- |
| `cluster` | The login of the cluster |
| `namespace` | The output `namespace` of the capability `gitOpsEngine` |
| `group` | Only for the primary of a [group](groups.md), from the hand-over of its first workload on: `name`; `mark`, the owner mark for its root; and `placed`, when something else places this root (GROUPS-13). `read` then gives `group` back, the names of what this engine has of the group, and in `leaving` those that are being deleted. A `read` that looks for the root (GROUPS-11), and `remove`, get it on every member. Of a placed group, `remove` does not get it |
| `applications[]` | `name`, `repository`, `path`; `group`, when its engine file is in the folder of the group; `namespace`, the first of `access.namespaces`; `selfHeal` and `prune`; `file`, the engine file as data; `objects`, what Bootwright applied, each with its UID |
| `repositories[]` | `name`, `url`, `branch`, `access`; `engine`, whether it holds the engine files; `login`, with `username` and `password`, the path of a private file |
| `commits` | Per repository, the last commit of its branch (ENGINE-66) |

An application of the operator's own content has no `objects`, and `existing` when the
binding names some. One that only Git has comes with `name` and `file`, and with `group`
when it is in that folder.

## Rules

### Which clusters and repositories

- **ENGINE-5** The add-on of `addonBindingRef` MUST deliver `gitOpsEngine` with the
  output `namespace`. Else `validate` refuses (`engine.invalid`). The implementation
  MUST name in `fieldManager` the name with which this engine writes fields (ADDONS-31).
- **ENGINE-6** A cluster MUST get at most one `GitOpsEngine` (`engine.invalid`).
- **ENGINE-60** The engine repository MUST hold no content of an add-on, and `validate`
  refuses `access` or `sync` in it. Every other repository that a binding names needs
  `access` (`engine.invalid`).
- **ENGINE-61** Every `k8s` step of a run with `gitOps` MUST become one application. A
  step with `keepOutOfGit`, a `program` and a `secrets` step never do.

### Limits

- **ENGINE-23** The limits of a repository MUST allow only this repository as a source
  and only the own cluster as a destination. The applications of a repository use its
  limits and no others.
- **ENGINE-46** Limits with `access.namespaces` MUST allow exactly these namespaces and
  exactly these kinds: no pattern, and nothing that belongs to the whole cluster.
  `validate` refuses `Secret` (`engine.invalid`), and the implementation refuses the
  kinds of its engine.
- **ENGINE-62** Before Bootwright applies a step that goes to Git, each object of the
  rendered result MUST have a kind and a namespace that the `access` of its repository
  allows. Else nothing of the step is applied (`engine.not-allowed`).
- **ENGINE-63** The limits of the root MUST allow only the engine repository, only the
  namespace of the engine, and only applications.
- **ENGINE-64** `create` MUST prove first that the engine itself has the rights that the
  limits promise. Else it fails (`engine.no-rights`) and places nothing.

### Login

- **ENGINE-24** Before the first application, `create` MUST place one read login per
  content repository on the cluster. That of the engine repository comes only with
  `activate`, right before the root. So a root that is there already, for example from a
  backup, reads nothing before the comparison is empty. Each Secret has the mark.
- **ENGINE-65** Only the engine on the cluster can prove that it reads a repository:
  name, route, authority and login. `create` MUST end only when it read the pushed
  commit of each content repository with an application on this cluster, and `activate`
  proves it for the engine repository.
  Else it fails (`engine.cannot-read`) with the words of the engine.

### Taking over

- **ENGINE-66** A held application MUST be the engine file, with a commit in place of the
  branch and without automatic sync. It is the last commit of the branch, which the core
  reads right before. So what people pushed since is compared too, and never applied
  unseen. Neither the marks that the engine sets
  nor the owner mark count as a difference. Nothing else may start a sync before the
  comparison is empty.
- **ENGINE-67** `compare` MUST work on what the engine itself renders at the commit, not
  on a second rendering of Bootwright. Each of these is a difference:

  | Finding | Reported as |
  | --- | --- |
  | An object that Bootwright applied is not in it | missing object |
  | It has an object that Bootwright did not apply | unknown object |
  | The engine would delete an object | deletion |
  | A field would change | object, path, both values |

  An application without `objects` only has to be readable and within its limits, and to
  take nothing from others: an object that is on the cluster already, without the mark of
  this application, is an unknown object too. The binding can name it in
  `gitOps.existing`.

  An object that shows already that the engine applied it for this application counts as
  it is now. Its UID in the record can be old: the engine can have made it again.
- **ENGINE-68** With any difference, the core MUST push no engine file of this cluster
  and create no root (`handover.differs`). The held applications stay for a look at
  them.
- **ENGINE-69** An engine file MUST be pushed only after the comparison of its
  application. So a root that works already never sees an application that nobody
  compared.
- **ENGINE-78** An engine file of this cluster that belongs to no run, in the branch or in
  `gitops-repos/`, MUST count as an application without `objects`: somebody added it
  through Git. It is held, compared and activated with the others, and the report names
  it. So a cluster that is built again gets what Git added since, and nothing unseen. A
  file `*.yaml` in the folder of the cluster that does not hold exactly one YAML mapping
  ends the hand-over (`engine.invalid`), also when its name begins with a dot. It can
  have no automatic sync. When it is not healthy after `activate`, that is a note: the
  others do not wait for it.
- **ENGINE-70** After `activate`, each application MUST follow the branch, and each
  object of `objects` MUST have the UID that it had at the comparison. An object with a
  new UID was replaced: the hand-over fails and names it (`engine.replaced`).
- **ENGINE-71** An application that the engine already keeps MUST NOT be held, changed
  or compared again.
- **ENGINE-72** The unit MUST run again in each `apply` in which a run of its cluster is
  finished and not handed over yet, only for the applications of these runs.

### Keeping

- **ENGINE-73** An engine file MUST have `selfHeal` and `prune` of `sync` of its
  repository. The root always takes changes back and never deletes an application.
- **ENGINE-74** The applications of the add-on that installs the Git server, and of
  every run that it needs on its cluster or on a member of its group, MUST have
  `selfHeal` and `prune` `false`, whatever `sync` says. A sync that goes wrong there would
  take away the repository that could repair it.
- **ENGINE-75** Bootwright MUST declare no order between applications. A sync that fails
  because something is not there yet is tried again by the engine.
- **ENGINE-76** While the Git server does not answer, the engine MUST leave everything
  as it is. No setting of Bootwright deletes something because a repository is not
  readable.

### Removal

- **ENGINE-77** `remove` MUST delete the root first, then applications, limits and
  logins. What the applications applied stays. After that, the runs of the cluster no
  longer have `handedOver`. On a member of a group, the root of the group and its
  applications go too when they are there, but not those of a placed group (GROUPS-13). A
  workload keeps `handedOver` (GROUPS-10).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `engine.invalid` | ENGINE-5, ENGINE-6, ENGINE-46, ENGINE-60, ENGINE-78 | Correct the named field or file. |
| `engine.not-allowed` | ENGINE-62 | Name another repository in the binding, or allow the named kind or namespace in `access`. |
| `engine.no-rights` | ENGINE-64 | Give the engine the rights through its add-on, or make the `access` of the repository smaller. |
| `engine.cannot-read` | ENGINE-65 | Check name, route and authority of the Git server from this cluster, then run `apply` again. |
| `engine.added` | ENGINE-78: a note | Look at the named application. Git added it, and no add-on of the input declares it. |
| `engine.replaced` | ENGINE-70 | Look at the named object and its data. Correct the content in Git before other clusters follow. |
