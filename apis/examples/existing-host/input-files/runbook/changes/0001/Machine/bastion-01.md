# Machine/bastion-01: reach it

<!-- Written once by Bootwright. It is never written again. -->

Nothing changes on this machine. When the instruction under "Check" succeeds with your
work folder, you are done here.

## Reach it

1. Keep how the machine is reached.

   ```sh
   install -D -m 0600 "$PAGES/Machine/bastion-01/ssh" "$RUN/ssh/bastion-01"
   ```

2. Read its host key, and show the fingerprint.

   **This trusts something new:** the host key of `192.0.2.20`. Compare the fingerprint with the one that the owner of the machine gives you by another way. Stop when it differs.

   ```sh
   keep ssh/bastion-01.seen ssh-keyscan -t ed25519 192.0.2.20 &&
   ssh-keygen -l -f "$RUN/ssh/bastion-01.seen"
   ```

3. Trust exactly this key.

   ```sh
   mv -- "$RUN/ssh/bastion-01.seen" "$RUN/ssh/bastion-01.known"
   ```

## Check

4. Run a command as root there.

   ```sh
   on bastion-01 id --user
   ```

   It prints `0`.
