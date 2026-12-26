# cephadm's own SSH does not verify host keys or follow the crypto policy

- **Rules:** CEPH-91, CEPH-168, CEPH-179
- **Source:** read in the source of cephadm and AsyncSSH; the account and the key
  options ran on hosts
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_ssh_policy.py`

## Host keys: a known limit

The manager connects with AsyncSSH and passes `known_hosts=None`. This turns the check
of host keys off, and an explicit argument wins over the configuration. So
`StrictHostKeyChecking yes` in the configuration of cephadm proves nothing. Whoever can
take over the address of a host between the members can pose as this host.

The old code put a tunnel with checked keys around each connection. It cost thousands of
lines. Bootwright accepts the limit instead. Keep the network between the members closed
to others.

## Algorithms

- AsyncSSH reads only its own configuration, never the crypto policy of the host.
  Without `Ciphers`, `MACs` and `KexAlgorithms`, a FIPS cluster uses Curve25519 and
  ChaCha20.
- A policy of the host can name an algorithm that the AsyncSSH of the image does not
  have.
- FIPS refuses Ed25519 keys. Use RSA or ECDSA P-256.
- The manager reads its configuration from the monitors. `ceph cephadm get-ssh-config`
  shows it, and `ceph cephadm set-ssh-config -i <file>` replaces all of it. **Keep the
  two spaces before `User`:** a later `set-user` finds the line only with them.

## The account

- `--ssh-user`, `--ssh-private-key` and `--ssh-public-key` at the bootstrap work with an
  account of your own. Its public key must be on every host before.
- It needs `NOPASSWD: ALL` in `/etc/sudoers.d` and `Defaults:<user> !requiretty`. Test
  it from the bootstrap host to each host: `ssh -i <key> <user>@<host> sudo -n true`.
- The manager looks at a host that failed again only after 600 seconds.
  `ceph cephadm check-host <host>` clears the mark at once.

## Adding a host by hand

Put the output of `ceph cephadm get-pub-key` into `authorized_keys` of the account on
the new host, prepare `sudo` as above and install the [packages](packages.md) that a
host needs. Then `ceph orch host add <name> <address> --labels <labels>` and
`ceph cephadm check-host <name>`. Keep the SSH account and its key as long as the
cluster lives: the manager uses them all the time.

## `Host key verification failed`, although the keys were read on the host

`/etc/ssh/ssh_host_*_key.pub` is not the list of keys that `sshd` offers. A
configuration can name one key without a `.pub` file, while `sshd-keygen` still makes
pairs that nobody gets to see (seen on RHEL 9.8). Take the `hostkey` lines of `sshd -T`,
and `ssh-keygen -y -f <key>` for each.
