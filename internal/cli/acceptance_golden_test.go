package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Rewrite the acceptance goldens: ./scripts/go test ./internal/cli -run AcceptanceGolden -update
var updateAcceptance = flag.Bool("update", false, "rewrite testdata/acceptance/*.golden from the current output")

func matchesAcceptanceGolden(t *testing.T, name, text string) {
	t.Helper()
	text = strings.TrimRight(text, "\n") + "\n"
	for number, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab, which git diff --check refuses", name, number+1)
		}
	}
	path := filepath.Join("testdata", "acceptance", name+".golden")
	if *updateAcceptance {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run ./scripts/go test ./internal/cli -run AcceptanceGolden -update", err)
	}
	if string(want) != text {
		t.Errorf("%s differs; rerun with -update only if the consent change is intended\n--- golden\n%s--- got\n%s", path, want, text)
	}
}

func goldenJSON(v any) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(out.String(), "\n")
}

var opIdentity = regexp.MustCompile(`op-[0-9a-f]{32}`)

// Hashes over the preview or the retained records of one context.
var contextHash = regexp.MustCompile(`"(planSHA256|fingerprint)":"[0-9a-f]{64}"`)

// A command run keeps the typed result, so effect and tools bytes are read
// exactly as the acceptance id sees them.
type goldenRun struct {
	t       *testing.T
	app     App
	out     bytes.Buffer
	names   map[string]string
	fixture *timeFixture
}

func newGoldenRun(t *testing.T) *goldenRun {
	t.Helper()
	g := &goldenRun{t: t, names: map[string]string{}, fixture: &timeFixture{t: t}}
	g.app = App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: g.fixture, Out: &g.out, Err: &g.out}
	return g
}

func (g *goldenRun) do(want int, args ...string) {
	g.t.Helper()
	g.out.Reset()
	if code := g.app.Run(g.t.Context(), append(args, "-o", "json")); code != want {
		g.t.Fatalf("%v returned %d: %s", args, code, g.out.String())
	}
}

func (g *goldenRun) capture(args ...string) *command {
	g.t.Helper()
	c := &command{App: g.app}
	root := c.commands()
	strictFlags(root)
	root.SetArgs(append(args, "-o", "json"))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if _, err := root.ExecuteContextC(g.t.Context()); err != nil {
		g.t.Fatalf("%v: %v", args, err)
	}
	if c.operationInfo == nil || c.operationInfo.AcceptanceID == "" {
		g.t.Fatalf("%v showed no acceptance id", args)
	}
	return c
}

func (g *goldenRun) setup() {
	g.t.Helper()
	g.do(0, "context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	g.do(0, "context", "use", "--name", "test")
	active, err := g.app.Store.Open("test")
	if err != nil {
		g.t.Fatal(err)
	}
	g.names[active.ID] = "ctx-GOLDEN"
}

// Requests of a plan hash the context-bound service name, so they differ per run.
func (g *goldenRun) requests() {
	g.t.Helper()
	active, err := g.app.Store.Open("test")
	if err != nil {
		g.t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		g.t.Fatal(err)
	}
	for id, r := range state.Records {
		g.names[r.Request] = "<request:" + id + ">"
	}
}

func (g *goldenRun) commit(label, sha string) { g.names[sha] = "<commit:" + label + ">" }

func (g *goldenRun) normalize(text string) string {
	pairs := make([]string, 0, 2*len(g.names))
	for _, key := range slices.SortedFunc(maps.Keys(g.names), func(a, b string) int { return strings.Compare(g.names[a], g.names[b]) }) {
		pairs = append(pairs, key, g.names[key])
	}
	text = contextHash.ReplaceAllString(strings.NewReplacer(pairs...).Replace(text), `"$1":"<context-hash>"`)
	return opIdentity.ReplaceAllString(text, "op-GOLDEN")
}

func (g *goldenRun) normalized(v any, into any) {
	g.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		g.t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(g.normalize(string(raw))), into); err != nil {
		g.t.Fatal(err)
	}
}

// What the command passed to sensitive, rebuilt from its typed result.
type consent struct {
	owner, scope string
	point        *workspace.Point
	pins         map[string]string
	effects      []map[string]any
	tools        any
}

func (g *goldenRun) idFor(c *command, in consent) string {
	n := *c
	n.operationInfo, n.result, n.dry, n.accept, n.yes = nil, nil, true, "", false
	preview := map[string]any{}
	if in.tools != nil {
		preview["tools"] = in.tools
	}
	if err := n.sensitive(in.owner, in.scope, in.point, in.pins, in.effects, preview); err != nil {
		g.t.Fatal(err)
	}
	return n.operationInfo.AcceptanceID
}

func (g *goldenRun) render(name string, c *command, in consent) string {
	g.t.Helper()
	if real := g.idFor(c, in); real != c.operationInfo.AcceptanceID {
		g.t.Fatalf("%s: the id rebuilt from owner, scope, pins, effects and tools is %s, the command showed %s", name, real, c.operationInfo.AcceptanceID)
	}
	var out strings.Builder
	var scoped consent
	scoped.scope, scoped.tools = in.scope, in.tools
	g.normalized(in.owner, &scoped.owner)
	g.normalized(in.pins, &scoped.pins)
	g.normalized(in.effects, &scoped.effects)
	g.normalized(in.tools, &scoped.tools)
	if in.point != nil {
		point := *in.point
		g.normalized(point.ID, &point.ID)
		g.normalized(point.Owner, &point.Owner)
		g.normalized(point.Selected, &point.Selected)
		scoped.point = &point
	}
	scoped.scope = g.normalize(in.scope)
	scopedCommand := *c
	if c.isolation != nil {
		review := *c.isolation
		g.normalized(c.isolation, &review)
		scopedCommand.isolation = &review
	}
	fmt.Fprintf(&out, "## %s\n", name)
	fmt.Fprintf(&out, "command %s\n", c.path)
	fmt.Fprintf(&out, "acceptance %s\n", g.idFor(&scopedCommand, scoped))
	fmt.Fprintf(&out, "owner %s\nscope %q\nselected %q\nbindings %v\n", scoped.owner, scoped.scope, selectedOf(c, scoped.point), c.bindings)
	fmt.Fprintf(&out, "pins %s\n", goldenJSON(scoped.pins))
	if scopedCommand.isolation != nil {
		fmt.Fprintf(&out, "controllerReview %s\n", goldenJSON(scopedCommand.isolation))
	}
	if in.tools != nil {
		fmt.Fprintf(&out, "tools %s\n", g.normalize(goldenJSON(in.tools)))
	}
	fmt.Fprintf(&out, "effects %d\n", len(in.effects))
	for i, effect := range in.effects {
		fmt.Fprintf(&out, "  %d %s\n", i+1, g.normalize(goldenJSON(effect)))
	}
	return out.String()
}

func selectedOf(c *command, p *workspace.Point) string {
	if p != nil {
		return "point-GOLDEN"
	}
	return c.disposition
}

// The plan view adds kind and name to its copy of each effect.
func planEffects(c *command) []map[string]any {
	preview := c.result.(map[string]any)
	var effects []map[string]any
	if view, ok := preview["plan"].(*reviewPlan); ok {
		effects = view.Effects
	} else if listed, ok := preview["effects"].([]map[string]any); ok {
		effects = listed
	}
	if len(effects) == 0 {
		return nil
	}
	out := make([]map[string]any, len(effects))
	for i, effect := range effects {
		out[i] = maps.Clone(effect)
		if _, ok := effect["object"].(string); ok && strings.Contains(effect["object"].(string), "/") {
			if _, plan := preview["plan"].(*reviewPlan); plan {
				delete(out[i], "kind")
				delete(out[i], "name")
			}
		}
	}
	return out
}

func (g *goldenRun) head() string {
	active, err := g.app.Store.Open("test")
	if err != nil {
		g.t.Fatal(err)
	}
	head, err := active.Head(g.t.Context())
	if err != nil {
		g.t.Fatal(err)
	}
	return head
}

func (g *goldenRun) owner() string {
	active, err := g.app.Store.Open("test")
	if err != nil {
		g.t.Fatal(err)
	}
	return active.ID
}

func (g *goldenRun) applyConsent(c *command) consent {
	preview := c.result.(map[string]any)
	in := consent{owner: g.owner(), scope: "[null,false]", pins: preview["commits"].(map[string]string), effects: planEffects(c)}
	if tools, ok := preview["tools"]; ok {
		in.tools = tools
	}
	if p, ok := preview["point"].(*workspace.Point); ok {
		in.point = p
	}
	return in
}

func (g *goldenRun) retireConsent(c *command, kind, name string) consent {
	scope, _ := json.Marshal([]any{c.all, c.undeclared, kind, name, c.target, c.disposition})
	return consent{owner: g.owner(), scope: string(scope), pins: map[string]string{api.Blueprint: g.head()}, effects: planEffects(c)}
}

// Proves: SAFETY-19, SAFETY-47, SAFETY-48
// The id of apply and of the retirement commands, with the effects and pins
// that make it.
func TestAcceptanceGoldenApplyAndRetire(t *testing.T) {
	g := newGoldenRun(t)
	g.setup()
	g.commit("blueprint", g.head())
	var text strings.Builder
	apply := g.capture("apply", "--dry-run")
	text.WriteString(g.render("apply-dry-run-first-install", apply, g.applyConsent(apply)))
	g.do(0, "apply", "--yes")
	g.do(0, "apply", "--yes")
	g.do(0, "git", "update", "--from-dir", timeInputs(t, "time.example.test"), "--yes")
	g.commit("blueprint-update", g.head())
	update := g.capture("apply", "--dry-run")
	text.WriteString("\n" + g.render("apply-dry-run-source-change", update, g.applyConsent(update)))
	g.do(0, "apply", "--yes")
	g.do(0, "apply", "--yes")
	matchesAcceptanceGolden(t, "apply", text.String())

	text.Reset()
	g.requests()
	for i, c := range []struct {
		name string
		args []string
		kind string
		obj  string
	}{
		{"destroy-all", []string{"destroy", "--all", "--dry-run"}, "", ""},
		{"destroy-one-service", []string{"destroy", "--kind", "NTPServer", "--name", "time", "--dry-run"}, "NTPServer", "time"},
		{"forget-one-service", []string{"forget", "--kind", "NTPServer", "--name", "time", "--dry-run"}, "NTPServer", "time"},
	} {
		run := g.capture(c.args...)
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(g.render(c.name, run, g.retireConsent(run, c.kind, c.obj)))
	}
	matchesAcceptanceGolden(t, "retire", text.String())
}

// Every kind that retire.go names for a data-loss effect, forgotten from a
// synthetic record. Destroy needs a live driver at preview, so only forget
// reaches these kinds offline.
func TestAcceptanceGoldenForgetDataLossKinds(t *testing.T) {
	g := newGoldenRun(t)
	g.setup()
	g.do(0, "apply", "--yes")
	g.commit("blueprint", g.head())
	var kinds []api.Kind
	for _, kind := range api.Kinds() {
		name := string(kind)
		if kind.Location() == api.Input && (name == "Machine" || strings.HasPrefix(name, "Ceph") || name == "OpenShiftCluster" || name == "Registry" || name == "ArtifactServer") {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) < 6 {
		t.Fatal("data-loss kinds not found", kinds)
	}
	active, err := g.app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range kinds {
		id := string(kind) + "/golden"
		state.Records[id] = engine.Record{Object: id, Action: "reconcile", Commit: g.head(), Outcome: "done", Identity: "identity-" + string(kind), Request: "request-" + string(kind), Creator: "op-" + strings.Repeat("0", 32),
			Receipts: []engine.Receipt{{Kind: "Resource", Name: "golden", UID: "uid-1", Basis: "basis-1"}, {Kind: "Resource", Name: "other", UID: "uid-2", Basis: "basis-2"}}}
	}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for i, kind := range kinds {
		run := g.capture("forget", "--kind", string(kind), "--name", "golden", "--dry-run")
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(g.render("forget-"+string(kind), run, g.retireConsent(run, string(kind), "golden")))
	}
	matchesAcceptanceGolden(t, "forget-data-loss-kinds", text.String())
}

// Proves: SAFETY-19, SAFETY-47
// A recovery restore, a replacing restore and the activation of the restored
// point, each with its trust and data-loss effects.
func TestAcceptanceGoldenRecovery(t *testing.T) {
	g := newGoldenRun(t)
	g.setup()
	const pass = "synthetic independent passphrase"
	g.app.In = strings.NewReader(pass + "\n")
	g.do(0, "apply", "--yes")
	g.do(0, "apply", "--yes")
	path := filepath.Join(t.TempDir(), "test.bwbackup")
	g.app.In = strings.NewReader(pass + "\n")
	g.do(0, "recovery", "backup", "--output-file", path)
	g.commit("blueprint", g.head())
	archive, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	restore := func(args ...string) (*command, consent) {
		t.Helper()
		g.app.In = strings.NewReader(pass + "\n")
		c := g.capture(append([]string{"recovery", "restore", "--from-file", path, "--dry-run"}, args...)...)
		point := c.result.(map[string]any)["point"].(*workspace.Point)
		g.names[point.ID] = "point-GOLDEN"
		if point.Activation != "" {
			g.names[point.Activation] = "activation-GOLDEN"
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(archive))
		g.names[sum], g.names[host] = "<archive-sha256>", "<controller-host>"
		return c, consent{owner: point.Owner, scope: point.Name, point: point, pins: point.Selected, effects: planEffects(c)}
	}
	var text strings.Builder
	replace, in := restore("--replace")
	text.WriteString(g.render("recovery-restore-replace-existing", replace, in))
	g.app.Store.Root = t.TempDir()
	fresh, in := restore()
	text.WriteString("\n" + g.render("recovery-restore-new-controller", fresh, in))
	g.app.In = strings.NewReader(pass + "\n")
	g.do(0, "recovery", "restore", "--from-file", path, "--accept", fresh.operationInfo.AcceptanceID)
	g.do(0, "context", "use", "--name", "test")
	g.app.reviewController = isolatedController
	point := in.point
	activate := g.capture("recovery", "activate", "--point", point.ID, "--dry-run")
	g.names[activate.isolation.Activation] = "activation-GOLDEN"
	text.WriteString("\n" + g.render("recovery-activate-point", activate, g.applyConsent(activate)))
	matchesAcceptanceGolden(t, "recovery", text.String())
}

// Audit, delegation and the acceptance flags of every command path.
func TestAcceptanceGoldenCommandPolicy(t *testing.T) {
	var rows []string
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		if len(cmd.Commands()) == 0 {
			path := strings.TrimPrefix(cmd.CommandPath(), "bootwright ")
			has := func(name string) string {
				if cmd.Flags().Lookup(name) != nil {
					return name
				}
				return "-"
			}
			rows = append(rows, fmt.Sprintf("%-34s audit=%-5v delegate=%-5v flags=%s,%s,%s,%s", path, auditOperation(path), canDelegate(path), has("dry-run"), has("yes"), has("accept"), has("parallelism")))
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk((&command{}).commands())
	slices.Sort(rows)
	matchesAcceptanceGolden(t, "command-policy", strings.Join(rows, "\n"))
}

// Proves: SAFETY-19, SAFETY-47
// The id covers each input in turn. Tools are a map, so their order is the
// sorted key order; a pin that moves to another tool changes the id.
func TestAcceptanceGoldenComposition(t *testing.T) {
	tools := func(helm, oc string) map[string]engine.ToolPin {
		return map[string]engine.ToolPin{
			"helm": {Version: "4.2.2", Source: "https://tools.example.test/helm", SHA256: helm},
			"oc":   {Version: "4.20.1", Source: "https://tools.example.test/oc", SHA256: oc, Member: "oc"},
		}
	}
	effects := func() []map[string]any {
		return []map[string]any{
			{"class": "data-loss", "object": "Machine/n1", "action": "overwrite-root", "serialNumber": "os1"},
			{"class": "trust", "object": "Secret/ca", "transition": engine.TrustTransition{Phase: "add", Previous: "v1", Next: "v2", Consumers: map[string]string{"a": "1", "b": "2"}}},
			{"class": "access", "object": "Secret/login", "action": "switch", "transition": engine.TrustTransition{Phase: "switch", Previous: "v1", Next: "v2"}},
		}
	}
	type input struct {
		owner, scope string
		pins         map[string]string
		effects      []map[string]any
		tools        map[string]engine.ToolPin
		bindings     bool
		disposition  string
		operation    string
		isolation    *providers.ControllerReview
		point        *workspace.Point
	}
	base := func() input {
		return input{owner: "ctx-GOLDEN", scope: "[null,false]", pins: map[string]string{"blueprint": "aaaa", "platform": "bbbb"}, effects: effects(), tools: tools("h1", "o1")}
	}
	id := func(in input) string {
		c := &command{path: "apply", takesAccept: true}
		c.dry, c.bindings, c.disposition, c.expectedOperation, c.isolation = true, in.bindings, in.disposition, in.operation, in.isolation
		preview := map[string]any{}
		if in.tools != nil {
			preview["tools"] = in.tools
		}
		if err := c.sensitive(in.owner, in.scope, in.point, in.pins, in.effects, preview); err != nil {
			t.Fatal(err)
		}
		return c.operationInfo.AcceptanceID
	}
	type variant struct {
		name   string
		mutate func(*input)
	}
	variants := []variant{
		{"base", func(*input) {}},
		{"another-owner", func(in *input) { in.owner = "ctx-OTHER" }},
		{"another-scope", func(in *input) { in.scope = "[null,true]" }},
		{"another-blueprint-commit", func(in *input) { in.pins["blueprint"] = "cccc" }},
		{"another-repository-commit", func(in *input) { in.pins["platform"] = "dddd" }},
		{"with-bindings", func(in *input) { in.bindings = true }},
		{"disposition-retain", func(in *input) { in.disposition = "retain" }},
		{"continued-operation", func(in *input) { in.operation = "op-golden" }},
		{"no-tools", func(in *input) { in.tools = nil }},
		{"tool-pins-swapped", func(in *input) { in.tools = tools("o1", "h1") }},
		{"tool-added", func(in *input) { in.tools["kubectl"] = engine.ToolPin{Version: "1.33.0", SHA256: "k1"} }},
		{"effects-swapped", func(in *input) { in.effects[0], in.effects[1] = in.effects[1], in.effects[0] }},
		{"effects-reversed", func(in *input) { slices.Reverse(in.effects) }},
		{"effect-dropped", func(in *input) { in.effects = in.effects[:2] }},
		{"effect-field-changed", func(in *input) { in.effects[0]["serialNumber"] = "os2" }},
		{"transition-consumer-changed", func(in *input) {
			in.effects[1]["transition"] = engine.TrustTransition{Phase: "add", Previous: "v1", Next: "v2", Consumers: map[string]string{"a": "1", "b": "3"}}
		}},
		{"recovery-point", func(in *input) { in.point = &workspace.Point{ID: "point-GOLDEN", Owner: "ctx-GOLDEN"} }},
		{"recovery-point-controller-review", func(in *input) {
			in.point = &workspace.Point{ID: "point-GOLDEN", Owner: "ctx-GOLDEN"}
			in.isolation = &providers.ControllerReview{Owner: "ctx-GOLDEN", Point: "point-GOLDEN", Controller: "test", Mode: "isolated-rehearsal", Evidence: strings.Repeat("a", 64)}
		}},
	}
	var text strings.Builder
	seen := map[string]string{}
	for _, v := range variants {
		in := base()
		v.mutate(&in)
		got := id(in)
		if prior, ok := seen[got]; ok {
			t.Errorf("%s and %s share the id %s", prior, v.name, got)
		}
		seen[got] = v.name
		fmt.Fprintf(&text, "%-30s %s\n", v.name, got)
	}
	matchesAcceptanceGolden(t, "composition", text.String())
}
