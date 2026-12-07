//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// planningCorpus holds the focused planning inputs: each directory keeps its
// desired state under state/ and its declaration in corpus.yaml
// (testdata/planning/README.md).
const planningCorpus = "testdata/planning"

// corpusDeclaration is a focused input's corpus.yaml: the tracked example its
// state overlays, if any, the files of that example it leaves out, by path
// under the example, and each diagnostic admission or the engine must refuse
// it with, if it must refuse.
type corpusDeclaration struct {
	Base    string          `yaml:"base"`
	Omit    []string        `yaml:"omit"`
	Refuses []corpusRefusal `yaml:"refuses"`
}

// corpusRefusal is one listed diagnostic: its code and refused subject, and,
// for a diagnostic that names no object, the message that names its subject.
type corpusRefusal struct {
	Code    string `yaml:"code"`
	Kind    string `yaml:"kind"`
	Name    string `yaml:"name"`
	Field   string `yaml:"field"`
	Message string `yaml:"message"`
}

func (r corpusRefusal) String() string {
	subject := diagnosticTuple{r.Code, r.Kind, r.Name, r.Field}.String()
	if r.Kind == "" && r.Name == "" {
		subject += " | " + r.Message
	}
	return subject
}

// planningInput is one planning corpus input: a tracked example or a focused
// input, with the refusals it is listed with.
type planningInput struct {
	name    string
	sources desiredstate.Sources
	refuses []corpusRefusal
}

// exampleRefusals lists each tracked example that admission or the engine
// refuses whole, by every code and refused subject it refuses with.
func exampleRefusals() map[string][]corpusRefusal {
	var reference []corpusRefusal
	for _, tuple := range referenceRefusals() {
		reference = append(reference, corpusRefusal{Code: tuple.code, Kind: tuple.kind, Name: tuple.name, Field: tuple.field})
	}
	return map[string][]corpusRefusal{refusedExample: reference}
}

var trackedFocusedInputs struct {
	once  sync.Once
	names []string
	err   error
}

// focusedInputNames lists the focused inputs Git tracks, so an untracked local
// directory never joins the corpus.
func focusedInputNames(t *testing.T) []string {
	t.Helper()
	trackedFocusedInputs.once.Do(func() {
		command := exec.Command("git", "ls-files", "-z", "--", ".")
		command.Dir = planningCorpus
		command.Env = slices.DeleteFunc(os.Environ(), func(value string) bool { return strings.HasPrefix(value, "GIT_") })
		output, err := command.Output()
		if err != nil {
			trackedFocusedInputs.err = fmt.Errorf("list tracked focused inputs: %w", err)
			return
		}
		for name := range strings.SplitSeq(string(output), "\x00") {
			if input, _, nested := strings.Cut(name, "/"); nested && !slices.Contains(trackedFocusedInputs.names, input) {
				trackedFocusedInputs.names = append(trackedFocusedInputs.names, input)
			}
		}
		slices.Sort(trackedFocusedInputs.names)
	})
	if trackedFocusedInputs.err != nil || len(trackedFocusedInputs.names) == 0 {
		t.Fatalf("no tracked focused input: %v", trackedFocusedInputs.err)
	}
	return slices.Clone(trackedFocusedInputs.names)
}

func focusedDeclaration(t *testing.T, name string) corpusDeclaration {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(planningCorpus, name, "corpus.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var declaration corpusDeclaration
	if err := decoder.Decode(&declaration); err != nil {
		t.Fatalf("%s: corpus.yaml: %v", name, err)
	}
	return declaration
}

// focusedSources reads a focused input's state, over its base example when it
// declares one.
func focusedSources(t *testing.T, name string, declaration corpusDeclaration) desiredstate.Sources {
	t.Helper()
	var roots []string
	omitted := map[string]bool{}
	if declaration.Base != "" {
		example, err := filepath.Abs(examplePath(t, declaration.Base))
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, example)
		for _, path := range declaration.Omit {
			omitted[filepath.Join(example, filepath.FromSlash(path))] = true
		}
	} else if len(declaration.Omit) != 0 {
		t.Fatalf("%s: corpus.yaml omits files of no base example", name)
	}
	state, err := filepath.Abs(filepath.Join(planningCorpus, name, "state"))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), append(roots, state))
	if err != nil {
		t.Fatalf("%s: %v", name, diagnostics.Of(err))
	}
	kept := sources.Files[:0]
	for _, file := range sources.Files {
		if omitted[file.Path()] {
			delete(omitted, file.Path())
			continue
		}
		kept = append(kept, file)
	}
	if len(omitted) != 0 {
		t.Fatalf("%s: corpus.yaml omits %v, which its base example does not hold", name, slices.Sorted(maps.Keys(omitted)))
	}
	sources.Files = kept
	return sources
}

func focusedInput(t *testing.T, name string) (planningInput, bool) {
	t.Helper()
	if !slices.Contains(focusedInputNames(t), name) {
		return planningInput{}, false
	}
	declaration := focusedDeclaration(t, name)
	return planningInput{name: name, sources: focusedSources(t, name, declaration), refuses: declaration.Refuses}, true
}

// corpusInputs is the planning corpus: every tracked example and every focused
// input under testdata/planning, with the refusals each is listed with.
func corpusInputs(t *testing.T) []planningInput {
	t.Helper()
	listed := exampleRefusals()
	var inputs []planningInput
	for _, name := range slices.Sorted(maps.Keys(exampleDirectories(t))) {
		inputs = append(inputs, planningInput{name: name, sources: exampleDirectory(t, name), refuses: listed[name]})
	}
	for _, name := range focusedInputNames(t) {
		if _, tracked := exampleDirectories(t)[name]; tracked {
			t.Fatalf("focused input %s repeats a tracked example's name", name)
		}
		input, _ := focusedInput(t, name)
		inputs = append(inputs, input)
	}
	return inputs
}

func refusalTuples(err error) []string {
	var tuples []string
	for _, reported := range diagnostics.Of(err) {
		refusal := corpusRefusal{Code: reported.Code, Field: reported.Field, Message: reported.Message}
		if reported.Object != nil {
			refusal.Kind, refusal.Name = reported.Object.Kind, reported.Object.Name
		}
		tuples = append(tuples, refusal.String())
	}
	if len(tuples) == 0 && err != nil {
		tuples = append(tuples, err.Error())
	}
	slices.Sort(tuples)
	return tuples
}

func listedTuples(listed []corpusRefusal) []string {
	var tuples []string
	for _, tuple := range listed {
		tuples = append(tuples, tuple.String())
	}
	slices.Sort(tuples)
	return tuples
}

// planCorpus compiles and plans each input through the resolver and the
// engine's one planning entry, and returns the inputs that plan, with one
// failure for each refusal the input is not listed with: an unlisted refusal,
// a listed code with another subject, and a listing the input no longer meets.
func planCorpus(resolver lifecycle.CapabilityResolver, inputs []planningInput) ([]plannedExample, []string) {
	var planned []plannedExample
	var failures []string
	for _, input := range inputs {
		state, _, err := compiledAcceptance(input.sources)
		var frozen lifecycle.OfflinePlan
		if err == nil {
			frozen, err = lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: strings.ReplaceAll(input.name, "+", "-")}, state, nil)
		}
		got, want := refusalTuples(err), listedTuples(input.refuses)
		switch {
		case err != nil && len(want) == 0:
			failures = append(failures, fmt.Sprintf("%s: it is refused, and the corpus lists no refusal: %s", input.name, strings.Join(got, "; ")))
		case err != nil && !slices.Equal(got, want):
			failures = append(failures, fmt.Sprintf("%s: it is refused with %s, and the corpus lists %s", input.name, strings.Join(got, "; "), strings.Join(want, "; ")))
		case err == nil && len(want) != 0:
			failures = append(failures, fmt.Sprintf("%s: the corpus lists the refusal %s, and the engine plans it", input.name, strings.Join(want, "; ")))
		}
		if err != nil {
			continue
		}
		blocks := make([]familyBlock, 0, len(frozen.Definitions))
		for _, definition := range frozen.Definitions {
			blocks = append(blocks, familyBlock{definition.Family, definition})
		}
		planned = append(planned, plannedExample{name: input.name, state: state, blocks: blocks, plan: frozen})
	}
	slices.Sort(failures)
	return planned, failures
}

// plannedCorpus plans every planning corpus input through this build's
// composition and the engine's one planning entry; an input refused other than
// as the corpus lists it fails the calling test.
func plannedCorpus(t *testing.T) []plannedExample {
	t.Helper()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	planned, failures := planCorpus(resolver, corpusInputs(t))
	for _, failure := range failures {
		t.Error(failure)
	}
	return planned
}

// corpusSources reads a focused input, over its base example, or else the
// tracked example of that name.
func corpusSources(t *testing.T, name string) desiredstate.Sources {
	t.Helper()
	if input, found := focusedInput(t, name); found {
		return input.sources
	}
	return exampleDirectory(t, name)
}

// corpusRefusalCodes are the distinct codes the corpus lists the named input
// refused with, in order.
func corpusRefusalCodes(t *testing.T, name string) []string {
	t.Helper()
	input, found := focusedInput(t, name)
	if !found {
		return nil
	}
	var codes []string
	for _, refusal := range input.refuses {
		if !slices.Contains(codes, refusal.Code) {
			codes = append(codes, refusal.Code)
		}
	}
	return codes
}

// Every planning corpus input plans, or is refused exactly as the corpus lists
// it.
func TestEveryPlanningCorpusInputPlansOrIsRefusedAsListed(t *testing.T) {
	t.Parallel()
	if len(plannedCorpus(t)) == 0 {
		t.Fatal("no planning corpus input plans")
	}
}

// envHaShapeCensus is each class the HA reference template emits that its
// anonymized reduction, env-ha-shape, must keep: a block family and kind it
// plans at least so many times, on a named object where one is named, or a
// fact of its effective state.
var envHaShapeCensus = []struct {
	class               string
	family, kind, named string
	least               int
	fact                func(plannedExample) bool
}{
	{class: "three sites", fact: func(p plannedExample) bool {
		environment, _ := lifecycleEnvironment(p)
		return len(environment.Get("sites").Items()) >= 3
	}},
	{class: "a stretched Ceph cluster with a tiebreaker", fact: func(p plannedExample) bool {
		return slices.ContainsFunc(p.state.Effective().OfKind("CephCluster"), func(cluster api.Object) bool {
			return cluster.Spec().Has("topology", "stretch", "tiebreaker")
		})
	}},
	{class: "external DNS, NTP and proxy services", fact: func(p plannedExample) bool {
		for _, kind := range []api.Kind{api.DNSServer, api.NTPServer, api.Proxy} {
			if !slices.ContainsFunc(p.state.Effective().OfKind(kind), func(service api.Object) bool {
				return service.Spec().Get("management").Text() == "external"
			}) {
				return false
			}
		}
		return true
	}},
	{class: "a provided tiebreaker's update", family: "os-provided-update", kind: "Machine", least: 1},
	{class: "a provided tiebreaker's hostname", family: "os-provided-hostname", kind: "Machine", least: 1},
	{class: "a provided tiebreaker's registration", family: "os-provided-registration", kind: "Machine", least: 1},
	{class: "a provided tiebreaker's time", family: "os-provided-time", kind: "Machine", least: 1},
	{class: "a provided tiebreaker's enrollment", family: "machine-enrollment", kind: "Machine", least: 1},
	{class: "a managed controller firewall", family: "os-host-firewall", kind: "Machine", named: "controller", least: 1},
	{class: "six installed physical Ceph hosts", family: "os-install", kind: "Machine", least: 6},
	{class: "a data-only physical erase", family: "physical-erase", kind: "Machine", least: 1},
	{class: "a physical Ceph retirement", family: "storage-physical-retirement", kind: "CephCluster", least: 1},
	{class: "two bare-metal OpenShift clusters", family: "cluster-install", kind: "OpenShiftCluster", least: 2},
	{class: "a Ceph consumer for each cluster", family: "storage-consumer", kind: "CephConsumer", least: 2},
	{class: "a data foundation add-on for each cluster", family: "addon-instance", kind: "ClusterAddonBinding", least: 2},
	{class: "a Ceph sign-on", family: "storage-signon", kind: "CephSignOn", least: 1},
	{class: "a managed artifact mirror", family: "mirror-fill", kind: "ArtifactServer", least: 1},
}

func lifecycleEnvironment(p plannedExample) (api.Value, bool) {
	environments := p.state.Effective().OfKind(api.Environment)
	if len(environments) != 1 {
		return api.Value{}, false
	}
	return environments[0].Spec(), true
}

// envHaShapeMissing names each census class the planned input lacks.
func envHaShapeMissing(p plannedExample) []string {
	var missing []string
	for _, entry := range envHaShapeCensus {
		if entry.fact != nil {
			if !entry.fact(p) {
				missing = append(missing, entry.class)
			}
			continue
		}
		count := 0
		for _, block := range p.blocks {
			if block.family == entry.family && block.definition.Kind == entry.kind && (entry.named == "" || block.definition.Object == entry.named) {
				count++
			}
		}
		if count < entry.least {
			missing = append(missing, entry.class)
		}
	}
	return missing
}

// env-ha-shape plans whole and keeps every class of the HA reference
// template its census lists; a census class it loses fails.
func TestEnvHaShapeKeepsEveryClass(t *testing.T) {
	t.Parallel()
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	shape := corpus[index]
	if missing := envHaShapeMissing(shape); len(missing) != 0 {
		t.Fatalf("env-ha-shape lost %v", missing)
	}
	shape.blocks = slices.DeleteFunc(slices.Clone(shape.blocks), func(block familyBlock) bool { return block.family == "os-provided-time" })
	if missing := envHaShapeMissing(shape); !slices.Equal(missing, []string{"a provided tiebreaker's time"}) {
		t.Fatalf("a planted loss of the provided time block reports %v", missing)
	}
}
