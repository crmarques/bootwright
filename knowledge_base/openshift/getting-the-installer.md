# Another OpenShift version is installed, or the FIPS installer refuses

- **Rules:** OPENSHIFT-1, OPENSHIFT-10, OPENSHIFT-58, OPENSHIFT-115, OPENSHIFT-137
- **Source:** "seen" was seen in installs by the older code lines; the rest was read in
  the sources of the installer
- **Code on main-v3:** `internal/providers/signed_download.go`,
  `ansible/collections/ansible_collections/bootwright/core/roles/containercluster_media_agent/tasks/build.yml`

| Symptom | Cause | What works |
| --- | --- | --- |
| A cluster got another patch version than the declared one (seen) | An old `openshift-install` in `/usr/local/bin` was used. The release is compiled into the program: **the program is the pin.** | One program per release in a private folder. The last word of the first line of `openshift-install version` must be the version. |
| `fips: true` is refused | The normal program is static. It needs `openshift-install-fips`, and a host with `1` in `/proc/sys/crypto/fips_enabled`. | `openshift-install-rhel9-amd64.tar.gz` of the client mirror holds only `openshift-install-fips`. A bypass exists that marks the configuration. Do not use it. |
| `sha256sum.txt.gpg` "has no signature" | It is a message with the signature **inside**, not a detached one. | Verify the message (Red Hat release key 2) and use the list inside it. |
| `install nmstate package`, and the image build stops | The installer runs `nmstatectl gc` of the controller, once per host. | The package `nmstate`. Its version decides which network fields pass. |
| The build loads a base image from the internet | `oc` is missing in `PATH`, or did not get the image from the release. The installer only warns. Its address is fixed, so no mirror and no `NeverContactSource` stops it. | The `oc` of the release first in `PATH`. Then look into `.openshift_install.log` for `Downloading base ISO` and `Failed to extract base ISO from release payload`. |
| Two builds at the same time fail (seen) | Both use `~/.cache/agent/image_cache`. | An own `XDG_CACHE_HOME` for each build. `HOME` must exist, also for `wait-for`. |
| The cluster later says `CannotRetrieveUpdates` or `VersionNotFound` (seen) | The version is only in the candidate channel. | A version that is in the declared channel. The install itself works. |

The files are below
`https://mirror.openshift.com/pub/openshift-v4/clients/ocp/<version>/`:
`openshift-client-linux.tar.gz`, `openshift-install-linux.tar.gz`,
`openshift-install-rhel9-amd64.tar.gz`, `sha256sum.txt` and `sha256sum.txt.gpg`.
