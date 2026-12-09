package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const storeFilesystems = "the filesystems that hold /var/lib/bootwright and /var/log/bootwright"

var (
	engineRecordsFull = diagnostics.Stop{Code: "engine.records-full", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultStorage, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block stopped because a filesystem holding the context's records or logs had no room",
		Remedy:  "free space, or raise the quota, on " + storeFilesystems + ", then repeat the operation",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRecordsReadOnly = diagnostics.Stop{Code: "engine.records-read-only", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultStorage, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block stopped because a filesystem holding the context's records or logs is read-only",
		Remedy:  "make " + storeFilesystems + " writable, then repeat the operation",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRecordsDenied = diagnostics.Stop{Code: "engine.records-denied", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultStorage, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block stopped because a record or log of the context could not be accessed",
		Remedy:  "run the command as the invoking user through its elevation, and check the ownership of " + storeFilesystems + ", then repeat the operation",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRecordsDevice = diagnostics.Stop{Code: "engine.records-device", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultStorage, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block stopped because a record or log write met a device error",
		Remedy:  "inspect " + storeFilesystems + " (the kernel log names the device), then repeat the operation",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineEscaped = diagnostics.Stop{Code: "engine.escaped", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a block stopped on a failure that escaped a typed boundary; its own words are never shown, since they may name a private path",
		Remedy:  "repeat the operation; report the failure if it stops the same way",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineStartUnrecorded = diagnostics.Stop{Code: "engine.start-unrecorded", Level: diagnostics.LevelAttempt, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an attempt could not record its start, so it performed no effect", Remedy: "repeat the operation",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitDefect}}}
	engineDependencyUnsettled = diagnostics.Stop{Code: "engine.dependency-unsettled", Level: diagnostics.LevelAttempt, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an attempt's start was refused because its block is not pending or failed, or a frozen dependency is not done, so it performed no effect",
		Remedy:  "repeat the operation; report it if it stops the same way",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitDefect}}}
	applyUnresolved = diagnostics.Stop{Code: "apply.unresolved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseUnclassified, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the apply ended with an effect whose outcome is unproved", Remedy: "repeat the apply, which observes that effect before anything else starts",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyUnresolved = diagnostics.Stop{Code: "destroy.unresolved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseUnclassified, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the destroy ended with an effect whose outcome is unproved", Remedy: "repeat the destroy, which observes that effect before anything else starts",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	applyIncomplete = diagnostics.Stop{Code: "apply.incomplete", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseUnclassified, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the apply ended with blocks not done; the diagnostics before it say why", Remedy: "continue the apply once each cause is fixed",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyIncomplete = diagnostics.Stop{Code: "destroy.incomplete", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseUnclassified, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the destroy ended with blocks not proved gone; the diagnostics before it say why", Remedy: "repeat the destroy once each cause is fixed",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	startPowerRefused = diagnostics.Stop{Code: "lifecycle.start-power", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a new apply or destroy could not prove every managed machine, or one an open power intent names, off or absent, or a step's power session could not start a machine", Remedy: "stop or start the named machines as the message says, or restore access to their power state, and repeat the command; for a machine that can never answer again, the orphan-acknowledged context deletion",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitRun, Verb: "apply"}}}
	proofWindowExhausted = diagnostics.Stop{Code: "lifecycle.proof-window-exhausted", Level: diagnostics.LevelAttempt, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDeadline, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a step found the proofs it uses expired and unused after this apply had renewed its proof windows twice, so it performed no effect",
		Remedy:  "run bootwright apply --context <context> again; a new apply renews the expired proofs with a fresh budget, and no destroy is needed",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyInUse = diagnostics.Stop{Code: "destroy.in-use", Level: diagnostics.LevelRemoval, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning:  "a removal would take back state that is still in use, that it could not prove idle, or that its capability refuses by design, so it takes back nothing at that boundary",
		Remedy:   "stop what the message names as in use, or restore access to what it could not read, then repeat the destroy; for a target that can never answer again, the orphan-acknowledged context deletion",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyAccessUnproved = diagnostics.Stop{Code: "destroy.access-unproved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning:  "a destroy could not prove first access to a Machine its removal connects to, so it started no removal that needs that access",
		Remedy:   "run the destroy as an operator who administers the named Machine, or abandon a Machine that is gone",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyServingUnready = diagnostics.Stop{Code: "apply.serving-unready", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning:  "a step this apply would start borrows from a done service step that no longer proves it serves, so the apply started no step that borrows it",
		Remedy:   "repair the named service on its Machine by hand so it serves as its apply left it, then repeat the apply",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyConsumerSurvives = diagnostics.Stop{Code: "destroy.consumer-survives", Level: diagnostics.LevelRemoval, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a removal would retire what a consumer that outlives it on a kept managed Machine, or that cannot be read or located, still uses, through a produced input, a host-bound host, or a declared service use",
		Remedy:  survivingConsumerRemedy,
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRecordsContradict = diagnostics.Stop{Code: "engine.records-contradict", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "an incomplete operation holds records that contradict what it started", Remedy: "read the records with bootwright status --context <context>; a fresh destroy naming one --authorize relaxation or --unregistered acknowledgement that the unfinished steps of an incomplete destroy admit and its plan does not hold replaces it, and otherwise the only exit is to delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}}}
	engineOtherVerbIncomplete = diagnostics.Stop{Code: "engine.other-verb-incomplete", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "an incomplete operation of the other verb must be continued before another operation", Remedy: "continue or replace the incomplete operation the message names",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "continuation"}}}
	applyRecordsMissing = diagnostics.Stop{Code: "apply.records-missing", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "a completed apply records no completion for blocks it froze, so nothing proves its input applied", Remedy: "take back its frozen plan with destroy, or delete the context with bootwright context delete --name <context> --purge",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}, {Kind: diagnostics.ExitDestroy}}}
	destroyRecordsMissing = diagnostics.Stop{Code: "destroy.records-missing", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "a completed destroy records no completion for blocks it froze, so nothing proves their effects removed", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}}}
	applyInputChanged = diagnostics.Stop{Code: "apply.input-changed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the desired state changed after the apply completed, and it is no addition to it", Remedy: "take back what the context owns with destroy, then apply the changed input",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}, {Kind: diagnostics.ExitChangeInput}}}
	applyNotAnAddition = diagnostics.Stop{Code: "apply.not-an-addition", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a changed input over a completed apply adds something an additive apply cannot take", Remedy: "take back what the context owns with destroy, then apply the changed input",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}, {Kind: diagnostics.ExitChangeInput}}}
	applyEdgesKeptFrozen = diagnostics.Stop{Code: "apply.edges-kept-frozen", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a warning: this executable orders a started step of the lineage differently, and the step keeps the edges its apply froze", Remedy: "none needed; to take the new order, take the step back with destroy and apply again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	applyPrerequisiteLost = diagnostics.Stop{Code: "apply.prerequisite-lost", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a block an addition needs, held by an earlier apply of its lineage, is gone or no longer done", Remedy: "take back what the lineage owns with destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	applyNothingDeclared = diagnostics.Stop{Code: "apply.nothing-declared", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the selected Environment declares nothing this executable would create", Remedy: "declare a managed infrastructure service",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	applyStageEmpty = diagnostics.Stop{Code: "apply.stage-empty", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the selected stages or the --until instance have nothing to start", Remedy: "repeat the apply with a wider selection",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyControllerUnproved = diagnostics.Stop{Code: "apply.controller-unproved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the selected stages leave out the controller stage while one of its effects is unproved", Remedy: "repeat the apply with the controller stage added, which observes that effect",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyTargetOwnershipMissing = diagnostics.Stop{Code: "apply.target-ownership-missing", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a cluster selection over a frozen plan that records no cluster ownership for one of its blocks", Remedy: "continue the recorded apply by stage, or destroy it and review a fresh apply with --clusters",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyTargetUnknown = diagnostics.Stop{Code: "apply.target-unknown", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a selected target has no block in the plan", Remedy: "inspect the context with status and select a target with planned work",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyStageExcludesRetry = diagnostics.Stop{Code: "apply.stage-excludes-retry", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the block the operation must retry first is outside the selected stages", Remedy: "repeat the apply with a selection that holds that block",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyUntilUnknown = diagnostics.Stop{Code: "apply.until-unknown", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "--until names no add-on instance of the plan", Remedy: "name an add-on instance the plan holds, or repeat without --until",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	planInputUncompilable = diagnostics.Stop{Code: "plan.input-uncompilable", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the context's frozen desired state could not be compiled", Remedy: "repair the input with validate and import it again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planCapabilityMissing = diagnostics.Stop{Code: "plan.capability-missing", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryNone,
		Meaning: "no lifecycle capability of this build plans the selected state", Remedy: "use a build that carries the capability; report it if this build should",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	planCapabilityDefect = diagnostics.Stop{Code: "plan.capability-defect", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a capability planned a block it may not plan", Remedy: "report the message as a defect",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	planInputInvalid = diagnostics.Stop{Code: "plan.input-invalid", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the context's frozen desired state breaks a rule validation states", Remedy: "repair the input with validate and import it again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planHostKeyUnbound = diagnostics.Stop{Code: "plan.host-key-unbound", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "an SSH placement binds no host key, or reaches the controller where its pinned key does not apply", Remedy: "author access.ssh.knownHostsRef on the Machine the message names",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	apiHostKeyShared = diagnostics.Stop{Code: "api.host-key-shared", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "distinct Machines bind the same SSH host public key", Remedy: "use one Machine per host or give each cloned host its own SSH host key",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planEnvironmentInvalid = diagnostics.Stop{Code: "plan.environment-invalid", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the selected state holds no single Environment naming its controller Machine", Remedy: "repair the input with validate",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineUnindexedRecords = diagnostics.Stop{Code: "engine.unindexed-records", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "the context holds operation records or evidence its index names no operation for", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}}}
	engineRequestDefect = diagnostics.Stop{Code: "engine.request-defect", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a capability declared or requested something the engine refuses to compose", Remedy: "report the message as a defect",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	lendUndeclared = diagnostics.Stop{Code: "lend.undeclared", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a capability reads bound material its block does not declare for that read, so the engine lends it nothing", Remedy: "report the message as a defect",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	engineOtherBuild = diagnostics.Stop{Code: "engine.other-build", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRegisteringBuild,
		Meaning: "this executable cannot prove it would continue or remove the operation as the build that registered it", Remedy: "repeat the command with the build that registered the operation",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRegisteringBuild}}}
	engineEdgesMoved = diagnostics.Stop{Code: "engine.edges-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRegisteringBuild,
		Meaning: "this executable orders the operation's steps otherwise than it froze them: a started step waits for a step not done, a step gains, drops or changes an exclusive key, a prerequisite or a throttle, or the fresh dependencies merged with the frozen order make a cycle", Remedy: "continue the operation with the build that registered it",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRegisteringBuild}}}
	destroyInverseMoved = diagnostics.Stop{Code: "destroy.inverse-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRegisteringBuild,
		Meaning: "this executable computes another answer than the removal plan froze for which blocks a step's effect leaves with, what a Machine's removal covers, what a host-bound step needs, a step's power need per Machine or its influence, where a step's effects are and what becomes of each, or whether a step is settled by declaration or its check reads its target, for a step's removal phase, order, replay safety or stop step, or for what the original apply's records answer for the step, so it performed no effect", Remedy: "continue or replace the removal with the build that registered it",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRegisteringBuild}}}
	planPowerConflict = diagnostics.Stop{Code: "plan.power-conflict", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "one step of a plan needs a Machine on and another needs it off in no frozen order, so nothing was registered", Remedy: "report the message as a defect",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	destroyInverseUnstated = diagnostics.Stop{Code: "destroy.inverse-unstated", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a removal step declares an effect outside the closed sets or with no disposition, takes no action of its own while it leaves with the steps that remove its hosts, or takes no action beside an effect it performs or removes, so nothing was registered", Remedy: "report this message as a defect of the build that planned the removal",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	enginePlanMoved = diagnostics.Stop{Code: "engine.plan-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the context changed between the plan and the transition, so nothing was registered", Remedy: "repeat the command to plan from what the context holds now",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineInputMoved = diagnostics.Stop{Code: "engine.input-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the context's input is no longer the revision the operation froze", Remedy: "restore the exact input revision the operation froze",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineBindingLost = diagnostics.Stop{Code: "engine.binding-lost", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "a Secret binding the operation froze is lost, so its material cannot be lent again", Remedy: "delete the context with bootwright context delete --name <context> --purge --allow-orphans, which abandons what it named",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}}}
	authorizeUnneeded = diagnostics.Stop{Code: "authorize.unneeded", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "--authorize names a token the plan does not require or a relaxation that changes nothing, or an --unregistered that acknowledges nothing", Remedy: "repeat the command without that --authorize",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	authorizeMissing = diagnostics.Stop{Code: "authorize.missing", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryAuthorize,
		Meaning: "the plan has consequences no --authorize grants", Remedy: "review the plan, then repeat the command with the authorization it names",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitAuthorize}}}
	authorizeStale = diagnostics.Stop{Code: "authorize.stale", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryAuthorize,
		Meaning: "an --authorize digest names steps the plan no longer holds, or an unattended run binds none", Remedy: "review the plan, then repeat the command with the digest it prints",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitAuthorize}}}
	authorizeRebindInvalid = diagnostics.Stop{Code: "authorize.rebind-invalid", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "an --authorize rebind names a Secret the operation cannot rebind", Remedy: "repeat the command naming each rotated access credential once as --authorize rebind=<secret>",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyStageSelected = diagnostics.Stop{Code: "destroy.stage-selected", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the next operation is a destroy, which accepts no stage selection", Remedy: "repeat the command without --stage and --until",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyStageBelowFloor = diagnostics.Stop{Code: "destroy.stage-below-floor", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a step below the floor depends on what a staged destroy from it takes back, so nothing was registered", Remedy: "repeat with the lower stage the message names, or destroy without --from-stage",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyStageKeepsUnfinished = diagnostics.Stop{Code: "destroy.stage-keeps-unfinished", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a step a staged destroy would keep is not done, so nothing was registered", Remedy: "finish it with apply, take it back with a lower stage, or destroy without --from-stage",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}, {Kind: diagnostics.ExitStagedDestroy}, {Kind: diagnostics.ExitDestroy}}}
	destroyStageKeepsHost = diagnostics.Stop{Code: "destroy.stage-keeps-host", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a step a staged destroy would take back runs on a Machine it keeps, which nothing yet takes such a step back from, so nothing was registered", Remedy: "repeat with the stage or the item the message names, or destroy without --from-stage",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyKeptHostStopped = diagnostics.Stop{Code: "destroy.kept-host-stopped", Level: diagnostics.LevelRemoval, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a staged destroy takes back steps on a kept Machine while it runs, and that Machine was not proved running, so it took back nothing", Remedy: "start the Machine the message names, then repeat the destroy; for a Machine that can never answer again, the orphan-acknowledged context deletion",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyStageOtherCluster = diagnostics.Stop{Code: "destroy.stage-other-cluster", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a step of a cluster a staged destroy does not name depends on what it takes back, so nothing was registered", Remedy: "repeat naming the clusters the message names, or destroy without --clusters",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyStageChanged = diagnostics.Stop{Code: "destroy.stage-changed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a later floor than an unfinished staged destroy froze, clusters that do not cover the ones it froze, or any floor over an unfinished whole destroy, would narrow it, so nothing was registered", Remedy: "finish it with the command the message names, or review and take back the whole context with the commands it names",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	applyKeptBlockChanged = diagnostics.Stop{Code: "apply.kept-block-changed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the selected input or this build would plan a kept step of a trimmed context otherwise", Remedy: "run the destroy the message names, then apply",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	applySettleReadsKeptOutput = diagnostics.Stop{Code: "apply.settle-reads-kept-output", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the selected input drops a step a staged destroy took back that reads a produced output of a step the context keeps, and no settle revokes that output yet", Remedy: "declare the dropped step again and apply, or take back the whole context with destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitDestroy}}}
	applyRestoreAddsNew = diagnostics.Stop{Code: "apply.restore-adds-new", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the selected input declares a step no staged destroy of the context took back, which a restoring apply never creates", Remedy: "restore without it, then add an add-on instance with the additive apply, or take back the whole context with destroy, then apply",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	applyTargetBeforePreparation = diagnostics.Stop{Code: "apply.target-before-preparation", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "every step of a selected target waits for the disk inventory of a Machine outside the selection", Remedy: "complete the named machine inventories, or select those Machines too, and review the scoped apply again",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "machine discover"}}}
	applyInventoryPending = diagnostics.Stop{Code: "apply.inventory-pending", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a warning: a scoped apply freezes no step that waits for the disk inventory of a Machine outside its selection", Remedy: "none needed; a later apply adds those steps for review once machine discover or a plain apply completes the inventory",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "machine discover"}}}
	applyUntilBeforePreparation = diagnostics.Stop{Code: "apply.until-before-preparation", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the add-on boundary --until names cannot be planned before preparation completes", Remedy: "run apply without --until to complete preparation, then select --until",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}}}
	engineRecordsDamaged      = operationstore.RecordsDamaged
	applyProducedInputMissing = diagnostics.Stop{Code: "apply.produced-input-missing", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block borrows an output its producer has not proved, or no longer offers", Remedy: "complete the producer block, then repeat the operation",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRecaptureMismatch = diagnostics.Stop{Code: "engine.recapture-mismatch", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "an output a block recaptured presents another identity than the one custody holds", Remedy: "find what replaced the effect the block proved; the context's records name the original",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineEvidenceRejected = diagnostics.Stop{Code: "engine.evidence-rejected", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a block reported success with evidence its capability does not accept", Remedy: "repeat the operation, which observes or retries the block; report the evidence as a defect if it repeats",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineResolvedUnperformed = diagnostics.Stop{Code: "engine.resolved-unperformed", Level: diagnostics.LevelResolution, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an observation proved a frozen effect never performed, so the block is failed and retried", Remedy: "repeat the operation, which retries the block",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineResolvedPartial = diagnostics.Stop{Code: "engine.resolved-partial", Level: diagnostics.LevelResolution, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an observation left a frozen effect partly realized or a removal's postcondition unreadable, so the block is failed and retried", Remedy: "repeat the operation, which retries the block",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyPostconditionUnknown = diagnostics.Stop{Code: "destroy.postcondition-unknown", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a retried removal read its target again and still could not tell its postcondition, so it performed no effect", Remedy: "restore the target the removal reads, then repeat the destroy",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	destroyRootResetUnproved = diagnostics.Stop{Code: "destroy.root-reset-unproved", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a staged destroy's removal reset the root disks of kept Machines and could not prove one of them blank, so some disks may already be blank", Remedy: "repeat the destroy, which reads each reset again by its mark",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	prepareRefused = diagnostics.Stop{Code: "prepare.refused", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a preparation cannot start or advance over the context's current operation or input", Remedy: "finish or take back the current operation, or restore the input the preparation recorded",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	prepareUnsupported = diagnostics.Stop{Code: "prepare.unsupported", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryNone,
		Meaning: "this executable registers no preparation for the requested owner", Remedy: "use a build that registers the preparation",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	engineBorrowedSSH = diagnostics.Stop{Code: "engine.borrowed-ssh", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a lifecycle operation was given borrowed SSH credentials, which it never uses", Remedy: "remove the SSH override flags and declare Machine access, or use machine enroll for a single-Machine first-access key",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitRun, Verb: "machine enroll"}}}
	engineConfirmationRequired = diagnostics.Stop{Code: "engine.confirmation-required", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryAuthorize,
		Meaning: "the operation needs a confirmation the invocation cannot ask for", Remedy: "repeat the command on a terminal, or with --yes once the plan is reviewed",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitAuthorize}}}
	engineAdmissionFailed = diagnostics.Stop{Code: "engine.admission-failed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a check before the first effect found a prerequisite that does not hold", Remedy: "correct what the check names, then repeat the command",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineAdmissionUnknown = diagnostics.Stop{Code: "engine.admission-unknown", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a check before the first effect could not prove a prerequisite, and an unknown fact never authorizes an effect", Remedy: "make the fact the check names observable, then repeat the command",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineInputInvalid = diagnostics.Stop{Code: "engine.input-invalid", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "an invocation option holds a value the engine refuses", Remedy: "repeat the command with the value the message names",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineCredentialMoved = diagnostics.Stop{Code: "engine.credential-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a cluster administrator credential changed while its update was decided or pending", Remedy: "repeat the credential update against the current context",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineFinalizationIncomplete = diagnostics.Stop{Code: "engine.finalization-incomplete", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyOwed,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an operation's effects are complete and its finalization is not", Remedy: "repeat the command, which finishes the finalization",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyReleaseIncomplete = diagnostics.Stop{Code: "destroy.release-incomplete", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyOwed,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the removal completed, and releasing what it owned did not", Remedy: "repeat the destroy to finish it",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyUnprovedEffects = diagnostics.Stop{Code: "destroy.unproved-effects", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a removal cannot prove what some effects left behind, so it registered nothing", Remedy: "do what each block's diagnostic reports, then repeat the destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineOutcomeUnknown = diagnostics.Stop{Code: "engine.outcome-unknown", Level: diagnostics.LevelResolution, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a block's outcome is still unknown after an observation, for the reason the message names", Remedy: "do what the reason names, then repeat the command to observe the block again",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	authorizeRelaxationChanged = diagnostics.Stop{Code: "authorize.relaxation-changed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "an operation continues only under the relaxations its plan froze, and the invocation names others", Remedy: "continue it naming the relaxations its plan froze, or replace it with a fresh destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	authorizeRelaxationUnattended = diagnostics.Stop{Code: "authorize.relaxation-unattended", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryAuthorize,
		Meaning: "an unattended destroy or apply names a relaxation only an operator's confirmation accepts (abandon=, powered-off=, erase=<machine>:retain waiving a Ceph disk no declared erase covers, or rollback= adopting another apply's provided-host records), so nothing was registered", Remedy: "run the command in a terminal without --yes and confirm the plan",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitAuthorize}}}
	statusBasisMoving = diagnostics.Stop{Code: "status.basis-moving", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "status read the context twice and the current operation records moved during both reads",
		Remedy:  "repeat status to read the current state",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	diffBasisMoving = diagnostics.Stop{Code: "diff.basis-moving", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "a warning: the context's records moved twice while a records-only diff read them, so the comparison may join two of their states", Remedy: "repeat the diff once the running operation settles",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	diffContextMoved = diagnostics.Stop{Code: "diff.context-moved", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the context changed while diff read it", Remedy: "repeat the diff",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineCredentialUnapplied = diagnostics.Stop{Code: "engine.credential-unapplied", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "an administrator credential update names a cluster no completed apply installed and proved", Remedy: "complete the cluster's apply before updating its credentials",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}}}
	engineCredentialClusterUnknown = diagnostics.Stop{Code: "engine.credential-cluster-unknown", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "an administrator credential update names a cluster the context does not select", Remedy: "bootwright cluster info --context <context> lists the selected clusters",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineCredentialLoginInapplicable = diagnostics.Stop{Code: "engine.credential-login-inapplicable", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a credential update names a login the cluster does not have", Remedy: "bootwright cluster info --context <context> --name <cluster> shows its logins",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineCredentialExternal = diagnostics.Stop{Code: "engine.credential-external-cluster", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "an administrator credential update names an external cluster, whose credentials its own administrator keeps", Remedy: "update the credentials through the external cluster's administrator",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineCredentialCustody = diagnostics.Stop{Code: "engine.credential-custody-unproved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the custody of a cluster administrator credential is missing, unproved or invalid, so its update changed nothing", Remedy: "leave the credential as it is: Bootwright supports no restore of its custody, so only bootwright destroy --context <context>, which takes back the entire context and not only this cluster, followed by a new apply issues a new one",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	engineCredentialPending = diagnostics.Stop{Code: "engine.credential-update-pending", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "an administrator credential update was left pending, so custody holds no credential proved current", Remedy: "finish the retained update with bootwright cluster update-admin-creds --context <context>",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "cluster update-admin-creds"}}}
	engineCredentialPreparationInvalid = diagnostics.Stop{Code: "engine.credential-preparation-invalid", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the cluster's read-only preparation of an administrator credential update was not proved or returned no valid update, so nothing changed", Remedy: "check the cluster's original administrator account",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineCredentialUpdateUnproved = diagnostics.Stop{Code: "engine.credential-update-unproved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the adapter that updates a cluster administrator credential ended without proving the update", Remedy: RepeatAdminCredentialUpdate,
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	engineControllerUnprepared = diagnostics.Stop{Code: "engine.controller-unprepared", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseEnvironment, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "this host has no completed controller setup, so nothing ran", Remedy: "run bootwright install",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineControllerUnbound = diagnostics.Stop{Code: "engine.controller-unbound", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the context is not bound to the controller host it runs on, so nothing ran", Remedy: "run bootwright install to record the controller binding and host evidence",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineControllerOtherHost = diagnostics.Stop{Code: "engine.controller-other-host", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "this host is not the controller host the context is bound to, or the recorded binding does not match it, so nothing ran", Remedy: "run the command on the host the context is bound to",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineRuntimeUnprepared = diagnostics.Stop{Code: "engine.runtime-unprepared", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseEnvironment, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the controller runtime for this build is not prepared on this host and could not be rebuilt, so nothing ran", Remedy: "run bootwright install",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitDestroy}, {Kind: diagnostics.ExitDeleteContext}}}
	engineClientNotInstalled = diagnostics.Stop{Code: "engine.client-not-installed", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a controller client the work needs is not installed by the context's controller stage, so nothing ran", Remedy: "apply the context's controller stage, then repeat the command",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineWiringMissing = diagnostics.Stop{Code: "engine.wiring-missing", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "this build was wired without a part the command needs, so nothing ran", Remedy: "repeat the command; a repeated failure is a Bootwright defect to report",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitDefect}}}
	engineLogUnmaintained = diagnostics.Stop{Code: "engine.log-unmaintained", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultStorage, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a required private operation log could not be maintained, so the invocation canceled any step in flight and recorded it unknown, and apply and destroy are refused while the log tree is not writable", Remedy: "make the context's private log tree under /var/log/bootwright writable before repeating the operation",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	engineProducedNameInvalid = diagnostics.Stop{Code: "engine.produced-name-invalid", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a block offered produced material under an invalid, repeated or undeclared name, or with no identity, so custody kept none of it", Remedy: "report the message as a defect",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	planControllerOrder = diagnostics.Stop{Code: "plan.controller-order", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a block the controller stage waits for runs only after that stage", Remedy: "place the object the message names where the controller stage need not wait for it",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planRemovalUnavailable = diagnostics.Stop{Code: "plan.removal-unavailable", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a destroy of what this apply would build would refuse on what its request freezes, so nothing was registered", Remedy: "declare the field the message names, then apply again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planReservationKeyTooLong = diagnostics.Stop{Code: "plan.reservation-key-too-long", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a host reservation key would exceed its bound once keyed by the SSH host it is placed on", Remedy: "reach the Machine by a shorter address, or give the reserving service a shorter name",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planHostKeyUnreadable = diagnostics.Stop{Code: "plan.host-key-unreadable", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "the SSH host key Secret of a Machine binds no readable host key, so the reservations placed there cannot name the host it pins", Remedy: "author access.ssh.knownHostsRef on the Machine as one known-hosts entry for its SSH host",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planSocketConflict = diagnostics.Stop{Code: "plan.socket-conflict", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "two services of the context would listen on one socket of a host", Remedy: "give one of them another bind address or port",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planTemplateValue = diagnostics.Stop{Code: "plan.template-value", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a composed request holds a template delimiter or a key ansible-core reserves, which no adapter may take as data", Remedy: "remove it from the desired-state values, import them, then plan again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planObjectUnsupported = diagnostics.Stop{Code: "plan.object-unsupported", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "this executable cannot realize a selected object, for the reason the message names, so nothing was registered", Remedy: "remove the object this executable cannot realize, or use a build that supports it",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	planConsumerOutlivesDestroy = diagnostics.Stop{Code: "plan.consumer-outlives-destroy", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a warning that a consumer runs on a managed Machine a destroy of this context will neither delete nor release, so that destroy will refuse before registration; or that a provided host keeps using what that destroy removes, which the destroy freezes as a retained line and every invocation's preview and result name again", Remedy: "run the consumer on Machines this context deletes or releases, or keep this context while the consumer runs",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	destroyKeepUnreadable = diagnostics.Stop{Code: "destroy.keep-unreadable", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone, Confinement: diagnostics.ConfinementNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a kept copy of produced access cannot be read whole, so the removal that would delete it did not run", Remedy: "inspect the named path; replace it with a regular file within its bound to keep the access, or move it aside to accept losing it, then repeat the destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	planAccessOutlivesDestroy = diagnostics.Stop{Code: "plan.access-outlives-destroy", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a warning that a destroy withdraws custodied access while the effect it opens stays, such as a released bare-metal cluster's kubeconfig and console password, or withdraws an entry whose producer it does not hold, the withdrawal consuming data-loss; or that the keyring cannot list custody, so the completion refuses until it reads again", Remedy: "export the access with the command the warning names before confirming, or keep this context while it is needed; for an unlisted keyring, restore it as the warning says before the completion",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	destroyAbandonUnsafe = diagnostics.Stop{Code: "destroy.abandon-unsafe", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "an abandonment names a Machine with a guarding part or a declared erase, or whose root disk this destroy keeps while steps that cannot be abandoned still take back what they placed on it, so nothing was registered", Remedy: "repeat the destroy without that abandonment once the Machine can boot",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}, {Kind: diagnostics.ExitDeleteContext}}}
	destroyMachinesLeftRunning = diagnostics.Stop{Code: "destroy.machines-left-running", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryNone,
		Meaning: "a warning that a destroy started Machines for a hosted removal and completed without stopping them again", Remedy: "stop the Machines the message names before a new apply or destroy",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	enginePowerUndeclared = diagnostics.Stop{Code: "engine.power-undeclared", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "an engine path asked to start a machine its step's column does not need on", Remedy: "report the message as a defect",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	powerLeftOn = diagnostics.Stop{Code: "lifecycle.power-left-on", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning:  "Bootwright started a machine it found off and could not return it off",
		Remedy:   "stop it with bootwright machine stop --context <context> --name <machine>, or restore its power access and repeat; a destroy may abandon it attended",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}
	powerIntentTakenOver = diagnostics.Stop{Code: "lifecycle.power-intent-taken-over", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryNone,
		Meaning: "a warning: a step needed on a machine another operation's open power intent names, read it off, and took the intent over, so this operation returns it off, or keeps it on when its step keeps that machine on",
		Remedy:  "nothing to do; a failed return names lifecycle.power-left-on",
		Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	cephUnhealthy = diagnostics.Stop{Code: "ceph.unhealthy", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryNone,
		Meaning: "a warning: a read-only Ceph observation reported a health check naming a pool or filesystem", Remedy: "resolve the health check through the Ceph cluster",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	cephUnready = diagnostics.Stop{Code: "ceph.unready", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryNone,
		Meaning: "a warning: a read-only Ceph observation completed with checks that kept the block from ready", Remedy: "resolve the checks the message names through the Ceph cluster",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	libvirtNetworkShadowed = diagnostics.Stop{Code: "libvirt.network-shadowed", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryNone,
		Meaning: "a warning: a libvirt host apply admitted a main-table route broader than a managed network's", Remedy: "narrow the route the message names on the libvirt host",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDefect}}}
	controllerOutdatedClient = diagnostics.Stop{Code: "controller.outdated-client", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a warning: an apply's controller stage proved a client below this build's minimum, which a settling apply and a removal keep running", Remedy: "take the apply back with destroy and apply again to install this build's default client, or keep the build that applied it",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}, {Kind: diagnostics.ExitRegisteringBuild}}}
	engineSignOnUnapplied = diagnostics.Stop{Code: "engine.sign-on-unapplied", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a sign-on suspend or resume names a cluster whose sign-on no completed current apply realized", Remedy: "complete the cluster's apply before suspending or resuming its sign-on",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}}}
	engineSignOnClusterUnknown = diagnostics.Stop{Code: "engine.sign-on-cluster-unknown", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a sign-on suspend or resume names a cluster the context does not select", Remedy: "bootwright cluster info --context <context> lists the selected clusters",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineSignOnExternal = diagnostics.Stop{Code: "engine.sign-on-external-cluster", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a sign-on suspend or resume names an external cluster, whose sign-on its own administrator keeps", Remedy: "change the sign-on through the external cluster's administrator",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineSignOnAbsent = diagnostics.Stop{Code: "engine.sign-on-absent", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a sign-on suspend or resume names a cluster no apply of the context gave a single sign-on", Remedy: "bootwright cluster info --context <context> --name <cluster> shows the cluster's sign-on",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}
	engineSignOnSuspensionDamaged = diagnostics.Stop{Code: "engine.sign-on-suspension-damaged", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the context's sign-on suspension record is unreadable or names another block or request, so nothing ran", Remedy: "run bootwright destroy --context <context>, which takes back the Ceph cluster with its data and leaves the damaged record with its operation, then apply again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	engineUpdateUnfinished = diagnostics.Stop{Code: "engine.update-unfinished", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "an update that places a held Secret's new version is unfinished, so no apply decision or Secret rebind started before it", Remedy: "run apply, which finishes the update first, then repeat the command",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}}}
	engineUpdateMoved = diagnostics.Stop{Code: "engine.update-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the context's operation, its updates or a held Secret's current version changed after an apply planned the update of a held Secret, so nothing was registered", Remedy: "repeat the apply, which plans the update again",
		Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	destroyUpdateUnresolved = diagnostics.Stop{Code: "destroy.update-unresolved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "an update step whose outcome is unresolved holds a Secret its removal reads, so the destroy did not start", Remedy: "run apply, which continues the update forward, then repeat the destroy",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRun, Verb: "apply"}}}
	applyUpdateUnleafed = diagnostics.Stop{Code: "apply.update-unleafed", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "a step holds a Secret at a version that is no longer current, and its capability declares no way to place the current one in it, so nothing ran", Remedy: "take back the step with destroy, which releases the version it holds, then apply",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}}
	engineSignOnMoved = diagnostics.Stop{Code: "engine.sign-on-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the context's operation, input or sign-on suspension changed while a suspend or resume was decided, so nothing ran", Remedy: "repeat the command against the current context",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitRepeat}}}
	RemoteRunActive = diagnostics.Stop{Code: "runner.remote-run-active", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryWait,
		Meaning: "a remote worker of this block, or a process it left, still holds the block's lease on a host, so that remote phase could not start",
		Remedy:  "wait for the remote worker on the host the message names to end, then repeat the command; restarting that host also ends it"}
)

var stops = []diagnostics.Stop{engineRecordsFull, engineRecordsReadOnly, engineRecordsDenied, engineRecordsDevice, engineEscaped, engineStartUnrecorded, engineDependencyUnsettled, applyServingUnready, lendUndeclared,
	applyUnresolved, destroyUnresolved, applyIncomplete, destroyIncomplete, startPowerRefused, proofWindowExhausted, destroyInUse, destroyAccessUnproved, destroyConsumerSurvives,
	engineRecordsContradict, engineOtherVerbIncomplete, applyRecordsMissing, destroyRecordsMissing, applyInputChanged, applyEdgesKeptFrozen,
	applyNotAnAddition, applyPrerequisiteLost, applyNothingDeclared, applyStageEmpty, applyControllerUnproved, applyTargetOwnershipMissing, applyTargetUnknown, applyStageExcludesRetry, applyUntilUnknown,
	planInputUncompilable, planInputInvalid, planCapabilityMissing, planDeadlineExceeded, planCapabilityDefect, planHostKeyUnbound, apiHostKeyShared, planEnvironmentInvalid,
	engineUnindexedRecords, engineRequestDefect, engineOtherBuild, engineEdgesMoved, destroyInverseMoved, destroyInverseUnstated, planPowerConflict, enginePlanMoved, engineInputMoved, engineBindingLost, authorizeUnneeded,
	authorizeMissing, authorizeStale, authorizeRebindInvalid, destroyStageSelected,
	destroyStageBelowFloor, destroyStageKeepsUnfinished, destroyStageKeepsHost, destroyKeptHostStopped, destroyStageOtherCluster, destroyStageChanged, applyKeptBlockChanged, applySettleReadsKeptOutput, applyRestoreAddsNew, applyUntilBeforePreparation, applyTargetBeforePreparation, applyInventoryPending,
	applyProducedInputMissing, engineRecaptureMismatch, engineEvidenceRejected, engineResolvedUnperformed, engineResolvedPartial, destroyPostconditionUnknown, destroyRootResetUnproved,
	prepareRefused, prepareUnsupported,
	engineBorrowedSSH, engineConfirmationRequired, engineAdmissionFailed, engineAdmissionUnknown, engineInputInvalid, engineCredentialMoved, engineFinalizationIncomplete,
	destroyReleaseIncomplete, destroyUnprovedEffects, engineOutcomeUnknown, authorizeRelaxationChanged, authorizeRelaxationUnattended, statusBasisMoving, diffBasisMoving, diffContextMoved,
	engineCredentialUnapplied, engineCredentialClusterUnknown, engineCredentialLoginInapplicable, engineCredentialExternal, engineCredentialCustody, engineCredentialPending,
	engineCredentialPreparationInvalid, engineCredentialUpdateUnproved, engineControllerUnprepared, engineControllerUnbound, engineControllerOtherHost,
	engineRuntimeUnprepared, engineClientNotInstalled, engineWiringMissing, engineLogUnmaintained, engineProducedNameInvalid,
	planControllerOrder, planRemovalUnavailable, planReservationKeyTooLong, planHostKeyUnreadable, planSocketConflict, planTemplateValue, planObjectUnsupported,
	planConsumerOutlivesDestroy, planAccessOutlivesDestroy, destroyKeepUnreadable, destroyAbandonUnsafe, destroyMachinesLeftRunning, enginePowerUndeclared, powerLeftOn, powerIntentTakenOver, cephUnhealthy, cephUnready, libvirtNetworkShadowed, controllerOutdatedClient,
	engineSignOnUnapplied, engineSignOnClusterUnknown, engineSignOnExternal, engineSignOnAbsent, engineSignOnSuspensionDamaged, engineSignOnMoved, engineUpdateUnfinished, engineUpdateMoved, applyUpdateUnleafed, destroyUpdateUnresolved}

var relayedWarnings = []string{cephUnhealthy.Code, cephUnready.Code, libvirtNetworkShadowed.Code, "kubevirt.access-unrevoked", OutputRedactedWarning}

func RelayedWarnings() []string { return slices.Clone(relayedWarnings) }

func Stops() []diagnostics.Stop { return slices.Clone(stops) }

func raised(stop diagnostics.Stop, message, remediation string) diagnostics.Diagnostic {
	return diagnostics.Of(stop.Fail(message, remediation))[0]
}

func warned(stop diagnostics.Stop, message, remediation string) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "warning", Code: stop.Code, Message: message, Remediation: remediation}
}
