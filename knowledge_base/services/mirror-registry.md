# The mirror registry for Red Hat OpenShift: support, traps and unknowns

**For later.** In the first version others run and fill the registry
([plan](../../PLAN.md)). This note helps a person who plans one with this installer.

- **Source:** vendor documents and the source code of Quay and of the installer
  `mirror-registry`. None of it has been run yet.

Vendor documents: [Creating a mirror
registry](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/installing-mirroring-creating-registry),
[installer source](https://github.com/quay/mirror-registry), [Quay
configuration](https://docs.projectquay.io/config_quay.html).

## What the vendors support

| Images | Support |
| --- | --- |
| Those that install a disconnected OpenShift: releases and Red Hat's operators | Red Hat, with each OpenShift subscription. It advises against one registry for several clusters. |
| Images of IBM, and all others | Nobody promises it. Red Hat limits its support to the row above. IBM describes the copy into a private registry and names no product that it supports. |

Red Hat's documents name the options of the installer. They do not say whether a changed
`config.yaml` stays supported.

## How the installer and Quay behave

- As installed, everyone can pull, and everyone can sign up, also as the superuser
  `admin`.
- A second run of `mirror-registry install` does not ask: it writes a new `config.yaml`
  over the old one.
- `mirror-registry upgrade` keeps `config.yaml`.
- There is no way back from an upgrade: it may have changed the database.
- Quay refuses a password with fewer than 8 characters or with white space.
- Quay has no switch that closes it for writing alone.
- Quay offers no documented way to change a password without a token or a browser.
- The installer knows one server name, takes no IPv6 address and opens its port on every
  address of the machine.

## What a test must show first

Before anybody plans with it, one host with SELinux must show that:

- the installer works in an account that cannot become root. **On RHEL this is the first
  thing that can fail:** the installer sets the SELinux boolean
  `container_manage_cgroup` itself and never becomes root for it. Setting the boolean as
  root before it may not be enough to let that task pass. If it fails,
  [DEC-218](../decisions/products.md) is open again, and the way out is the installer as
  root.
- the reader can be made while `FEATURE_USER_CREATION` is `false`, and pulls as a
  restricted user;
- an upgrade keeps the changed values of `config.yaml`;
- `skopeo copy` and `oc-mirror` fill it with images of both vendors.
