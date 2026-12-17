# lab-sno journey

A single-node OpenShift cluster, `sno`, on one libvirt guest, `sno-01`, with
managed DNS, time and artifact services on the controller. The node answers
the API, the internal API and `*.apps` itself. The journey installs the
cluster with the agent installer, proves it from a client, interrupts the
install, installs the NMState and MetalLB add-ons, retires one, destroys the
cluster and leaves the host clean. Read [lab journeys](../journey.md) first: it
holds the conventions, the capacity table, the host preparation, the evidence
step and the cleanup that this page uses.

The case needs 9 host CPUs, 18 GiB of available memory and 130 GiB of free
disk, and about 4 GiB more for the installer media. Allow more than an hour
for the install.

## What the journey proves

| Switch | Proof |
| --- | --- |
| default | An installed cluster with one Ready node, the release that `openshift.version` names, and a clean observed diff ([OPENSHIFT-27](../../specs/base/openshift.md)). |
| `security.fips` | A FIPS cluster built from a FIPS-mode controller ([OPENSHIFT-11](../../specs/base/openshift.md)). |
| `security.tpm2` | A LUKS root on the node's installation disk bound to the TPM2. |
| `addons.nmstate` | The NMState operator and instance delivered by the `nmstate` add-on. |
| `addons.metallb` | The MetalLB operator, instance and layer 2 pool delivered by the `metallb` add-on, and a `LoadBalancer` Service that answers. |

Test at most one add-on per journey. The retirement drill removes it. Enable
both only when you will not need separate evidence for each.

## 1. Prepare

Prepare the host as [lab journeys](../journey.md#prepare-the-host) says. This
case needs no RHEL media: the agent image is built from the release. It needs
the pull secret as an owner-only file, `$HOME/lab-secrets/openshift-pull-secret`.
Bootwright acquires `oc` and the installer itself for the pinned release.

With `security.fips=true` the controller must be in FIPS mode; check it:

```sh
cat /proc/sys/crypto/fips_enabled
```

It prints `1`. Otherwise `apply --dry-run` refuses the cluster.

An add-on needs an OLM channel and an exact CSV, which no default can supply.
Run the default selection first, read the choices in step 6 and finish that
journey through cleanup. Start the add-on journey with those values.

## 2. Render, validate and start the context

```sh
labs/render.sh lab-sno --out-dir "$HOME/lab-renders/lab-sno"
bootwright validate --from-dir "$HOME/lab-renders/lab-sno" --effective
bootwright context init --name lab-sno --from-dir "$HOME/lab-renders/lab-sno"
bootwright context use --name lab-sno
bootwright secret set --name openshift-pull-secret --from-file "$HOME/lab-secrets/openshift-pull-secret"
bootwright secret generate
bootwright secret list
```

For an add-on journey, render with its switch and the two values that step 6
read, here for NMState:

```sh
labs/render.sh lab-sno --out-dir "$HOME/lab-renders/lab-sno" --set addons.nmstate=true --set "addons.subscriptions.nmstate.channel=$NMSTATE_CHANNEL" --set "addons.subscriptions.nmstate.startingCSV=$NMSTATE_CSV"
labs/render.sh lab-sno --out-dir "$HOME/lab-renders/lab-sno" --set addons.metallb=true --set "addons.subscriptions.metallb.channel=$METALLB_CHANNEL" --set "addons.subscriptions.metallb.startingCSV=$METALLB_CSV"
```

An enabled add-on with an empty channel or CSV fails the render. Check that the
catalog holds both packages:

```sh
bootwright catalog addon list
bootwright catalog addon show --name nmstate
bootwright catalog addon show --name metallb
```

## 3. Prepare the controller for this context

```sh
bootwright controller prepare --dry-run
bootwright controller prepare
bootwright controller check
bootwright preflight --observe
bootwright apply --dry-run
```

The preview names the services, the provider and network, the guest, the
cluster and, with an add-on, its binding. The cluster install is a
`data-loss` effect on the node's disk. The plan must not report
`providers.capacity-exceeded`.

Start the managed services first, so that the controller can read the cluster
names:

```sh
bootwright apply --kind DNSServer --name lab-dns
bootwright apply --kind NTPServer --name lab-ntp
bootwright apply --kind ArtifactServer --name lab-artifacts
```

They answer on `host.address`, here `$HOST_ADDRESS`:

```sh
curl -sk "https://$HOST_ADDRESS:8443/" -o /dev/null -w '%{http_code}\n'
dig @"$HOST_ADDRESS" +short api.sno.lab.example.test test.apps.sno.lab.example.test
chronyd -Q -t 10 "server $HOST_ADDRESS iburst port 123"
```

The artifact server answers with any HTTP status, and both names return the
guest address. The install refuses to boot a node before `api`, `api-int` and a
name under `*.apps` resolve to the declared address
(`openshift.dns-not-ready`, [OPENSHIFT-22](../../specs/base/openshift.md)). That
check resolves through the controller's own resolver. If it blocks, let the
resolver send the lab domain to the managed DNS for this run only:

```sh
sudo install -d -m 0755 /etc/systemd/resolved.conf.d
printf '[Resolve]\nDNS=%s\nDomains=~lab.example.test\n' "$HOST_ADDRESS" | sudo tee /etc/systemd/resolved.conf.d/bootwright-lab.conf
sudo systemctl restart systemd-resolved
bootwright apply --kind OpenShiftCluster --name sno --dry-run
```

Test first that `/etc/systemd/resolved.conf.d/bootwright-lab.conf` does not
exist, so that you never replace a file of the host. Step 9 removes it.

## 4. Install and interrupt

Read the table before you start. Each row is a deliberate interruption of this
one install, and each needs its own wait phase:

| Phase of the install | Action | Result of the next `apply` |
| --- | --- | --- |
| Building the agent image | Ctrl-C | The image is built again; no node has booted it. |
| Waiting for the bootstrap | Ctrl-C | The install continues. |
| Waiting for the install | Ctrl-C | The install continues. |
| Waiting for the install | `kill -9` of the `apply` process | The step reads `unknown`; `apply` observes it first and continues. |

```sh
bootwright apply
```

The progress lines name each phase as it starts; press Ctrl-C once in the
named phase. After each interruption, wait for the process to exit with code
130 and read the state:

```sh
bootwright status
bootwright apply
```

For the forced stop, use a second terminal. Identify this run's process and
check it before the signal:

```sh
ps -eo pid,args
ps -p "$APPLY_PID" -o pid,args
kill -9 "$APPLY_PID"
```

Then, in the first terminal, `status` must show the install `unknown`, and the
same `apply` resolves it by observation: a cluster that answers with its
recorded identity is waited for again, with no second boot
([OPENSHIFT-30](../../specs/base/openshift.md)). No node that runs is booted
again, and the installer's work folder survives
([OPENSHIFT-21](../../specs/base/openshift.md)).

Each phase must have been observed. A missed phase leaves its drill untested;
test it in a new journey. Record the duration of every phase from the progress
lines, and the operation id.

## 5. Verify from a client

```sh
bootwright status
bootwright get --kind OpenShiftCluster --name sno --detailed
bootwright machine check --name sno-01
bootwright diff --observe --exit-code
bootwright apply
```

Require the cluster `done`, the access facts `api`, `apiInternal`, `console`,
`node` and `login`, `diff` exit 0, and the last `apply` unchanged: it writes
nothing and contacts no node. The vendor client `oc` runs through Bootwright
with its identity:

```sh
bootwright cluster oc --name sno -- version
bootwright cluster oc --name sno -- get nodes
bootwright cluster oc --name sno -- get clusterversion
bootwright cluster oc --name sno -- get clusteroperators
```

Require one Ready node `master-0`, the release equal to `openshift.version`
and every cluster operator Available. Read the administrator password only
into a private file, and keep it there:

```sh
install -d -m 0700 "$HOME/lab-secrets/lab-sno"
bootwright secret reveal --of OpenShiftCluster/sno --part kubeadmin-password --output-file "$HOME/lab-secrets/lab-sno/kubeadmin-password"
```

### Switches

| Switch | Check |
| --- | --- |
| `security.fips` | `bootwright cluster oc --name sno -- debug node/master-0 -- chroot /host cat /proc/sys/crypto/fips_enabled` prints `1`. |
| `security.tpm2` | `bootwright cluster oc --name sno -- debug node/master-0 -- chroot /host lsblk -f` shows a `crypto_LUKS` root. |

## 6. Add-on choices and the add-ons

Read the channel and CSV that a cluster of this release offers. Run this on the
default journey, and use the values in the next one:

```sh
bootwright cluster oc --name sno -- get packagemanifest kubernetes-nmstate-operator -n openshift-marketplace -o jsonpath='{range .status.channels[*]}{.name}{"\t"}{.currentCSV}{"\n"}{end}'
bootwright cluster oc --name sno -- get packagemanifest metallb-operator -n openshift-marketplace -o jsonpath='{range .status.channels[*]}{.name}{"\t"}{.currentCSV}{"\n"}{end}'
```

In an add-on journey, the apply of step 4 delivers the binding after the
cluster. Interrupt it with Ctrl-C at each phase that the progress lines name:
the creation of the operator objects, the approval of the first install plan,
and the readiness wait; for MetalLB also between the instance and the pool.
After each interruption run `status` and the same `apply`. The step reads not
`done` after the interruption and `done` after the repeat, and the objects that
exist report `unchanged`.

Bootwright approves the first install plan only, and only when it installs the
CSV that you set. While the approval waits, a second terminal can watch it:

```sh
bootwright cluster oc --name sno -- get subscription -n openshift-nmstate -w -o yaml
bootwright cluster oc --name sno -- get installplan -n openshift-nmstate
```

### NMState

```sh
bootwright get --kind AddonBinding --name nmstate
bootwright cluster oc --name sno -- get csv,installplan,subscription -n openshift-nmstate
bootwright cluster oc --name sno -- get nmstate
bootwright cluster oc --name sno -- get deploy -n openshift-nmstate
bootwright cluster oc --name sno -- get nns
```

Require the CSV equal to `startingCSV`, one approved install plan, the
`NMState` instance Available and the Deployment `nmstate-webhook`.

### MetalLB

```sh
bootwright get --kind AddonBinding --name metallb
bootwright cluster oc --name sno -- get csv,installplan -n metallb-system
bootwright cluster oc --name sno -- get metallb,ipaddresspool,l2advertisement -n metallb-system
```

Require the pool `services` with eight addresses. Test a `LoadBalancer`
Service in a namespace that Bootwright does not own, then reach it from the
controller over the bridge:

```sh
bootwright cluster oc --name sno -- create namespace lb-canary
bootwright cluster oc --name sno -- -n lb-canary create deployment web --image=registry.access.redhat.com/ubi9/httpd-24 --port=8080
bootwright cluster oc --name sno -- -n lb-canary expose deployment web --type=LoadBalancer --port=80 --target-port=8080
bootwright cluster oc --name sno -- -n lb-canary get svc web -o jsonpath='{.status.loadBalancer.ingress[0].ip}'
```

Require an address inside `addons.metallbPool`, then:

```sh
curl -sI "http://$LB_ADDRESS"
bootwright cluster oc --name sno -- get servicel2status -n metallb-system
bootwright cluster oc --name sno -- delete namespace lb-canary
```

Require an HTTP status line, and the node `master-0` named as the announcer.

## 7. Drill: retire the add-on

Retire the add-on that this journey installed. The disposition is explicit.
`remove` withdraws what the run created and exclusively owns:

```sh
bootwright destroy --kind AddonBinding --name nmstate --disposition remove --dry-run
```

The removal needs the review file of
[DESTROY-50](../../specs/lifecycle/destroy.md), which a root administrator
writes after checking the named resources. Without it, the command blocks with
`destroy.review-required` and names the path. Write the file, repeat the
dry run and then the command:

```sh
bootwright destroy --kind AddonBinding --name nmstate --disposition remove
bootwright cluster oc --name sno -- get namespace openshift-nmstate
bootwright get --kind OpenShiftCluster --name sno
```

For MetalLB, use `--name metallb` and the namespace `metallb-system`. Require
the namespace gone and the cluster untouched. The operators' CRDs may stay:
OLM leaves them ([nmstate](../../addons/nmstate/README.md)).

## 8. Drill: destroy an interrupted install

A cluster whose install never recorded completion has no workload to review
([OPENSHIFT-45](../../specs/base/openshift.md)). This is a second install with
the same input and Secrets, so first remove the verified one as step 9 says,
then start again and interrupt the install:

```sh
bootwright apply
```

Press Ctrl-C while the install waits. `status` shows it `unknown`. Review and
start the removal:

```sh
bootwright destroy --all --dry-run
bootwright destroy --all
```

Expect the guest powered off, its media ejected, the published image and the
installer's work folder deleted and the cluster recorded removed, with no
review file. If the removal blocks with `safety.unknown-state`, the message
names the proof that it needs: repeat `apply` until it ends, or give the stop
proof it names. Require no domain, disk or image of the context left.

## 9. Destroy, clean up and record

Remove the verified installation. A whole cluster with a recorded identity
needs the cluster review file of [DESTROY-48](../../specs/lifecycle/destroy.md);
without it the command blocks with `destroy.review-required` and names the
path. The removal names what the cluster's workloads lose.

```sh
bootwright destroy --all --dry-run
bootwright destroy --all
bootwright status
bootwright get --kind Machine
```

Require the guest, its disks and media, the installer work area, the managed
services and the network removed:

```sh
virsh --connect qemu:///system list --all
virsh --connect qemu:///system net-list --all
```

Remove what the journey added to the host: the resolver file of step 3 and the
private files.

```sh
sudo rm -- /etc/systemd/resolved.conf.d/bootwright-lab.conf
sudo systemctl restart systemd-resolved
rm -rf -- "$HOME/lab-secrets/lab-sno"
```

Then preserve the evidence, delete the context and prove the host clean as
[lab journeys](../journey.md#preserve-the-evidence) says:

```sh
bootwright context delete --name lab-sno
bootwright controller uninstall --dry-run
```

Record the result as [lab journeys](../journey.md#record-the-result) says.

## Not covered

| Old journey | Why it is not here |
| --- | --- |
| Retire an add-on over a stopped guest whose API is unreachable | The current rule needs a verified inventory ([DESTROY-21](../../specs/lifecycle/destroy.md)). Whether an unreachable API ends in `done` or in a refusal is not stated, so the drill has no expected result. Step 7 retires with the API up. |
| `kept-unproved` custody event of the installer's kubeconfig | The event and the `history` command are not in the current build. Step 8 proves the cleanup by what the destroy removes. |
| Removal of `nmstatectl` before the controller stage | The controller stage is gone. `controller prepare` installs the execution dependency itself. |
| Facts about the Subscription's field manager, owner references and the transient `ResolutionFailed` condition | The package owns the approval. They are checked in [the add-on README](../../addons/nmstate/README.md#not-verified), not by this journey. |
| `security.tpm2` as a separate acceptance | The switch renders and plans. Its journey is the TPM2 read of step 5. |

## Needs a live run

Every step above. No step has passed on a live host. The steps most likely to
need a correction are the add-on interruptions of step 6, the review files of
steps 7 and 9, and the interrupted-install destroy of step 8.
