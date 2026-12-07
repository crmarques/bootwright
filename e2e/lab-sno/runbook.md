# lab-sno

Single-node OpenShift on one libvirt guest: `sno-01` at `198.51.100.31`
(8 vCPU, 16 GiB, 120 GiB, an emulated TPM), installed by the agent installer
through an emulated Redfish BMC, beside managed DNS, NTP, proxy and artifact
services on the controller. The node answers `api`, `api-int` and `*.apps`
itself (`platform: none`). Toggles add FIPS mode, TPM2 disk encryption and the
NMState and MetalLB add-ons. Context `lab-sno`, cluster `sno`.

It accepts [B61](../../specs/milestones/m3.md#b61) with
[B705](../../specs/milestones/m3.md#b705),
[B706](../../specs/milestones/m3.md#b706) and
[B462](../../specs/milestones/m3.md#b462) (default render) and
[B1125](../../specs/milestones/m4.md#b1125) (`addons.nmstate` and `addons.metallb`, with their
drills), one ledger row per item run. `security.tpm2` only rehearses
[B720](../../specs/milestones/delivered.md#x302--two-isolated-environments-on-one-node), accepted on one node by
[lab-sno-fips-controller](../lab-sno-fips-controller/runbook.md); FIPS was
accepted on one node from a FIPS controller ([B722](../../specs/milestones/delivered.md#x294--a-fips-cluster-built-from-a-controller-off-its-libvirt-host)).

Run every numbered step in order, in one Bash session from the checkout
being tested. A successful run includes the selected feature checks, deliberate
acceptance drills and cleanup. Stop on any unexpected failure; that attempt is
not a successful run. Select features before rendering and keep them unchanged.
Test another selection in a new complete run after cleanup.

## Drills

A drill counts only when its read-back names its target block ([Journey row](../../docs/acceptance.md#journey-row)). Read back with `./bin/bootwright status --context "$CONTEXT" --output json` and the `lifecycle.blocks` entry whose `id` is the target block.

| Drill | Target block | Interruption | Read-back |
| --- | --- | --- | --- |
| Interrupted image build | `cluster-media-sno` | Ctrl-C during the image build | entry `cluster-media-sno` reads not `done` after the interruption and `done` after the same apply |
| Interrupted bootstrap wait | `cluster-install-sno` | Ctrl-C during the bootstrap wait | entry `cluster-install-sno` reads not `done` after the interruption and `done` after the same apply |
| Interrupted installation wait | `cluster-install-sno` | Ctrl-C during the installation wait | entry `cluster-install-sno` reads not `done` after the interruption and `done` after the same apply |
| Forced stop | `cluster-install-sno` | `kill -9` the apply process during the installation wait | entry `cluster-install-sno` reads `unknown`, then `done` after the next apply resolves it by observation |
| NMState phases (B1125), with `addons.nmstate=true` | `addon-nmstate-sno` | Ctrl-C during object creation, the approval wait and the readiness wait | entry `addon-nmstate-sno` reads not `done` after the interruption and `done` after the same apply, with already-created objects `unchanged` |
| MetalLB phases (B1125), with `addons.metallb=true` | `addon-metallb-sno` | Ctrl-C during the approval wait and between the resource and the pools | entry `addon-metallb-sno` reads not `done` after the interruption and `done` after the same apply, with already-created objects `unchanged` |
| Add-on retirement over interrupted readiness (B1125) | `addon-nmstate-sno` or `addon-metallb-sno` | Ctrl-C during the readiness wait, stop the guest, then start a fresh destroy | the selected `addon-nmstate-sno` or `addon-metallb-sno` apply entry is incomplete before destroy, and the completed destroy shows that block `done` with outcome `unchanged` |
| Interrupted installation cleanup (B462) | `cluster-media-sno` | Ctrl-C after the media block is removed and before destroy completes | entry `cluster-media-sno` reads `done` within the interrupted destroy, and its log records `kept-unproved` before removal |

Contract deviations open at this build: none.

## Facts

Count these names in the [Journey row](../../docs/acceptance.md#journey-row)
when the [Step 5 checks](#5-verify) establish them.

| Fact | Implied by | Item |
| --- | --- | --- |
| `nmstate-not-found-only` | A missing NMState instance succeeds with `--ignore-not-found`, and a missing kind fails with the same flag. | B1125 |
| `nmstate-installplan-owner` | The InstallPlan's owner reference identifies its Subscription. | B1125 |
| `nmstate-field-manager` | The Subscription's managed fields name the field manager used by Bootwright. | B1125 |
| `nmstate-transient-resolution-failure` | A Subscription's `ResolutionFailed=True` condition appears and clears during the approval drill while its catalog stays `READY`. | B1125 |
| `nmstate-webhook-name` | The installed webhook Deployment is named `nmstate-webhook`. | B1125 |
| `metallb-installplan-csv` | The InstallPlan lists the MetalLB CSV as its only CSV. | B1125 |
| `metallb-csv-modes` | The installed CSV supports only `AllNamespaces` and carries the disconnected feature annotation. | B1125 |
| `metallb-webhook-admission` | The operation log shows the pool and advertisement admitted once each after MetalLB became available, and events show no webhook refusal. | B1125 |
| `metallb-assigned-ipv4` | The pool reports `status.assignedIPv4` after the load-balancer Service receives an address. | B1125 |
| `metallb-announcing-node` | `ServiceL2Status` identifies the announcing node. | B1125 |
| `metallb-machine-network-service` | The Service receives an address from the machine-network pool and responds to the controller over the bridge. | B1125 |

## Inputs

| `--set` | Default | Effect | Needs |
| --- | --- | --- | --- |
| `security.fips=true` | `false` | FIPS cluster; the fleet and cluster keys become ECDSA P-256 | a FIPS-mode controller (`cat /proc/sys/crypto/fips_enabled` prints `1`); otherwise `./bin/bootwright apply --dry-run --context "$CONTEXT"` and `./bin/bootwright apply --dry-run --context "$CONTEXT" --stage controller` refuse `controller.unsupported` |
| `security.tpm2=true` | `false` | TPM2-bound LUKS on the node's installation disk | nothing; the profile already carries `tpm: {}` |
| `addons.nmstate=true` | `false` | binding `lab-sno-nmstate`: Kubernetes NMState operator and instance | `addons.subscriptions.nmstate.channel` and `.startingCSV` |
| `addons.metallb=true` | `false` | binding `lab-sno-metallb`: MetalLB operator, instance and layer 2 pool `services` | `addons.subscriptions.metallb.channel` and `.startingCSV` |

An enabled add-on with an empty channel or CSV fails the render with
`required`: they are operator choices with no default. `addons.metallbPool`
(default `198.51.100.200-198.51.100.207`) serves `LoadBalancer` Services only;
a single node has no virtual IPs and MetalLB never serves the API or ingress.
[values.yaml](values.yaml) holds the rest: addresses, upstreams, the release
(`openshift.version`) and the guest size.

## 1. Prepare

- Complete [host preparation](../README.md#prepare-the-host). Prepare a pull
  secret at `~/openshift-pull-secret` with mode `0600` and an `oc` matching
  `openshift.version`, installed independently of Bootwright. Require
  `oc version --client` to succeed. No RHEL media is needed: the agent ISO
  is built from the release.
- Capacity, which the apply gate and `./bin/bootwright apply --dry-run --context "$CONTEXT" --stage clusters` count
  ([capacity admission](../../specs/substrates.md#capacity-admission)): the
  guest plus the provider's `capacityReserve` (1 CPU, 2 GiB, 10 GiB) need 9
  host CPUs not reserved by other libvirt domains, 18 GiB of `MemAvailable` in
  `/proc/meminfo` (swap never counts) and 130 GiB free on the filesystem
  backing `/var/lib/libvirt/images`, beside about 4 GiB for the image's three
  copies ([lab-sno profile](../../specs/openshift-coverage.md#acceptance-profiles)).
  Check with `nproc`, `grep MemAvailable /proc/meminfo` and
  `df -h /var/lib/libvirt/images`.
- Record the build commit and require `Source clean` in `bootwright version`.
  B61 needs the build containing X111–X115, B755 needs X138, and B757 needs
  X134, with their required integration gates passed before live acceptance.
- B706 requires `nmstatectl` to be absent before the controller stage. Review
  the removal transaction and confirm that it removes only `nmstate`; cancel
  if it proposes removing any other package. The controller stage below must
  install this execution dependency itself.

  ```sh
  if command -v nmstatectl >/dev/null; then
      sudo dnf remove --setopt=assumeyes=False --setopt=defaultyes=False \
          --setopt=clean_requirements_on_remove=False nmstate
  fi
  if command -v nmstatectl >/dev/null; then
      printf '%s\n' 'B706 requires nmstatectl to be absent before the controller stage.' >&2
      exit 1
  fi
  ```

Add-on channels and CSVs come from a cluster of the same release, so run the
default selection first (the B61 run), read the choices in step 5, and finish
that run through cleanup. Use those values when starting a new complete add-on run.

## 2. Render and initialize

Choose the feature flags here. Leave both add-ons off for B61. For an enabled
add-on, copy its channel and CSV recorded by a completed default run of the same release.
Test at most one add-on per complete acceptance run: the final cleanup test
must interrupt that add-on's readiness. This runbook restriction gives each
add-on its own evidence; Bootwright supports enabling both. Keep boolean
values `true` or `false`:

```sh
FIPS_ENABLED="false"
PULL_SECRET_FILE="$HOME/openshift-pull-secret"
TPM2_ENABLED="false"
NMSTATE_ENABLED="false"
METALLB_ENABLED="false"
NMSTATE_CHANNEL=""
NMSTATE_CSV=""
METALLB_CHANNEL=""
METALLB_CSV=""
```

Render the selected flags once:

```sh
(
    set -e
    if [ "$NMSTATE_ENABLED:$METALLB_ENABLED" = true:true ]; then
        printf '%s\n' 'Select one add-on per complete acceptance run.' >&2
        exit 1
    fi
    if [ "$NMSTATE_ENABLED" = "true" ]; then
        : "${NMSTATE_CHANNEL:?Set NMSTATE_CHANNEL from the same-release package manifest}" \
          "${NMSTATE_CSV:?Set NMSTATE_CSV to currentCSV for the selected channel}"
    fi &&
    if [ "$METALLB_ENABLED" = "true" ]; then
        : "${METALLB_CHANNEL:?Set METALLB_CHANNEL from the same-release package manifest}" \
          "${METALLB_CSV:?Set METALLB_CSV to currentCSV for the selected channel}"
    fi &&
    e2e/render.sh lab-sno \
      --set "security.fips=$FIPS_ENABLED" --set "security.tpm2=$TPM2_ENABLED" \
      --set "addons.nmstate=$NMSTATE_ENABLED" --set "addons.metallb=$METALLB_ENABLED" \
      --set "addons.subscriptions.nmstate.channel=$NMSTATE_CHANNEL" \
      --set "addons.subscriptions.nmstate.startingCSV=$NMSTATE_CSV" \
      --set "addons.subscriptions.metallb.channel=$METALLB_CHANNEL" \
      --set "addons.subscriptions.metallb.startingCSV=$METALLB_CSV"
)
```

Continue after rendering with context import and the staged apply:

```sh
CONTEXT="lab-sno"
INPUT_DIR="$HOME/bootwright-e2e/lab-sno"
umask 077
RUN_DIR=$(mktemp -d)
printf 'Run records: %s\n' "$RUN_DIR"
CONTROLLER_ADDRESS="$(ip -4 route get 192.0.2.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
./bin/bootwright validate --input-dir "$INPUT_DIR"
./bin/bootwright context init --name "$CONTEXT" --input-dir "$INPUT_DIR"
./bin/bootwright secret set --context "$CONTEXT" --name openshift-pull-secret --value-file "${PULL_SECRET_FILE:?Set PULL_SECRET_FILE to the private pull-secret JSON file}" --yes
./bin/bootwright secret generate --context "$CONTEXT"
./bin/bootwright secret check --context "$CONTEXT"
./bin/bootwright apply --dry-run --context "$CONTEXT"
```

## 3. Prepare the controller and services

```sh
./bin/bootwright apply --context "$CONTEXT" --stage controller --yes
```

Complete [Prepare listener firewall](../README.md#prepare-listener-firewall)
in this shell, then require controller preflight to report `ready`:

```sh
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage controller
command -v nmstatectl                      # B706: now installed by the controller stage
./bin/bootwright apply --context "$CONTEXT" --stage infrastructure-services --yes
```

The services answer on `$CONTROLLER_ADDRESS`:

```sh
curl -sk "https://$CONTROLLER_ADDRESS:8443/" -o /dev/null -w '%{http_code}\n'   # 404 on an empty root
dig @"$CONTROLLER_ADDRESS" +short api.sno.e2e.example.test test.apps.sno.e2e.example.test   # both 198.51.100.31
chronyd -Q -t 10 "server $CONTROLLER_ADDRESS iburst port 123"
```

Create this run's resolver drop-in and let preflight prove resolution (B705).
The initial check must succeed so an existing file is never overwritten:

```sh
(
    set -e
    test ! -e /etc/systemd/resolved.conf.d/bootwright-e2e.conf
    test ! -L /etc/systemd/resolved.conf.d/bootwright-e2e.conf
    sudo install -d -m 0755 /etc/systemd/resolved.conf.d
    printf '[Resolve]\nDNS=%s\nDomains=~e2e.example.test\n' "$CONTROLLER_ADDRESS" | sudo tee /etc/systemd/resolved.conf.d/bootwright-e2e.conf
    sudo systemctl restart systemd-resolved
)
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage clusters
```

Every `resolution.*` and `capacity.*` check must be `passed`.

## 4. Install and perform the interruption drills

Read this sequence before starting the apply. These are deliberate acceptance
tests during this installation:

| Phase | Action | Required result on the next apply |
| --- | --- | --- |
| Image build | Ctrl-C | The image rebuilds |
| Bootstrap wait | Ctrl-C | Installation continues |
| Installation wait | Ctrl-C | Installation continues |
| Installation wait | Force-stop the apply process using the guarded commands below | Status shows `unknown`; apply resolves the outcome by observation |
| NMState object creation, approval wait, readiness wait, when enabled | Ctrl-C at each phase | Already-created objects report `unchanged` |
| MetalLB approval wait and the interval between the MetalLB resource and pools, when enabled | Ctrl-C at each phase | Already-created objects report `unchanged` |

With NMState enabled, also run [Observe NMState approval](#observe-nmstate-approval)
in the second terminal during the approval wait. Read that block before
launching apply so the required condition observations are captured in time.

Start the installation in the original terminal and perform the table's
Ctrl-C drills and the selected observations as their phases arrive:

```sh
./bin/bootwright apply --dry-run --context "$CONTEXT"
./bin/bootwright apply --context "$CONTEXT" --yes
```

After each deliberate interruption, wait for that process to exit, then use
these commands in the original terminal:

```sh
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright apply --context "$CONTEXT" --yes
```

For the forced stop, use a second terminal in this checkout while the
installation wait is running. Identify and verify this run's apply process:

```bash
ps -eo pid,args
read -r -p "PID of this run's apply process: " BOOTWRIGHT_PID
case "$BOOTWRIGHT_PID" in
    ''|0*|1|*[!0-9]*) printf '%s\n' 'Refusing an invalid process PID' >&2; exit 1 ;;
esac
ps -p "$BOOTWRIGHT_PID" -o pid,args
```

Confirm the displayed command belongs to this run, then send the signal:

```sh
kill -9 "${BOOTWRIGHT_PID:?Identify the current apply process first}"
```

In the original terminal, observe `unknown`, then continue apply. Perform the
remaining selected add-on drills and the approval observation while it runs:

```sh
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright apply --context "$CONTEXT" --yes
```

### Observe NMState approval

With NMState enabled, while the approval wait is running, observe its
Subscription from a second terminal. Use a private kubeconfig and remove that
export after recording whether `ResolutionFailed=True` appeared and cleared:

```sh
umask 077
WATCH_KUBECONFIG=$(mktemp)
./bin/bootwright cluster kubeconfig --context lab-sno --name sno > "$WATCH_KUBECONFIG"
KUBECONFIG="$WATCH_KUBECONFIG" oc get subscription -n openshift-nmstate -w -o yaml
```

Before the condition changes, start a second watch using the same private
export. Set `NMSTATE_CATALOG` and `NMSTATE_CATALOG_NAMESPACE` from the
Subscription's `spec.source` and `spec.sourceNamespace`. Watch
`status.connectionState.lastObservedState` while the approval condition
changes.

```sh
KUBECONFIG="$WATCH_KUBECONFIG" oc get catalogsource "$NMSTATE_CATALOG" -n "$NMSTATE_CATALOG_NAMESPACE" -w -o yaml
```

Press Ctrl-C in each watch to end it, then remove the private export:

```sh
rm -- "$WATCH_KUBECONFIG"
```

Every selected phase must be observed. A missed phase leaves acceptance
incomplete; finish cleanup and use a new complete run to test it.

Allow over an hour: image build, boot, bootstrap wait, installation wait,
release. Record each phase's duration as the progress lines print it (`./bin/bootwright status --detail full --context "$CONTEXT"` repeats them) and the release installed. The apply names a
private operation-log directory before effects start; keep it as evidence.

## 5. Verify

These editable namespace values come from the rendered add-on bindings:

```sh
NMSTATE_NAMESPACE="openshift-nmstate"
METALLB_NAMESPACE="metallb-system"
```

1. State and access:

   ```sh
   ./bin/bootwright status --context "$CONTEXT"
   ./bin/bootwright machine list --context "$CONTEXT" --power-status
   ./bin/bootwright cluster list --context "$CONTEXT"
   ./bin/bootwright cluster info --context "$CONTEXT" --name sno
   ./bin/bootwright diff --context "$CONTEXT" --observe
   ./bin/bootwright apply --context "$CONTEXT" --yes      # settles: boots nothing, contacts no cluster
   umask 077
   KUBECONFIG="$RUN_DIR/kubeconfig"
   export KUBECONFIG
   ./bin/bootwright cluster kubeconfig --context "$CONTEXT" --name sno > "$KUBECONFIG"
   oc version; oc get nodes; oc get clusterversion; oc get co
   ```

   `oc` is the independent client. B61 wants one Ready node, the release equal
   to `openshift.version` and a clean `./bin/bootwright diff --observe --context "$CONTEXT"`.

2. First-run facts, recorded for B61 and B462: the `openshift-client-linux`
   archive Bootwright fetched carried the release stamp (the controller stage
   did not refuse); the installer's cached base image directory, from `sudo find
   / -xdev -path '*agent/image_cache*' 2>/dev/null`; the keep task, proved by
   the B462 drill below. B706 is proved by the image building on a controller
   where `command -v nmstatectl` printed nothing before the controller stage,
   after the Prepare owner step.
   Before destroying the default run, read the add-on choices:

   ```sh
   oc get packagemanifest kubernetes-nmstate-operator -n openshift-marketplace -o jsonpath='{range .status.channels[*]}{.name}{"\t"}{.currentCSV}{"\n"}{end}'
   oc get packagemanifest metallb-operator -n openshift-marketplace -o jsonpath='{range .status.channels[*]}{.name}{"\t"}{.currentCSV}{"\n"}{end}'
   ```

3. Toggle checks:

   | Toggle | Check |
   | --- | --- |
   | fips | `oc debug node/master-0 -- chroot /host cat /proc/sys/crypto/fips_enabled` prints `1` |
   | tpm2 | `oc debug node/master-0 -- chroot /host lsblk -f` shows a `crypto_LUKS` root |
   | nmstate | `oc get csv,installplan,subscription -n openshift-nmstate`: the CSV equals `startingCSV`, one InstallPlan approved; `oc get nmstate`; `oc get deploy -n openshift-nmstate` (the webhook Deployment's name); `oc get nns` |
   | metallb | `oc get csv,installplan -n metallb-system`; `oc get metallb,ipaddresspool,l2advertisement -n metallb-system`; the pool `services` holds eight addresses |

   For B755 and B757 also record `./bin/bootwright diff --observe --context "$CONTEXT"` reporting no drift, the
   build commit, the release minor, the channel and `startingCSV`, and the
   phase durations. The checks below re-verify the facts each section lists;
   they are this runbook's reading of those facts, unverified on a cluster
   until the first run records them.

   With `NMSTATE_ENABLED=true`, check B755 in `openshift-nmstate`:

   - `--ignore-not-found` classifies only NotFound:
     `oc get nmstate no-such-instance --ignore-not-found; echo $?` prints no
     object and `0`, while `oc get no-such-kind x --ignore-not-found; echo $?`
     fails with a nonzero status (a missing kind is not NotFound).
   - Read the Subscription's name, UID and selected InstallPlan name:
     `oc get subscription -n "$NMSTATE_NAMESPACE" -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.metadata.uid}{"\t"}{.status.installPlanRef.name}{"\n"}{end}'`.
     Set `NMSTATE_INSTALL_PLAN` to that InstallPlan name. Require its owner
     reference to have kind `Subscription` and the same name and UID:
     `oc get installplan "$NMSTATE_INSTALL_PLAN" -n "$NMSTATE_NAMESPACE" -o jsonpath='{.metadata.ownerReferences}'`.
   - Creation with an explicit field manager records the manager:
     `oc get subscription -n "$NMSTATE_NAMESPACE" -o yaml --show-managed-fields` shows
     Bootwright's manager in `metadata.managedFields`.
   - Keep the Subscription and selected CatalogSource observations from
     step 4. Count the transient failure only when the catalog stays
     `READY` throughout the condition window and `ResolutionFailed=True` appears and clears during approval.
   - The webhook Deployment's name: `oc get deploy -n "$NMSTATE_NAMESPACE"` lists
     `nmstate-webhook`, the name the readiness check uses.

   With `METALLB_ENABLED=true`, check B757 in `metallb-system`:

   - The InstallPlan lists only the MetalLB CSV:
     `oc get installplan -n "$METALLB_NAMESPACE" -o jsonpath='{.items[*].spec.clusterServiceVersionNames}'`.
   - The installed CSV supports all namespaces only and declares
     disconnected support:
     `oc get csv -n "$METALLB_NAMESPACE" -o jsonpath='{.items[*].spec.installModes}'` shows
     `AllNamespaces` alone supported, and
     `oc get csv -n "$METALLB_NAMESPACE" -o jsonpath='{.items[*].metadata.annotations}'`
     shows the disconnected feature annotation; record its exact key and
     value.
   - The webhook refuses no pool or advertisement create once `MetalLB`
     reports `Available`: the apply creates the pool and advertisement after
     that readiness without a refusal (its progress and operation log show
     each object created once), and `oc get events -n "$METALLB_NAMESPACE"` shows no webhook
     denial.
   - `oc get ipaddresspool services -n "$METALLB_NAMESPACE" -o yaml` shows
     `status.assignedIPv4` after the Service test in this section's item 4.
   - `oc get servicel2status -n "$METALLB_NAMESPACE"` names the announcing node.

4. With `METALLB_ENABLED=true`, test the MetalLB Service (B757) in a namespace
   Bootwright does not own:

   ```sh
   oc create namespace lb-canary
   oc -n lb-canary create deployment web --image=registry.access.redhat.com/ubi9/httpd-24 --port=8080
   oc -n lb-canary expose deployment web --type=LoadBalancer --port=80 --target-port=8080
   oc -n lb-canary get svc web -w          # EXTERNAL-IP is inside 198.51.100.200-207
   curl -sI "http://$(oc -n lb-canary get svc web -o jsonpath='{.status.loadBalancer.ingress[0].ip}')"
   ```

   The controller reaches the address over the bridge. Remove the namespace
   afterwards: `oc delete namespace lb-canary`.

## 6. Destroy the verified installation

First verify the expected refusal while the guest runs:

```sh
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
```

Require the refusal to name `sno-01`. Stop it and complete removal:

```sh
./bin/bootwright machine stop --context "$CONTEXT" --name sno-01 --yes
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
./bin/bootwright status --context "$CONTEXT"
```

Require the guest, disks, media, installer work area, managed services and
network to be removed. This also proves that domain ownership metadata
survived the emulator's boot selection and insert. Keep the context, secrets
and run records for the final acceptance test below.

## 7. Prove cleanup of an interrupted installation

This is a planned second installation using the same input and secrets.
Read the interruption point before starting:

- With both add-ons off, perform B462: in the second terminal watch the
  installer's kubeconfig until the cluster reports `Available=True`. Before
  apply records completion, use step 4's guarded PID lookup to force-stop it.
- With NMState enabled, press Ctrl-C during NMState's readiness wait.
- With only MetalLB enabled, press Ctrl-C during MetalLB's readiness wait.

The add-on tests must prove retirement after the guest stops and its API
becomes unreachable. Restore services and require passing preflight, then
start the apply in the original terminal:

```sh
./bin/bootwright apply --context "$CONTEXT" --stage controller --yes
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage controller
./bin/bootwright apply --context "$CONTEXT" --stage infrastructure-services --yes
./bin/bootwright apply --dry-run --context "$CONTEXT" --stage clusters
./bin/bootwright apply --context "$CONTEXT" --yes
```

For B462, while that apply runs, repeat this observation in the second terminal:

```sh
sudo KUBECONFIG=/var/lib/bootwright-hosted/lab-sno/clusters/sno/auth/kubeconfig oc get clusterversion
```

Perform the interruption selected above and wait for apply to exit. For
B1125, save the status before starting removal:

```sh
./bin/bootwright status --context "$CONTEXT" --output json
```

Require `lifecycle.verb` to be `apply` and the readiness block you interrupted
(`addon-nmstate-sno` or `addon-metallb-sno`) to have a `state` other than
`done`. For B1125, export the second installation's kubeconfig to a private
file and require this read to succeed while the guest is still running:

```sh
umask 077
RETIREMENT_KUBECONFIG="$RUN_DIR/retirement-kubeconfig"
./bin/bootwright cluster kubeconfig --context "$CONTEXT" --name sno > "$RETIREMENT_KUBECONFIG"
KUBECONFIG="$RETIREMENT_KUBECONFIG" oc --request-timeout=10s get --raw /readyz
```

In the original terminal, stop the guest:

```sh
./bin/bootwright machine stop --context "$CONTEXT" --name sno-01 --yes
```

For B1125, repeat the same read. Require a connection-level failure such as
connection refused or a network timeout. A TLS or authentication error leaves
the drill incomplete.

```sh
KUBECONFIG="$RETIREMENT_KUBECONFIG" oc --request-timeout=10s get --raw /readyz
```

Start a fresh destroy:

```sh
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
```

### Add-on retirement (B1125)

Let destroy finish. Read `./bin/bootwright status --context "$CONTEXT" --output json`
again. Require `lifecycle.verb` to be `destroy`, `lifecycle.state` to be
`done`, and the same target block to read `state: done` and
`outcome: unchanged`. Record both status read-backs and API observations
in the [Journey row](../../docs/acceptance.md#journey-row). A missed
readiness interruption leaves the drill incomplete. Keep kubeconfig contents
out of the Journey row.

### Interrupted installation cleanup (B462)

Press Ctrl-C after the media block is removed. Read the interrupted
install and its removal from the controller before resuming destroy.

```sh
./bin/bootwright status --context "$CONTEXT" --history
./bin/bootwright logs --context "$CONTEXT" --step cluster-media-sno
./bin/bootwright cluster kubeconfig --context "$CONTEXT" --name sno > /dev/null
sudo test ! -e /var/lib/bootwright-hosted/lab-sno/clusters/sno
```

In history, find the original `cluster-install-sno` attempt and its recorded
outcome. An `unknown` outcome or a `running` attempt left by the force-stop
shows the install did not record completion. Any resolution destroy makes
appears separately. In the destroy log, require one `kept-unproved` event for
`cluster-install-sno/kubeconfig` before the media step removes the work area.
Require the export to succeed with one `access.unproved` warning on stderr.
The log and export prove custody held the entry before the successful
work-area absence check. Record the operation IDs and these read-backs in the
[B462 acceptance row](../../docs/acceptance.md#journey-row) without storing the
kubeconfig or its contents.

Finish removal after collecting those observations.

```sh
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
```

A missed timing leaves the drill incomplete.

In all selections, inspect removal before deleting the context:

```sh
./bin/bootwright status --context "$CONTEXT"
./bin/bootwright context delete --name "$CONTEXT" --purge --yes
```

## 8. Clean up the host

Complete [Restore listener firewall](../README.md#restore-listener-firewall)
with this run's `RUN_DIR`. Then remove the resolver drop-in created in step 3:

```sh
sudo rm -- /etc/systemd/resolved.conf.d/bootwright-e2e.conf
sudo systemctl restart systemd-resolved
```

If `nmstate` was present in `$HOST_CHECKS/before`, require it to remain
installed after the run; restore it only if missing:

```sh
if grep -Fxq nmstate "$HOST_CHECKS/before" && ! rpm -q nmstate; then
    sudo dnf install nmstate
fi
```

Complete [Remove diagnostic tools](../README.md#remove-diagnostic-tools).
Only after both cleanup procedures succeed, remove this run's private files:

```sh
rm -rf -- "${RUN_DIR:?Keep RUN_DIR until cleanup succeeds}" "${INPUT_DIR:?Keep INPUT_DIR until destroy completes}"
unset KUBECONFIG
```

## 9. Record the result

Record the build commit, selected inputs, installed release, phase durations,
verification results, deliberate drill outcomes and completed cleanup in the
[acceptance ledger](../../docs/acceptance.md). A run is successful only when
all steps for its selected features pass from preparation through cleanup.
