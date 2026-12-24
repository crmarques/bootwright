# Change 0001

<!-- Written once by Bootwright. It is never written again. -->

A second web server behind the load balancer. This is for a platform that was
built before this change. This folder has everything that you need.

## 1. Get ready

You work on a Linux host that reaches the machines, in `bash`. It needs these
programs:

| Program | For |
| --- | --- |
| `bootwright` | The variables: it has the secrets and the owner id |
| `jq`, `openssl` | The variables |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
| `nc` | `LoadBalancer/front` |

The context `lab` is the current one (`bootwright context use --name lab`).

## 2. Set the variables

Open a shell in this folder and paste this block. Do it again in each new shell.
No other page and no file beside a page holds a value: they name these variables.

```sh
{
# This runbook
ENVIRONMENT=lab
WORK=$HOME/bootwright-runs/lab-0001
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
load BASTION_01_SEEN BASTION_01_HOST_KEY FRONT_DIGEST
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

## 3. Change

On each page, paste the blocks in their order, one at a time. The commands judge
the result themselves. A block that worked ends with `ok`. Without `ok` it failed,
and the rest of it did not run: stop, find the cause, and begin the page again.
Do the same after Ctrl-C or a lost connection. Following a page twice does no harm.

| Order | Page | What changed |
| --- | --- | --- |
| 1 | [Machine/bastion-01](Machine/bastion-01.md) | Nothing: reach it |
| 2 | [LoadBalancer/front](LoadBalancer/front.md) | A second web server: `spec.frontends[https].addresses` |

Nothing is to remove.

## 4. Back up

The context has secrets and an owner id that nothing else has. When it is lost
without a backup, nobody can manage this platform with Bootwright or this runbook
again. So make one now:

```sh
bootwright recovery backup --output-file <file>
```

Keep the file and its passphrase away from this host.
