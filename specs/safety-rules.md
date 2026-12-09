# Safety rules

This page catalogs the rules that keep an apply or destroy from acting on the
wrong target, acting twice or reading a lost answer as absence. Each rule
stays owned by the section it links; a row here states what it protects
against, what must hold before the effect, what proves it, the stop it raises
when the proof fails, the way out of that stop and the test that holds it.
A stop's typed exits and recovery are the [stop catalog](cli/stops.md)'s; a
standing whose only exit is deleting the context is a row of
[accepted terminals](state-reconciliation.md#accepted-terminals).

## Rule catalog

| Rule | Risk | Precondition | Proof | Stop | Exit | Held by |
| --- | --- | --- | --- | --- | --- | --- |
| SR1 [one mutator](state-reconciliation.md#mutation-safety) | two commands change one context at once | the context's exclusive lease | the kernel lock the lease holds | `context.busy` | wait for the other command, then repeat | `TestMutatingSeesAnExclusiveLeaseAndNotASharedOne`, `TestSecondLifecycleMutatorRefusesWhileOneHoldsTheStore`, `TestALifecycleReadRunsBesideAHeldLeaseAndRefusesBusyOnlyOnTheRootLock` |
| SR2 [frozen plan and input](state-reconciliation.md#frozen-requests-and-contract-guards) | a continuation runs effects its operation did not freeze | the input revision and plan the operation froze | the recorded plan digest and input revision address | `engine.input-moved`, `engine.plan-moved` | restore the frozen input, or repeat to plan from the context | `TestAContinuationUnderAnotherRevisionRefusesWithItsMessage` |
| SR3 [authorization](state-reconciliation.md#plan-and-execution) | a destructive step runs that no operator approved | every token the plan's steps consume by [the data-loss criterion](state-reconciliation.md#the-data-loss-criterion), bound to their digest when unattended | the authorization digest of the frozen steps | `authorize.missing`, `authorize.stale` | review the plan, then repeat with the tokens it prints | `TestAnUnattendedAuthorizationIsBoundToTheStepsItAuthorizes` |
| SR4 [unknown is not absence](state-reconciliation.md#mutation-safety) | a failed probe reads as gone, and a removal skips or a create duplicates | a positive answer for every read | a decoded, owned observation | `apply.unresolved`, `destroy.unresolved` | repeat, which observes before anything else starts | `TestAnObservationThatCouldNotRunIsRecordedAndStatusNamesIt`, `TestAnUnreachableTargetRendersUnknownNeverAbsent` |
| SR5 [the cautious outcome join](state-reconciliation.md#attempt-outcomes) | an attempt whose effect is unproved is retried without observing | every stop of the attempt names its certainty | the join of the returned outcome and each stop's certainty | the attempt records `unknown` | repeat, which observes it first | `TestALostStopGroupReplyRecordsTheAttemptUnknown` |
| SR6 [power before a new apply or destroy](state-reconciliation.md#power-before-a-new-apply-or-destroy) | a Machine an earlier operation left running is acted on twice | each owned Machine's power read under its bound credential, and every open [power intent](state-reconciliation.md#power-session) | the power reading of every owned Machine and of every Machine an open intent names | `lifecycle.start-power` | stop the named Machines or restore access to their power, then repeat | `TestStartPowerRefusesAnOwnerWhoseBindingCannotSupplyTheCredentials`, `TestPowerIntentsRecordFailsClosed` |
| SR7 [quiescence before removal](state-reconciliation.md#quiescence-before-removal) | a removal runs under a consumer still using its target | every quiescence check of the removal plan | each probe settled before the first effect | `destroy.in-use` | stop what the message names as in use, then repeat the destroy | `TestTheQuiescenceGateReportsOneCheckAheadOfEveryEffect` |
| SR8 [abandonment](state-reconciliation.md#abandoned-removal) | a step left in place keeps state another step needs gone | an operator confirmation and a Machine every remaining step can leave | the frozen relaxation and the retirement need of each step | `authorize.relaxation-unattended`, `destroy.abandon-unsafe` | confirm on a terminal, or repeat without that abandonment | `TestAnAbandonmentRefusesAnUnattendedDestroyAndAMachineItCannotLeave` |
| SR9 [erase identity](state-reconciliation.md#opt-in-physical-logical-overwrite) | an erase writes a disk of another machine | the original system UUID, MAC set and each target's serial, size and WWN | identity read before media insertion and again in the RAM worker | `erase.target-mismatch` | correct the target the message names, then repeat the destroy | `TestPhysicalEraseBindsOriginalUUIDAndRemovalLineageBeforeAcknowledgement` |
| SR10 [erase targets](state-reconciliation.md#opt-in-physical-logical-overwrite) | an erase picks a disk nothing declared | the root and data disks the Machine declares for erase, each one whole disk | exact root agreement and distinct whole targets | `erase.target-mismatch` | correct the declaration or the disk, then repeat | `TestPhysicalEraseRequiresExactRootAndDistinctWholeTargets` |
| SR11 [unbooted installations](state-reconciliation.md#unbooted-installations) | an installation that never booted is erased for nothing | its attempts' stops, raised before any installer image | the frozen `no-action` recorded answer | `erase.install-unbooted` | repeat the destroy, which replaces the frozen erase | `TestAFrozenEraseOverAnUnbootedInstallRefusesWithTheReplacementExit`, `TestPhysicalEraseRetainsAnInstallationThatNeverStarted` |
| SR12 [erase receipt](state-reconciliation.md#erase-methods-and-coverage) | a removal records disks erased that were not | a complete receipt for every target's method and regions | the receipt's written and verified coverage | `erase.receipt-incomplete` | repeat the destroy, which reads the receipt again | `TestPhysicalEraseReceiptRequiresAllReadbackAndOriginalIdentity` |
| SR13 [disk discovery ownership](managed-os.md#automatic-root-disk-discovery) | discovery boots over a disk an install or erase owns | no prior install or erase ownership of the Machine | the Machine's apply and removal records | `discovery.machine-installed` | retain the existing installation or remove it through its recorded lifecycle first | `TestDiscoveryRefusesEveryPriorInstallOrEraseOwnership` |
| SR14 [fresh physical install](managed-os.md#physical-installation) | an installation overwrites what another store left on a powered-off Machine whose marker cannot be read | the `data-loss` authorization of the installation step | the data-loss requirement derived from its root `disk-overwrite` effect, bound to the frozen step by the authorization digest | `authorize.missing`, `authorize.stale` | review the plan and authorize, or correct the Machine declaration | `TestPhysicalVariantRequestRetainsApplyDataLossAuthorization`, `TestACapabilitySettingDataLossByHandIsADefect` |
| SR15 [bounded owned clear](ceph.md#devices-and-destructive-ownership) | an interrupted OSD creation is cleared over a disk it did not prepare | the volume is this operation's own unfinished creation, so it consumes nothing | the operation's own preparation record for the disk | `ceph.osd-unproved` | inspect the disk the message names, then repeat | `TestAPartialOSDDiskRefusesUnknownAndNamesOnlyTheOwnedClear` |
| SR16 [erase-free zap of a kept host](ceph.md#a-never-used-cluster-on-kept-hosts) | a kept host's disks are zapped under another owner | the host-preparation binding rows, re-proved per call, and the `data-loss` the cluster's kept teardown consumes | the device identity read before each zap | `destroy.stage-keeps-host` | repeat the destroy, or keep the hosts with the cluster | `TestAPhysicalKeptHostIsTornDownWithoutAnErase` |

## Erase proof chain

A declared disk reaches an erased device only through each link below; a
link that does not hold refuses before the next, as its section states.

1. The Machine declares the disk's `onRemoval` with its serial number, exact
   size and an optional WWN
   ([disk actions](api/machines.md#data-disks-and-disk-actions)); the frozen
   erase request carries a device path only together with the WWN it derives
   from, and otherwise names the disk by serial number and size alone.
2. The removal plan freezes each target with its resolved method and names a
   `logical-overwrite` or `metadata-clear` impact for it; the plan consumes
   `data-loss` ([erase contract](state-reconciliation.md#opt-in-physical-logical-overwrite)).
3. An installation proved never to have booted freezes the recorded answer `no-action` instead,
   and no disk is written ([unbooted installations](state-reconciliation.md#unbooted-installations)).
4. The operator authorizes `data-loss` against the plan, or relaxes a
   Machine's erase with `erase=<machine>:retain`
   ([removal-time relaxation](state-reconciliation.md#removal-time-relaxation)).
5. Private custody and a fresh erase-only host key are committed under the
   original apply's identity before boot; custody of another request or
   apply refuses `foreign-custody`.
6. The management controller proves the original system UUID and complete
   MAC set immediately before it inserts the erase media.
7. The RAM worker proves the same identity again, finds each target by its
   serial and size, releases holders over the targets
   ([holder release](state-reconciliation.md#device-mapper-holder-release)) and
   opens every target exclusively before the first write.
8. Each chunk rechecks the deadline and the held disk's sequence, size and
   sysfs identity while the worker writes and reads back its regions.
9. A complete receipt binds the request, the original attempt, the system
   identity and the written and verified coverage of every target, and is
   recorded on the execution host and in the attempt before shutdown is
   acknowledged ([erase methods and coverage](state-reconciliation.md#erase-methods-and-coverage)).
10. Completion proves the Machine powered off, the media ejected and the
    private image withdrawn; cleanup then removes the boot-private material
    and publishes the completion record.

## Dead ends

Every standing whose only exit is deleting the context is a row of the
generated [accepted terminals](state-reconciliation.md#accepted-terminals)
table, held equal to the catalog's stops whose every exit deletes the
context, or, with no exit declared, whose recovery is `abandon-context`.
