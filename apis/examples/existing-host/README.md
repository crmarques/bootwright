# Services on a machine that others provide

This example adds a DNS server and a load balancer to a Linux host that
already runs. Bootwright installs no operating system. It adds the parts of the
two services to `bastion-01` and changes nothing else there. No Bootwright
build reads these files yet. They use the [definitions](../../README.md).

## What it needs

- A supported Linux host with an account that can become root without a
  password, and its key pair.
- The addresses of two web servers that others run. Bootwright never opens a
  session there.

## Files

| File in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The domain, and who provisions. |
| `bastion-01.yaml` | The existing host that carries the services. |
| `names.yaml` | The DNS server, with `extension: dnsmasq`. |
| `front.yaml` | The load balancer, with `extension: haproxy`, and the addresses behind it. |
| `secrets.yaml` | The key pair of the login. It holds no value. |
| `runbook/` | How people do the same by hand. Bootwright writes it, because `environment.yaml` says `provisioning: both`, and never reads it as input. |

`plan.golden` is the plan that is derived from the definitions.

## Run it

Replace the addresses and the account with your own.

```sh
sudo bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright secret set --name machine-key --part ssh-privatekey --from-file <file>
bootwright machine trust --name bastion-01
bootwright apply --dry-run
bootwright apply
```

## Or do it by hand

[runbook/](input-files/runbook/README.md) leads to the same result with commands
to paste ([runbook](../../../specs/lifecycle/runbook.md)). One block of its start
page sets the variables, and reads the secret from the keyring. No other page
holds a value. `build/` makes everything from nothing. `changes/0001/` shows what
a later change of the input files gives: here the second web server. With
`provisioning: runbook`, only people would change this host.

No build writes these pages yet. They come from a small writer that follows the
contract, with the instructions that the extensions would give. A program
followed them with stand-ins for the programs of the host. Nobody followed them
on a real host yet.

## Change it

A web server that joins later needs only its address in `front.yaml`, then
`bootwright git update --from-dir input-files --local` and
`bootwright apply`.
