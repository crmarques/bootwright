# An SSH client loses or overrides the system crypto policy

- **Rules:** ACCESS-8, ACCESS-50, ACCESS-51, ACCESS-52, OS-72
- **Source:** ssh(1), ssh_config(5) and the work on main
- **Code on main:** `internal/trust/sshpolicy.go`, `internal/trust/hostkeys.go`

Symptom: on a controller under FIPS or a site crypto policy, an SSH connection
offers `ssh-ed25519` or SHA-1 `ssh-rsa` again, or a key that the host-key trust
already holds is refused (`access.host-key-excluded`).

- `ssh -F <file>` skips `/etc/ssh/ssh_config` and `~/.ssh/config`. That keeps a
  personal `ProxyCommand`, `IdentityFile` or `Match` block out of a session. It
  also skips the crypto-policies include that Red Hat's system file carries, so
  the site's algorithm set is dropped without a message. `-F /dev/null` drops
  the policy too.
- For each parameter the first value wins, and the command line is read first.
  So `-o HostKeyAlgorithms=` on the command line replaces the policy's list. On
  a FIPS controller that brings back algorithms that the policy removed.
- crypto-policies writes no `HostKeyAlgorithms` for the client. It states its
  signature set as `PubkeyAcceptedAlgorithms`.
- A `known_hosts` line records an RSA key as `ssh-rsa`, but a server signs with
  `rsa-sha2-256` or `rsa-sha2-512`, and many refuse SHA-1. So
  `HostKeyAlgorithms=ssh-rsa` refuses a trusted key. An RSA key stands for
  `rsa-sha2-512,rsa-sha2-256,ssh-rsa`, narrowed by the policy.
- Do not observe a host key with `ssh-keyscan` on a FIPS controller. It ignores
  the controller's policy and offers curve25519 groups that the policy removed,
  so it can record nothing at all.
- A container image has its own crypto policy. A connection that a product
  opens from its container, as Ceph does, is limited by that policy.
