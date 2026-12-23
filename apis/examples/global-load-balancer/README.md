# Shared application VIPs

This example adds the optional add-on `global-load-balancer` to the
`cloud-platform` example. One binding, `edge`, serves HTTPS applications on
`ocp-east` and `ocp-west` over two shared layer-2 networks. No Bootwright build
reads these files yet. They use the [definitions](../../README.md).

## Files

| Path | Holds |
| --- | --- |
| `input-files/` | The platform plus `addon-bindings/edge.yaml`. The binding delivers through the repository `infra-basic`. |
| `Containerfile.proxy`, `Containerfile.router` | How to build the two images from a base that you approve. |
| `plan.golden` | The plan that is derived from the definitions for the whole folder. |

## What it needs

The values of `edge.yaml` are placeholders. Replace all of them.

- Your own images, pinned by digest.
- The names of your nodes, and free addresses for them and for each VIP. The
  sample addresses are documentation addresses that also appear in the
  platform's own networks.
- The bridges `br-blue` and `br-green` on every listed node. The platform does
  not create them. If a binding of yours does, name it in `dependsOn`.
- The two ingress addresses, host names with trusted certificates, and VRRP
  traffic between the listed nodes.
- A live check of the failover behavior. VRRP has no quorum, so isolation can
  give two owners.
- A trusted source for each vendor tool that the preview names:
  `bootwright controller trust approve` or `catalog artifact add`.
- A login on `ceph-dc3-arbiter` that can become root. The platform only
  uses that machine; others provide it.

## Run it

```sh
bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright secret generate
bootwright machine trust --name ceph-dc3-arbiter
bootwright machine enroll --name ceph-dc3-arbiter --ssh-user <user>
bootwright apply --kind AddonBinding --name edge --dry-run
```

The preview refuses while a Secret that it needs has no value, and names it.
Set each one with `bootwright secret set --name <name>`. A Secret with
several parts takes them all in one command, with `--part <part>
--from-file <file>` for each. Then preview again, and run the last command
without `--dry-run`. After the hand-off, change the configuration in Git.
