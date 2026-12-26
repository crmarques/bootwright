# Trust

- **Area:** `trust` (rules `TRUST-n`, codes `trust.*`)
- **Owns:** How Bootwright proves with whom it talks: TLS and SSH host keys
- **Related:** [secrets](secrets.md), [calls](../core/calls.md),
  [machines](../infra/machines.md), [downloads](../infra/downloads.md)

## Model

Bootwright sends a login only to a server or a machine that proved who it is.

| Connection | What proves the other side | Where the input says it |
| --- | --- | --- |
| HTTPS to anything | A certificate for this name, signed by an authority of the declared `caBundle`, or without one of the system trust of the controller | The field `trustBundleRef` beside the address |
| HTTPS through a proxy that opens TLS | The same, and the authority of the proxy counts too | `Proxy.spec.trustBundleRef` |
| HTTPS to a hardware controller | The same, or one exact certificate, or nothing | `tls` of the `BareMetalHost` or of its provider |
| SSH to a machine that others installed | Its host key | `Machine.spec.access.ssh.hostKey` |
| SSH to a machine that Bootwright installed | The host key that Bootwright made for it | Nowhere. It is in the record. |

Downloads have checks of their own ([downloads](../infra/downloads.md)).

Code is trusted when it is in the build, or in a commit of the input repository. An
add-on of the operator runs its programs as `root` on the controller, without any limit.
The review of that commit is the only check.

### The first host key of a machine of others

The operator reads the public key on the machine itself, on its console or through a
login that they already trust, and puts type and key into the input:

```
sudo sshd -T | grep '^hostkey '
sudo ssh-keygen -y -f <one of these files>
```

A file `*.pub` in `/etc/ssh` can belong to a key that the machine never shows.

Bootwright never learns a key from the network. When the machine shows another key, the
message has the shown key and its SHA-256 fingerprint. So the operator can compare it
with the console and correct the input.

## Rules

### TLS

- **TRUST-7** Bootwright MUST verify the certificate of every HTTPS server: chain, name
  and dates. Where a field beside the address names a `caBundle`, only its authorities
  count for this address, else the system trust of the controller. When the check fails,
  nothing is sent (`trust.tls-verification-failed`).
- **TRUST-8** Only `tls.verification` of a hardware controller MAY replace this check.
  With `certificate`, the certificate of the server MUST be, byte for byte, the one that
  `trustBundleRef` holds, before a login is sent. With `unverified`, any certificate
  passes, and `plan` names each such address.
- **TRUST-58** A call MUST get a `caBundle` as the private file of its part `ca.crt`
  (CALLS-13), and gives this file to each program that it starts for this address. For
  an address behind a proxy that opens TLS, the `trustBundleRef` of the proxy is added.
  A call for a storage cluster also gets the one of the proxy of each member.
- **TRUST-59** A login MUST NOT follow a redirect to another host, port or scheme.
- **TRUST-10** Bootwright MUST NOT turn off a check of a vendor's tool, neither by a
  flag nor in a file that it writes, for example `--insecure`, `gpgcheck=0` or a
  registry marked as insecure. An installed product gets the declared authority through
  its own setting. A host that asks itself needs no check. What a product never checks,
  the README of its extension names.
- **TRUST-14** An image that is named with the tag `latest`, or with neither tag nor
  digest, MUST be refused (`input.invalid`), because its content can change between two
  calls.

### SSH

- **TRUST-36** Bootwright MUST give `ssh` exactly one accepted host key per machine: the
  declared one, or for a machine that it installed the one in its record. The key in the
  record comes from Bootwright, never from the first contact.
- **TRUST-37** When the machine shows another key, the call MUST end before a login is
  sent (`calls.host-key`). The message holds the shown key in the form of the input, and
  its fingerprint. Bootwright never stores this key.
- **TRUST-39** `validate` MUST refuse two Machines with the same `hostKey`
  (`input.invalid`). Such a key does not prove which of them answered.
- **TRUST-60** Bootwright MUST start `ssh` without the configuration of an account or of
  the system, without an agent, forwarding or a question. Only the crypto policy of the
  controller still holds. An RSA host key is accepted only with a SHA-2 signature.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `trust.tls-verification-failed` | TRUST-7, TRUST-8. The message names the address, the reason, and subject, issuer and dates of the certificate. | Correct the address, or name the right authority in the `trustBundleRef` beside it. |
