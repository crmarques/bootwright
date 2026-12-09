package lifecycle

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const purgeExit = "bootwright context delete --name lab --purge --allow-orphans, which abandons every effect this context owns"

// A refused entry check repeats the command it refused with the tokens its
// plan requires, and tells a live Machine's operator to stop it, never an
// unproved one's: that remedy names the access to restore and the deletion
// left if the Machine never answers again.
func TestTheStartPowerRemedyRepeatsTheRefusedCommandAndNamesTheDeletionExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	machine.consumes = map[string][]string{"machine-first-v1-node-a": {reconciliation.AuthorizationDataLoss}}
	destroy := func() diagnostics.Diagnostic {
		t.Helper()
		_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != startPowerRefused.Code {
			t.Fatalf("the destroy returned %v %+v", err, reported)
		}
		return reported[0]
	}
	machine.state = Unproved
	unproved := destroy()
	if !strings.Contains(unproved.Remediation, "repeat bootwright destroy --context lab --authorize data-loss=") || !strings.HasSuffix(unproved.Remediation, purgeExit) ||
		strings.Contains(unproved.Remediation, "machine stop") {
		t.Fatalf("the unproved Machine's remedy is %q", unproved.Remediation)
	}
	machine.state = Live
	if live := destroy(); !strings.Contains(live.Remediation, "repeat bootwright destroy --context lab --authorize data-loss=") || strings.Contains(live.Remediation, "context delete") {
		t.Fatalf("the live Machine's remedy is %q", live.Remediation)
	}
	if len(machine.destroys) != 0 {
		t.Fatalf("a refused destroy removed %v", machine.destroys)
	}
	machine.state = Quiescent
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true}); err != nil {
		t.Fatalf("the repeated destroy, once the Machine reads off: %+v", diagnostics.Of(err))
	}
}

// The selection a refused apply ran under is part of the command its remedy
// repeats.
func TestTheStartPowerRemedyCarriesTheSelection(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Live}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", Machines: []string{"node-a"}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != startPowerRefused.Code || !strings.Contains(reported[0].Remediation, "repeat bootwright apply --context lab --machines node-a") {
		t.Fatalf("the selected apply returned %v %+v", err, reported)
	}
}

// The last exit is the orphan-acknowledged deletion, which the context guard
// admits over a context that still owns objects
// (TestOrphanAcknowledgementIsRequiredToDeleteAContextThatStillOwnsObjects).
func TestTheUnprovedPowerExitIsTheOrphanAcknowledgedDeletion(t *testing.T) {
	t.Parallel()
	if got := unprovedPowerExit("lab"); got != "a Machine that can never answer again leaves only "+purgeExit {
		t.Fatalf("unprovedPowerExit = %q", got)
	}
}

// unreadStopping reports the machine block unproved, with the stop command a
// capability composes for a live one, and leaves every other block to the
// harness's capability.
type unreadStopping struct {
	*testCapability
	machine string
}

func (c unreadStopping) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	if probe.Block.ID != c.machine {
		return c.testCapability.Quiescent(ctx, probe)
	}
	return Quiescence{State: Unproved, Reason: "its hypervisor did not answer", Stop: "bootwright machine stop --context " + probe.Context + " --name " + probe.Block.Object}, nil
}

// The removal gate never tells the operator to stop a Machine it could not
// read: it names the access to restore, the destroy to repeat with its tokens,
// and the deletion left if the Machine never answers again.
func TestTheRemovalGateNeverAsksToStopAnUnprovedMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab", "rhel-01")
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.consumes = map[string][]string{"rhel-01": {reconciliation.AuthorizationDataLoss}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: unreadStopping{testCapability: h.capability, machine: "rhel-01"}}
	})
	_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	want := "restore native access to what could not be read, then repeat bootwright destroy --context lab --authorize " + unfixed + "; a Machine that can never answer again leaves only " + purgeExit
	if len(reported) != 1 || reported[0].Code != "destroy.in-use" || reported[0].Remediation != want {
		t.Fatalf("the removal over an unread machine reported %+v, want the remedy %q", reported, want)
	}
	if message := reported[0].Message; !strings.Contains(message, "could not be proved idle: ") || !strings.Contains(message, "rhel-01 (its hypervisor did not answer)") || strings.Contains(message, "still in use") {
		t.Fatalf("the removal over an unread machine calls it %q", message)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("the refused removal destroyed %v", h.capability.destroys)
	}
	requirePurgeAdmitted(t, h.workspace.evidence)
}

// unreadRemedying reports the machine block unproved with the remedy its
// capability supplies for a hypervisor that stays silent.
type unreadRemedying struct {
	*testCapability
	machine string
	refused bool
	repeats bool
	refusal diagnostics.Stop
}

func (c unreadRemedying) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	if probe.Block.ID != c.machine {
		return c.testCapability.Quiescent(ctx, probe)
	}
	return Quiescence{State: Unproved, Reason: "neither its hypervisor nor its controller answered", Remedy: "restore the provider host", Refused: c.refused, Repeats: c.repeats, Refusal: c.refusal}, nil
}

// A target whose capability supplies its own remedy keeps it first, and the
// deletion exit follows it, because a host that never answers again leaves
// nothing else.
func TestARemovalGateOverASilentProviderHostNamesTheDeletionExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab", "rhel-01")
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.consumes = map[string][]string{"rhel-01": {reconciliation.AuthorizationDataLoss}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: unreadRemedying{testCapability: h.capability, machine: "rhel-01"}}
	})
	_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	want := "restore the provider host, then repeat bootwright destroy --context lab --authorize " + unfixed + "; a Machine that can never answer again leaves only " + purgeExit
	if len(reported) != 1 || reported[0].Code != "destroy.in-use" || reported[0].Remediation != want {
		t.Fatalf("the removal over a silent provider host reported %+v, want the remedy %q", reported, want)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("the refused removal destroyed %v", h.capability.destroys)
	}
	requirePurgeAdmitted(t, h.workspace.evidence)
}

// A capability that read its target and refuses by design keeps only its own
// remedy, with the exact repeat when it asks for one, and never the deletion
// exit, which is for a target nothing answered for.
func TestARemovalGateOverATargetRefusedByDesignKeepsOnlyItsOwnRemedy(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		repeats bool
		want    string
	}{
		"alone":                 {false, "restore the provider host"},
		"with the exact repeat": {true, "restore the provider host, then repeat bootwright destroy --context lab --authorize " + unfixed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := newHarness(t, "artifact-server-lab", "rhel-01")
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			h.capability.consumes = map[string][]string{"rhel-01": {reconciliation.AuthorizationDataLoss}}
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = testResolver{capability: unreadRemedying{testCapability: h.capability, machine: "rhel-01", refused: true, repeats: test.repeats}}
			})
			_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "destroy.in-use" || reported[0].Remediation != test.want {
				t.Fatalf("the removal over a refused target reported %+v, want the remedy %q", reported, test.want)
			}
			if message := reported[0].Message; !strings.Contains(message, "refused: ArtifactServer/rhel-01") || strings.Contains(message, "could not be proved idle") {
				t.Fatalf("the removal over a refused target says %q", message)
			}
		})
	}
}

// A gate whose every finding is a refusal by design that names its capability's
// own stop reports that stop, the one the capability's catalog promises, with
// the same message and remedy; any other finding keeps destroy.in-use.
func TestARemovalGateRefusedOnlyByOneCapabilityStopReportsThatStop(t *testing.T) {
	t.Parallel()
	survive := diagnostics.Stop{Code: "test.hosts-survive", Level: diagnostics.LevelRemoval, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "a synthetic capability refuses by design", Remedy: "remove it with its hosts"}
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab", "rhel-01")
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.consumes = map[string][]string{"rhel-01": {reconciliation.AuthorizationDataLoss}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: unreadRemedying{testCapability: h.capability, machine: "rhel-01", refused: true, refusal: survive}}
	})
	_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != survive.Code || reported[0].Remediation != "restore the provider host" || !strings.Contains(reported[0].Message, "refused: ArtifactServer/rhel-01") {
		t.Fatalf("the removal refused by one capability stop reported %+v, want %s with the capability's remedy", reported, survive.Code)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("the refused removal destroyed %v", h.capability.destroys)
	}

	block := func(object string) reconciliation.Block {
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: "ArtifactServer", Object: object}}
	}
	refused := Quiescence{State: Unproved, Reason: "refused by design", Remedy: "remove it with its hosts", Refused: true, Refusal: survive}
	other := survive
	other.Code = "test.other-refusal"
	for name, test := range map[string]struct {
		second Quiescence
		first  bool
	}{
		"a refusal naming no stop":              {Quiescence{State: Unproved, Reason: "refused by design", Remedy: "remove it with its hosts", Refused: true}, false},
		"a refusal naming no stop, found first": {Quiescence{State: Unproved, Reason: "refused by design", Remedy: "remove it with its hosts", Refused: true}, true},
		"a refusal naming other stop":           {Quiescence{State: Unproved, Reason: "refused by design", Remedy: "remove it with its hosts", Refused: true, Refusal: other}, false},
		"a live target":                         {Quiescence{State: Live, Reason: "running", Stop: "bootwright machine stop --context lab --name b"}, false},
		"a live target naming the stop":         {Quiescence{State: Live, Reason: "running", Remedy: "remove it with its hosts", Refused: true, Refusal: survive}, false},
		"an unread target":                      {Quiescence{State: Unproved, Reason: "silent"}, false},
		"an unread target naming the stop":      {Quiescence{State: Unproved, Reason: "silent", Remedy: "remove it with its hosts", Refusal: survive}, false},
		"a refusal with no remedy naming it":    {Quiescence{State: Unproved, Reason: "silent", Refused: true, Refusal: survive}, false},
	} {
		var found gateFindings
		if test.first {
			found.add(block("b"), test.second, "bootwright destroy --context lab")
		}
		found.add(block("a"), refused, "bootwright destroy --context lab")
		if !test.first {
			found.add(block("b"), test.second, "bootwright destroy --context lab")
		}
		if reported := diagnostics.Of(found.refusal("lab", "bootwright destroy --context lab")); len(reported) != 1 || reported[0].Code != destroyInUse.Code {
			t.Fatalf("a gate with a refusal by %s and %s reported %+v, want %s", survive.Code, name, reported, destroyInUse.Code)
		}
	}
	var same gateFindings
	same.add(block("a"), refused, "bootwright destroy --context lab")
	same.add(block("b"), refused, "bootwright destroy --context lab")
	if reported := diagnostics.Of(same.refusal("lab", "bootwright destroy --context lab")); len(reported) != 1 || reported[0].Code != survive.Code || reported[0].Remediation != "remove it with its hosts" {
		t.Fatalf("a gate refused twice by %s reported %+v", survive.Code, reported)
	}
}

// A whole destroy continued over its own interrupted removal repeats with the
// authorization tokens its plan consumes, and the repeat it names is admitted.
func TestAStopGroupStopOfAWholeDestroyNamesTheAuthorizedRepeat(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	m := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: m, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	m.consumes = map[string][]string{"machine-first-v1-node-a": {reconciliation.AuthorizationDataLoss}}
	m.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err == nil {
		t.Fatal("destroy should have been interrupted")
	}
	m.state = Unproved
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error { return nil }
	})
	err := destroyWith(h, reconciliation.AuthorizationDataLoss)
	var named string
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Code == "destroy.in-use" {
			named = diagnostic.Remediation
		}
	}
	if !strings.Contains(named, "then repeat bootwright destroy --context lab --authorize "+unfixed+"; ") {
		t.Fatalf("the stop group over an unread Machine named %q (%v)", named, diagnostics.Of(err))
	}
	m.state = Quiescent
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil {
		t.Fatalf("the repeat the stop names: %+v", diagnostics.Of(err))
	}
}

// askingStopped is an installation whose removal observation asks whether its
// Machine is stopped, arming that Machine's unreadable power just before it
// asks, as a power controller that went silent after the entry check would.
type askingStopped struct {
	*testCapability
	machine *flippingMachine
}

func (c askingStopped) ObserveRemoval(ctx context.Context, execution Execution) (Observation, error) {
	if c.machine.armed.CompareAndSwap(false, true) {
		c.machine.silent.Store(true)
	}
	if _, err := execution.MachineStopped(ctx, "node-a"); err != nil {
		return Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return c.testCapability.ObserveRemoval(ctx, execution)
}

type flippingMachine struct {
	*powerMachine
	silent atomic.Bool
	armed  atomic.Bool
}

func (m *flippingMachine) StartPower(ctx context.Context, probe Probe) (Quiescence, error) {
	if m.silent.Load() {
		return Quiescence{State: Unproved, Reason: "native state"}, nil
	}
	return m.powerMachine.StartPower(ctx, probe)
}

// A destroy over an apply that left its installation unknown resolves that
// installation first, and a Machine it cannot prove stopped refuses there. The
// repeat that refusal names is the destroy the operator is running, with the
// tokens its own removal consumes, which the apply's frozen plan never held,
// and that repeat is admitted once the Machine answers.
func TestAResolutionStopOverAnApplyNamesTheDestroysOwnTokens(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &flippingMachine{powerMachine: &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}}
	install := claimingCapability("os-install-v1", "node-a")
	install.definitions[0].Requires = []reconciliation.ObjectRef{{Kind: "Machine", Object: "node-a", Family: "substrate-machine"}}
	install.consumes = map[string][]string{"os-install-v1-node-a": {reconciliation.AuthorizationDataLoss}}
	install.outcomeFor = map[string]Result{"os-install-v1-node-a": {Outcome: reconciliation.OutcomeUnknown}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: askingStopped{testCapability: install, machine: machine}}
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose installation is unknown completed")
	}
	err := destroyWith(h, reconciliation.AuthorizationDataLoss)
	var named string
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Code == "destroy.in-use" {
			named = diagnostic.Remediation
		}
	}
	if !strings.Contains(named, "then repeat bootwright destroy --context lab --authorize "+unfixed+"; ") {
		t.Fatalf("the resolution stop named %q (%v)", named, diagnostics.Of(err))
	}
	machine.silent.Store(false)
	install.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`)}}
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil {
		t.Fatalf("the repeat the stop names: %+v", diagnostics.Of(err))
	}
}

// A destroy over a destroy proves its Machines stopped in a stop group; one
// whose power cannot be read is not stopped and not told to stop: the remedy
// names the access to restore, the destroy to repeat and the deletion left.
func TestAStopGroupNeverAsksToStopAnUnprovedMachine(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	m := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: m, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	m.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h); err == nil {
		t.Fatal("destroy should have been interrupted")
	}
	m.state = Unproved
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
			t.Fatal("the stop group drove a Machine whose power it could not read")
			return nil
		}
	})
	err := destroyWith(h)
	reported := diagnostics.Of(err)
	refused := 0
	for _, diagnostic := range reported {
		if diagnostic.Code != "destroy.in-use" {
			continue
		}
		refused++
		if !strings.HasPrefix(diagnostic.Remediation, "restore native power access to Machine/node-a, then repeat bootwright destroy --context lab") ||
			!strings.HasSuffix(diagnostic.Remediation, purgeExit) || strings.Contains(diagnostic.Remediation, "machine stop") {
			t.Fatalf("the stop group over an unread Machine reported %+v", reported)
		}
	}
	if refused != 1 {
		t.Fatalf("the stop group over an unread Machine reported %+v", reported)
	}
	requirePurgeAdmitted(t, h.workspace.evidence)
}

type purgeRepository struct {
	contexts.Repository
	tx *purgeTransaction
}

func (r purgeRepository) TransactDeletion(_ context.Context, _ string, fn func(contexts.Transaction) error) error {
	return fn(r.tx)
}

type purgeTransaction struct {
	contexts.Transaction
	registry contexts.Registry
	evidence []byte
	deleted  bool
}

func (tx *purgeTransaction) Registry() contexts.Registry { return tx.registry }
func (tx *purgeTransaction) MutationState(context.Context, string) ([]byte, error) {
	return tx.evidence, nil
}
func (tx *purgeTransaction) OperationIndex(context.Context, string) ([]byte, error) { return nil, nil }
func (tx *purgeTransaction) CurrentOperation(context.Context, string) (*contexts.CurrentOperation, error) {
	return nil, nil
}
func (tx *purgeTransaction) HostReservations(context.Context, string) ([]string, error) {
	return nil, nil
}
func (tx *purgeTransaction) ExclusiveHostReservations(context.Context, string) ([]string, error) {
	return nil, nil
}
func (tx *purgeTransaction) Remains(context.Context, string) (reconciliation.Remains, error) {
	return nil, nil
}
func (tx *purgeTransaction) OwnedObjects(context.Context, string) ([]contexts.OwnedObject, error) {
	return nil, contexts.ErrUnreadableEvidence
}
func (tx *purgeTransaction) InstallerWorkAreas(context.Context, string) ([]contexts.WorkArea, error) {
	return nil, nil
}
func (tx *purgeTransaction) Delete(context.Context, contexts.Record) error {
	tx.deleted = true
	return nil
}

type noSelection struct{}

func (noSelection) Read(context.Context) (contexts.Selection, error) {
	return contexts.Selection{}, nil
}
func (noSelection) Write(context.Context, contexts.Selection) error { return nil }
func (noSelection) Clear(context.Context, contexts.Selection) error { return nil }

// requirePurgeAdmitted runs the context deletion the refusal names over the
// evidence the refused destroy left: without the orphan acknowledgement it
// refuses, and with it the deletion completes and abandons what it owns.
func requirePurgeAdmitted(t *testing.T, evidence []byte) {
	t.Helper()
	ctx := context.Background()
	run := func(allowOrphans bool) (*contexts.DeleteResult, *purgeTransaction, error) {
		tx := &purgeTransaction{registry: contexts.Registry{Contexts: []contexts.Record{{Name: "lab", Mode: contexts.Ready}}}, evidence: evidence}
		service := contexts.New(nil, nil, purgeRepository{tx: tx}, contextguard.Guard{}, nil, contexts.Options{Selection: noSelection{}})
		result, err := service.Delete(ctx, contexts.DeleteRequest{Name: "lab", Purge: true, AllowOrphans: allowOrphans, SkipConfirmation: true})
		return result, tx, err
	}
	if _, tx, err := run(false); err == nil || tx.deleted {
		t.Fatalf("the purge without the orphan acknowledgement was admitted over the refused destroy (%v)", err)
	}
	result, tx, err := run(true)
	if err != nil || result == nil || !result.OrphansAbandoned || !tx.deleted {
		t.Fatalf("the orphan-acknowledged purge over the refused destroy = %+v (%+v)", result, diagnostics.Of(err))
	}
}

type namedTransaction struct {
	Transaction
	name string
}

func (t namedTransaction) Identity() ContextIdentity { return ContextIdentity{Name: t.name} }

// The repeat a removal stop names is the destroy the operator ran: the staged
// floor and the authorization tokens its plan consumes, never a bare destroy,
// which would decide a fresh whole destroy that takes the kept Machines back.
func TestAStagedRemovalStopNamesTheStagedRepeat(t *testing.T) {
	t.Parallel()
	block := destructive("alpha")
	block.Impacts = []string{"blank the kept root disk"}
	block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-1"}, Blanks: []string{"node-1"},
		Effects: []reconciliation.LocatedEffect{reconciliation.BlankedRoot("node-1")}}
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{block})
	if err != nil {
		t.Fatal(err)
	}
	run := invocation{tx: namedTransaction{name: "lab"}, plan: plan, floor: stagedFloor{stage: reconciliation.StageClusters}}
	if got, want := run.destroyRepeat(), "bootwright destroy --context lab --from-stage clusters --authorize "+unfixed; got != want {
		t.Fatalf("a staged removal stop repeats %q, want %q", got, want)
	}
	run.floor.clusters = []string{"c1", "c2"}
	if got, want := run.destroyRepeat(), "bootwright destroy --context lab --from-stage clusters --clusters c1,c2 --authorize "+unfixed; got != want {
		t.Fatalf("a staged removal stop over clusters repeats %q, want %q", got, want)
	}
	run.floor.clusters = nil
	stop := run.unprovedStop("cannot prove a safe stop for Machine/node-1", "node-1")
	if remedy := diagnostics.Of(stop)[0].Remediation; !strings.Contains(remedy, "then repeat bootwright destroy --context lab --from-stage clusters --authorize "+unfixed+"; ") {
		t.Fatalf("the stop names %q", remedy)
	}
	if got := (invocation{tx: namedTransaction{name: "lab"}, plan: plan}).destroyRepeat(); got != "bootwright destroy --context lab --authorize "+unfixed {
		t.Fatalf("a whole removal stop repeats %q", got)
	}
}

// A stop group whose power-off lost its reply cannot tell whether the Machine
// stopped: the attempt that ran it records unknown, never failed, because the
// outcome is the cautious join of what the engine returned and the certainty
// of the stop it raised.
func TestALostStopGroupReplyRecordsTheAttemptUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	m := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: m, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	m.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h); err == nil {
		t.Fatal("destroy should have been interrupted")
	}
	m.state = Live
	lost := diagnostics.Stop{Code: "test.reply-lost", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseEnvironment, Fault: diagnostics.FaultUnreachable, Recovery: diagnostics.RecoveryRepeat, Meaning: "a power reply was lost", Remedy: "repeat"}
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
			return lost.Fail("the power controller stopped answering after the stop was sent", "")
		}
	})
	if err := destroyWith(h); err == nil {
		t.Fatal("a lost power-off reply let the destroy finish")
	}
	if state := blockState(t, h, "gate-managed"); state != reconciliation.BlockUnknown {
		t.Fatalf("the attempt behind a lost power-off reply recorded %q, want unknown", state)
	}
}
