# An SSH session offers an algorithm the host's crypto policy forbids

Symptom: on a FIPS or site-policy controller, an SSH connection that Bootwright
opens offers `ssh-ed25519` or SHA-1 `ssh-rsa`, or a refusal reads
`access.host-key-excluded` for a key that the host record already trusts.

Cause, from ssh(1) and ssh_config(5):

- `ssh -F <file>` skips `/etc/ssh/ssh_config` and `~/.ssh/config`. That keeps a
  personal `ProxyCommand`, `IdentityFile` or `Match` block out of a session
  ([ACCESS-8](../../specs/trust/access.md)). It also skips the crypto-policies
  include that Red Hat's system file carries, so the site's algorithm set is
  silently dropped. `-F /dev/null` drops the policy entirely.
- For each parameter the first obtained value wins, and the command line is read
  first. A `-o HostKeyAlgorithms=` on the command line therefore replaces the
  policy's list, which on a FIPS controller re-enables the algorithms the policy
  removed.
- A `known_hosts` entry records an RSA key as `ssh-rsa`, but the server signs
  with `rsa-sha2-256` or `rsa-sha2-512`, and many refuse SHA-1. Pinning
  `HostKeyAlgorithms=ssh-rsa` refuses a key that is trusted.

What Bootwright does ([ACCESS-50 and ACCESS-51](../../specs/trust/access.md)):

- [`internal/trust/sshpolicy.go`](../../internal/trust/sshpolicy.go) reads
  `/etc/crypto-policies/back-ends/openssh.config` itself, refuses it unless it
  is a root-owned file only root can write and holds only algorithm and key-size
  directives (`access.crypto-policy-invalid`), and passes those directives
  explicitly.
- The pinned `HostKeyAlgorithms` is the intersection of the trusted key's set and
  the policy. `HostKey.Algorithms` expands an RSA key to
  `rsa-sha2-512,rsa-sha2-256,ssh-rsa` first
  ([`hostkeys.go`](../../internal/trust/hostkeys.go)), and an empty result refuses
  with `access.host-key-excluded` before any connection.
- crypto-policies writes no `HostKeyAlgorithms` for the client and states its
  signature set as `PubkeyAcceptedAlgorithms`, so that list narrows the pinned
  key when `HostKeyAlgorithms` is absent.
- `ConnectionAttempts=3` repeats only the TCP connect, and Ansible does not
  repeat an SSH command ([retries and timeouts](ansible-retries-and-timeouts.md)).

Do not observe a host key with `ssh-keyscan` on a FIPS controller. It ignores the
controller's policy and offers curve25519 groups the policy removed, so it can
record nothing at all.

The Ceph image has its own policy, and the Ceph tunnel intersects the pinned
keys with it as well; see [the native SSH tunnel](ceph-native-ssh-tunnel.md).
