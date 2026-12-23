# Two load balancers that share one address

This example puts HAProxy on two Linux hosts that already run. Keepalived gives
the address `192.0.2.10` to one of them, and to the other when the first fails.
No Bootwright build reads these files yet. They use the
[definitions](../../../../README.md).

## What it needs

- Two supported Linux hosts in one network, each with an account that can become
  root without a password, and its key pair.
- An address that is free in that network.
- A number for `virtualRouterID` that no other VRRP group in that network uses.
  Ceph's `ingress` service and many routers have such numbers.
- A network that carries VRRP (IP protocol 112) between the two hosts.

## Files

| File | Holds |
| --- | --- |
| `environment.yaml` | The domain. |
| `lb-01.yaml`, `lb-02.yaml` | The two hosts. |
| `secrets.yaml` | The key pair of their login. It holds no value. |
| `front.yaml` | The load balancer, with `extension: haproxy`, and the addresses behind it. |

`plan.golden` is the plan that is derived from the definitions.

## Run it

Replace the addresses and the account with your own.

```sh
bootwright controller install
bootwright validate --from-dir .
bootwright context init --name lab --from-dir .
bootwright context use --name lab
bootwright secret set --name machine-key --part ssh-privatekey --from-file <file>
bootwright machine trust --name lb-01
bootwright machine trust --name lb-02
bootwright apply --dry-run
bootwright apply
```

Then stop the first host and open the address again: the second one answers.
Open connections end when the address moves.
