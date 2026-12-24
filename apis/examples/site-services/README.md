# Services for two sites, on hosts that already run

A company has two small sites and five Linux hosts that others provide. This
example runs names, time, a proxy, a registry, a file server and a pair of load
balancers on them. Bootwright installs no operating system and no cluster. The
people of the sites do the work by hand, with pages that Bootwright writes. No
Bootwright build reads these files yet. They use the
[definitions](../../README.md).

| Site | Host | Carries |
| --- | --- | --- |
| `north` | `north-svc-1` | names, time |
| | `north-lb-1`, `north-lb-2` | the address of the web shop, on one of them at a time |
| `south` | `south-svc-1`, login as `root` | names, time, the proxy for both sites |
| | `south-store-1`, SSH on port 2222 | the registry, the file server |

`south-svc-1` reaches the internet through the proxy of the carrier, which asks
for a login. All other hosts go through `south-svc-1`.

## What it needs

- Five RHEL 9 hosts, registered to a Satellite, and two web servers. Each has an
  account that becomes root without a password. Its owner puts the public key
  there.
- A registry of the company with the images, its login and its CA.
- Two free addresses in the network of the office, and a free VRRP number.
- The certificate of the file server. Bootwright makes all other ones.

## Files

| Folder in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The sites, who does the work, who approves, and the resolvers behind both DNS servers. |
| `machines/` | The five hosts, and two web servers that others run. |
| `networks/` | The two networks, which exist already. |
| `services/` | One file for each service, for the proxy of the carrier, and for each way out. |
| `addon-bindings/` | Host names, time, who may use SSH, and updates in two waves. |
| `secrets/` | Logins, certificates and access to the images. No value is here. |

`plan.golden` is the plan that is derived from the definitions. `runbook/` is
not here yet, because no build writes it.

## Run it

Replace the addresses, names and accounts with your own.

```sh
sudo bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name site-services --from-dir input-files
bootwright context use --name site-services
bootwright secret generate
bootwright secret set --name company-images-ca --part ca.crt --from-file <file>
bootwright machine trust --selector site
bootwright runbook --from-dir input-files
```

Store the other Secrets without `generate` in the same way. Then follow
`input-files/runbook/README.md` from top to bottom.
