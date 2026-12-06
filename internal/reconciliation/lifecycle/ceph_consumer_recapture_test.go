package lifecycle_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// A Ceph consumer's external details present the cluster fsid and the
// principals its evidence names, and custody refuses details presenting
// another identity than it holds with engine.recapture-mismatch, keeping what
// it held, while details of the same identity replace them. The observation
// here is scripted: the consumer's own evaluation reads another fsid or
// principal set unknown before it offers details, so in production the
// identity is fixed by the owner, the cluster and the frozen request, and this
// guard detects no cluster bootstrapped again under its derived fsid.
func TestCustodyRefusesCephConsumerDetailsOfAnotherIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	block := ceph.ConsumerBlockID("df")
	definitions := []reconciliation.BlockDefinition{{ID: block, Description: "export Ceph consumer df", Stage: reconciliation.StageClusters, Kind: string(api.CephConsumer), Object: "df",
		Implementation: ceph.ConsumerImplementation, ContentDigest: strings.Repeat("c", 64), Request: json.RawMessage(`{"name":"df"}`)}}
	journey := lifecycle.NewScriptedJourney(t, definitions, map[string]lifecycle.Result{block: {Outcome: reconciliation.OutcomeUnknown}})
	details := func(fsid, value string) lifecycle.Observation {
		evidence, err := json.Marshal(ceph.ConsumerEvidence{FSID: fsid, Name: "df", Principals: map[string]map[string]string{"client.bw-df-health": {"mon": "allow r"}}, Ready: true})
		if err != nil {
			t.Fatal(err)
		}
		produced := []lifecycle.Produced{{Name: ceph.ConsumerOutput, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})}}
		if err := ceph.IdentifyConsumerDetails(produced, "df", evidence); err != nil {
			t.Fatal(err)
		}
		return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: evidence, Produced: produced}
	}
	apply := func() error {
		_, err := journey.Service.Apply(ctx, lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
		return err
	}
	if err := apply(); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	first := details("fsid-a", "first")
	journey.HoldingProduced(block, ceph.ConsumerOutput, "first", first.Produced[0].Identity)
	lifecycle.ClearProduced(first.Produced)
	journey.Observing(details("fsid-b", "other cluster"))
	err := apply()
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.recapture-mismatch" || !strings.Contains(reported[0].Message, "another identity (cluster fsid fsid-b consumer df as client.bw-df-health)") {
		t.Fatalf("a recapture against another fsid = %v", err)
	}
	held := block + "/" + ceph.ConsumerOutput
	if !slices.Equal(journey.Kept(), []string{held + "=first"}) {
		t.Fatalf("custody %v after a refused recapture", journey.Kept())
	}
	journey.Observing(details("fsid-a", "rotated"))
	if err := apply(); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if !slices.Equal(journey.Kept(), []string{held + "=rotated"}) {
		t.Fatalf("custody %v after a recapture of the same cluster", journey.Kept())
	}
}
