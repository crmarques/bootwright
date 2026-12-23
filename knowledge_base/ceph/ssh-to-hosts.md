# cephadm's own SSH does not verify host keys or follow the crypto policy

- **Rules:** CEPH-72, CEPH-77, CEPH-91, CEPH-127, CEPH-128
- **Source:** read in the upstream source of cephadm and AsyncSSH; seen while
  building the code on main
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_tunnel.py`, `ceph_ssh_policy.py`)

## Host keys

The cephadm manager connects with AsyncSSH and passes `known_hosts=None`
explicitly. AsyncSSH documents that this disables host-key verification, and
that explicit arguments beat configuration. So `StrictHostKeyChecking yes` in
the native configuration proves nothing about manager-to-host verification.

The answer is an outer, verified OpenSSH `ProxyCommand` that forwards to the
loopback sshd of the host, with pinned keys and no direct fallback.

## Algorithms

- AsyncSSH reads only its own SSH configuration, never the crypto policy of
  the host. Without `Ciphers`, `MACs` and `KexAlgorithms`, a FIPS cluster uses
  its defaults, which include Curve25519 and ChaCha20.
- A host policy can name an algorithm that the AsyncSSH of the image lacks,
  such as a newer hybrid key exchange.
- The manager reads the SSH configuration from the key store of the monitors,
  never from mounted files.

## Traps that a simple test misses

- **Keep fd 2 open.** AsyncSSH closes the connection on EOF from any pipe of
  the proxy command, stderr included. Redirecting it to `/dev/null` ends the
  channel before forwarding starts. Use OpenSSH's own `-E /dev/null`.
- **One unknown policy line refuses the host.** The generated OpenSSH back
  end of the crypto policy can carry `GSSAPIKeyExchange no`. A strict reader
  must keep that disabling value (case-insensitive) and still refuse an
  enabling value after it. Test against a generated file, not a hand-written
  one.
- **A replacement listener needs `reuse_address=True`.** Closing an AsyncSSH
  listener leaves `TIME_WAIT`, and the default is `False`. Keep
  `reuse_port=False`, so that a duplicate bind still fails.
- **The cached `cephadm` binary is not trusted by its place.** The manager
  keeps it under `/var/lib/ceph/<fsid>`; it may be owned by the SSH account
  with mode 0744. Compare its bytes before running it.
- **Key options may not forbid listeners.** The old notes say that `restrict`
  in `authorized_keys` does not stop remote or Unix-socket forwards, so the
  sshd policy of the host must. `sshd(8)` says `restrict` turns port
  forwarding off, so this can hold only for a line that allows forwarding
  again. Check before relying on it.

## Registry password

The vendor's registry login puts the password on a command line. The code on
main wrote the protected authfile `/etc/ceph/podman-auth.json` itself and
checked that the manager's stored registry key was absent.
