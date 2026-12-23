# Runbook of `lab`

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

These pages say how a person makes what the input files beside this folder
describe, with the tools of the vendors and without Bootwright. The result is the
same as after `bootwright apply`.

**Who provisions: both.** Bootwright changes this platform. Follow the pages only
while nobody runs `bootwright apply`. The next `apply` shows what you changed by
hand.

| You have | Do |
| --- | --- |
| Nothing yet | [Build it](#build) |
| The platform, built from older input files | Each [change](#changes) that it did not get yet, in their order |
| The platform, and no work folder | [Fill one](#the-platform-stands-and-you-have-no-work-folder) first |

Write what you did into [notes/](notes/done.md). Everything else here is written
by Bootwright, together with each change of the input files.

## Before you begin

You need a Linux host that reaches the machines, with `bash` and these programs:

| Program | For |
| --- | --- |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
| `openssl` | Ids |
| `jq` | `DNSServer/names`, `LoadBalancer/front` |
| `dig` | `DNSServer/names` |
| `nc`, `skopeo` | `LoadBalancer/front` |

The work folder is private. It holds the secrets, so never put it into Git. In
each new shell, start with these lines, in the folder of this page:

```sh
export RUN="$HOME/bootwright-runs/lab"
. ./env.sh
```

### Nothing is built yet

Make the id that marks what you build. Keep it for as long as the platform
stands: with it, Bootwright can take over later.

```sh
have owner 2> /dev/null ||
keep owner printf 'ctx-%s\n' "$(openssl rand -hex 16)"
```

Make the id of this pass. Keep it when you go on after an interruption.

```sh
have operation 2> /dev/null ||
keep operation printf 'op-%s\n' "$(openssl rand -hex 16)"
```

Before the commands of a page, go to its folder, for example
`files DNSServer/names`. Stop when a command fails and the page does not say to
go on, or when you do not see what the page says. You can then follow the page
again from its first instruction.

### The platform stands, and you have no work folder

Ask whoever built the platform for a copy of their work folder. When Bootwright
built it, take these values from there. Never make a new one: what stands has the
old one.

| Value | Where Bootwright has it | File in the work folder |
| --- | --- | --- |
| The owner id | `bootwright context current` | `owner` |
| `Secret/machine-key` | `bootwright secret reveal --name machine-key --part <part> --output-file <file>`, for `ssh-privatekey` and `ssh-publickey` | `secrets/machine-key/<part>` |

Then follow only "Reach it" and "Check" of each page, in the order of
[Build](#build). They change nothing on the platform.

## Bring

| Value | File in the work folder |
| --- | --- |
| The private key for `automation` on `bastion-01` | `secrets/machine-key/ssh-privatekey` |

By hand, without a command: [Secret/machine-key](build/Secret/machine-key.md),
instruction 1.

## Build

| Order | Page | After |
| --- | --- | --- |
| 1 | [Secret/machine-key](build/Secret/machine-key.md) | |
| 2 | [Machine/bastion-01](build/Machine/bastion-01.md) | 1 |
| 3 | [DNSServer/names](build/DNSServer/names.md) | 2 |
| 3 | [LoadBalancer/front](build/LoadBalancer/front.md) | 2 |

Pages with the same number can be followed at the same time.

## Changes

| Change | What it does |
| --- | --- |
| [0001](changes/0001/README.md) | `LoadBalancer/front`: a second web server |

## Written with

| | Version |
| --- | --- |
| Bootwright | 0.1.0 |
| `dnsmasq` | 0.1.0 |
| `haproxy` | 0.1.0 |
| `host-services` | 0.1.0 |
