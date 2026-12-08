package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func diagnosed(err error, code string) bool {
	return slices.ContainsFunc(diagnostics.Of(err), func(found diagnostics.Diagnostic) bool { return found.Code == code })
}

func messagesOf(err error) string {
	var messages []string
	for _, found := range diagnostics.Of(err) {
		messages = append(messages, found.Code+": "+found.Message)
	}
	return strings.Join(messages, "; ")
}

func warnedOf(warnings []diagnostics.Diagnostic, code string) []string {
	var messages []string
	for _, warning := range warnings {
		if warning.Code == code {
			messages = append(messages, warning.Message)
		}
	}
	return messages
}

// An output whose effect stays when its producer is taken back, as a released
// bare-metal cluster's access, is withdrawn as a loss of data: the step names
// the withdrawal, consumes data-loss, warns, and the confirmation names it.
func TestAWithdrawalOfAccessToAnEffectThatStaysConsumesDataLoss(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outputAt = map[string]string{"install": reconciliation.LocationController}
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if _, err := destroy(h); !diagnosed(err, "authorize.missing") || len(kept(h)) != 1 {
		t.Fatalf("an unauthorized withdrawal = %v, kept %v", err, kept(h))
	}
	presented := destroyConfirmationOf(t, h)
	step := presented.Steps[slices.IndexFunc(presented.Steps, func(step PlanStep) bool { return step.ID == "install" })]
	const export = "bootwright cluster kubeconfig --context lab --name install"
	if !slices.Contains(step.Impacts, WithdrawsAccessImpact+" install/kubeconfig (export it first with "+export+")") ||
		!slices.Contains(step.Consumes, reconciliation.AuthorizationDataLoss) {
		t.Fatalf("the step presents impacts %v consuming %v", step.Impacts, step.Consumes)
	}
	if !slices.ContainsFunc(presented.Warnings, func(warning diagnostics.Diagnostic) bool {
		return warning.Code == planAccessOutlivesDestroy.Code && strings.Contains(warning.Remediation, export)
	}) {
		t.Fatalf("the preview warned %v", presented.Warnings)
	}
	h.confirmer.decline = true
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Authorizations: []string{reconciliation.AuthorizationDataLoss}}); err == nil || len(h.confirmer.questions) == 0 {
		t.Fatalf("a declined destroy = %v", err)
	}
	h.confirmer.decline = false
	asked := h.confirmer.questions[len(h.confirmer.questions)-1]
	if asked.Plan == nil || !slices.Equal(asked.Plan.Withdraws, []string{"install/kubeconfig"}) || !slices.Equal(asked.Plan.Exports, []string{export}) {
		t.Fatalf("the confirmation names %+v", asked.Plan)
	}
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil || len(kept(h)) != 0 {
		t.Fatalf("the authorized destroy = %v, kept %v", err, kept(h))
	}
}

// A pending administrator credential no command exports refuses the destroy
// that would withdraw it while the effect it opens stays, before any inverse;
// once custody no longer holds it the destroy runs.
func TestAWithdrawalOfAPendingCredentialNoCommandExportsRefuses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outputAt = map[string]string{"install": reconciliation.LocationController}
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	h.capability.mutex.Lock()
	h.capability.outputs["install"] = append(h.capability.outputs["install"], "admin-password-update")
	h.capability.mutex.Unlock()
	h.binder.produced["install/admin-password-update"] = "a candidate the update retained"
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
	if !diagnosed(err, engineCredentialPending.Code) || !strings.Contains(messagesOf(err), "install/admin-password-update") || len(h.capability.destroys) != 0 {
		t.Fatalf("the destroy = %s after the inverses %v", messagesOf(err), h.capability.destroys)
	}
	delete(h.binder.produced, "install/admin-password-update")
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil || len(kept(h)) != 0 {
		t.Fatalf("the destroy = %v, kept %v", err, kept(h))
	}
}

// An output whose effect leaves with its producer is withdrawn silently.
func TestAWithdrawalOfAccessThatLeavesWithItsEffectIsSilent(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	presented := destroyConfirmationOf(t, h)
	if len(warnedOf(presented.Warnings, planAccessOutlivesDestroy.Code)) != 0 || slices.ContainsFunc(presented.Steps, func(step PlanStep) bool {
		return slices.Contains(step.Consumes, reconciliation.AuthorizationDataLoss)
	}) {
		t.Fatalf("a silent withdrawal presented %+v", presented)
	}
	if _, err := destroy(h); err != nil || len(kept(h)) != 0 {
		t.Fatalf("the destroy = %v, kept %v", err, kept(h))
	}
}

// A proved capture that presents no identity, or names an output its contract
// does not declare, refuses before publication and leaves custody unchanged.
func TestACaptureWithNoIdentityRefusesBeforePublication(t *testing.T) {
	t.Parallel()
	for name, configure := range map[string]func(*testCapability){
		"no identity": func(c *testCapability) {
			c.declare("install", "kubeconfig")
			c.identity = func(string, secrets.Material) string { return "" }
		},
		"undeclared": func(c *testCapability) { c.undeclared = true },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "install")
			configure(h.capability)
			h.capability.outcomes = []Result{changedWithKubeconfig()}
			if _, err := apply(h); !diagnosed(err, engineProducedNameInvalid.Code) || len(kept(h)) != 0 || blockState(t, h, "install") != reconciliation.BlockUnknown {
				t.Fatalf("the apply = %v, kept %v, state %s", err, kept(h), blockState(t, h, "install"))
			}
		})
	}
}

// A whole destroy names an entry custody holds that no step of it produces,
// withdraws it with data-loss and ends with custody empty.
func TestAWholeDestroyNamesAHeldEntryNoStepProducesAndEndsEmpty(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	h.binder.produced["earlier/kubeconfig"] = "left by an earlier removal"
	presented := destroyConfirmationOf(t, h)
	if messages := warnedOf(presented.Warnings, planAccessOutlivesDestroy.Code); len(messages) != 1 || !strings.Contains(messages[0], "earlier/kubeconfig") {
		t.Fatalf("the preview warned %v", presented.Warnings)
	}
	if _, err := destroy(h); !diagnosed(err, "authorize.missing") {
		t.Fatalf("an unauthorized orphan withdrawal = %v", err)
	}
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil || len(kept(h)) != 0 {
		t.Fatalf("the destroy = %v, kept %v", err, kept(h))
	}
}

// A whole destroy whose keyring reports its custody listing corrupt or
// undecryptable still plans and tears the infrastructure down: its preview
// warns, naming the keyring's path and never its content, that the completion
// will refuse, and the completion does.
func TestAnUnreadableKeyringWarnsAndTheCompletionRefuses(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"store.corrupt", "store.crypto"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "install")
			h.capability.outcomes = []Result{changedWithKubeconfig()}
			if _, err := apply(h); err != nil {
				t.Fatal(err)
			}
			h.reconfigure(func(c *TestConfig) {
				c.Options.Paths = &pathsSource{paths: []ContextPath{{Kind: "store", Path: "/var/lib/bootwright/contexts/lab", Present: true}}}
			})
			h.binder.heldErr = secretstore.Failure(code, "secret metadata is invalid or incompatible")
			presented := destroyConfirmationOf(t, h)
			warnings := warnedOf(presented.Warnings, planAccessOutlivesDestroy.Code)
			if len(warnings) != 1 || !strings.Contains(warnings[0], "/var/lib/bootwright/contexts/lab/secrets") || !strings.Contains(warnings[0], "completion refuses") || strings.Contains(warnings[0], "kubeconfig") {
				t.Fatalf("the preview warned %v", presented.Warnings)
			}
			_, err := destroy(h)
			if !diagnosed(err, "secret."+code) || len(h.capability.destroys) == 0 || len(kept(h)) != 1 {
				t.Fatalf("the destroy = %s after the inverses %v, kept %v", messagesOf(err), h.capability.destroys, kept(h))
			}
		})
	}
}

// An entry that reaches custody after the removal froze refuses its
// completion before any withdrawal, naming it.
func TestAnEntryOutsideTheFrozenSetFailsTheCompletionBeforeAnyWithdrawal(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	planted := false
	h.capability.destroyHold = func(string) {
		if !planted {
			planted = true
			h.binder.produced["intruder/kubeconfig"] = "planted after the freeze"
		}
	}
	_, err := destroy(h)
	if !planted || !diagnosed(err, engineRecordsDamaged.Code) || !strings.Contains(messagesOf(err), "intruder/kubeconfig") || len(kept(h)) != 2 {
		t.Fatalf("planted %t, the destroy = %s, kept %v", planted, messagesOf(err), kept(h))
	}
}

type orphanKeeper struct{ *testCapability }

func (c orphanKeeper) Keeps(reconciliation.Block) (KeptEntry, bool, error) {
	return KeptEntry{Block: "earlier-install", Name: "kubeconfig"}, true, nil
}

func (c orphanKeeper) Keep(context.Context, Execution) (KeptCopy, error) {
	return KeptCopy{State: KeptOffered, Produced: []Produced{{Name: "kubeconfig", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("kept-kubeconfig")})}}}, nil
}

// A whole removal freezes the entry a step keeps before it runs when no step
// of it produces that entry, so the copy it publishes is withdrawn at
// completion, with data-loss, instead of failing the completion.
func TestAKeptEntryOfAProducerOutsideTheRemovalIsFrozen(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "media")
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: orphanKeeper{h.capability}} })
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if _, err := destroy(h); !diagnosed(err, "authorize.missing") || len(h.capability.destroys) != 0 {
		t.Fatalf("an unauthorized destroy = %s after the inverses %v", messagesOf(err), h.capability.destroys)
	}
	if err := destroyWith(h, reconciliation.AuthorizationDataLoss); err != nil || len(kept(h)) != 0 || len(h.capability.destroys) == 0 {
		t.Fatalf("the destroy = %s, kept %v after the inverses %v", messagesOf(err), kept(h), h.capability.destroys)
	}
}

// The replacement of a failed staged destroy withdraws the custody of a step
// the replaced destroy took back only as that destroy froze it: an entry it
// did not freeze refuses the completion before any withdrawal.
func TestAReplacedStagedDestroyWithdrawsOnlyTheCarriedStepsFrozenCustody(t *testing.T) {
	t.Parallel()
	for name, planted := range map[string]bool{"frozen": false, "planted": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{
				stagedDefinition("alpha", reconciliation.StageInfrastructureServices),
				stagedDefinition("bravo", reconciliation.StageClusters, "alpha"),
				stagedDefinition("charlie", reconciliation.StageClusters, "bravo"),
			})
			h.capability.outcomes = []Result{changedWithKubeconfig(), changedWithKubeconfig(), changedWithKubeconfig()}
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
			request := DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}
			if _, err := h.service.Destroy(context.Background(), request); err == nil || !slices.Contains(h.capability.destroys, "charlie") {
				t.Fatalf("the seeded failed staged destroy = %v after %v", err, h.capability.destroys)
			}
			h.capability.outcomes = nil
			if planted {
				h.binder.produced["charlie/intruder"] = "planted after the freeze"
			}
			_, err := h.service.Destroy(context.Background(), request)
			if _, replacement := currentRecord(t, h); slices.Contains(planIDs(replacement), "charlie") {
				t.Fatalf("the replacement plans %v", planIDs(replacement))
			}
			switch {
			case planted && (!diagnosed(err, engineRecordsDamaged.Code) || !strings.Contains(messagesOf(err), "charlie/intruder") || len(kept(h)) != 4):
				t.Fatalf("the replacement = %s, kept %v", messagesOf(err), kept(h))
			case !planted && (err != nil || !slices.Equal(kept(h), []string{"alpha/kubeconfig=" + producedCanary})):
				t.Fatalf("the replacement = %s, kept %v", messagesOf(err), kept(h))
			}
		})
	}
}

type unreadableKeeper struct{ *testCapability }

func (c unreadableKeeper) Keeps(reconciliation.Block) (KeptEntry, bool, error) {
	return KeptEntry{Block: "install", Name: "kubeconfig"}, true, nil
}

func (c unreadableKeeper) Keep(context.Context, Execution) (KeptCopy, error) {
	return KeptCopy{State: KeptUnofferable, Path: "/srv/work/.bootwright-kubeconfig", Reason: "not-regular"}, nil
}

// A kept copy that cannot be read whole refuses the removal that would delete
// it before its inverse runs, naming its path.
func TestKeepRefusesAnUnreadableCopyBeforeTheRemoval(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: unreadableKeeper{h.capability}} })
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	_, err := destroy(h)
	if !diagnosed(err, destroyKeepUnreadable.Code) || !strings.Contains(messagesOf(err), "/srv/work/.bootwright-kubeconfig") {
		t.Fatalf("the destroy = %s", messagesOf(err))
	}
	if len(h.capability.destroys) != 0 || len(kept(h)) != 0 {
		t.Fatalf("the inverse ran on %v, kept %v", h.capability.destroys, kept(h))
	}
}

// A keyring whose listing cannot be read cannot prove a frozen pending
// candidate absent, so the destroy that would withdraw it refuses as a held
// one does; and a pending candidate no step of the plan produces, withdrawn
// as an orphan, refuses too.
func TestAPendingCredentialRefusesUnlistedOrOrphaned(t *testing.T) {
	t.Parallel()
	t.Run("unlisted", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "install")
		h.capability.outputAt = map[string]string{"install": reconciliation.LocationController}
		h.capability.outcomes = []Result{changedWithKubeconfig()}
		if _, err := apply(h); err != nil {
			t.Fatal(err)
		}
		h.capability.mutex.Lock()
		h.capability.outputs["install"] = append(h.capability.outputs["install"], "admin-password-update")
		h.capability.mutex.Unlock()
		h.binder.heldErr = secretstore.Failure("store.corrupt", "secret metadata is invalid or incompatible")
		_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
		if !diagnosed(err, engineCredentialPending.Code) || !strings.Contains(messagesOf(err), "install/admin-password-update") || len(h.capability.destroys) != 0 {
			t.Fatalf("the destroy = %s after the inverses %v", messagesOf(err), h.capability.destroys)
		}
	})
	t.Run("orphaned", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "install")
		h.capability.outcomes = []Result{changedWithKubeconfig()}
		if _, err := apply(h); err != nil {
			t.Fatal(err)
		}
		h.binder.produced["gone/admin-password-update"] = "a candidate whose producer this plan does not hold"
		_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
		if !diagnosed(err, engineCredentialPending.Code) || !strings.Contains(messagesOf(err), "gone/admin-password-update") || len(h.capability.destroys) != 0 {
			t.Fatalf("the destroy = %s after the inverses %v", messagesOf(err), h.capability.destroys)
		}
	})
}
