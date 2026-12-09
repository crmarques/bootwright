package installation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func markerPrepared(t *testing.T, request Request, block reconciliation.Block) []json.RawMessage {
	t.Helper()
	marker, err := MarkerFor(request, block.RequestDigest)
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(string(marker))
	return []json.RawMessage{json.RawMessage(`{"marker":` + string(quoted) + `}`)}
}

func physicalSource(t *testing.T) Request {
	t.Helper()
	request := pinnedRequest(t, subscriptionSourceCatalog())
	request.Target.Physical = true
	return request
}

// The apply records decide one closed answer: no registration answers skip, a
// recorded marker proof guest, a Bootwright-created guest disk whose installer
// registered from its subscription source probe within the frozen wait, a
// physical one skip with its consumer kept, any other skip with its consumer
// absent, and --unregistered skip with its consumer absent by that statement.
func TestARegisteringInstallationAnswersItsRegistrationShapeFromItsRecords(t *testing.T) {
	registering := pinnedRequest(t, labCatalog(registeringProfile(), rhelEntitlement()))
	source := pinnedRequest(t, subscriptionSourceCatalog())
	consumer := func(request Request) string { return consumerEffect(request, reconciliation.RecordedGuest, 0).Key() }
	for name, test := range map[string]struct {
		request    Request
		prepared   bool
		relaxation string
		want       reconciliation.Recorded
	}{
		"not registering":               {request: pinnedRequest(t, labCatalog()), want: reconciliation.Recorded{Answer: reconciliation.RecordedSkip}},
		"marker proved":                 {request: registering, prepared: true, want: reconciliation.Recorded{Answer: reconciliation.RecordedGuest}},
		"never proved":                  {request: registering, want: reconciliation.Recorded{Answer: reconciliation.RecordedSkip, Absent: []string{consumer(registering)}}},
		"source on a guest disk":        {request: source, want: reconciliation.Recorded{Answer: reconciliation.RecordedProbe, WaitSeconds: 600}},
		"source proved":                 {request: source, prepared: true, want: reconciliation.Recorded{Answer: reconciliation.RecordedGuest}},
		"source on a physical target":   {request: physicalSource(t), want: reconciliation.Recorded{Answer: reconciliation.RecordedSkip}},
		"unregistered by the operator":  {request: source, prepared: true, relaxation: lifecycle.Unregistered, want: reconciliation.Recorded{Answer: reconciliation.RecordedSkip, Absent: []string{consumer(source)}}},
		"unregistered and never proved": {request: registering, relaxation: lifecycle.Unregistered, want: reconciliation.Recorded{Answer: reconciliation.RecordedSkip, Absent: []string{consumer(registering)}}},
	} {
		t.Run(name, func(t *testing.T) {
			block := registeringBlock(t, test.request)
			block.Relaxation = test.relaxation
			var records lifecycle.RemovalRecords
			if test.prepared {
				records.Preparations = markerPrepared(t, test.request, block)
			}
			shape, err := New(nil).RecordedShape(block, records)
			if err != nil || shape.Answer != test.want.Answer || shape.WaitSeconds != test.want.WaitSeconds || !slices.Equal(shape.Absent, test.want.Absent) {
				t.Fatalf("the shape = %+v (%v), want %+v", shape, diagnostics.Of(err), test.want)
			}
		})
	}
}

// Each shape renders its own removal: guest is the removal of a completed
// apply, byte for byte; probe starts the installed disk and powers it off;
// skip runs no power and no unregistration. The consumer is removed by a guest
// read and kept, naming the Machine and the Satellite, otherwise; each shape
// freezes its own plan digest.
func TestEachRegistrationShapeRendersItsOwnRemoval(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	block := registeringBlock(t, request)
	plain, err := New(nil).Removal(context.Background(), block)
	if err != nil {
		t.Fatal(err)
	}
	consumerOf := func(removal lifecycle.Removal) reconciliation.LocatedEffect {
		index := slices.IndexFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
			return effect.Location == "external/"+request.Registration.EntitlementRef
		})
		if index < 0 {
			t.Fatalf("the removal %+v locates no consumer", removal.Effects)
		}
		return removal.Effects[index]
	}
	digests := map[string]string{}
	for _, test := range []struct {
		answer      string
		description string
		groups      []string
		power       bool
		consumer    reconciliation.Disposition
	}{
		{reconciliation.RecordedGuest, "unregister rhel-01 from its subscription service and remove its installer media",
			[]string{"unregister-subscription", "remove-published", "verify-absence"}, true, reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}},
		{reconciliation.RecordedProbe, "read the marker of rhel-01 within 600 seconds, unregister the installer's consumer when the marker proves it, and remove its installer media",
			[]string{"probe-guest", "unregister-subscription", "remove-published", "verify-absence"}, true,
			reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedUnprovedOwner, Exit: "this step's probe removes it when rhel-01 answers with this installation's marker within 600 seconds"}},
		{reconciliation.RecordedSkip, "remove the installer media of rhel-01 without reading its guest, whose apply never proved its install marker",
			[]string{"remove-published", "verify-absence"}, false,
			reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedUnprovedOwner, Exit: "remove host rhel-01 from Satellite satellite.example.test with the Satellite's own tools before the next apply"}},
	} {
		recorded := reconciliation.Recorded{Answer: test.answer}
		if test.answer == reconciliation.RecordedProbe {
			recorded.WaitSeconds = 600
		}
		removal, err := New(nil).ShapedRemoval(context.Background(), block, recorded)
		if err != nil {
			t.Fatal(err)
		}
		unregisters := slices.Contains(removal.Impacts, "unregister-subscription rhel-01")
		handWritten := slices.ContainsFunc(removal.Impacts, func(impact string) bool { return strings.HasPrefix(impact, "power-") })
		if removal.Description != test.description || !slices.Equal(groupIDs(removal.Groups), test.groups) || unregisters != test.power || handWritten || !slices.IsSorted(removal.Impacts) {
			t.Errorf("%s renders %q, groups %v and impacts %v", test.answer, removal.Description, groupIDs(removal.Groups), removal.Impacts)
		}
		consumer := consumerOf(removal)
		if !consumer.Disposition.Equal(test.consumer) || consumer.Object != "the subscription consumer of rhel-01 on Satellite satellite.example.test" || consumer.Class != reconciliation.EffectCredential {
			t.Errorf("%s keeps the consumer as %s", test.answer, consumer.Line())
		}
		if test.answer == reconciliation.RecordedGuest && (removal.Description != plain.Description || !slices.Equal(removal.Impacts, plain.Impacts) || !slices.EqualFunc(withoutMedia(request, removal.Effects), plain.Effects, reconciliation.LocatedEffect.Equal)) {
			t.Errorf("the guest shape %+v is not the removal of a completed apply %+v", removal, plain)
		}
		definition := block.BlockDefinition
		definition.ID, definition.Kind, definition.Implementation, definition.Stage, definition.ContentDigest = "os-install-rhel-01", Kind, Implementation, reconciliation.StageMachines, ContentDigest()
		definition.Description, definition.Impacts, definition.Groups, definition.Consumes = removal.Description, removal.Impacts, removal.Groups, []string{}
		plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{definition})
		if err != nil {
			t.Fatalf("%s: %v", test.answer, diagnostics.Of(err))
		}
		digest, _ := plan.Digest()
		digests[digest] = test.answer
	}
	if len(digests) != 3 {
		t.Errorf("the three shapes freeze %d plan digests", len(digests))
	}
	released, ok, err := New(nil).Unregistered(context.Background(), block)
	if err != nil || !ok || !strings.Contains(released.Description, "--unregistered") || consumerOf(released).Disposition.Kind != reconciliation.DispositionAbsent ||
		slices.Contains(released.Impacts, "power-on rhel-01") {
		t.Fatalf("the --unregistered removal = %+v (%v)", released, err)
	}
}

// A probe's run reads only its frozen block: it sends the frozen wait and
// records its receipt; the capability has no power transition of its own, so
// the engine's session owns every start and stop.
func TestAProbeRunsOnItsFrozenWaitAndRecordsItsReceiptWithoutPower(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	for _, test := range []struct {
		answer   string
		wait     int
		receipts int
	}{
		{reconciliation.RecordedProbe, 900, 1},
		{reconciliation.RecordedSkip, 0, 0},
		{reconciliation.RecordedGuest, 0, 1},
	} {
		execution := encryptionExecution(t, request, nil)
		execution.Block.Object, execution.Attempt = request.Identity.Object, 1
		execution.Block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: test.answer, WaitSeconds: test.wait}}
		var receipts []json.RawMessage
		execution.PrepareRemoval = func(_ context.Context, receipt json.RawMessage) error {
			receipts = append(receipts, receipt)
			return nil
		}
		registration := RegistrationEvidence{}
		if test.answer == reconciliation.RecordedGuest {
			registration = RegistrationEvidence{Consumer: ownedConsumer, State: registrationUnregistered}
		}
		runner := removalRunner(t, registration)
		result, err := New(runner).Destroy(context.Background(), execution)
		if err != nil || len(runner.requests) != 1 || result.Outcome != reconciliation.OutcomeChanged {
			t.Fatalf("%s: the destroy = %+v, %v, adapter %+v", test.answer, result, diagnostics.Of(err), runner.requests)
		}
		values := runner.requests[0].MaterialValues
		wait, waits := values["probeSeconds"]
		if values["unregister"] != test.answer || waits != (test.answer == reconciliation.RecordedProbe) || waits && wait != "900" {
			t.Errorf("%s: the run is told %q with probeSeconds %q", test.answer, values["unregister"], wait)
		}
		if len(receipts) != test.receipts || test.receipts == 1 && string(receipts[0]) != string(result.Evidence) {
			t.Errorf("%s: the removal recorded %d receipts, want %d", test.answer, len(receipts), test.receipts)
		}
	}
}

// A removal that fails or cannot settle after it ran stops where it is: it
// returns the failure with no receipt and no settled outcome, and leaves the
// Machine's power to the engine session.
func TestAFailedRemovalRecordsNoReceiptAndLeavesPowerToTheEngine(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	failures := map[string]func(*fakeRunner, *lifecycle.Execution){
		"refused": func(runner *fakeRunner, _ *lifecycle.Execution) {
			runner.err = errors.New("unregistration refused after the guest started")
		},
		"receipt lost": func(_ *fakeRunner, execution *lifecycle.Execution) {
			execution.PrepareRemoval = func(context.Context, json.RawMessage) error { return errors.New("receipt custody lost") }
		},
	}
	for _, shape := range []string{reconciliation.RecordedProbe, reconciliation.RecordedGuest} {
		for name, fail := range failures {
			execution := encryptionExecution(t, request, nil)
			execution.Block.Object, execution.Attempt = request.Identity.Object, 1
			execution.Block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: shape, WaitSeconds: 600}}
			var receipts []json.RawMessage
			execution.PrepareRemoval = func(_ context.Context, receipt json.RawMessage) error {
				receipts = append(receipts, receipt)
				return nil
			}
			registration := RegistrationEvidence{}
			if shape == reconciliation.RecordedGuest {
				registration = RegistrationEvidence{Consumer: ownedConsumer, State: registrationUnregistered}
			}
			runner := removalRunner(t, registration)
			fail(runner, &execution)
			result, err := New(runner).Destroy(context.Background(), execution)
			if err == nil || result.Outcome == reconciliation.OutcomeChanged || len(result.Evidence) != 0 {
				t.Errorf("%s %s: the failed removal = %+v, %v", shape, name, result, err)
			}
			if len(receipts) != 0 {
				t.Errorf("%s %s: the failed removal recorded %d receipts", shape, name, len(receipts))
			}
		}
	}
}

type interruptingRunner struct {
	*fakeRunner
	interrupt context.CancelFunc
}

func (r interruptingRunner) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.interrupt()
	r.fakeRunner.requests = append(r.fakeRunner.requests, request)
	return lifecycle.RunResult{}, ctx.Err()
}

// An interrupt cancels the run's context while the removal runs; the removal
// returns the interruption with no receipt and no settled outcome, so the
// engine session returns the Machine to its found power.
func TestAnInterruptedRemovalRecordsNoReceipt(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	for _, shape := range []string{reconciliation.RecordedProbe, reconciliation.RecordedGuest} {
		execution := encryptionExecution(t, request, nil)
		execution.Block.Object, execution.Attempt = request.Identity.Object, 1
		execution.Block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: shape, WaitSeconds: 600}}
		receipts := 0
		execution.PrepareRemoval = func(context.Context, json.RawMessage) error { receipts++; return nil }
		ctx, interrupt := context.WithCancel(context.Background())
		result, err := New(interruptingRunner{removalRunner(t, RegistrationEvidence{}), interrupt}).Destroy(ctx, execution)
		interrupt()
		if err == nil || result.Outcome.Settled() || receipts != 0 {
			t.Errorf("%s: the interrupted removal = %+v, %v, receipts %d", shape, result, err, receipts)
		}
	}
}

// Under probe the guest is read only when it answers with this installation's
// marker, so either an unread registration or a released one proves the
// release; guest needs a released one and skip an unread one.
func TestOnlyAProbeAcceptsAnUnreadOrAReleasedRegistration(t *testing.T) {
	request := pinnedRequest(t, subscriptionSourceCatalog())
	unread := encode(t, Evidence{Absent: true, Postcondition: true, Request: fixtureDigest})
	released := encode(t, Evidence{Absent: true, Postcondition: true, Registration: RegistrationEvidence{Consumer: ownedConsumer, State: registrationUnregistered}, Request: fixtureDigest})
	for shape, want := range map[string][2]bool{
		reconciliation.RecordedProbe: {true, true},
		reconciliation.RecordedGuest: {false, true},
		reconciliation.RecordedSkip:  {true, false},
	} {
		for index, evidence := range [][]byte{unread, released} {
			if accepted := ValidateReleased(evidence, request, fixtureDigest, shape) == nil; accepted != want[index] {
				t.Errorf("%s accepts evidence %d: %v, want %v", shape, index, accepted, want[index])
			}
		}
	}
	owned := encode(t, Evidence{Absent: true, Postcondition: true, Registration: RegistrationEvidence{Consumer: ownedConsumer, State: registrationOwned}, Request: fixtureDigest})
	if ValidateReleased(owned, request, fixtureDigest, reconciliation.RecordedProbe) == nil {
		t.Error("a probe accepts a registration it still owns")
	}
}

func withoutMedia(request Request, effects []reconciliation.LocatedEffect) []reconciliation.LocatedEffect {
	media := mediaEffects(request)
	return slices.DeleteFunc(slices.Clone(effects), func(effect reconciliation.LocatedEffect) bool {
		return slices.ContainsFunc(media, func(held reconciliation.LocatedEffect) bool { return held.Key() == effect.Key() })
	})
}
