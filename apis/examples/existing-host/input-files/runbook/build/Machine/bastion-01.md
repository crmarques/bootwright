# Machine/bastion-01

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | Nothing: others provide this machine. The page says how you reach it |
| **Do first** | [The variables](../../README.md#2-set-the-variables) |

Begin here, in a shell that has the [variables](../../README.md#2-set-the-variables):

```sh
page build/Machine/bastion-01
```

## Reach it

### 1. Read its host key

```sh
need BASTION_01_ADDRESS &&
{ given BASTION_01_HOST_KEY ||
  { BASTION_01_SEEN=$(ssh-keyscan -t ed25519 "$BASTION_01_ADDRESS" | cut --delimiter=" " --fields=2-) && need BASTION_01_SEEN &&
    printf 'host %s\n' "$BASTION_01_SEEN" | ssh-keygen -l -f -; }; } &&
echo ok
```

It prints the fingerprint. It prints nothing when you trusted the key before: then go on with "Check".

### 2. Compare the fingerprint (by hand)

Compare it with the one that the owner of the machine gives you in another way, for example from its console. Stop when it differs.

### 3. Trust exactly this key

> **This trusts something new.** The host key that you just compared.

```sh
{ given BASTION_01_HOST_KEY || { need BASTION_01_SEEN && BASTION_01_HOST_KEY=$BASTION_01_SEEN && save BASTION_01_HOST_KEY; }; } &&
machine "$BASTION_01" "$BASTION_01_USER" "$BASTION_01_ADDRESS" MACHINE_KEY_SSH_PRIVATEKEY \
  BASTION_01_HOST_KEY &&
echo ok
```

## Check

### 4. Run a command as root there

```sh
prints 0 on "$BASTION_01" id --user &&
echo ok
```
