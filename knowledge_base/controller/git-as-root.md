# `fatal: detected dubious ownership`, or a repository that its owner cannot write

- **Rules:** CONTEXT-3, CONTROLLER-54, CAPTURE-6
- **Source:** tried on Fedora 44 with Git 2.56 and a repository of another account

| Git runs as | Result |
| --- | --- |
| `root` | `fatal: detected dubious ownership` |
| `root`, with `SUDO_UID` of the owner in the environment | Works |
| `root`, with `-c safe.directory=*` | Works |
| `root`, then a commit | New objects and the file of the branch belong to `root`. The owner cannot commit any more. |

Both ways that "work" are wrong. Files change their owner, and settings of the
repository (`fsmonitor`, filters, `gpg.program`) start programs as `root`. Run Git as
the account that owns the repository. Then its settings gain nothing.

- Set the supplementary groups of the account too. Without them, a repository that is
  readable for a group fails.
- `GIT_CONFIG_GLOBAL=/dev/null` also hides `user.name` and `user.email`. Read both first
  with `git config --get`, or give the author in the environment.
- Read a commit (`ls-tree`, `cat-file --batch`) and not the folder. Then nobody can
  change a file while it is read, and a link leads nowhere.
- The account of the operator can come from a directory service. It is then not in
  `/etc/passwd`. `getent passwd <uid>` and `getent initgroups <name>` find it. A Go
  program that is built with `CGO_ENABLED=0` reads only `/etc/passwd`, also in
  `os/user`.
