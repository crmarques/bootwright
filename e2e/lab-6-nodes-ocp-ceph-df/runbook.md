# lab-6-nodes-ocp-ceph-df

This is the [addons-df](../../specs/add-on-coverage.md#acceptance-profiles)
journey for [B761](../../specs/milestones/m4.md#b761), shaped from the
[compact Data Foundation example](../../examples/add-ons/lab-compact-df/).
One libvirt host runs the compact OpenShift cluster and a three-node RHEL Ceph
cluster with one TLS gateway. Run after compact OpenShift
[B66](../../specs/milestones/m3.md#b66) and the Ceph prerequisites of B761
are accepted. The six guests and provider reserve require 34 logical CPUs,
95 GiB of available RAM and 820 GiB of pool disk, plus room for the media and
package tree. Reserve six emulated BMC ports starting at 8000.

Follow the steps in one Bash session. Retain private evidence of each
interruption. A missed timing leaves the drill incomplete.

## Drills

Read `./bin/bootwright status --context "$CONTEXT" --output json` and record
the operation and the target entry under `lifecycle.blocks`.

| Drill | Target block | Interruption | Read-back |
| --- | --- | --- | --- |
| Principal mint | `ceph-consumer-compact-storage` | Ctrl-C after the planned principals exist and before export finishes | `ceph-consumer-compact-storage` reads incomplete, then `done` on the same apply; no new principal appears and the export details are the same |
| Operator approval | `addon-fdf-compact` | Ctrl-C during the odf-operator InstallPlan wait | `addon-fdf-compact` reads incomplete, then `done` on the same apply with existing objects unchanged |
| StorageCluster readiness | `addon-fdf-compact` | Ctrl-C during the readiness wait | `addon-fdf-compact` reads incomplete, then `done` on the same apply with existing objects unchanged |
| Replaced pinned CSV (B1130) | `addon-fdf-compact` | In a separate fresh context, supply a non-head starting CSV that the operator replaces | the failed `addon-fdf-compact` entry and operation log name both CSVs at the mismatch before the readiness budget expires |
| Retirement during readiness | `addon-fdf-compact` | On a fresh install, Ctrl-C during readiness, stop the masters and destroy with the API unreachable | `addon-fdf-compact` reads incomplete in apply and `done` with outcome `unchanged` in the completed destroy |

Contract deviations open at this build: `ceph-export-v1/diff-observation`, `ceph-export-v1/runner-free-refuses-without-evidence`, `storage-ceph-core-v1/runner-free-refuses-without-evidence`.

## Facts

Use these names in the [Journey row](../../docs/acceptance.md#journey-row)
when the observations are present in the archived run.

| Fact | Implied by | Item |
| --- | --- | --- |
| `fdf-first-installplan-csv` | The first InstallPlan lists only the selected odf-operator CSV. | B761 |
| `fdf-csi-user-id` | RBD and CephFS claims mount or map and their CSI Secrets use the observed `userID` form. | B761 |
| `fdf-client-cephx-key-type` | The declared CephX type matches the issued keys and both claim canaries can read and write. | B761 |
| `fdf-noobaa-gateway-trust` | NooBaa reaches the TLS gateway using the installation trust bundle, and the gateway canary returns matching bytes. | B761 |
| `fdf-gateway-ca-only` | ocs-operator and Rook accept the imported `ceph-rgw-tls-cert` holding the certificate chain alone, and gateway I/O succeeds. | B761 |
| `fdf-storage-monitoring-label` | The observed `openshift-storage` namespace carries the declared cluster-monitoring label. | B761 |
| `fdf-rgw-zone-group-endpoint` | Import and S3 I/O succeed against the observed non-default RGW zone group and preserve its endpoint spelling. | B761 |
| `fdf-no-storage-system` | The StorageCluster and canary requirements succeed on the tested minor without a StorageSystem object. | B761 |
| `fdf-install-pull-secret` | Operand pods pull successfully with only the install-time entitlement. | B761 |
| `fdf-red-hat-catalog` | On the Red Hat variant, the package manifest selects `redhat-operators` and the same namespace and object checks pass. | B761 |

## 1. Prepare and initialize

Complete [host preparation](../README.md#prepare-the-host), including RHEL
9.8 media and approved packages. Provide private OpenShift pull-secret JSON,
the IBM entitlement file for user `cp`, the RGW serving chain with a leaf
valid for `s3.e2e.example.test` followed by any intermediates, its private
key and the public issuer bundle. Supply
`oc` matching the selected OpenShift release and a local S3 client. Accept
the IBM license before starting. Verify the declared Ceph coordinates
against the [three-node rehearsal](../lab-3-nodes-ceph/runbook.md#releases-b626)
and use a Data Foundation CSV that supports the chosen key type. Read the
same-release channel head and verify its catalog source through
`oc get packagemanifest odf-operator -n openshift-marketplace -o yaml`.
The installation joins the IBM login to the install pull secret and sets
`rgw-issuer` as an additional trust bundle under policy `Always`.

Set `PULL_SECRET_FILE`, `IBM_REGISTRY_FILE`, `RGW_CA_FILE`,
`RGW_CERT_FILE`, `RGW_KEY_FILE`, `FDF_CHANNEL` and `FDF_CSV` to those
inputs. Set `FDF_SOURCE` to `redhat-operators` and `FDF_CATALOG_IMAGE` to an
empty string for the Red Hat variant. For IBM, select `ibm` and supply its
catalog image.

```sh
CONTEXT=lab-6-nodes-ocp-ceph-df
INPUT_DIR="$HOME/bootwright-e2e/$CONTEXT"
umask 077
RUN_DIR=$(mktemp -d)
e2e/render.sh lab-6-nodes-ocp-ceph-df --out-dir "$INPUT_DIR" \
    --set "fdf.subscription.channel=$FDF_CHANNEL" \
    --set "fdf.subscription.startingCSV=$FDF_CSV" \
    --set "fdf.subscription.source=$FDF_SOURCE" \
    --set "fdf.catalog.image=$FDF_CATALOG_IMAGE"
./bin/bootwright validate --input-dir "$INPUT_DIR"
./bin/bootwright context init --name "$CONTEXT" --input-dir "$INPUT_DIR"
./bin/bootwright secret generate --context "$CONTEXT"
./bin/bootwright secret set --context "$CONTEXT" --name openshift-pull-secret --value-file "$PULL_SECRET_FILE" --yes
cut -d: -f2- "$IBM_REGISTRY_FILE" > "$RUN_DIR/ibm-password"
./bin/bootwright secret set --context "$CONTEXT" --name ibm-registry --username cp --password-file "$RUN_DIR/ibm-password" --yes
rm -- "$RUN_DIR/ibm-password"
./bin/bootwright secret set --context "$CONTEXT" --name rgw-issuer --certificate-file "$RGW_CA_FILE" --yes
./bin/bootwright secret set --context "$CONTEXT" --name rgw-objects-tls --certificate-file "$RGW_CERT_FILE" --private-key-file "$RGW_KEY_FILE" --yes
./bin/bootwright secret check --context "$CONTEXT"
```

## 2. Prepare the controller and install both clusters

Follow [compact service and resolver setup](../lab-3-nodes-ocp/runbook.md#3-prepare-the-controller-and-services)
with this context, its private `RUN_DIR`, and the rendered controller address
as `CONTROLLER_ADDRESS`. In addition to the compact records, require the Ceph
guest records and `s3.e2e.example.test` to resolve. Require controller and
cluster dry-run preflight to pass. Apply the Machine stage, then start the
cluster stage with its Ceph monitoring, RBD, CephFS, gateway and consumer steps.

```sh
./bin/bootwright apply --context "$CONTEXT" --stage machines --yes
./bin/bootwright apply --context "$CONTEXT" --stage clusters --yes
```

For the principal mint drill, interrupt `ceph-consumer-compact-storage`
after it creates the last planned principal and before the export completes.
Save the incomplete JSON status entry. Through
[Ceph administrator access](../lab-sno-ceph-df/runbook.md#5-verify-the-ceph-side),
record the five export CephX names and the RGW user ID on the guest.
Hash their credential and capability data on the guest and keep the digests
private. Read the export details digest if the journal has published it.
Record the frozen request digest. Repeat the same cluster-stage apply.
Compare the full set of names, IDs and digests and require that no principal
was minted again. Compare the published details digest when available before
the interruption. Otherwise compare the final details against the same
frozen pool, filesystem, endpoint, credentials and capabilities recorded
before continuation. An interruption earlier in the mint, or a missing
before/after comparison, leaves this drill incomplete.

Require three Ready masters and the declared OpenShift release. Require
three up/in Ceph OSDs and active and clean placement groups. Verify the
gateway's TLS chain with the public issuer and record its zone group, zone
and resolved endpoint.

## 3. Install and verify Data Foundation

Export the compact cluster's kubeconfig under `RUN_DIR`:

```sh
export KUBECONFIG="$RUN_DIR/kubeconfig"
./bin/bootwright cluster kubeconfig --context "$CONTEXT" --name compact > "$KUBECONFIG"
```

Run `./bin/bootwright apply --context "$CONTEXT" --yes`. Interrupt during
operator approval, repeat the same apply, then interrupt during the
StorageCluster readiness wait. Save status JSON after each interruption.
Require each continuation to preserve already-created objects and the last
continuation to leave the block `done`. Record phase durations and the
InstallPlans, distinguishing Bootwright's one approval from the product's
later approvals.

```sh
FDF_NAMESPACE=openshift-storage
oc get subscription,csv,installplan,storagecluster,noobaa -n "$FDF_NAMESPACE"
oc get installplan -n "$FDF_NAMESPACE" -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.approved}{"\t"}{.spec.clusterServiceVersionNames}{"\n"}{end}'
oc get storageclass
oc get namespace "$FDF_NAMESPACE" --show-labels
oc get pods -n "$FDF_NAMESPACE"
```

Require the selected CSV to be `Succeeded`, the StorageCluster and NooBaa
to be `Ready`, and the RBD, CephFS, RGW and NooBaa classes to exist. Record
the namespace label, node kernel, StorageSystem object presence and operand
image readiness. Inspect only the CSI `userID` fields and public certificate
fields. Compare the imported public chain with the submitted serving
chain and record whether the chain alone was used. Keep private keys and credential values out of evidence.

Run the [RBD and CephFS PVC checks](../lab-sno-ceph-df/runbook.md#6-verify-openshift-and-data-foundation)
in the isolated `fdf-canary` namespace, with the two classes from this
cluster. Both claims must bind and each pod must write and read a file.
Follow the [Key types](../lab-sno-ceph-df/runbook.md#key-types) checks if a
pod cannot mount or map. For object I/O, create an ObjectBucketClaim on
`ocs-external-storagecluster-ceph-rgw` and another on `openshift-storage.noobaa.io`.
Use each claim's endpoint and credentials in a private shell to put and get
a canary object. For RGW, verify with `RGW_CA_FILE`. For NooBaa, verify with
the Route's trusted issuer. Use a bucket class with a tier on the external
RGW BackingStore as the OBC's bucket class. Read back the bound bucket,
class and tier, and require that the written object lands on that RGW
backing store. Require both claims `Bound` and byte-identical objects after
both reads. Remove the canary namespace before settling.

```sh
./bin/bootwright apply --context "$CONTEXT" --yes
./bin/bootwright diff --context "$CONTEXT" --observe --exit-code
```

The repeated apply makes no changes. Diff must exit 0. Exit 3 means drift
and exit 5 means unreadable. Preserve the result and exit status.

### Replaced pinned CSV

After the primary case and retirement are cleaned up, render a separate
fresh context. Choose a non-head `startingCSV` the catalog
still serves and whose operator can self-upgrade. Repeat through add-on
apply. When the installed CSV differs from the pin, require the recorded
refusal to name the expected and installed CSVs without waiting for the
StorageCluster readiness budget. A refusal before that mismatch or an
upgrade that never appears leaves B1130 unproved. Archive its operation
status and remove the fresh context through the ordinary destroy and
cleanup steps.

## 4. Rehearse retirement and clean up

Stop the guests and complete removal. Retain the installed run's records.
In the same context, repeat setup and installation, interrupt
`addon-fdf-compact` during readiness and read its incomplete apply entry.
Export the new kubeconfig and prove a bounded `oc --request-timeout=10s get
--raw /readyz` succeeds. Stop the masters, repeat the read and require a
connection-level failure. Stop the Ceph guests and start a fresh destroy.

```sh
./bin/bootwright machine stop --context "$CONTEXT" --name compact-01,compact-02,compact-03 --yes
./bin/bootwright machine stop --context "$CONTEXT" --name rhel-01,rhel-02,rhel-03 --yes
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
./bin/bootwright status --context "$CONTEXT" --output json
```

Require destroy `done`, including `addon-fdf-compact` with outcome
`unchanged` and removal of both clusters and the export. Check that the
domains, disks, media, installer work area, managed services and network
are gone. Set `EVIDENCE_CONTEXT="$CONTEXT"` and complete
[Preserve evidence before context purge](../README.md#preserve-evidence-before-context-purge).

```sh
./bin/bootwright context delete --name "$CONTEXT" --purge --yes
```

Follow [compact host cleanup](../lab-3-nodes-ocp/runbook.md#7-clean-up-the-host).
Record the build, release, image and catalog coordinates, phase durations,
drill read-backs and proved fact names in the archive and the applicable
fields of the [Journey row](../../docs/acceptance.md#journey-row).
