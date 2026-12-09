package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// otherBuilds are the three ways a build differs from the one that registered
// an operation: other automation, another version or commit, and a source
// modified since, which no recorded identity tells from the registering build.
func otherBuilds() []struct {
	name     string
	switchTo func(*harness)
} {
	return []struct {
		name     string
		switchTo func(*harness)
	}{
		{"other automation", func(h *harness) {
			h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
		}},
		{"another commit", func(h *harness) {
			h.reconfigure(func(c *TestConfig) { c.Options.Executable = Executable{Version: "devel", Commit: "1234567"} })
		}},
		{"a modified build", func(h *harness) { h.reconfigure(func(c *TestConfig) { c.Options.Executable.Modified = true }) }},
	}
}

// Another build continues through current contract and strict request proofs;
// the operation keeps its registering identity and exact saved plan.
func TestAnotherBuildComparesTheExecutableDigest(t *testing.T) {
	h := newHarness(t)
	stamp := Executable{Version: "devel", Commit: "abcdef1", SHA256: strings.Repeat("a", 64), Modified: true}
	h.reconfigure(func(c *TestConfig) { c.Options.Executable = stamp })
	record := operationstore.Operation{Executable: stamp, AutomationDigest: h.service.automation.CatalogDigest()}
	record.Executable.Version = "another spelling"
	if h.service.otherBuild(record) {
		t.Fatal("the same executable was reported as another build")
	}
	record.Executable = stamp
	record.Executable.SHA256 = strings.Repeat("b", 64)
	if !h.service.otherBuild(record) {
		t.Fatal("different bytes were treated as the same build")
	}
}

func TestAnotherBuildContinuesAnOperationWhoseBlocksItFreezesTheSame(t *testing.T) {
	t.Parallel()
	for _, build := range otherBuilds() {
		for _, test := range []struct {
			verb      reconciliation.Verb
			start     func(*testing.T, *harness)
			continued func(*harness) []string
			proving   func(*harness) *func()
		}{
			{reconciliation.Apply, failedApply, func(h *harness) []string { return h.capability.applies }, func(h *harness) *func() { return &h.capability.removed }},
			{reconciliation.Destroy, unknownRemoval, func(h *harness) []string { return h.capability.observes }, func(h *harness) *func() { return &h.capability.removed }},
		} {
			t.Run(build.name+" "+string(test.verb), func(t *testing.T) {
				h := newHarness(t, "artifact-server-lab")
				test.start(t, h)
				registered, _ := durableOperation(t, h)
				build.switchTo(h)
				proved := 0
				*test.proving(h) = func() {
					proved++
					if h.workspace.transacting {
						t.Error("the blocks were planned again inside the exclusive transaction")
					}
				}
				h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
				before := len(test.continued(h))
				var result *OperationResult
				var err error
				if test.verb == reconciliation.Destroy {
					result, err = h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
				} else {
					result, err = apply(h)
				}
				if err != nil || result.Receipt.Operation != registered.ID || result.Receipt.State != string(reconciliation.OperationDone) || len(test.continued(h)) == before {
					t.Fatalf("the continuation under %s = %+v (%v)", build.name, result, err)
				}
				if proved == 0 {
					t.Fatalf("the continuation under %s did not validate its requests", build.name)
				}
				continued, _ := durableOperation(t, h)
				if continued.Executable != registered.Executable || continued.AutomationDigest != registered.AutomationDigest {
					t.Fatalf("the continuation re-stamped the record: %+v %q, registered %+v %q",
						continued.Executable, continued.AutomationDigest, registered.Executable, registered.AutomationDigest)
				}
				if test.verb == reconciliation.Destroy {
					if ran := resolutionBuild(t, h, registered.ID, "artifact-server-lab"); ran != buildOf(h, h.capability.definitions[0].ContentDigest) {
						t.Fatalf("the removal's resolution under %s names %+v", build.name, ran)
					}
				}
			})
		}
	}
}

// Unsupported effects and unreadable requests still refuse without effects.
func TestAnotherBuildRefusesUnsupportedFrozenExecution(t *testing.T) {
	t.Parallel()
	const install = "install bootwright devel (abcdef1), which registered this operation, and run bootwright install"
	const differently = "this executable does not support the execution contract of block artifact-server-lab"
	const unreadable = "the request the block artifact-server-lab froze cannot be read by this executable: the frozen request has an unsupported version"
	for _, test := range []struct {
		name        string
		verb        reconciliation.Verb
		start       func(*testing.T, *harness)
		change      func(*harness)
		message     string
		remediation string
	}{
		{"moved content digest", reconciliation.Apply, failedApply, func(h *harness) {
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
		}, differently, install},
		{"unknown apply under a moved content digest", reconciliation.Apply, applyLeftUnknown, func(h *harness) {
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
		}, differently, install},
		{"moved content digest and a frozen request this build cannot read", reconciliation.Apply, failedApply, func(h *harness) {
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
			h.capability.removalErr = failure("lifecycle.state", "the frozen request has an unsupported version", "")
		}, differently, install},
		{"plan fails and a frozen request this build cannot read", reconciliation.Apply, failedApply, func(h *harness) {
			h.capability.planErr = failure("lifecycle.state", "the planner refused", "")
			h.capability.removalErr = failure("lifecycle.state", "the frozen request has an unsupported version", "")
		}, unreadable, "remove it with bootwright devel (abcdef1)"},
		{"unreadable request", reconciliation.Destroy, unknownRemoval, func(h *harness) {
			h.capability.removalErr = failure("engine.other-build", "the frozen request has an unsupported version", "")
		}, unreadable, "remove it with bootwright devel (abcdef1)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			test.start(t, h)
			h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
			test.change(h)
			refusedUnchanged(t, h, test.verb, test.message, test.remediation)
		})
	}
}

func TestAnotherBuildRefusesWhenTheFrozenInverseMoves(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	unknownRemoval(t, h)
	registered, _ := durableOperation(t, h)
	h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
	h.capability.consumes = map[string][]string{"artifact-server-lab": {reconciliation.AuthorizationDataLoss}}
	before := durableOf(h)
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "destroy.inverse-moved" ||
		!strings.Contains(reported[0].Message, "artifact-server-lab") ||
		!strings.Contains(reported[0].Message, "no effects and no basis") ||
		!strings.Contains(reported[0].Message, "data external/artifact-server-lab") ||
		reported[0].Remediation != "continue or replace the removal "+registered.ID+" with bootwright devel (abcdef1)" {
		t.Fatalf("the moved inverse reported %+v", reported)
	}
	if !before.equal(durableOf(h)) {
		t.Fatal("the moved inverse changed durable state or reached the host")
	}
}

// Status offers another build the continuation its blocks admit, and where the
// build would freeze a block differently only the removal that supersedes.
func TestStatusOffersAnotherBuildTheContinuationItsBlocksAdmit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab")
	failedApply(t, h)
	same, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	for _, build := range otherBuilds() {
		t.Run(build.name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			failedApply(t, h)
			build.switchTo(h)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, same.NextSteps) {
				t.Fatalf("status under %s = %+v (%v), want steps %q", build.name, status.NextSteps, err, same.NextSteps)
			}
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
			status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || len(status.NextSteps) != 0 {
				t.Fatalf("status under %s with a moved content digest = %+v (%v)", build.name, status.NextSteps, err)
			}
		})
	}
}

// Only the words a block is presented in may differ between two plans that
// freeze the same effects; every other member names the block that moved.
func TestDifferingBlockIgnoresOnlyPresentationWords(t *testing.T) {
	t.Parallel()
	plan := func(t *testing.T, change func(*reconciliation.BlockDefinition), extra ...reconciliation.BlockDefinition) reconciliation.Plan {
		t.Helper()
		first := definition("a")
		if change != nil {
			change(&first)
		}
		built, err := reconciliation.NewPlan(reconciliation.Apply, append([]reconciliation.BlockDefinition{first}, extra...))
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	for _, test := range []struct {
		name   string
		change func(*reconciliation.BlockDefinition)
		block  string
	}{
		{"identical", nil, ""},
		{"a description", func(d *reconciliation.BlockDefinition) { d.Description = "serve it differently" }, ""},
		{"impacts", func(d *reconciliation.BlockDefinition) { d.Impacts = []string{"serve-a"} }, ""},
		{"a group description", func(d *reconciliation.BlockDefinition) { d.Groups[0].Description = "fetch the image" }, ""},
		{"no exclusive against empty", func(d *reconciliation.BlockDefinition) { d.Exclusive = []string{} }, ""},
		{"a request", func(d *reconciliation.BlockDefinition) { d.Request = json.RawMessage(`{"name":"a","x":1}`) }, "a"},
		{"a content digest", func(d *reconciliation.BlockDefinition) { d.ContentDigest = strings.Repeat("8", 64) }, "a"},
		{"an implementation", func(d *reconciliation.BlockDefinition) { d.Implementation = "another-artifact-server-v1" }, "a"},
		{"an object", func(d *reconciliation.BlockDefinition) { d.Object = "other" }, "a"},
		{"a stage", func(d *reconciliation.BlockDefinition) { d.Stage = reconciliation.StageClusters }, "a"},
		{"an exclusive claim", func(d *reconciliation.BlockDefinition) { d.Exclusive = []string{"path:/srv"} }, "a"},
		{"a throttle", func(d *reconciliation.BlockDefinition) { d.Throttle = "ceph-orchestrator/example" }, "a"},
		{"a consumed authorization", func(d *reconciliation.BlockDefinition) { d.Consumes = []string{reconciliation.AuthorizationDataLoss} }, "a"},
		{"a group id", func(d *reconciliation.BlockDefinition) { d.Groups[0].ID = "other-group" }, "a"},
		{"a group machine", func(d *reconciliation.BlockDefinition) { d.Groups[0].Machines = []string{"elsewhere"} }, "a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			block, differs := differingBlock(plan(t, nil), plan(t, test.change))
			if differs != (test.block != "") || block != test.block {
				t.Fatalf("differing block = %q, %t, want %q", block, differs, test.block)
			}
		})
	}
	t.Run("a dependency", func(t *testing.T) {
		later := func(requires ...reconciliation.ObjectRef) reconciliation.BlockDefinition {
			d := definition("b")
			d.Requires = requires
			return d
		}
		block, differs := differingBlock(plan(t, nil, later()), plan(t, nil, later(reconciliation.ObjectRef{Kind: "ArtifactServer", Object: "a", Family: reconciliation.EveryBlock})))
		if !differs || block != "b" {
			t.Fatalf("differing block = %q, %t, want b", block, differs)
		}
	})
	t.Run("a block only the fresh plan holds", func(t *testing.T) {
		block, differs := differingBlock(plan(t, nil), plan(t, nil, definition("extra")))
		if !differs || block != "extra" {
			t.Fatalf("differing block = %q, %t, want extra", block, differs)
		}
	})
	t.Run("a block only the frozen plan holds", func(t *testing.T) {
		block, differs := differingBlock(plan(t, nil, definition("missing")), plan(t, nil))
		if !differs || block != "missing" {
			t.Fatalf("differing block = %q, %t, want missing", block, differs)
		}
	})
}

// A continuation under another build that carries no proof refuses, and one
// under the build that registered the operation needs none.
func TestAContinuationWithNoSameBlocksProofRefusesUnderAnotherBuild(t *testing.T) {
	t.Parallel()
	const message = "this executable has not proved the recorded execution contracts"
	const take = "take back what this operation owns under this executable with bootwright destroy --context lab, or install bootwright devel (abcdef1), which registered it"
	ctx := context.Background()
	verify := func(t *testing.T, h *harness) error {
		t.Helper()
		operation, _ := durableOperation(t, h)
		return h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
			return h.service.serving(command{}).verifyContinuation(ctx, view, operation, executionProof{takesBack: true}, nil)
		})
	}
	for _, build := range otherBuilds() {
		t.Run(build.name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			failedApply(t, h)
			build.switchTo(h)
			reported := diagnostics.Of(verify(t, h))
			if len(reported) != 1 || reported[0].Code != "engine.other-build" || reported[0].Message != message || reported[0].Remediation != take {
				t.Fatalf("an unproved continuation under %s reported %+v", build.name, reported)
			}
		})
	}
	t.Run("the registering build", func(t *testing.T) {
		h := newHarness(t, "artifact-server-lab")
		failedApply(t, h)
		if err := verify(t, h); err == nil {
			t.Fatal("the registering build skipped the execution proof")
		}
	})
}

// registeringBuild is the build the harness registers its operations under,
// running a block of contentDigest.
func registeringBuild(contentDigest string) operationstore.Build {
	return operationstore.Build{AutomationDigest: testAutomaton, ContentDigest: contentDigest,
		Executable: fixtureExecutable(Executable{Version: "devel", Commit: "abcdef1"})}
}

// buildOf is the build the harness's service now runs a block of
// contentDigest under.
func buildOf(h *harness, contentDigest string) operationstore.Build {
	executable := h.service.options.Executable
	return operationstore.Build{AutomationDigest: h.service.automation.CatalogDigest(), ContentDigest: contentDigest,
		Executable: executable}
}

func recordsOf(h *harness) *operationstore.Store {
	return operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Unix(0, 0) })
}

// attemptBuilds is the build each attempt of one block names, in order.
func attemptBuilds(t *testing.T, h *harness, id, block string) []operationstore.Build {
	t.Helper()
	ctx := context.Background()
	record, err := recordsOf(h).Block(ctx, id, block)
	if err != nil {
		t.Fatal(err)
	}
	builds := []operationstore.Build{}
	for number := 1; number <= record.Attempts; number++ {
		attempt, err := recordsOf(h).Attempt(ctx, id, block, number)
		if err != nil {
			t.Fatalf("attempt %d of %s: %v", number, block, err)
		}
		builds = append(builds, attempt.Build)
	}
	return builds
}

// resolutionBuild is the build the last resolution of one block's last
// attempt names.
func resolutionBuild(t *testing.T, h *harness, id, block string) operationstore.Build {
	t.Helper()
	attempt, err := recordsOf(h).LastAttempt(context.Background(), id, block)
	if err != nil {
		t.Fatal(err)
	}
	return resolutionBuildOf(t, h, id, block, attempt)
}

// resolutionBuildOf is the build the last resolution of one attempt of a block
// names, so a retry that follows the resolution does not hide it.
func resolutionBuildOf(t *testing.T, h *harness, id, block string, attempt int) operationstore.Build {
	t.Helper()
	resolution, found, err := recordsOf(h).LastResolution(context.Background(), id, block, attempt)
	if err != nil || !found {
		t.Fatalf("the resolution of %s is missing (%t, %v)", block, found, err)
	}
	return resolution.Build
}

// stoppedPair applies two blocks, each under its own content digest:
// artifact-server-lab completes and artifact-server-web, which runs after it,
// ends as outcome says.
func stoppedPair(t *testing.T, outcome Result) *harness {
	t.Helper()
	lab, web := definition("artifact-server-lab"), definition("artifact-server-web")
	web.ContentDigest = strings.Repeat("d", 64)
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{lab, web})
	h.capability.outcomeFor = map[string]Result{"artifact-server-web": outcome}
	if _, err := apply(h); err == nil {
		t.Fatal("the apply a continuation starts from completed")
	}
	if _, states := durableOperation(t, h); states["artifact-server-lab"] != reconciliation.BlockDone {
		t.Fatalf("the apply a continuation starts from left %v", states)
	}
	h.capability.outcomeFor = nil
	return h
}

// The record of an operation another build continues keeps naming the build
// that registered it, so each attempt names the build it ran under: the retry
// of a failed block names the other build, the attempt before it the
// registering one, and a block that was done gains no attempt.
func TestAnotherBuildRetriesAFailedBlockUnderItsOwnBuild(t *testing.T) {
	t.Parallel()
	for _, build := range otherBuilds() {
		t.Run(build.name, func(t *testing.T) {
			h := stoppedPair(t, Result{Outcome: reconciliation.OutcomeFailed})
			registered, _ := durableOperation(t, h)
			done, stopped := h.capability.definitions[0].ContentDigest, h.capability.definitions[1].ContentDigest
			build.switchTo(h)
			result, err := apply(h)
			if err != nil || result.Receipt.Operation != registered.ID || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the continuation under %s = %+v (%v)", build.name, result, err)
			}
			if other := buildOf(h, stopped); other == registeringBuild(stopped) {
				t.Fatalf("%s runs under the registering build", build.name)
			}
			if builds := attemptBuilds(t, h, registered.ID, "artifact-server-web"); !slices.Equal(builds, []operationstore.Build{registeringBuild(stopped), buildOf(h, stopped)}) {
				t.Fatalf("the attempts of the failed block under %s name %+v", build.name, builds)
			}
			if builds := attemptBuilds(t, h, registered.ID, "artifact-server-lab"); !slices.Equal(builds, []operationstore.Build{registeringBuild(done)}) {
				t.Fatalf("the attempts of the done block under %s name %+v", build.name, builds)
			}
			continued, _ := durableOperation(t, h)
			if continued.Executable != registered.Executable || continued.AutomationDigest != registered.AutomationDigest {
				t.Fatalf("the continuation re-stamped the record: %+v %q", continued.Executable, continued.AutomationDigest)
			}
		})
	}
}

// Another build resolves an unknown apply first and names itself in the
// resolution. A resolution that proves the block done lets the same
// invocation complete the operation; one that proves no effect is followed by
// that invocation's retry, which names that build too.
func TestAnotherBuildResolvesAnUnknownApplyThenRetriesIt(t *testing.T) {
	t.Parallel()
	for _, build := range otherBuilds() {
		t.Run(build.name+" completed", func(t *testing.T) {
			h := stoppedPair(t, Result{Outcome: reconciliation.OutcomeUnknown})
			registered, _ := durableOperation(t, h)
			stopped := h.capability.definitions[1].ContentDigest
			build.switchTo(h)
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
			result, err := apply(h)
			if err != nil || result.Receipt.Operation != registered.ID || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the continuation under %s = %+v (%v)", build.name, result, err)
			}
			if ran := resolutionBuild(t, h, registered.ID, "artifact-server-web"); ran != buildOf(h, stopped) {
				t.Fatalf("the resolution under %s names %+v", build.name, ran)
			}
			if builds := attemptBuilds(t, h, registered.ID, "artifact-server-web"); !slices.Equal(builds, []operationstore.Build{registeringBuild(stopped)}) {
				t.Fatalf("a block its resolution proved done was attempted again: %+v", builds)
			}
		})
		t.Run(build.name+" no effect", func(t *testing.T) {
			h := stoppedPair(t, Result{Outcome: reconciliation.OutcomeUnknown})
			registered, _ := durableOperation(t, h)
			stopped := h.capability.definitions[1].ContentDigest
			build.switchTo(h)
			h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
			unproved, err := recordsOf(h).LastAttempt(context.Background(), registered.ID, "artifact-server-web")
			if err != nil {
				t.Fatal(err)
			}
			result, err := apply(h)
			if err != nil || result.Receipt.Operation != registered.ID || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the continuation under %s = %+v (%v)", build.name, result, err)
			}
			if ran := resolutionBuildOf(t, h, registered.ID, "artifact-server-web", unproved); ran != buildOf(h, stopped) {
				t.Fatalf("the resolution under %s names %+v", build.name, ran)
			}
			if builds := attemptBuilds(t, h, registered.ID, "artifact-server-web"); !slices.Equal(builds, []operationstore.Build{registeringBuild(stopped), buildOf(h, stopped)}) {
				t.Fatalf("the attempts of the resolved block under %s name %+v", build.name, builds)
			}
		})
	}
}

func differingBlock(frozen, fresh reconciliation.Plan) (string, bool) {
	change, differs := reconciliation.Compare(frozen, fresh).First()
	return change.Block, differs
}

// The take-back a refusal offers is the one bootwright destroy would plan: over
// the blocks the apply started, so a pending block this build cannot read does
// not withdraw it.
func TestTheTakeBackIsOfferedWhenOnlyAnUnstartedBlockIsUnreadable(t *testing.T) {
	t.Parallel()
	const differently = "the request the block second froze cannot be read by this executable: the frozen request has an unsupported version"
	second := definition("second")
	second.Dependencies = []string{"first"}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("first"), second})
	failedApply(t, h)
	h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
	h.capability.removalErrs = map[string]error{"second": failure("engine.other-build", "the frozen request has an unsupported version", "")}
	refusedUnchanged(t, h, reconciliation.Apply, differently, "take back what this operation owns under this executable with bootwright destroy --context lab, or install bootwright devel (abcdef1), which registered it")
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("an unreadable unstarted block prevented removal of owned work: %v", err)
	}
}

// canTakeBack mirrors supersede: an empty owned set is offered only to an apply
// whose own state admits it started nothing, and a removal is judged over what
// it has not yet proved gone.
func TestTheTakeBackMirrorsTheSubsetDestroyWouldPlan(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "first")
	applied, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{definition("first")})
	if err != nil {
		t.Fatal(err)
	}
	removal, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{definition("first")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		verb       reconciliation.Verb
		state      reconciliation.OperationState
		block      reconciliation.BlockState
		unreadable bool
		want       bool
	}{
		{"a failed apply that started its block", reconciliation.Apply, reconciliation.OperationFailed, reconciliation.BlockFailed, false, true},
		{"a failed apply that records no started block", reconciliation.Apply, reconciliation.OperationFailed, reconciliation.BlockPending, false, false},
		{"an unknown apply that records no started block", reconciliation.Apply, reconciliation.OperationUnknown, reconciliation.BlockPending, false, false},
		{"a running apply that started nothing", reconciliation.Apply, reconciliation.OperationRunning, reconciliation.BlockPending, false, true},
		{"a paused apply that started nothing", reconciliation.Apply, reconciliation.OperationPaused, reconciliation.BlockPending, false, true},
		{"a completed apply", reconciliation.Apply, reconciliation.OperationDone, reconciliation.BlockDone, false, false},
		{"a failed apply whose started block is unreadable", reconciliation.Apply, reconciliation.OperationFailed, reconciliation.BlockFailed, true, false},
		{"a failed removal with a block left", reconciliation.Destroy, reconciliation.OperationFailed, reconciliation.BlockFailed, false, true},
		{"a failed removal with nothing left", reconciliation.Destroy, reconciliation.OperationFailed, reconciliation.BlockDone, false, false},
		{"a failed removal whose block left is unreadable", reconciliation.Destroy, reconciliation.OperationFailed, reconciliation.BlockFailed, true, false},
		{"an unknown removal", reconciliation.Destroy, reconciliation.OperationUnknown, reconciliation.BlockUnknown, false, false},
		{"a removal stored unknown whose block left reads failed", reconciliation.Destroy, reconciliation.OperationUnknown, reconciliation.BlockFailed, false, true},
		{"a removal stored failed whose block left reads unknown", reconciliation.Destroy, reconciliation.OperationFailed, reconciliation.BlockUnknown, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.capability.removalErrs = nil
			if tc.unreadable {
				h.capability.removalErrs = map[string]error{"first": failure("lifecycle.state", "the frozen request has an unsupported version", "")}
			}
			frozen := applied
			if tc.verb == reconciliation.Destroy {
				frozen = removal
			}
			contracts, err := h.service.executionContracts(frozen)
			if err != nil {
				t.Fatal(err)
			}
			operation := operationstore.Operation{Verb: tc.verb, State: tc.state, Contracts: contracts}
			states := map[string]reconciliation.BlockState{"first": tc.block}
			if got := h.service.canTakeBack(context.Background(), operation, frozen, states); got != tc.want {
				t.Fatalf("canTakeBack = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAnotherBuildDestroysAnApplyFrozenWithOtherClaims(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.definitions[0].Exclusive = []string{"ceph-orchestrator/example"}
	failedApply(t, h)
	h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
	h.capability.definitions[0].Exclusive = nil
	h.capability.definitions[0].Throttle = "ceph-orchestrator/example"
	h.capability.outcomes = nil
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("a destroy under a build that releases the claim refused: %+v", diagnostics.Of(err))
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroyed %v", h.capability.destroys)
	}
}

func TestAnIncompatibleCandidateLeavesTheDeployedBuildAbleToRemoveItsEffects(t *testing.T) {
	t.Parallel()
	for _, interrupted := range []bool{false, true} {
		name := "completed"
		if interrupted {
			name = "interrupted"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			if interrupted {
				failedApply(t, h)
			} else if _, err := apply(h); err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			before, _ := durableOperation(t, h)
			deployed := h.service
			digest := h.capability.definitions[0].ContentDigest
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
			h.reconfigure(func(c *TestConfig) { c.Options.Executable = Executable{Version: "devel", Commit: "1234567"} })
			request := DestroyRequest{ContextName: testContextName, SkipConfirmation: true}
			_, err := h.service.Destroy(context.Background(), request)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "engine.other-build" || len(h.capability.destroys) != 0 {
				t.Fatalf("incompatible destroy reached effects or missed its refusal: %v, %v", reported, h.capability.destroys)
			}
			after, _ := durableOperation(t, h)
			if before.ID != after.ID || before.State != after.State || before.Executable != after.Executable {
				t.Fatalf("the candidate changed the deployed operation: %+v", after)
			}
			h.capability.definitions[0].ContentDigest = digest
			h.capability.outcomes = nil
			result, err := deployed.Destroy(context.Background(), request)
			if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || len(h.capability.destroys) != 1 {
				t.Fatalf("deployed build could not finish removal: %+v (%v)", result, diagnostics.Of(err))
			}
		})
	}
}
