package ansiblerunner

import (
	"context"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestAdapterTransportFaultsRequireAnOptedInRefusalAfterLoad(t *testing.T) {
	const transport = lifecycle.RefusalAdapterTransport
	const named = "reading-unanswered"
	original := diagnostics.Stop{Code: "test.reading-unanswered", Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseEnvironment, Recovery: diagnostics.RecoveryRepeat}.Fail("the proof did not answer", "repeat the reading")
	request := lifecycle.RunRequest{
		TransportRefusals: []string{transport, named},
		Refusals:          map[string]error{named: original, "other": original},
		NativeErrors:      true,
	}
	for _, fault := range []string{"dns", "unreachable", "timeout", "certificate", "credential", "proxy"} {
		t.Run(fault, func(t *testing.T) {
			for _, reason := range []string{transport, named} {
				judge := lifecycleJudge{request: request, loaded: true}
				wire := fmt.Appendf(nil, `{"detail":"fault:%s","phase":"refused","reason":"%s"}`, fault, reason)
				record, err := adapterprotocol.Decode(wire, adapterprotocol.Lifecycle)
				if err != nil {
					t.Fatal(err)
				}
				verdict := judge.Judge(context.Background(), record, adapterprotocol.Moment{Open: true})
				got := diagnostics.Of(verdict.Failure)
				if reason == named {
					if len(got) != 2 || got[0].Code != "test.reading-unanswered" || !diagnostics.Unproved(verdict.Failure) {
						t.Fatalf("lost the named proof refusal: %+v", got)
					}
					got = got[1:]
				}
				if !verdict.Valid || len(got) != 1 || got[0].Code != "runner.adapter-"+fault ||
					got[0].Cause != diagnostics.CauseEnvironment || got[0].Certainty != diagnostics.CertaintyPossible {
					t.Fatalf("fault verdict = %+v, diagnostics = %+v", verdict, got)
				}
			}
		})
	}
	for _, test := range []struct {
		label, reason, detail string
		unloaded, native      bool
	}{
		{"before load", transport, "fault:dns", true, false},
		{"not opted in", "other", "fault:dns", false, false},
		{"unrecognized reason", "unknown", "fault:dns", false, false},
		{"missing fault", transport, "", false, false},
		{"bare fault name", transport, "dns", false, false},
		{"unknown fault", transport, "fault:storage", false, false},
		{"extra material", named, "fault:dns.private", false, false},
		{"untyped named detail", named, "private-sentinel", false, false},
		{"native detail on dedicated reason", transport, "fault:dns", false, true},
	} {
		t.Run(test.label, func(t *testing.T) {
			judge := lifecycleJudge{request: request, loaded: !test.unloaded}
			record := adapterprotocol.Record{Phase: "refused", Reason: test.reason, Detail: test.detail}
			if test.native {
				record.NativeError = &adapterprotocol.NativeError{Coordinate: "synthetic", Cause: "fixed"}
			}
			if verdict := judge.Judge(context.Background(), record, adapterprotocol.Moment{Open: true}); verdict.Valid || verdict.Failure != nil {
				t.Fatalf("admitted %+v as %+v", record, verdict)
			}
		})
	}
}

func TestClassifiedNamedRefusalKeepsTheAdmittedNativeProjection(t *testing.T) {
	const reason = "discovery"
	original := diagnostics.Stop{Code: "test.boundary-unproved", Certainty: diagnostics.CertaintyUnproved}.
		Fail("discovery refused", "repeat")
	request := lifecycle.RunRequest{Refusals: map[string]error{reason: original}, TransportRefusals: []string{reason}, NativeErrors: true}
	native := &adapterprotocol.NativeError{Coordinate: "selected-image", Cause: "a fixed detail"}
	record := adapterprotocol.Record{Phase: "refused", Reason: reason, Detail: "fault:proxy", NativeError: native}
	result := diagnostics.Of(adapterRefusal(request, record))
	if len(result) != 2 || result[0].Message != "discovery refused (selected selected-image: a fixed detail)" ||
		result[1].Code != "runner.adapter-proxy" {
		t.Fatalf("named native refusal = %+v", result)
	}
	request.NativeErrors = false
	if adapterRefusal(request, record) != nil {
		t.Fatal("admitted a native diagnostic for a run that prohibits it")
	}
}
