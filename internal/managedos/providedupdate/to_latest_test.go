package providedupdate

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestProvidedUpdateToLatestFreezesItsMajorAndNamesTheMove(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), providedUpdateInput(PolicyToLatest))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v, %v, want one update", plan, err)
	}
	definition := plan.Definitions[0]
	request, err := decodeBlock(reconciliation.Block{BlockDefinition: definition})
	if err != nil || request.Policy != PolicyToLatest || request.Release != "9" {
		t.Fatalf("frozen update request = %+v, %v", request, err)
	}
	if definition.Description != "update witness to the newest release of RHEL 9" ||
		!slices.Equal(definition.Impacts, []string{"update packages to the newest release of RHEL 9 and reboot if changed on witness"}) {
		t.Fatalf("update definition = %q %v", definition.Description, definition.Impacts)
	}
}

func TestProvidedUpdateRequestAdmitsAMajorOnlyUnderToLatest(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), providedUpdateInput(PolicyToLatest))
	if err != nil {
		t.Fatal(err)
	}
	latest, err := decodeRequest(plan.Definitions[0].Request)
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Request){
		"a minor under toLatest":      func(r *Request) { r.Release = "9.8" },
		"a major under toRelease":     func(r *Request) { r.Policy = PolicyToRelease },
		"a major under withinRelease": func(r *Request) { r.Policy = PolicyWithinRelease },
		"a hosted DVD under toLatest": func(r *Request) {
			r.Pin = &ReleasePin{PackageTree: &PackageTreePin{CertificateRef: "ca", Media: "rhel.iso", Profile: "dvd",
				PublicationPath: "/os/trees/dvd/ctx-cccccccccccccccccccccccccccccccc/tree", URL: "https://artifacts.example.test/os/trees/dvd/ctx-cccccccccccccccccccccccccccccccc/tree"}}
		},
	} {
		request := latest
		edit(&request)
		data, err := reconciliation.Freeze(request, "provided OS update test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRequest(data); err == nil {
			t.Errorf("%s decoded", name)
		}
	}
}

func TestProvidedUpdateToLatestWithItsPinNamesTheClearedLockAndRetainsNone(t *testing.T) {
	input := providedUpdateInput(PolicyToLatest)
	objects := input.State.Effective().Objects()
	pin := api.MapValue(api.FieldValue{Name: "subscriptionManager", Value: api.MapValue()})
	for i, object := range objects {
		if object.Name() == "witness" {
			objects[i] = api.NewObject(api.Machine, object.Name(), api.Value{}, object.Spec().WithPath(pin, "os", "provided", "updates", "pin"))
		}
	}
	catalog := api.NewCatalog(objects)
	input.State = compilation.NewState(catalog, catalog, nil)
	capability := New(nil)
	plan, err := capability.Plan(t.Context(), input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	block := reconciliation.Block{BlockDefinition: plan.Definitions[0]}
	if block.Description != "clear the RHEL release lock with Subscription Manager and update witness to the newest release of RHEL 9" ||
		block.Impacts[0] != "clear the persistent RHEL release lock on witness" {
		t.Fatalf("definition = %q %v", block.Description, block.Impacts)
	}
	removal, err := capability.Removal(t.Context(), block)
	if err != nil || !slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
		return effect.Object == "the installed updates and their receipts"
	}) {
		t.Fatalf("removal = %+v, %v", removal, err)
	}
}

func TestProvidedUpdateToLatestAcceptsAReleaseOfTheMajorNotBelowItsTarget(t *testing.T) {
	request := Request{Policy: PolicyToLatest, Release: "9"}
	for _, tc := range []struct {
		name     string
		evidence Evidence
		want     bool
	}{
		{"a complete minor without its target", Evidence{State: "complete", Release: "9.8"}, false},
		{"an upgraded minor without its target", Evidence{State: "upgraded", Release: "9.8"}, false},
		{"an upgraded minor at its target", Evidence{State: "upgraded", Release: "9.8", Target: "9.8"}, true},
		{"an observed minor before any target", Evidence{State: "absent", Release: "9.6"}, true},
		{"a pending minor before any target", Evidence{State: "pending", Release: "9.6"}, true},
		{"a pending minor naming a target", Evidence{State: "pending", Release: "9.6", Target: "9.8"}, false},
		{"the target itself", Evidence{State: "complete", Release: "9.8", Target: "9.8"}, true},
		{"a release of another major", Evidence{State: "complete", Release: "10.0", Target: "9.8"}, false},
		{"a numerically larger minor", Evidence{State: "complete", Release: "9.10", Target: "9.9"}, true},
		{"a minor below the target", Evidence{State: "complete", Release: "9.7", Target: "9.8"}, false},
		{"another major", Evidence{State: "complete", Release: "10.1", Target: "10.1"}, false},
		{"the bare major once complete", Evidence{State: "complete", Release: "9", Target: "9.8"}, false},
		{"the bare major before completion", Evidence{State: "absent", Release: "9"}, false},
		{"a target of another major", Evidence{State: "complete", Release: "9.8", Target: "10.1"}, false},
		{"a malformed minor", Evidence{State: "complete", Release: "9.x", Target: "9.8"}, false},
		{"an overflowing minor", Evidence{State: "complete", Release: "9.99999999999999999999999", Target: "9.8"}, false},
	} {
		if got := validReleaseEvidence(request, tc.evidence); got != tc.want {
			t.Errorf("%s: toLatest evidence valid = %t, want %t", tc.name, got, tc.want)
		}
	}
	exact := Request{Policy: PolicyToRelease, Release: "9.8"}
	if validReleaseEvidence(exact, Evidence{State: "complete", Release: "9.8", Target: "9.8"}) || validReleaseEvidence(exact, Evidence{State: "complete", Release: "9.9"}) ||
		!validReleaseEvidence(exact, Evidence{State: "complete", Release: "9.8"}) {
		t.Fatal("a toRelease evidence release is not the declared one alone")
	}
}

func TestProvidedUpdateToLatestPinEvidenceNamesNoRelease(t *testing.T) {
	request := Request{Policy: PolicyToLatest, Release: "9", Pin: &ReleasePin{SubscriptionManager: &struct{}{}}}
	for _, tc := range []struct {
		state, release string
		want           bool
	}{
		{"complete", "", true}, {"complete", "9.8", false}, {"complete", "9", false},
		{"pending", "", true}, {"upgraded", "", true}, {"absent", "", true}, {"upgraded", "9.8", false},
	} {
		if got := validPinEvidence(request, Evidence{State: tc.state, PinnedRelease: tc.release}); got != tc.want {
			t.Errorf("toLatest pin evidence for %s at %q = %t, want %t", tc.state, tc.release, got, tc.want)
		}
	}
}

func TestProvidedUpdateToLatestCompletesOnTheRealizedMinor(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), providedUpdateInput(PolicyToLatest))
	if err != nil {
		t.Fatal(err)
	}
	definition := plan.Definitions[0]
	digest, err := reconciliation.RequestDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	execution := lifecycle.Execution{ApplyOperation: "op-0123456789abcdef0123456789abcdef", Context: "lab", OwnershipID: "ctx-0123456789abcdef0123456789abcdef",
		Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
	for _, test := range []struct {
		name     string
		evidence Evidence
		want     reconciliation.Outcome
	}{
		{"the newest minor", Evidence{Packages: 3, Postcondition: true, Rebooted: true, Release: "9.9", Target: "9.9", State: "complete"}, reconciliation.OutcomeUnchanged},
		{"a minor at a target nothing newer moved", Evidence{Postcondition: true, Release: "9.8", Target: "9.8", State: "complete"}, reconciliation.OutcomeUnchanged},
		{"a minor without a target", Evidence{Postcondition: true, Release: "9.8", State: "complete"}, reconciliation.OutcomeUnknown},
		{"a minor below the target", Evidence{Postcondition: true, Release: "9.7", Target: "9.8", State: "complete"}, reconciliation.OutcomeUnknown},
		{"the declared major as the release", Evidence{Postcondition: true, Release: "9", State: "complete"}, reconciliation.OutcomeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			apply := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
				test.evidence.Request, test.evidence.Version = r.Digest, EvidenceVersion
				data, err := json.Marshal(test.evidence)
				return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, err
			}))
			if result, _ := apply.Apply(t.Context(), execution); result.Outcome != test.want {
				t.Fatalf("apply outcome = %q, want %q", result.Outcome, test.want)
			}
		})
	}
}

func TestProvidedUpdateToLatestWordsEveryRefusalForTheNewestRelease(t *testing.T) {
	request := Request{Identity: Identity{Object: "witness"}, Policy: PolicyToLatest, Release: "9"}
	refusals := refusals(request)
	if _, ok := refusals["update-release-unavailable"]; ok {
		t.Error("toLatest names the toRelease-only unavailable-release refusal")
	}
	for reason, refusal := range refusals {
		got := diagnostics.Of(refusal)
		if len(got) != 1 || !strings.HasPrefix(got[0].Message, "Machine/witness: ") || strings.Contains(got[0].Message, "9.") {
			t.Errorf("%s toLatest refusal = %+v", reason, got)
		}
	}
	for reason, want := range map[string]string{
		"update-release-mismatch": "the installed system must run a RHEL 9 minor release",
		"update-release-drift":    "away from the newest release of RHEL 9 the update repositories offer",
		"update-failed":           "the package update to the newest release of RHEL 9 did not settle",
	} {
		if got := diagnostics.Of(refusals[reason]); len(got) != 1 || !strings.Contains(got[0].Message, want) {
			t.Errorf("%s = %+v, want %q", reason, got, want)
		}
	}
}

func TestProvidedUpdateToLatestRefusesALockedHostWithItsRemedy(t *testing.T) {
	request := Request{Identity: Identity{Object: "witness"}, Policy: PolicyToLatest, Release: "9"}
	refusals := refusals(request)
	detailedRefusal := func(reason, detail string) diagnostics.Diagnostic {
		completed, ok := refusals[reason].(interface{ WithDetail(string) error })
		if !ok {
			t.Fatalf("%s carries no closed detail", reason)
		}
		got := diagnostics.Of(completed.WithDetail(detail))
		if len(got) != 1 {
			t.Fatalf("%s %q = %+v", reason, detail, got)
		}
		return got[0]
	}
	locked := detailedRefusal("update-pin-unproved", "locked")
	if locked.Message != "Machine/witness: the host holds a persistent Subscription Manager release lock, which keeps it from updating to the newest release of RHEL 9" ||
		locked.Remediation != "add spec.os.provided.updates.pin.subscriptionManager: {} to the Machine so Bootwright clears it, or run subscription-manager release --unset on witness, then repeat apply" {
		t.Fatalf("locked refusal = %+v", locked)
	}
	releasever := detailedRefusal("update-pin-unproved", "releasever")
	if !strings.Contains(releasever.Message, "a DNF releasever variable in /etc/dnf/vars or another configured variable directory names a minor") ||
		releasever.Remediation != "set the releasever file in each DNF variable directory on witness to 9 or remove it, which Bootwright never changes, then repeat apply" {
		t.Fatalf("releasever refusal = %+v", releasever)
	}
	present := detailedRefusal("update-package-policy", "present")
	if !strings.Contains(present.Message, "hosted DVD release policy that no released Bootwright record names is installed") || !strings.Contains(present.Remediation, "bootwright_release_policy.*") {
		t.Fatalf("present refusal = %+v", present)
	}
	const unproved = "Machine/witness: the Subscription Manager release lock could not be proved clear for an update to the newest release of RHEL 9; check subscription-manager release --show and the host's subscription service before retrying"
	for _, detail := range []string{"", "other", "locked;rm -rf /"} {
		if got := detailedRefusal("update-pin-unproved", detail); got.Message != unproved {
			t.Fatalf("an unknown detail %q reached the message: %+v", detail, got)
		}
	}
	for _, detail := range []string{"timeout", "set", "read-back"} {
		if got := detailedRefusal("update-pin-unproved", detail); got.Message != unproved+" (adapter detail: "+detail+")" {
			t.Fatalf("the closed cause %q is not named: %+v", detail, got)
		}
	}
}
