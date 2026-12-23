# One private registry for the images of Red Hat and of IBM

This example installs a small OpenShift and a small IBM Storage Ceph whose
container images come only from a private registry. Bootwright sets up a private
registry with the extension `mirror-registry`, copies the images of both vendors
into it, and then installs the two clusters. Everything runs on one Linux host.
No Bootwright build reads these files yet. They use the
[definitions](../../README.md).

## What it needs

- A Linux host with KVM that is also the controller, with room for two virtual
  machines and in `/home` for the images. It reaches the registries of both
  vendors.
- An OpenShift pull secret and the entitlement key of IBM.
- A Satellite with the packages of RHEL, its authority, and an activation key.
  The Ceph host registers there. Replace `satellite.example.test` and the
  resolver in `names.yaml` with your own.
- A resolver of the host that sends the names below `dev.example.test` to
  192.0.2.10. This example runs a DNS server there. The controller needs these
  names to follow the install of `dev`.
- The packages of Ceph. The host takes them from IBM's repository, unless
  `config.packageRepository` in `ceph.yaml` names another one. The keys that
  verify them lie in two folders of the controller, which TRUST-42 names.
- The installer `mirror-registry` from Red Hat's download page and the install
  image of RHEL. Both go into the catalog.

Red Hat supports this registry only for the images that install OpenShift. IBM
does not say which registries it supports. Use the example for a lab, or ask
both vendors first.

## Files

| File in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The domain, and the key of the installed machines. |
| `controller.yaml` | The host. |
| `image-mirror.yaml` | The private registry, with `extension: mirror-registry`. |
| `red-hat.yaml`, `ibm.yaml` | The registries of the two vendors. |
| `virtualization.yaml`, `network.yaml` | The provider of the virtual machines, and their network. |
| `names.yaml` | The DNS server for the machines and for the names of `dev`. |
| `files.yaml`, `rhel.yaml` | The server of install files, and the operating system of the Ceph host. |
| `store-01.yaml`, `dev-01.yaml`, `network-config.yaml` | The two virtual machines. |
| `openshift.yaml` | The cluster `dev`. Its images come only from `image-mirror`. |
| `ceph.yaml` | The cluster `store`. Its images come only from `image-mirror`. |
| `secrets.yaml` | Every Secret, without a value. |

`plan.golden` is the plan that is derived from the definitions.

## Run it

```sh
bootwright controller install
bootwright catalog artifact add --name mirror-registry-2.0.13 --from-file <file>
bootwright catalog artifact add --name rhel-9.8-dvd --from-file <file>
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright secret generate
bootwright secret set --name openshift-pull-secret --from-file <file>
bootwright secret set --name ibm-entitlement
bootwright secret set --name rhel-organization
bootwright secret set --name rhel-activation-key
bootwright secret set --name satellite-ca --from-file <file>
bootwright apply --dry-run
bootwright apply
```

Later releases do not come from these files: `version` of `dev` and
`config.release` of `store` count only for the install. The add-ons
`openshift-release` and `ceph-upgrade` bring them, and Bootwright then copies
what the registry lacks. It does not copy the images of operators and add-ons.
Copy those yourself with `oc-mirror`, as the user `writer`.
