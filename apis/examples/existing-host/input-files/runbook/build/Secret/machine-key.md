# Secret/machine-key

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| Makes | The login of Bootwright and of this runbook on `bastion-01`: a value that you bring |
| Do first | [The work folder](../../README.md#before-you-begin) |

If the instructions under "Check" succeed, this page is done.

## Do

1. Put the private key for the account `automation` on `bastion-01` into the file `$RUN/secrets/machine-key/ssh-privatekey`, with the mode `0600`. (by hand)

2. Make its public part.

   ```sh
   have secrets/machine-key/ssh-privatekey &&
   keep secrets/machine-key/ssh-publickey ssh-keygen -y -f "$RUN/secrets/machine-key/ssh-privatekey"
   ```

## Check

3. See that both parts are there.

   ```sh
   have secrets/machine-key/ssh-privatekey secrets/machine-key/ssh-publickey
   ```

   It prints nothing.

## Used by

- [Machine/bastion-01](../Machine/bastion-01.md)
