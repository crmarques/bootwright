# Machine/bastion-01

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | Nothing: others provide this machine. The page says how you reach it |
| **Do first** | [The variables](../../README.md#2-set-the-variables) |

Set the [variables](../../README.md#2-set-the-variables) first, once in each shell.

## Reach it

### 1. Read its host key

```sh
page build/Machine/bastion-01 BASTION_01_ADDRESS BASTION_01_PORT &&
{ given BASTION_01_HOST_KEY ||
  { take BASTION_01_SEEN ssh-keyscan -t ed25519 -p "$BASTION_01_PORT" "$BASTION_01_ADDRESS" &&
    BASTION_01_SEEN=${BASTION_01_SEEN#* } &&
    printf 'host %s\n' "$BASTION_01_SEEN" | ssh-keygen -l -f -; }; } &&
echo ok
```

It prints the fingerprint. It prints nothing when you trusted the key before: then go on with "Check".

### 2. Compare the fingerprint (by hand)

Compare it with the one that the owner of the machine gives you in another way, for example from its console. Stop when it differs.

### 3. Trust exactly this key

> **This trusts something new.** The host key that you just compared.

```sh
page build/Machine/bastion-01 BASTION_01 BASTION_01_USER MACHINE_KEY_SSH_PRIVATEKEY \
  BASTION_01_ADDRESS BASTION_01_PORT &&
{ given BASTION_01_HOST_KEY || { need BASTION_01_SEEN && BASTION_01_HOST_KEY=$BASTION_01_SEEN && save BASTION_01_HOST_KEY; }; } &&
machine "$BASTION_01" "$BASTION_01_USER" "$BASTION_01_ADDRESS" "$BASTION_01_PORT" \
  MACHINE_KEY_SSH_PRIVATEKEY BASTION_01_HOST_KEY &&
echo ok
```

## Check

### 4. Run a command as root there

```sh
page build/Machine/bastion-01 BASTION_01 &&
prints 0 on "$BASTION_01" id --user &&
echo ok
```
