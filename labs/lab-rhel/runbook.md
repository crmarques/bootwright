# lab-rhel journey

One RHEL 9.8 guest, `rhel-01`, on a NAT network, beside managed DNS, time,
proxy and artifact servers on the controller. The journey installs the guest,
proves it from a client, interrupts and repeats the work, removes the guest
and leaves the host clean. Read [lab journeys](../journey.md) first: it holds
the conventions, the capacity table, the host preparation, the evidence step
and the cleanup that this page uses.

The case needs 3 host CPUs, 6 GiB of available memory and 50 GiB of free disk.

## What the journey proves

| Switch | Proof |
| --- | --- |
| default | An installed guest that answers its lifecycle login, with the install recorded `done` ([OS-45](../../specs/base/os.md)), and a repeat that writes nothing. |
| `security.fips` | FIPS mode on, and a FIPS-approved lifecycle key ([OS-40](../../specs/base/os.md), OS-41). |
| `security.tpm2` | A LUKS2 root bound to the TPM2 with a working recovery passphrase ([OS-43](../../specs/base/os.md)). |
| `registration.enabled` | A registered consumer that `destroy` unregisters ([OS-50](../../specs/base/os.md), OS-51). |
| `registration.updateWithinRelease` | The release pinned to 9.8 and the packages updated within it ([OS-35](../../specs/base/os.md)). |

Run one selection per journey. Another selection is another journey from the
start.

## 1. Choose the switches and prepare

Set the switches once. `UPDATE_WITHIN_RELEASE=true` needs `REGISTER=true`.

```sh
FIPS=true
TPM2=false
REGISTER=false
UPDATE_WITHIN_RELEASE=false
```

Prepare the host as [lab journeys](../journey.md#prepare-the-host) says. The
guest installs from the DVD, or from the content of the activation key with the
boot media when `REGISTER=true`:

```sh
bootwright catalog artifact add --name rhel-9.8-x86_64-dvd.iso --from-file "$HOME/lab-media/rhel-9.8-x86_64-dvd.iso"
bootwright catalog artifact add --name rhel-9.8-x86_64-boot.iso --from-file "$HOME/lab-media/rhel-9.8-x86_64-boot.iso"
```

With registration, keep two owner-only files, `$HOME/lab-secrets/rhsm-org` and
`$HOME/lab-secrets/rhsm-key`, with the organization id and the activation key,
and a way to read the Red Hat Hybrid Cloud Console, which can show the
guest's consumer. Inventory profiles in the console are separate from the live
consumer: a profile can outlive an unregistration, and neither its presence
nor its absence proves a registration. Record what you see as supplementary
evidence only.

## 2. Render, validate and start the context

```sh
labs/render.sh lab-rhel --out-dir "$HOME/lab-renders/lab-rhel" --set "security.fips=$FIPS" --set "security.tpm2=$TPM2" --set "registration.enabled=$REGISTER" --set "registration.updateWithinRelease=$UPDATE_WITHIN_RELEASE"
bootwright validate --from-dir "$HOME/lab-renders/lab-rhel" --effective
bootwright context init --name lab-rhel --from-dir "$HOME/lab-renders/lab-rhel"
bootwright context use --name lab-rhel
bootwright secret generate
```

`secret generate` creates the lifecycle key, the CA, the artifact server's
certificate and, with `security.tpm2`, the `luks-recovery` passphrase. Never
renew `luks-recovery` while the guest exists. With registration, store the two
values from their files:

```sh
bootwright secret set --name rhsm-org --from-file "$HOME/lab-secrets/rhsm-org"
bootwright secret set --name rhsm-key --from-file "$HOME/lab-secrets/rhsm-key"
bootwright secret list
```

## 3. Drill: a foreign listener holds a service port

Before any apply, hold the proxy port with another process on the host
address, in a second terminal. `HOST_ADDRESS` is the `host.address` of the
render, the address of the `controller` Machine:

```sh
python3 -I -m http.server 3128 --bind "$HOST_ADDRESS"
```

Preview and apply only the proxy:

```sh
bootwright apply --kind Proxy --name lab-proxy --dry-run
bootwright apply --kind Proxy --name lab-proxy
```

Expect the proxy blocked with `safety.foreign` and no change on the Machine
([SERVICES-8](../../specs/base/services.md)). The listener keeps its port.
Stop it with Ctrl-C in the second terminal and repeat the apply. The proxy
then reads `done`.

## 4. Preview, install and interrupt

```sh
bootwright controller prepare --dry-run
bootwright controller prepare
bootwright preflight --observe
bootwright apply --dry-run
```

The preview shows the controller services, the provider and network, and the
guest, with the install as a `data-loss` effect. The plan must not report
`providers.capacity-exceeded`. Start the apply and press Ctrl-C once while the guest installs:

```sh
bootwright apply
```

Expect exit 130, the result per object and the next command. Read the state,
then repeat the same apply:

```sh
bootwright status
bootwright apply
```

The install of `Machine/rhel-01` reads `unknown` or not `done` after the
interruption. The second apply observes it first. When the guest answers with
its recorded identity, the install is recorded `done` without a second
install ([APPLY-S4](../../specs/lifecycle/apply.md)). A missed interruption
leaves this drill untested.

## 5. Verify from a client

The controller is the client. These services answer on `host.address`:

```sh
curl -sk "https://$HOST_ADDRESS:8443/" -o /dev/null -w '%{http_code}\n'
dig @"$HOST_ADDRESS" +short rhel-01.lab.example.test
chronyd -Q -t 10 "server $HOST_ADDRESS iburst port 123"
```

The artifact server answers HTTPS (any status line is an answer), and the
resolver returns the guest address. Then read the guest through Bootwright:

```sh
bootwright get --kind Machine --name rhel-01 --detailed
bootwright machine check --name rhel-01
bootwright machine exec --name rhel-01 -- cat /etc/os-release
bootwright machine exec --name rhel-01 -- chronyc sources
bootwright machine exec --name rhel-01 -- getent hosts controller.lab.example.test
bootwright diff --observe --exit-code
bootwright apply
```

Require `VERSION_ID="9.8"`, a time source, and `diff` with exit 0. The last
`apply` is the replay: it plans nothing and writes nothing.

### FIPS

Run this block when `FIPS=true`:

```sh
bootwright machine exec --name rhel-01 -- fips-mode-setup --check
bootwright machine exec --name rhel-01 -- cat /proc/cmdline
bootwright machine exec --name rhel-01 --sudo -- update-crypto-policies --show
bootwright machine exec --name rhel-01 -- ssh-keygen -lf /etc/ssh/ssh_host_ecdsa_key.pub
bootwright secret reveal --name machine-key --part ssh-publickey
```

Require `FIPS mode is enabled.`, `fips=1` once on the command line, the policy
`FIPS`, an ECDSA host key and `ecdsa-sha2-nistp256` for the lifecycle key.

### TPM2

Run this block when `TPM2=true`:

```sh
bootwright machine exec --name rhel-01 -- lsblk -pf
```

Find the `crypto_LUKS` partition whose child holds `/`, and set `ROOT_PARTITION`
to its full `/dev/...` path. Require a `tpm2` pin on it:

```sh
bootwright machine exec --name rhel-01 --sudo -- clevis luks list -d "$ROOT_PARTITION"
```

### Registration and update within the release

Run these blocks when `REGISTER=true`. Save the consumer UUID privately before
the destroy:

```sh
bootwright machine exec --name rhel-01 --sudo -- subscription-manager status
bootwright machine exec --name rhel-01 --sudo -- subscription-manager identity
```

Require `Overall Status: Registered` (or `Disabled` under Simple Content
Access) and a consumer UUID. With `UPDATE_WITHIN_RELEASE=true` also run:

```sh
bootwright machine exec --name rhel-01 -- cat /etc/dnf/vars/releasever
bootwright machine exec --name rhel-01 --sudo -- subscription-manager release --show
bootwright machine exec --name rhel-01 --sudo -- dnf check-update
```

Require `9.8` in both reads and no package newer than the release. `dnf
check-update` exits 0 when nothing is left to update and 100 when updates are
available. `VERSION_ID` in `/etc/os-release` must still read `9.8`.

## 6. Drill: restart and recovery

```sh
bootwright machine power restart --name rhel-01
bootwright machine check --name rhel-01
bootwright machine exec --name rhel-01 -- uptime
```

Repeat `machine exec` until SSH answers: the restart returns at power-on.
Require a short uptime and the install still `done` in `bootwright get --kind
Machine --name rhel-01`. Repeat the FIPS reads with `FIPS=true`. With
`TPM2=true` the answer itself proves the unattended TPM2 unlock; repeat the
`lsblk` read.

### Recovery passphrase

With `TPM2=true`, test the recovery passphrase and a wrong one. Reveal the
stored passphrase to a private file, copy it to the guest, test it and remove
it. The test opens nothing:

```sh
install -d -m 0700 "$HOME/lab-secrets/lab-rhel"
bootwright secret reveal --name luks-recovery --part token --output-file "$HOME/lab-secrets/lab-rhel/recovery"
bootwright machine cp --name rhel-01 --from "$HOME/lab-secrets/lab-rhel" --to /var/tmp/lab-recovery
bootwright machine exec --name rhel-01 --sudo -- cryptsetup open --test-passphrase -v --key-file /var/tmp/lab-recovery/recovery "$ROOT_PARTITION"
bootwright machine exec --name rhel-01 --sudo -- sh -c 'printf %s Lab-Wrong-Recovery-Passphrase-123! > /var/tmp/lab-recovery/wrong; cryptsetup open --test-passphrase -v --key-file /var/tmp/lab-recovery/wrong "$1"' lab "$ROOT_PARTITION"
bootwright machine exec --name rhel-01 --sudo -- rm -rf -- /var/tmp/lab-recovery
rm -rf -- "$HOME/lab-secrets/lab-rhel"
```

Require `Key slot <n> unlocked.` and exit 0 for the first test, then `No key
available with this passphrase.` and exit 2 for the second. The long wrong
value keeps FIPS length checks from refusing it before the unlock check.

## 7. Drill: copy a file to the guest

`machine cp` copies from the controller to the guest. Make a small source tree,
copy it, repeat without and then with `--overwrite`:

```sh
mkdir -p "$HOME/lab-secrets/lab-copy-source"
printf 'lab copy\n' > "$HOME/lab-secrets/lab-copy-source/text"
bootwright machine cp --name rhel-01 --from "$HOME/lab-secrets/lab-copy-source" --to /var/tmp/lab-copy
bootwright machine exec --name rhel-01 -- cat /var/tmp/lab-copy/text
bootwright machine cp --name rhel-01 --from "$HOME/lab-secrets/lab-copy-source" --to /var/tmp/lab-copy
bootwright machine cp --name rhel-01 --from "$HOME/lab-secrets/lab-copy-source" --to /var/tmp/lab-copy --overwrite
bootwright machine exec --name rhel-01 -- rm -rf -- /var/tmp/lab-copy
rm -rf -- "$HOME/lab-secrets/lab-copy-source"
```

Require the file contents on the guest, then a refusal of the second copy
before any write ([ACCESS-15](../../specs/trust/access.md)), then success with
`--overwrite`.

## 8. Drill: the guest does not answer at destroy

Run this drill with `REGISTER=true`. It shows that `destroy` does not remove a
registered guest it cannot reach ([OS-54](../../specs/base/os.md)). Save the
consumer UUID of step 5 first. Stop the guest's SSH daemon, then review and
start the removal:

```sh
bootwright machine exec --name rhel-01 --sudo -- systemctl stop sshd
bootwright destroy --all --dry-run
bootwright destroy --all
```

Expect `os.registration-unreachable` naming the consumer UUID, the guest left
in place and its claim held. Restart the guest through its provider, which
needs no SSH, wait for SSH, and run the same destroy again:

```sh
bootwright machine power restart --name rhel-01 --hard
bootwright machine exec --name rhel-01 -- uptime
bootwright destroy --all
```

The second destroy unregisters the consumer, then removes the guest. If the
guest can never answer, remove the consumer with the subscription service's own
tools using the saved UUID, then `forget` the Machine as
[lab journeys](../journey.md#when-destroy-cannot-finish) says.

## 9. Destroy, clean up and record

Without the previous drill, remove the lab now. With it, the removal is
already done and only the checks remain.

```sh
bootwright destroy --all --dry-run
bootwright destroy --all
bootwright status
bootwright get --kind Machine
```

With registration, `destroy` unregisters the recorded consumer before it stops
the guest. Require the install step of `rhel-01` `done` in the removal and the
saved consumer UUID gone from the subscription service. Do not use an Inventory
profile as proof. Require no domain, disk or network of the context on the host:

```sh
virsh --connect qemu:///system list --all
virsh --connect qemu:///system net-list --all
```

Then preserve the evidence, delete the context and prove the host clean as
[lab journeys](../journey.md#preserve-the-evidence) says:

```sh
bootwright context delete --name lab-rhel
bootwright controller uninstall --dry-run
```

Record the result as [lab journeys](../journey.md#record-the-result) says.

## Not covered

| Old journey | Why it is not here |
| --- | --- |
| Manual unregistration with `destroy --unregistered` | The flag is gone. Step 8 tests the refusal and the `forget` way out. |
| Foreign DNS and time listeners | The proxy drill in step 3 covers the rule. A foreign UDP listener needs a different holder than `http.server`. |
| The update record `/etc/bootwright/update.json` and its DNF history comment | The current specs name no such file. Step 5 reads the release pin and the pending updates instead. |
| Controller-stage readiness (`apply --stage controller`) | No command has `--stage` ([commands](../../specs/cli/commands.md#not-in-the-tree)). `controller check`, `controller prepare` and `preflight` replace it. |
| RHEL-controller package-tree facts (errata, one-byte range, include file) | They concerned a hosted DVD package tree. The guest now installs from the media or from the activation key (`installer.packageSource`). |

## Needs a live run

Every step above. No step has passed on a live host. The steps most likely to
need a correction are the TPM2 unlock tests of step 6 (the part name of
`luks-recovery`) and the unreachable-guest drill of step 8.
