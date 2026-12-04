package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestClassifyTransitionKinds(t *testing.T) {
	t.Parallel()
	const (
		apply   = reconciliation.Apply
		destroy = reconciliation.Destroy
	)
	type blocks struct{ pending, unknown bool }
	var (
		settled = blocks{}
		behind  = blocks{pending: true}
		lost    = blocks{pending: true, unknown: true}
	)
	held := func(verb reconciliation.Verb, state reconciliation.OperationState, shape blocks) standing {
		return standing{held: true, verb: verb, state: state, pending: shape.pending, unknown: shape.unknown}
	}
	additive := func(held standing) standing {
		held.additive = true
		return held
	}
	running, paused, failed, unknown, done := reconciliation.OperationRunning, reconciliation.OperationPaused, reconciliation.OperationFailed,
		reconciliation.OperationUnknown, reconciliation.OperationDone
	for name, row := range map[string]struct {
		requested reconciliation.Verb
		held      standing
		want      transitionKind
	}{
		"an apply over no operation":                         {apply, standing{}, transitionFresh},
		"a destroy over no operation":                        {destroy, standing{}, transitionSettle},
		"an apply over a running apply":                      {apply, held(apply, running, behind), transitionContinue},
		"an apply over a paused apply":                       {apply, held(apply, paused, behind), transitionContinue},
		"an apply over a failed apply":                       {apply, held(apply, failed, behind), transitionContinue},
		"an apply over an unknown apply":                     {apply, held(apply, unknown, lost), transitionResolve},
		"an apply over a failed apply holding an unknown":    {apply, held(apply, failed, lost), transitionResolve},
		"an apply over a running apply, every block done":    {apply, held(apply, running, settled), transitionFinalize},
		"an apply over an unknown apply, every block done":   {apply, held(apply, unknown, settled), transitionFinalize},
		"an apply over a failed apply, every block done":     {apply, held(apply, failed, settled), transitionFinalize},
		"an apply over a paused apply, every block done":     {apply, held(apply, paused, settled), transitionContinue},
		"an apply over a completed apply":                    {apply, held(apply, done, settled), transitionSettle},
		"an apply over a completed apply missing a block":    {apply, held(apply, done, behind), transitionSettle},
		"an apply over a completed apply under an addition":  {apply, additive(held(apply, done, settled)), transitionAdd},
		"a destroy over a completed apply under an addition": {destroy, additive(held(apply, done, settled)), transitionFresh},
		"a destroy over a running apply":                     {destroy, held(apply, running, behind), transitionReplaceRemoval},
		"a destroy over a paused apply":                      {destroy, held(apply, paused, behind), transitionReplaceRemoval},
		"a destroy over a failed apply":                      {destroy, held(apply, failed, behind), transitionReplaceRemoval},
		"a destroy over an unknown apply":                    {destroy, held(apply, unknown, lost), transitionReplaceRemoval},
		"a destroy over a failed apply, every block done":    {destroy, held(apply, failed, settled), transitionReplaceRemoval},
		"a destroy over a completed apply":                   {destroy, held(apply, done, settled), transitionFresh},
		"a destroy over a completed apply missing a block":   {destroy, held(apply, done, behind), transitionFresh},
		"a destroy over a running destroy":                   {destroy, held(destroy, running, behind), transitionContinue},
		"a destroy over an unknown destroy":                  {destroy, held(destroy, unknown, lost), transitionResolve},
		"a destroy over a failed destroy":                    {destroy, held(destroy, failed, behind), transitionReplaceRemoval},
		"a destroy over a failed destroy holding an unknown": {destroy, held(destroy, failed, lost), transitionReplaceRemoval},
		"a destroy over a running destroy, every block done": {destroy, held(destroy, running, settled), transitionFinalize},
		"a destroy over a failed destroy, every block done":  {destroy, held(destroy, failed, settled), transitionFinalize},
		"a destroy over a completed destroy":                 {destroy, held(destroy, done, settled), transitionSettle},
		"a destroy over a completed destroy missing a block": {destroy, held(destroy, done, behind), transitionRefuse},
		"an apply over a running destroy":                    {apply, held(destroy, running, behind), transitionRefuse},
		"an apply over an unknown destroy":                   {apply, held(destroy, unknown, lost), transitionRefuse},
		"an apply over a failed destroy":                     {apply, held(destroy, failed, behind), transitionRefuse},
		"an apply over a failed destroy, every block done":   {apply, held(destroy, failed, settled), transitionRefuse},
		"an apply over a completed destroy":                  {apply, held(destroy, done, settled), transitionFresh},
		"an apply over a completed destroy missing a block":  {apply, held(destroy, done, behind), transitionRefuse},
	} {
		if got := classify(row.requested, row.held); got != row.want {
			t.Errorf("%s: classify = %q, want %q", name, got, row.want)
		}
	}
}

func TestSupersedableIsTheReplacementClassification(t *testing.T) {
	t.Parallel()
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		for _, state := range []reconciliation.OperationState{
			reconciliation.OperationRunning, reconciliation.OperationPaused, reconciliation.OperationFailed,
			reconciliation.OperationUnknown, reconciliation.OperationDone,
		} {
			want := verb == reconciliation.Apply && state != reconciliation.OperationDone ||
				verb == reconciliation.Destroy && state == reconciliation.OperationFailed
			if got := supersedable(operationstore.Operation{Verb: verb, State: state}, reconciliation.Plan{}, nil); got != want {
				t.Errorf("a %s %s is supersedable = %t, want %t", state, verb, got, want)
			}
		}
	}
}

// No decision path chooses a verb: a preview or decision asked for none is
// refused as a defect, and no production source branches on an empty verb.
func TestEveryDecisionIsOfANamedVerb(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	if _, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName}); firstCode(err) != engineRequestDefect.Code {
		t.Fatalf("a preview of no verb returned %v, want %s", err, engineRequestDefect.Code)
	}
	if !slices.ContainsFunc(engineRequestDefect.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == diagnostics.ExitDefect }) {
		t.Fatalf("%s names no defect exit: %+v", engineRequestDefect.Code, engineRequestDefect.Exits)
	}
	err := h.workspace.ReadLifecycle(context.Background(), testContextName, func(view View) error {
		_, err := h.service.serving(command{}).decider(nil).decide(context.Background(), view, "", reconciliation.Selection{})
		return err
	})
	if firstCode(err) != engineRequestDefect.Code {
		t.Fatalf("a decision of no verb returned %v, want %s", err, engineRequestDefect.Code)
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	verbless := regexp.MustCompile(`chosenVerb|[vV]erb == ""|previewed == ""`)
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if found := verbless.Find(data); found != nil {
			t.Errorf("%s branches on an empty verb: %s", source, found)
		}
	}
}
