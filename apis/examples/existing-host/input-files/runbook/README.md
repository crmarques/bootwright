# Runbook of `lab`

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

Follow this runbook from top to bottom, and you have what `bootwright apply`
makes from the input files beside this folder. Each page uses the tools of the
vendors.

> **Who provisions: both.** Bootwright changes this platform too. Follow the pages
> only while nobody runs `bootwright apply`. The next `apply` shows what you
> changed by hand.

| You have | Do |
| --- | --- |
| Nothing yet | [1. Get ready](#1-get-ready), [2. Set the variables](#2-set-the-variables), [3. Build](#3-build), [4. Back up](#4-back-up) |
| The platform, built from older input files | Each [change](#5-changes) that it did not get yet, in their order |
| The platform, and it is new to you | Steps 1 and 2. Then "Reach it" and "Check" of each page: they change nothing |

## 1. Get ready

You work on a Linux host that reaches the machines, in `bash`. It needs these
programs:

| Program | For |
| --- | --- |
| `bootwright` | The variables: it has the secrets and the owner id |
| `jq`, `openssl` | The variables |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
| `dig` | `DNSServer/names` |
| `nc`, `skopeo` | `LoadBalancer/front` |

Make the context, when this host has none for this platform yet. In the folder of
the input files:

```sh
bootwright context init --name lab --from-dir .
```

Then select it, and see which secrets have no value yet:

```sh
bootwright context use --name lab
bootwright secret list
```

Give each one its value once.

| Secret | What it is | Give it |
| --- | --- | --- |
| `machine-key` | The key pair for the login on `bastion-01`. You bring it. | `bootwright secret set --name machine-key --part ssh-privatekey --from-file <file>` |

> **The platform stands already, and this host has no context for it?** Never make
> new values: what stands has the old ones. Restore a backup of its context
> (`bootwright recovery restore --from-file <file>`), or work on the host that has
> the context.

## 2. Set the variables

Open a shell in this folder and paste this block. Do it again in each new shell.
No other page and no file beside a page holds a value: they name these variables.

```sh
{
# This runbook
ENVIRONMENT=lab
WORK=$HOME/bootwright-runs/lab
. ./functions.sh
OWNER=$(bootwright context current -o json |
  jq --raw-output --exit-status --arg name "$ENVIRONMENT" '.result | select(.name == $name) | .id')

# Secret/machine-key
secret MACHINE_KEY_SSH_PRIVATEKEY bootwright secret reveal --context "$ENVIRONMENT" --name \
  machine-key --part ssh-privatekey

# Machine/bastion-01
BASTION_01=bastion-01
BASTION_01_USER=automation     # The account for the login
BASTION_01_ADDRESS=192.0.2.20  # Where it answers
BASTION_01_PORT=22             # Its port for SSH

# DNSServer/names
NAMES_FOLDER=/var/lib/bootwright-hosted/lab/services/DNSServer/names  # Its folder on the machine
NAMES_IMAGE=docker.io/4km3/dnsmasq@sha256:52e25fb2601156ab66f6a0872c180b285df7cafaa41267d8d65689f066490641  # Its container image
NAMES_ADDRESS=192.0.2.20                     # Where it listens
NAMES_PORT=53                                # Its port
NAMES_RECORD_1_NAME=bastion-01.example.test  # The first name that it serves
NAMES_RECORD_1_ADDRESS=192.0.2.20            # The address of this name

# LoadBalancer/front
FRONT_FOLDER=/var/lib/bootwright-hosted/lab/services/LoadBalancer/front  # Its folder on the machine
FRONT_IMAGE=docker.io/library/haproxy:3.0.8  # Its container image
FRONT_REPOSITORY=docker.io/library/haproxy   # The image without its tag
FRONT_ADDRESS=192.0.2.20                     # Where clients connect
FRONT_PORT=443                               # Their port
FRONT_TARGET_PORT=8443                       # The port of the web servers
FRONT_TARGET_1=192.0.2.31                    # The address of web server 1
FRONT_TARGET_2=192.0.2.32                    # The address of web server 2

# What an earlier shell found
load BASTION_01_SEEN BASTION_01_HOST_KEY NAMES_LINKS NAMES_INTERFACE NAMES_ZONE NAMES_ENDPOINTS \
  FRONT_DIGEST FRONT_LINKS FRONT_INTERFACE FRONT_ZONE
new_pass
machine "$BASTION_01" "$BASTION_01_USER" "$BASTION_01_ADDRESS" "$BASTION_01_PORT" \
  MACHINE_KEY_SSH_PRIVATEKEY BASTION_01_HOST_KEY

ready
}
```

It prints `ready`. Without `ready` no page works: the message names what is
missing. One shell belongs to one runbook, so open a new one for another platform.
Aliases are off in it.

- **Secrets** come from the keyring of Bootwright. When you keep them in another
  vault, put its command after `secret` and the name of the variable. Never write a
  secret here. Each block that uses one reads it again.
- **What a page finds**, such as an id, it saves in `$WORK`, and `load` reads it
  in the next shell. A tool that needs a folder of its own has it there too, and
  that can hold a secret. So the folder is private: never put it into Git, and
  delete it when everything is built.
- **Private files** for the tools are in memory, and go when you leave the shell with
  `exit`. When it ended in another way, delete the folders `runbook.*` in
  `$XDG_RUNTIME_DIR` or `/dev/shm`. They also go when this host restarts.

## 3. Build

On each page, paste the blocks in their order, one at a time. The commands judge
the result themselves. A block that worked ends with `ok`. Without `ok` it failed,
and the rest of it did not run: stop, find the cause, and begin the page again.
Do the same after Ctrl-C or a lost connection. Following a page twice does no harm.

| Order | Page | After |
| --- | --- | --- |
| 1 | [Machine/bastion-01](build/Machine/bastion-01.md) | |
| 2 | [DNSServer/names](build/DNSServer/names.md) | 1 |
| 2 | [LoadBalancer/front](build/LoadBalancer/front.md) | 1 |

Pages with the same number can be followed at the same time, each in its own
shell. One person follows a page, and nobody else at that time. These have work by
hand:

| Page | What |
| --- | --- |
| [Machine/bastion-01](build/Machine/bastion-01.md) | Compare the fingerprint |

Write what you did into [notes/](notes/done.md). Everything else here is written
by Bootwright, together with each change of the input files.

## 4. Back up

The context has secrets and an owner id that nothing else has. When it is lost
without a backup, nobody can manage this platform with Bootwright or this runbook
again. So make one now:

```sh
bootwright recovery backup --output-file <file>
```

Keep the file and its passphrase away from this host.

## 5. Changes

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
