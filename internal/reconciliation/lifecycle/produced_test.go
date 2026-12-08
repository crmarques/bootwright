package lifecycle

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

const producedCanary = "apiVersion: v1\nkind: Config\n# kubeconfig-canary-4f2a9c\n"

func producedKubeconfig() []Produced {
	return []Produced{{Name: "kubeconfig", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(producedCanary)})}}
}

func changedWithKubeconfig() Result {
	return Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}
}

// blockState reads one block's durable state in the context's current
// operation, as a later invocation would.
func blockState(t *testing.T, h *harness, block string) reconciliation.BlockState {
	t.Helper()
	ctx := context.Background()
	store := operationstore.New(h.workspace.area, h.workspace.logArea, time.Now)
	index, err := store.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Block(ctx, index.Current, block)
	if err != nil {
		t.Fatal(err)
	}
	return record.State
}

func apply(h *harness) (*OperationResult, error) {
	return h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
}

func destroy(h *harness) (*OperationResult, error) {
	return h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
}

func kept(h *harness) []string { return h.binder.producedEntries() }

func TestProducedMaterialIsInCustodyBeforeTheBlockIsDone(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	var atPublication reconciliation.BlockState
	h.binder.kill = func(point string) error {
		if point == "publish produced material" {
			atPublication = blockState(t, h, "install")
		}
		return nil
	}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if atPublication != reconciliation.BlockRunning {
		t.Fatalf("the block was %q when its material entered custody, want running", atPublication)
	}
	if state := blockState(t, h, "install"); state != reconciliation.BlockDone || !slices.Equal(kept(h), []string{"install/kubeconfig=" + producedCanary}) {
		t.Fatalf("the block is %s with custody %v", state, kept(h))
	}
}

// A publication that fails leaves a proved effect whose access custody does
// not hold, so the block is neither done nor failed but unknown: the
// continuation observes it again and captures what the observation proves.
func TestAFailedPublicationLeavesTheAttemptUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	refusal := secretstore.Failure("store.conflict", "secret publication was not committed")
	h.binder.produceErr = refusal
	result, err := apply(h)
	if !reports(err, refusal) || result.Receipt.State != string(reconciliation.OperationUnknown) {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	if state := blockState(t, h, "install"); state != reconciliation.BlockUnknown || len(kept(h)) != 0 {
		t.Fatalf("the block is %s with custody %v", state, kept(h))
	}
	h.binder.produceErr = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
	if _, err := apply(h); err != nil || blockState(t, h, "install") != reconciliation.BlockDone || !slices.Equal(kept(h), []string{"install/kubeconfig=" + producedCanary}) {
		t.Fatalf("the continuation did not capture: %v, custody %v", err, kept(h))
	}
	if !slices.Equal(h.capability.calls, []string{"apply:install", "observe:install"}) {
		t.Fatalf("calls %v", h.capability.calls)
	}
}

// A destroy that follows a failed publication resolves the installation by
// the apply's own observation (D123) and captures its access before any
// inverse runs, so the
// media block's inverse, which deletes the installer's copy, never runs while
// custody holds none, and a removal that then stops keeps the only access.
func TestADestroyAfterAFailedPublicationCapturesBeforeAnyInverse(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("cluster-media-sno", reconciliation.StageClusters),
		stagedDefinition("machine-sno-01", reconciliation.StageMachines),
		stagedDefinition("cluster-install-sno", reconciliation.StageClusters, "cluster-media-sno", "machine-sno-01"),
	})
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 1 })
	changed := Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}
	h.capability.outcomeFor = map[string]Result{"cluster-media-sno": changed, "machine-sno-01": changed, "cluster-install-sno": changedWithKubeconfig()}
	refusal := secretstore.Failure("store.conflict", "secret publication was not committed")
	h.binder.produceErr = refusal
	if _, err := apply(h); !reports(err, refusal) || len(kept(h)) != 0 {
		t.Fatalf("apply = %v with custody %v", err, kept(h))
	}
	h.binder.produceErr = nil
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
	h.capability.outcomes = []Result{changed, changed, {Outcome: reconciliation.OutcomeFailed}}
	access := []string{"cluster-install-sno/kubeconfig=" + producedCanary}
	heldAtInverse := map[string][]string{}
	h.capability.destroyHold = func(block string) { heldAtInverse[block] = kept(h) }
	result, err := destroy(h)
	if err == nil || result.Receipt.State != string(reconciliation.OperationFailed) || !slices.Equal(h.capability.destroys, []string{"cluster-install-sno", "cluster-media-sno", "machine-sno-01"}) {
		t.Fatalf("destroy = %+v, %v after removing %v", result, err, h.capability.destroys)
	}
	if !slices.Equal(h.capability.observes, []string{"cluster-install-sno"}) || !slices.Equal(heldAtInverse["cluster-install-sno"], access) || !slices.Equal(heldAtInverse["cluster-media-sno"], access) {
		t.Fatalf("observed %v; custody at each inverse %v", h.capability.observes, heldAtInverse)
	}
	if !slices.Equal(kept(h), access) || !slices.Equal(h.binder.journal, []string{"produce cluster-install-sno"}) {
		t.Fatalf("the stopped removal kept %v after %v", kept(h), h.binder.journal)
	}
}

func TestACancelledPublicationLeavesItUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{changedWithKubeconfig()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.binder.kill = func(point string) error {
		if point == "publish produced material" {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted capture completed")
	}
	if state := blockState(t, h, "install"); state != reconciliation.BlockUnknown || len(kept(h)) != 0 {
		t.Fatalf("the block is %s with custody %v", state, kept(h))
	}
}

// A resolution that proves an apply's block complete captures what its
// observation offers before it records the block done; one whose publication
// fails leaves the block unknown, so the next invocation observes it again.
// The observation ran, so the failure is custody's: the resolution records no
// observation failure, status never says the observation could not run, and
// the refusal is custody's own, diagnosed or not.
func TestAResolutionProvingCompletionPublishesAndAFailedPublicationStaysUnknown(t *testing.T) {
	t.Parallel()
	diagnosed := secretstore.Failure("store.conflict", "secret publication was not committed")
	undiagnosed := errors.New("secret publication was lost")
	for _, refusal := range []error{nil, diagnosed, undiagnosed} {
		h := newHarness(t, "install")
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
		if _, err := apply(h); err == nil {
			t.Fatal("an unknown outcome completed")
		}
		h.binder.produceErr = refusal
		h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
		result, err := apply(h)
		if refusal == nil {
			if err != nil || blockState(t, h, "install") != reconciliation.BlockDone || len(kept(h)) != 1 {
				t.Fatalf("resolution = %+v, %v with custody %v", result, err, kept(h))
			}
			continue
		}
		// An undiagnosed custody failure escapes as the internal failure it
		// was, never as the unresolved diagnosis an observation would give.
		refused := reports(err, diagnosed)
		if refusal == undiagnosed {
			got := diagnostics.Of(err)
			refused = len(got) > 0 && got[0].Code == "engine.escaped"
		}
		if !refused || blockState(t, h, "install") != reconciliation.BlockUnknown || len(kept(h)) != 0 || result.Receipt.State != string(reconciliation.OperationUnknown) {
			t.Fatalf("a failed publication resolved %+v, %+v with custody %v", result, diagnostics.Of(err), kept(h))
		}
		if recorded := settlingResolution(t, h, "install").Failure; recorded != nil {
			t.Fatalf("a failed publication recorded the observation failure %+v", recorded)
		}
		status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
		if err != nil || status.Lifecycle == nil {
			t.Fatalf("status = %+v (%v)", status, err)
		}
		for _, reported := range status.Lifecycle.Blocks {
			if reported.Unresolved != nil && strings.HasPrefix(reported.Unresolved.Reason, "its observation could not run") {
				t.Fatalf("status says %+v after a failed publication", reported.Unresolved)
			}
		}
	}
}

// A removal never captures: neither what its attempt offers nor what its
// removal observation offers, so only the apply's publication ever reaches
// custody.
func TestADestroyNeverCaptures(t *testing.T) {
	t.Parallel()
	removalOffer := func() []Produced {
		return []Produced{{Name: "kubeconfig", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("offered by the removal")})}}
	}
	for _, resolved := range []bool{false, true} {
		h := newHarness(t, "install")
		h.capability.outcomes = []Result{changedWithKubeconfig(), {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`), Produced: removalOffer()}}
		if resolved {
			h.capability.outcomes[1] = Result{Outcome: reconciliation.OutcomeUnknown, Produced: removalOffer()}
		}
		if _, err := apply(h); err != nil {
			t.Fatal(err)
		}
		var withdrawn []string
		h.binder.kill = func(point string) error {
			if point == "withdraw produced material" {
				withdrawn = kept(h)
			}
			return nil
		}
		_, err := destroy(h)
		if resolved {
			if err == nil {
				t.Fatal("an unknown removal completed")
			}
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: removalOffer()}}
			_, err = destroy(h)
		}
		if err != nil {
			t.Fatal(err)
		}
		if resolved && !slices.Contains(h.capability.calls, "observe-removal:install") {
			t.Fatalf("calls %v", h.capability.calls)
		}
		if !slices.Equal(h.binder.journal, []string{"produce install", "withdraw install/kubeconfig"}) || !slices.Equal(withdrawn, []string{"install/kubeconfig=" + producedCanary}) || len(kept(h)) != 0 {
			t.Fatalf("custody journal %v, withdrew %v, kept %v", h.binder.journal, withdrawn, kept(h))
		}
	}
}

// A fresh destroy over an apply that never proved its block resolves that
// block first by the apply's observation (D123), so a completion it proves is
// captured like the apply's own before the removal withdraws it.
func TestAFreshDestroyCapturesWhatItsResolutionOfTheApplyProves(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.declare("install", "kubeconfig")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
	if _, err := destroy(h); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.capability.calls, "observe:install") || !slices.Equal(h.binder.journal, []string{"produce install", "withdraw install/kubeconfig"}) || len(kept(h)) != 0 {
		t.Fatalf("calls %v, custody journal %v, kept %v", h.capability.calls, h.binder.journal, kept(h))
	}
}

func TestACompletedRemovalWithdrawsEveryEntryBeforeReleasingReservations(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install", "media")
	h.capability.reservations = []infrastructureservices.HostReservation{{Context: testContextName, Kind: "artifact-server", Service: "install", Keys: []string{"socket:192.0.2.1:8443"}}}
	h.capability.outcomes = []Result{changedWithKubeconfig(), {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`), Produced: []Produced{{Name: "password", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("secret")})}}}}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if len(kept(h)) != 2 || len(h.workspace.reservations) == 0 {
		t.Fatalf("the apply kept %v and reserved %v", kept(h), h.workspace.reservations)
	}
	var reservedAtWithdrawal int
	h.binder.kill = func(point string) error {
		if point == "withdraw produced material" {
			reservedAtWithdrawal = len(h.workspace.reservations)
		}
		return nil
	}
	if _, err := destroy(h); err != nil {
		t.Fatal(err)
	}
	if reservedAtWithdrawal == 0 || len(kept(h)) != 0 || len(h.workspace.reservations) != 0 || h.binder.journal[len(h.binder.journal)-1] != "withdraw install/kubeconfig media/password" {
		t.Fatalf("reserved at withdrawal %d, kept %v, reserved %v, journal %v", reservedAtWithdrawal, kept(h), h.workspace.reservations, h.binder.journal)
	}
	if !sameEvidence(h.workspace.evidence, pristineEvidence(t)) {
		t.Fatalf("the completed removal left evidence %s", h.workspace.evidence)
	}
}

// Removal runs dependents first, so the installation's inverse is done before
// the block its work area belongs to. A removal that stops there has not
// completed, and the access it would leave behind is the only one: custody
// keeps it.
func TestAStoppedDestroyKeepsTheAccess(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("media", reconciliation.StageClusters),
		stagedDefinition("install", reconciliation.StageClusters, "media"),
	})
	h.capability.outcomeFor = map[string]Result{"media": {Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}, "install": changedWithKubeconfig()}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomeFor = nil
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}, {Outcome: reconciliation.OutcomeFailed}}
	result, err := destroy(h)
	if err == nil || result.Receipt.State != string(reconciliation.OperationFailed) || !slices.Equal(h.capability.destroys, []string{"install", "media"}) {
		t.Fatalf("destroy = %+v, %v after removing %v", result, err, h.capability.destroys)
	}
	if blockState(t, h, "install") != reconciliation.BlockDone || !slices.Equal(kept(h), []string{"install/kubeconfig=" + producedCanary}) || slices.ContainsFunc(h.binder.journal, func(entry string) bool { return strings.HasPrefix(entry, "withdraw") }) {
		t.Fatalf("the stopped removal kept %v after %v", kept(h), h.binder.journal)
	}
}

// A removal whose record reads done but whose withdrawal failed has not
// finished: its evidence stays short of pristine, and the next invocation of
// either verb finalizes it, withdrawing what it left.
func TestAFinalizationWithdrawsWhatAnInterruptedRemovalLeft(t *testing.T) {
	t.Parallel()
	for _, verb := range []reconciliation.Verb{reconciliation.Destroy, reconciliation.Apply} {
		t.Run(string(verb), func(t *testing.T) {
			h := newHarness(t, "install")
			h.capability.outcomes = []Result{changedWithKubeconfig()}
			if _, err := apply(h); err != nil {
				t.Fatal(err)
			}
			refusal := secretstore.Failure("store.conflict", "secret publication was not committed")
			h.binder.withdrawErr = refusal
			if _, err := destroy(h); !reports(err, refusal) {
				t.Fatalf("the interrupted removal returned %v", err)
			}
			if len(kept(h)) != 1 || sameEvidence(h.workspace.evidence, pristineEvidence(t)) || len(h.workspace.reservations) == 0 && len(h.capability.reservations) != 0 {
				t.Fatalf("the interrupted removal left custody %v and evidence %s", kept(h), h.workspace.evidence)
			}
			h.binder.withdrawErr = nil
			var err error
			if verb == reconciliation.Destroy {
				_, err = destroy(h)
			} else {
				_, err = apply(h)
			}
			if err != nil && verb == reconciliation.Destroy {
				t.Fatal(err)
			}
			if len(kept(h)) != 0 || !slices.Equal(h.binder.journal, []string{"produce install", "withdraw install/kubeconfig"}) {
				t.Fatalf("the %s finalization left custody %v after %v (%v)", verb, kept(h), h.binder.journal, err)
			}
		})
	}
}

// Produced material is confidential: no operation record, log, evidence,
// adapter output or diagnostic carries its bytes, whether it entered custody
// or its publication failed.
func TestProducedMaterialNeverReachesRecordsLogsOrAdapterOutput(t *testing.T) {
	t.Parallel()
	for _, failing := range []bool{false, true} {
		h := newHarness(t, "install")
		h.capability.outcomes = []Result{changedWithKubeconfig()}
		if failing {
			h.binder.produceErr = secretstore.Failure("store.conflict", "secret publication was not committed")
		}
		progress := &testProgress{}
		h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
		_, err := apply(h)
		canary := []byte("kubeconfig-canary-4f2a9c")
		for _, area := range []*memoryArea{h.workspace.area, h.workspace.runArea} {
			for name, data := range area.clone().files {
				if bytes.Contains(data, canary) {
					t.Fatalf("%s carries produced material", name)
				}
			}
		}
		if bytes.Contains(h.workspace.evidence, canary) || strings.Contains(strings.Join(progress.reported(), "\n"), string(canary)) {
			t.Fatal("the evidence or the progress carries produced material")
		}
		for _, reported := range diagnostics.Of(err) {
			if strings.Contains(reported.Message+reported.Remediation, string(canary)) {
				t.Fatal("a diagnostic carries produced material")
			}
		}
		if failing && !logHas(h, "custody-failed") {
			t.Fatal("a failed publication logged no diagnosis")
		}
	}
}

// reports tells whether err carries the diagnosis refusal carries.
func reports(err, refusal error) bool {
	want := diagnostics.Of(refusal)[0]
	return slices.ContainsFunc(diagnostics.Of(err), func(found diagnostics.Diagnostic) bool {
		return found.Code == want.Code && found.Message == want.Message
	})
}

func logHas(h *harness, event string) bool {
	for name, data := range h.workspace.logArea.clone().files {
		if strings.HasSuffix(name, ".jsonl") && bytes.Contains(data, []byte(`"event":"`+event+`"`)) {
			return true
		}
	}
	return false
}

func pristineEvidence(t *testing.T) []byte {
	t.Helper()
	data, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// recordingKeeper keeps nothing and records the execution it is handed.
type recordingKeeper struct {
	executions []Execution
}

func (k *recordingKeeper) Keeps(block reconciliation.Block) (KeptEntry, bool, error) {
	return KeptEntry{Block: block.ID, Name: "kubeconfig"}, true, nil
}

func (k *recordingKeeper) Keep(_ context.Context, execution Execution) (KeptCopy, error) {
	k.executions = append(k.executions, execution)
	return KeptCopy{State: KeptAbsent}, nil
}

type dashboardKeeper struct {
	*testCapability
}

func (c dashboardKeeper) Keeps(block reconciliation.Block) (KeptEntry, bool, error) {
	return KeptEntry{Block: block.ID, Name: "dashboard"}, true, nil
}

func (c dashboardKeeper) Keep(context.Context, Execution) (KeptCopy, error) {
	return KeptCopy{State: KeptOffered, Produced: []Produced{{Name: "dashboard", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("dashboard-password")})}}}, nil
}

// A removal marks unproved whatever output its keeper hands over, a
// dashboard password as much as a kubeconfig, so a reveal of it warns.
func TestARemovalKeepsAnyOutputUnproved(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: dashboardKeeper{h.capability}} })
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := destroy(h); err == nil {
		t.Fatal("a failed removal completed")
	}
	if got := kept(h); !slices.Equal(got, []string{"install/dashboard (unproved)=dashboard-password"}) {
		t.Fatalf("custody after the removal = %v, want the dashboard password kept unproved", got)
	}
}

// A keep runs inside a destroy attempt but only observes, so it hands its
// keeper the attempt's execution marked read-only.
func TestAKeepRunsReadOnly(t *testing.T) {
	t.Parallel()
	keeper := &recordingKeeper{}
	execution := Execution{Operation: "op-x", Attempt: 1}
	if published, err := (Service{}).keep(context.Background(), nil, keeper, KeptEntry{Block: "install", Name: "kubeconfig"}, execution); err != nil || published {
		t.Fatalf("a keep finding nothing published %t (%v)", published, err)
	}
	if len(keeper.executions) != 1 || !keeper.executions[0].ReadOnly || !RunFor(keeper.executions[0], Invocation{}).ReadOnly {
		t.Fatalf("the keeper was handed %+v", keeper.executions)
	}
}

const clientCanary = "[client.rbd-canary]\n\tkey = AQBx57l5Y2FuYXJ5LWNsaWVudC1rZXk9PQ==\n"

func encodedForms(values ...string) []string {
	var forms []string
	for _, value := range values {
		raw := []byte(value)
		forms = append(forms, value, base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw),
			base64.URLEncoding.EncodeToString(raw), hex.EncodeToString(raw), strings.ToUpper(hex.EncodeToString(raw)))
	}
	return forms
}

func carriesForm(data []byte, forms []string) string {
	for _, form := range forms {
		if bytes.Contains(data, []byte(form)) {
			return form
		}
	}
	return ""
}

// The receipt, every record and log of the operation and its runs, the
// evidence, the progress and the diagnostics carry no form of produced
// material, encoded or not.
func TestApplyReceiptAndRunLogCarryNoProducedMaterial(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`),
		Produced: []Produced{{Name: "client", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(clientCanary)})}}}}
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	result, err := apply(h)
	if err != nil || !slices.Equal(kept(h), []string{"install/client=" + clientCanary}) {
		t.Fatalf("apply = %v with custody %v", err, kept(h))
	}
	forms := encodedForms(clientCanary, "AQBx57l5Y2FuYXJ5LWNsaWVudC1rZXk9PQ==")
	receipt, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if form := carriesForm(receipt, forms); form != "" {
		t.Fatalf("the receipt carries %q", form)
	}
	logs := 0
	for _, area := range []*memoryArea{h.workspace.area, h.workspace.logArea, h.workspace.runArea} {
		for name, data := range area.clone().files {
			if area == h.workspace.logArea {
				logs++
			}
			if form := carriesForm(data, forms); form != "" {
				t.Fatalf("%s carries %q", name, form)
			}
		}
	}
	if logs == 0 {
		t.Fatal("the operation wrote no log, so the scan proves nothing about it")
	}
	if form := carriesForm(append(h.workspace.evidence, strings.Join(progress.reported(), "\n")...), forms); form != "" {
		t.Fatalf("the evidence or the progress carries %q", form)
	}
	for _, reported := range diagnostics.Of(err) {
		if form := carriesForm([]byte(reported.Message+reported.Remediation), forms); form != "" {
			t.Fatalf("a diagnostic carries %q", form)
		}
	}
}

// A recapture keeps the identity of the effect its block proved: one that
// presents another, as a reinstalled cluster's new authority does, refuses
// engine.recapture-mismatch and leaves custody holding the original, while one of the
// same identity replaces the bytes.
func TestARecaptureOfAnotherIdentityRefusesBetweenAttempts(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.identity = func(_ string, material secrets.Material) string {
		value, _ := material.Part(secrets.ValuePart)
		return strings.SplitN(string(value), "\n", 2)[0]
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	h.binder.produced = map[string]string{"install/kubeconfig": "authority-a\nfirst"}
	h.binder.identities = map[string]string{"install/kubeconfig": "authority-a"}
	observed := func(value string) []Observation {
		return []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`),
			Produced: []Produced{{Name: "kubeconfig", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})}}}}
	}
	h.capability.observations = observed("authority-b\nsecond")
	_, err := apply(h)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.recapture-mismatch" || !strings.Contains(reported[0].Message, "another identity (authority-b)") {
		t.Fatalf("a recapture of another identity = %v", err)
	}
	if !slices.Equal(kept(h), []string{"install/kubeconfig=authority-a\nfirst"}) || blockState(t, h, "install") == reconciliation.BlockDone {
		t.Fatalf("custody %v and block %s after a refused recapture", kept(h), blockState(t, h, "install"))
	}
	h.capability.observations = observed("authority-a\nrecaptured")
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept(h), []string{"install/kubeconfig=authority-a\nrecaptured"}) {
		t.Fatalf("custody %v after a recapture of the same identity", kept(h))
	}
}

// A binder that wraps the port, as a counting double does, still runs the
// producer identity check: the port carries the produced reads, so no binder
// can skip it by lacking them.
func TestARecaptureThroughAWrappedBinderStillChecksItsIdentity(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.reconfigure(func(c *TestConfig) { c.Binder = &countingBinder{SecretBinder: h.service.binder} })
	h.capability.identity = func(_ string, material secrets.Material) string {
		value, _ := material.Part(secrets.ValuePart)
		return strings.SplitN(string(value), "\n", 2)[0]
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	h.binder.produced = map[string]string{"install/kubeconfig": "authority-a\nfirst"}
	h.binder.identities = map[string]string{"install/kubeconfig": "authority-a"}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`),
		Produced: []Produced{{Name: "kubeconfig", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("authority-b\nsecond")})}}}}
	_, err := apply(h)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.recapture-mismatch" || !strings.Contains(reported[0].Message, "another identity (authority-b)") {
		t.Fatalf("a recapture of another identity through a wrapped binder = %v", err)
	}
	if !slices.Equal(kept(h), []string{"install/kubeconfig=authority-a\nfirst"}) {
		t.Fatalf("custody %v after a refused recapture", kept(h))
	}
}

// A producer that presents its output's identity beside the material, as a
// Ceph output presents its cluster's fsid and principal, has custody record
// it: a recapture presenting another refuses engine.recapture-mismatch and leaves the
// original, one presenting the same replaces the bytes, and a proved entry
// recorded with no identity is replaced by none.
func TestARecordedRecaptureIdentityRefusesAnotherBetweenAttempts(t *testing.T) {
	t.Parallel()
	observed := func(value, identity string) []Observation {
		return []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`),
			Produced: []Produced{{Name: "client", Identity: identity, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})}}}}
	}
	pending := func(identity string) *harness {
		h := newHarness(t, "install")
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
		if _, err := apply(h); err == nil {
			t.Fatal("an unknown outcome completed")
		}
		h.binder.produced = map[string]string{"install/client": "first"}
		h.binder.identities = map[string]string{"install/client": identity}
		return h
	}
	h := pending("cluster fsid a as client.lab")
	h.capability.observations = observed("other cluster", "cluster fsid b as client.lab")
	_, err := apply(h)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.recapture-mismatch" || !strings.Contains(reported[0].Message, "another identity (cluster fsid b as client.lab)") {
		t.Fatalf("a recapture of another identity = %v", err)
	}
	if !slices.Equal(kept(h), []string{"install/client=first"}) || h.binder.identities["install/client"] != "cluster fsid a as client.lab" || blockState(t, h, "install") == reconciliation.BlockDone {
		t.Fatalf("custody %v and block %s after a refused recapture", kept(h), blockState(t, h, "install"))
	}
	h.capability.observations = observed("rotated", "cluster fsid a as client.lab")
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept(h), []string{"install/client=rotated"}) {
		t.Fatalf("custody %v after a recapture of the same identity", kept(h))
	}
	h = pending("")
	h.capability.observations = observed("recorded", "cluster fsid b as client.lab")
	if _, err := apply(h); firstCode(err) != "engine.recapture-mismatch" || !slices.Equal(kept(h), []string{"install/client=first"}) {
		t.Fatalf("a proved entry with no identity was replaced: %v, custody %v", diagnostics.Of(err), kept(h))
	}
}
