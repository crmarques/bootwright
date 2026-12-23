# Change 0001

<!-- Written once by Bootwright. It is never written again. -->

For a platform that was built before this change. This folder has everything that
you need.

| Order | Object | What changed | Do |
| --- | --- | --- | --- |
| 1 | `Machine/bastion-01` | Nothing | [Reach it](Machine/bastion-01.md) |
| 2 | `LoadBalancer/front` | A second web server: `spec.frontends[https].addresses` | [Change it in place](LoadBalancer/front.md) |

Nothing is to remove.

## Before you begin

You need a Linux host that reaches the machines, with `bash` and these programs:

| Program | For |
| --- | --- |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
| `openssl` | Ids |
| `nc` | `LoadBalancer/front` |

The work folder is private. It holds the secrets, so never put it into Git. In
each new shell, start with these lines, in the folder of this page:

```sh
export RUN="$HOME/bootwright-runs/lab"
. ./env.sh
```

You need the work folder with which this platform was built. Ask whoever built the platform for a copy of their work folder. When Bootwright
built it, take these values from there. Never make a new one: what stands has the
old one.

| Value | Where Bootwright has it | File in the work folder |
| --- | --- | --- |
| The owner id | `bootwright context current` | `owner` |
| `Secret/machine-key` | `bootwright secret reveal --name machine-key --part <part> --output-file <file>`, for `ssh-privatekey` and `ssh-publickey` | `secrets/machine-key/<part>` |

Begin a new pass:

```sh
keep operation printf 'op-%s\n' "$(openssl rand -hex 16)"
```

Before the commands of a page, go to its folder, for example
`files LoadBalancer/front`. Stop when a command fails and the page does not say to
go on, or when you do not see what the page says. You can then follow the page
again from its first instruction.
