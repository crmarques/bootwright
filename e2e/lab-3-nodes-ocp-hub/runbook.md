# lab-3-nodes-ocp-hub

This is the [addons-hub](../../specs/add-on-coverage.md#acceptance-profiles)
journey for [B766](../../specs/milestones/m4.md#b766), shaped from the
[compact hub example](../../examples/add-ons/lab-compact-hub/). It uses
three schedulable masters of 8 vCPU, 24 GiB and 120 GiB each. Wait for the
compact [B66](../../specs/milestones/m3.md#b66) acceptance. With the provider
reserve, the host needs 28 logical CPUs, 80 GiB of available RAM and 400 GiB
of pool disk. Reserve three emulated BMC ports starting at 8000.

Use one Bash session for the steps. Keep a private archive of observations.
A missed interruption leaves its drill incomplete.

## Drills

Read `./bin/bootwright status --context "$CONTEXT" --output json` and record
the operation and the target entry under `lifecycle.blocks`.

| Drill | Target block | Interruption | Read-back |
| --- | --- | --- | --- |
| Engine approval | `addon-acm-compact` | Ctrl-C during the MCE dependent InstallPlan wait | `addon-acm-compact` reads incomplete; the same apply continues with existing objects unchanged |
| Hub readiness | `addon-acm-compact` | Ctrl-C during the MultiClusterHub readiness wait | `addon-acm-compact` reads incomplete, then `done` on the same apply with existing objects unchanged |
| Argo CD readiness | `addon-gitops-compact` | Ctrl-C during the default Argo CD readiness wait | `addon-gitops-compact` reads incomplete, then `done` on the same apply with existing objects unchanged |
| Hub retirement | `addon-acm-compact` | On a fresh installation, Ctrl-C during hub readiness, stop the masters and destroy with the API unreachable | `addon-acm-compact` reads incomplete in apply and `done` with outcome `unchanged` in the completed destroy |

Contract deviations open at this build: none.

## Facts

Count a fact in the [Journey row](../../docs/acceptance.md#journey-row)
when its observable is in the run archive.

| Fact | Implied by | Item |
| --- | --- | --- |
| `hub-mce-annotation` | The engine Subscription is Manual and uses the channel and starting CSV declared in the hub annotation. | B766 |
| `hub-mce-source-channel` | The hub operator's source request names an engine channel, recorded beside the declared one. | B766 |
| `hub-mce-installplan-owner` | The engine InstallPlan owner kind, name and UID match its Subscription. | B766 |
| `hub-declared-spec` | The Running MultiClusterHub's authored spec fields equal the declaration. | B766 |
| `hub-webhook-window` | The first hub create meets the webhook window and its classified refusal is retained before a later success. | B766 |
| `hub-default-storage-class` | The hub reaches Running with no default StorageClass and the resulting PVCs or their absence are recorded. | B766 |
| `gitops-acm-order` | JSON status shows the ACM block done before the GitOps block starts, then both blocks done. | B766 |
| `gitops-csv-modes-and-defaults` | The selected GitOps CSV shows its supported install modes and operator environment defaults. | B766 |
| `gitops-controller-service-account` | Argo CD's application controller uses the recorded ServiceAccount and its observed built-in permissions. | B766 |
| `gitops-default-instance-status` | Argo CD's default instance reports `status.server` Running and `status.phase` Available. | B766 |
| `gitops-bootstrap-sync` | The bootstrap Application's authored spec fields still match after its first successful sync and both canary objects exist. | B766 |
| `gitops-credential-withheld` | The two placed credential markers are absent from captured Bootwright output, records and operation logs. | B766 |

## 1. Prepare and initialize

Complete [host preparation](../README.md#prepare-the-host). Supply a private
HTTPS Git repository with a canary namespace and a ConfigMap beneath the
rendered bootstrap path, and a read-only repository credential. The default
path is `clusters/compact`, revision `main` and destination namespace
`bootstrap-demo`. Embed a different non-secret marker in each part of the disposable
repository credential. Keep only those substrings in a private marker file,
one per line. Keep actual repository and credential values private. Use the same-release package catalog to choose the exact channel
and head CSV for `advanced-cluster-management`, `multicluster-engine` and
`openshift-gitops-operator`. Prepare an independent matching `oc` client.

Set `PULL_SECRET_FILE`, `BOOTSTRAP_REPO_URL`, `BOOTSTRAP_USER`,
`BOOTSTRAP_PASSWORD_FILE`, `ACM_CHANNEL`, `ACM_CSV`, `MCE_CHANNEL`,
`MCE_CSV`, `GITOPS_CHANNEL` and `GITOPS_CSV` to the chosen values.

```sh
CONTEXT=lab-3-nodes-ocp-hub
INPUT_DIR="$HOME/bootwright-e2e/$CONTEXT"
umask 077
RUN_DIR=$(mktemp -d)
e2e/render.sh lab-3-nodes-ocp-hub --out-dir "$INPUT_DIR" \
    --set "acm.subscription.channel=$ACM_CHANNEL" \
    --set "acm.subscription.startingCSV=$ACM_CSV" \
    --set "acm.mce.channel=$MCE_CHANNEL" --set "acm.mce.startingCSV=$MCE_CSV" \
    --set "gitops.subscription.channel=$GITOPS_CHANNEL" \
    --set "gitops.subscription.startingCSV=$GITOPS_CSV" \
    --set "gitops.bootstrap.repoURL=$BOOTSTRAP_REPO_URL"
./bin/bootwright validate --input-dir "$INPUT_DIR"
./bin/bootwright context init --name "$CONTEXT" --input-dir "$INPUT_DIR"
./bin/bootwright secret set --context "$CONTEXT" --name openshift-pull-secret --value-file "$PULL_SECRET_FILE" --yes
./bin/bootwright secret set --context "$CONTEXT" --name bootstrap-repository --username "$BOOTSTRAP_USER" --password-file "$BOOTSTRAP_PASSWORD_FILE" --yes
./bin/bootwright secret generate --context "$CONTEXT"
./bin/bootwright secret check --context "$CONTEXT"
```

## 2. Install the cluster and prepare the bootstrap role

Follow [compact service and resolver setup](../lab-3-nodes-ocp/runbook.md#3-prepare-the-controller-and-services)
with this context, its private `RUN_DIR`, and the rendered controller address
as `CONTROLLER_ADDRESS`. Apply through the cluster stage and export its
kubeconfig to `RUN_DIR`. Require three Ready masters and the declared release.
Record whether there is a default StorageClass before either add-on starts.

```sh
./bin/bootwright apply --context "$CONTEXT" --stage clusters --yes
export KUBECONFIG="$RUN_DIR/kubeconfig"
./bin/bootwright cluster kubeconfig --context "$CONTEXT" --name compact > "$KUBECONFIG"
oc get nodes
oc get clusterversion
oc get storageclass
```

Create the operator-authored dedicated ClusterRole named by
`gitops.bootstrap.clusterRole`. For the default canary content, scope its
rules to the namespace and ConfigMap resources, with create and the
read verbs needed by Argo CD. The repo canaries must be new objects. Keep
the policy outside the repo Argo CD syncs.

```sh
oc create -f - <<'ROLE'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: bootwright-e2e-bootstrap
rules:
  - apiGroups: [""]
    resources: ["namespaces", "configmaps"]
    verbs: ["get", "list", "watch", "create"]
ROLE
```

## 3. Apply and perform the drills

Start the apply and preserve its output in the private run directory:

```sh
./bin/bootwright apply --context "$CONTEXT" --yes > "$RUN_DIR/apply-1.log" 2>&1
```

Watch progress from the second terminal and perform the first three drill
interruptions in order. Save status after each and continue with the same
apply, using a new output filename each time. In the second terminal, poll status JSON from before the
hub is ready until GitOps starts. Save a read-back with `addon-acm-compact`
`done` and `addon-gitops-compact` pending, and one with GitOps running or
done after ACM completed. Compare the same operation throughout. Retain the
first hub-create diagnostic if the webhook window is observed. During the
Argo CD readiness interruption, before `bootwright-gitops-bootstrap` exists,
inspect the application-controller pod's ServiceAccount. Record its native
bindings and use `oc auth can-i --list --as` with that identity and the
relevant namespace to read its permissions. If the bootstrap binding already
exists, retain the native binding inventory separately from the test grant
and credit the fact only when that inventory establishes the permissions.

```sh
./bin/bootwright status --context "$CONTEXT" --output json
oc get multiclusterhub multiclusterhub -n open-cluster-management -o yaml
oc get subscription multicluster-engine -n multicluster-engine -o yaml
oc get subscription,csv,installplan -n open-cluster-management
oc get subscription,csv,installplan -n multicluster-engine
oc get subscription,csv,installplan -n openshift-gitops-operator
oc get argocd openshift-gitops -n openshift-gitops -o jsonpath='{.status.server}{"\t"}{.status.phase}{"\n"}'
oc get application bootwright-bootstrap -n openshift-gitops
oc get clusterrolebinding bootwright-gitops-bootstrap
oc get secret bootwright-bootstrap-repository -n openshift-gitops -o name
oc get pvc -A
oc get clusteroperator
```

Require the pinned CSVs, exactly one approved InstallPlan for each package,
the hub Running and Argo CD Available. Check the MCE annotation against its
Subscription and match the selected InstallPlan's owner kind, name and UID.
Compare the hub and Application's authored spec fields after readiness and
sync. Record the engine source channel, PVC use, CSV install modes and
environment defaults, any `olm.maxOpenShiftVersion`, and the OLM
ClusterOperator's reported name and `Upgradeable` condition. For the hub storage
observation, follow the [ACM installation record](../../.agents/knowledge/acm-hub-install.md).
Check the Application reports `Synced` and check the canary namespace and
ConfigMap independently. Check the placed Secret by name and metadata only.

Capture the Bootwright invocation output, private operation records and
operation logs for the context. Confirm the evidence sets are present and
readable. Search each with fixed-string, quiet matching using only the two
non-secret markers from the marker file. Require no match. A scan error or
a missing evidence file leaves the fact incomplete. Keep secret values out
of the search and archive.

```sh
./bin/bootwright apply --context "$CONTEXT" --yes
./bin/bootwright diff --context "$CONTEXT" --observe --exit-code
```

Require the repeated apply to make no changes and diff to exit 0. Exit 3
means drift and exit 5 means unreadable.

## 4. Retire and clean up

Follow [compact destroy](../lab-3-nodes-ocp/runbook.md#6-destroy) through the
first destroy and status read-back, keeping the context and records. Repeat
the setup and cluster install in it, restore the bootstrap role, then
interrupt ACM readiness. Save status before destroy. Export the second
installation's kubeconfig and require `oc --request-timeout=10s get --raw
/readyz` to succeed. Stop the three masters, repeat that read and require a
connection-level failure. Run fresh destroy.

```sh
./bin/bootwright machine stop --context "$CONTEXT" --name compact-01,compact-02,compact-03 --yes
./bin/bootwright destroy --context "$CONTEXT" --authorize data-loss
./bin/bootwright status --context "$CONTEXT" --output json
```

Require destroy `done`, including `addon-acm-compact` with outcome
`unchanged`. Check that domains, disks, media, installer work area, services
and network are gone. Set `EVIDENCE_CONTEXT="$CONTEXT"` and complete
[Preserve evidence before context purge](../README.md#preserve-evidence-before-context-purge).

```sh
./bin/bootwright context delete --name "$CONTEXT" --purge --yes
```

Follow [compact host cleanup](../lab-3-nodes-ocp/runbook.md#7-clean-up-the-host).
Record the build, OpenShift release, all three pins, phase durations,
drill read-backs and the proved facts in the private archive and their
applicable [Journey row](../../docs/acceptance.md#journey-row) fields.
