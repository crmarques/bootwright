# An SSH client loses or overrides the crypto policy of the system

- **Rules:** TRUST-60, OS-42, OS-72, RHEL-54
- **Source:** ssh(1), ssh_config(5), and seen on a controller and hosts in FIPS mode
- **Code on main-v3:** `internal/trust/sshpolicy.go`, `internal/trust/hostkeys.go`

Symptom: under FIPS or a crypto policy of the site, a connection offers `ssh-ed25519` or
the SHA-1 `ssh-rsa` again, or refuses a host key that is already trusted.

- `ssh -F <file>` skips `/etc/ssh/ssh_config` and `~/.ssh/config`. That keeps a personal
  `ProxyCommand` or `IdentityFile` out. It also skips the include of the crypto policy,
  so the algorithms of the site are lost without a message. `-F /dev/null` does this
  too. Include the file of the policy again.
- The first value of a setting wins, and the command line is read first. So
  `-o HostKeyAlgorithms=` replaces the list of the policy. Use only types that the
  policy allows. `ssh -G <host>` shows the result.
- The crypto policy writes no `HostKeyAlgorithms` for the client. Its set of signatures
  stands in `PubkeyAcceptedAlgorithms`.
- `known_hosts` names an RSA key `ssh-rsa`, but a server signs with `rsa-sha2-256` or
  `rsa-sha2-512`. `HostKeyAlgorithms=ssh-rsa` then refuses a trusted key.
- Do not read a host key with `ssh-keyscan` on a FIPS controller. It ignores the policy,
  asks with curve25519 and records nothing (seen).
- Under FIPS an Ed25519 key works neither for a login nor as a host key (seen). Use
  ECDSA P-256 or RSA.
- A container image has a crypto policy of its own. It limits a connection that a
  product opens from its container, as cephadm does.
