# guest-bridge

Publish an installation-time Linux bridge to a dedicated KubeVirt namespace.

Install the Linux bridge on the storage VLAN with a stable host IP
during node installation. Verify bridge markers on every VM destination.
Keep the namespace under this package and use namespaceSource existing
on the provider. Limit attachment privileges to the guest owner. Do not
remove the namespace, bridge or NAD while guests depend on it.
