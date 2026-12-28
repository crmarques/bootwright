# Bootwright

Bootwright builds a platform from files that say what should exist: machines, storage and
Kubernetes clusters, and what is installed on them. When everything stands, it hands the
clusters over to Git, and they live on without it.

**It is not released yet.** Whole builds with community Ceph, and with OpenShift on one
host, ran on virtual machines. Physical hosts are tested only against made-up ones.
[PLAN.md](PLAN.md) says what is proved, and each extension says it for its product.

## Build the program

You need a Linux host with `git`, `make`, `go` 1.21 or newer, and an Internet connection.
Go fetches the exact version that the build uses.

```
make
sudo install bin/bootwright /usr/local/bin/bootwright
```

## Your first platform

Start with an example. Its README says what you must have, and what you must change.

| Example | What it builds |
| --- | --- |
| [one-server](examples/one-server/README.md) | RHEL on one physical host. Try your hardware with it first. |
| [ceph-three-hosts](examples/ceph-three-hosts/README.md) | S3 storage on three physical hosts |
| [single-node-openshift](examples/single-node-openshift/README.md) | OpenShift on one physical host |
| [cloud-platform](examples/cloud-platform/README.md) | OpenShift on physical hosts, virtual hub clusters on them, storage over two data centers, and Git |

Then these steps lead to the platform. `<path>` is your copy of the example, as a Git
repository of its own. Type them one after the other: each can ask for your password.

```
bootwright controller install
bootwright validate --repository <path>
bootwright context init --name <name> --repository <path>
bootwright context use --name <name>
bootwright secret list
bootwright plan
bootwright apply
```

`apply` shows what it will do, and asks once. When it fails, correct the cause and run it
again: what is finished stays.

## Afterwards

| You want to | Command |
| --- | --- |
| See what stands, what failed and what comes next | `bootwright status` |
| Bring your files up to date with the real platform | `bootwright capture` |
| Keep records and secrets in a safe place | `bootwright export --to <file>` |
| Build by hand, without `apply` | `bootwright runbook --to <folder>` |
| Remove what was built, with its data | `bootwright destroy --all` |
| Understand an error | `bootwright explain --code <code>` |

`bootwright --help` lists all commands.

## Read more

- [specs/](specs/README.md): how it works, and each rule
- [knowledge_base/](knowledge_base/README.md): how the products behave, and why things are
  as they are
- [AGENTS.md](AGENTS.md): how to change Bootwright
