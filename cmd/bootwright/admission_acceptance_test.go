package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	effectiveencoding "github.com/crmarques/bootwright/internal/desiredstate/encoding"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func exampleSources(t *testing.T) desiredstate.Sources {
	t.Helper()
	return exampleDirectory(t, "multidc-platform")
}

func exampleDirectory(t *testing.T, name string) desiredstate.Sources {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("filesystem admission is qualified for linux/amd64")
	}
	root, err := filepath.Abs(examplePath(t, name))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{root})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return sources
}

func examplePath(t *testing.T, name string) string {
	t.Helper()
	path, ok := exampleDirectories(t)[name]
	if !ok {
		t.Fatalf("no categorized example named %q", name)
	}
	return path
}

const refusedExample = "multidc-platform"

var trackedExamples struct {
	once        sync.Once
	directories map[string]string
	err         error
}

// Discover tracked scenarios without entering ignored or untracked local input.
// The listing runs once per test binary; each caller gets its own copy.
func exampleDirectories(t *testing.T) map[string]string {
	t.Helper()
	trackedExamples.once.Do(func() {
		trackedExamples.directories, trackedExamples.err = listTrackedExamples()
	})
	if trackedExamples.err != nil {
		t.Fatal(trackedExamples.err)
	}
	return maps.Clone(trackedExamples.directories)
}

func listTrackedExamples() (map[string]string, error) {
	root := filepath.Join("..", "..")
	command := exec.Command("git", "ls-files", "-z", "--", "examples")
	command.Dir = root
	command.Env = slices.DeleteFunc(os.Environ(), func(value string) bool { return strings.HasPrefix(value, "GIT_") })
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("list tracked examples: %w", err)
	}
	examples := map[string]string{}
	tracked := map[string]bool{}
	for name := range strings.SplitSeq(string(output), "\x00") {
		tracked[name] = true
		parts := strings.Split(name, "/")
		if len(parts) < 4 || parts[1] == "wip" {
			continue
		}
		directory := filepath.Join(root, filepath.FromSlash(strings.Join(parts[:3], "/")))
		if previous, exists := examples[parts[2]]; exists && previous != directory {
			return nil, fmt.Errorf("duplicate example name %q in %s and %s", parts[2], previous, directory)
		}
		examples[parts[2]] = directory
	}
	for _, directory := range examples {
		relative, err := filepath.Rel(root, directory)
		if err != nil || !tracked[filepath.ToSlash(filepath.Join(relative, "environment.yaml"))] {
			return nil, fmt.Errorf("example %s needs a tracked environment.yaml file", directory)
		}
	}
	if len(examples) == 0 {
		return nil, errors.New("no categorized example was found under examples/")
	}
	return examples, nil
}

func readAcceptanceFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "admission", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func expandedExampleSources(t *testing.T) desiredstate.Sources {
	t.Helper()
	sources := exampleSources(t)
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "acceptance-extras.yaml"), readAcceptanceFixture(t, "extras.yaml")))
	return sources
}

// refusedKinds are the kinds the reference and the extras declare that
// admission refuses until their later slices (storage family refusals): the
// admissible projection cannot carry one, and no other kind may be missing
// from it.
var refusedKinds = []api.Kind{api.CephConsumer}

const (
	admissibleCephSources = "acceptance-ceph.yaml"
)

// mustReplaceOnce rewrites body and fails the test when the text it edits is
// gone, so a changed reference cannot silently stop being projected.
func mustReplaceOnce(t *testing.T, path, body, old, replacement string) string {
	t.Helper()
	if strings.Count(body, old) != 1 {
		t.Fatalf("%s: the projection expects %q exactly once", path, old)
	}
	return strings.Replace(body, old, replacement, 1)
}

// admissibleExampleSources is the reference as admission accepts it today:
// the Ceph sources and their FDF package consumers dropped (hubs retain an
// NMState fixture), a non-stretch CephCluster with its policy and pool
// substituted from testdata, external cluster endpoints projected onto
// platform none, and the extras without the refused families. The public
// example is untouched; its own refusals are pinned by referenceRefusals.
func admissibleExampleSources(t *testing.T, withExtras bool) desiredstate.Sources {
	t.Helper()
	sources := exampleSources(t)
	root := sources.Roots[0]
	ceph := filepath.Join(root, "clusters", "ceph") + string(filepath.Separator)
	var files []desiredstate.SourceFile
	dropped := 0
	for _, file := range sources.Files {
		body := string(file.Bytes())
		switch {
		case strings.HasPrefix(file.Path(), ceph):
			dropped++
			continue
		case strings.Contains(body, "kind: OpenShiftCluster\n") && strings.Contains(body, "    platform:\n      baremetal:\n"):
			body = mustReplaceOnce(t, file.Path(), body, "    platform:\n      baremetal:\n        provisioningNetwork: disabled\n", "    platform:\n      none: {}\n")
		case strings.Contains(body, "kind: ClusterAddonBinding\n"):
			kept, _, found := strings.Cut(body, "    fdf:\n")
			if !found {
				t.Fatalf("%s: projection expects the fdf package", file.Path())
			}
			body = kept
			if strings.HasSuffix(body, "  packages:\n") {
				body += "    nmstate:\n      subscription:\n        channel: example-channel\n        startingCSV: kubernetes-nmstate-operator.v0.0.0\n"
			}
		default:
			files = append(files, file)
			continue
		}
		files = append(files, desiredstate.NewSourceFile(file.Path(), []byte(body)))
	}
	if dropped != 14 {
		t.Fatalf("the projection dropped %d sources, want the 14 Ceph sources", dropped)
	}
	files = append(files, desiredstate.NewSourceFile(filepath.Join(root, admissibleCephSources), readAcceptanceFixture(t, "ceph-admissible.yaml")))
	if withExtras {
		files = append(files, desiredstate.NewSourceFile(filepath.Join(root, "acceptance-extras.yaml"), admissibleExtras(t)))
	}
	sources.Files = files
	return sources
}

// admissibleExtras is extras.yaml without its documents of refused kinds.
func admissibleExtras(t *testing.T) []byte {
	t.Helper()
	var kept []string
	removed := 0
	for _, document := range strings.Split(string(readAcceptanceFixture(t, "extras.yaml")), "\n---\n") {
		refused := false
		for _, kind := range refusedKinds {
			refused = refused || strings.Contains(document, "kind: "+string(kind)+"\n")
		}
		if refused {
			removed++
			continue
		}
		kept = append(kept, document)
	}
	if removed != 1 {
		t.Fatalf("the extras hold %d refused documents, want the external export", removed)
	}
	return []byte(strings.Join(kept, "\n---\n"))
}

type acceptanceCompilation struct {
	once   sync.Once
	state  *compilation.State
	report *compilation.Report
	err    error
}

var acceptanceCompilations struct {
	sync.Mutex
	byContent map[[sha256.Size]byte]*acceptanceCompilation
}

func acceptanceKey(sources desiredstate.Sources) [sha256.Size]byte {
	digest := sha256.New()
	section := func(label string, values ...string) {
		fmt.Fprintf(digest, "%s %d\n", label, len(values))
		for _, value := range values {
			fmt.Fprintf(digest, "%d:%s", len(value), value)
		}
	}
	files := func(label string, group []desiredstate.SourceFile) {
		section(label)
		for _, file := range group {
			section(file.Path(), string(file.Bytes()))
		}
	}
	files("files", sources.Files)
	section("roots", sources.Roots...)
	section("skipped", sources.SkippedSecrets...)
	var key [sha256.Size]byte
	digest.Sum(key[:0])
	return key
}

// compileAcceptance compiles each distinct set of sources once per test
// binary. The state is an immutable value (every accessor of its catalogs
// returns copies), and the report's slices are cloned for each caller.
func compileAcceptance(t *testing.T, sources desiredstate.Sources) (*compilation.State, *compilation.Report) {
	t.Helper()
	state, report, err := compiledAcceptance(sources)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return state, report
}

// compiledAcceptance is compileAcceptance's cached compilation, returning
// admission's refusal instead of failing the caller.
func compiledAcceptance(sources desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	key := acceptanceKey(sources)
	acceptanceCompilations.Lock()
	if acceptanceCompilations.byContent == nil {
		acceptanceCompilations.byContent = map[[sha256.Size]byte]*acceptanceCompilation{}
	}
	entry := acceptanceCompilations.byContent[key]
	if entry == nil {
		entry = &acceptanceCompilation{}
		acceptanceCompilations.byContent[key] = entry
	}
	acceptanceCompilations.Unlock()
	entry.once.Do(func() {
		entry.state, entry.report, entry.err = wireCompiler().Compile(context.Background(), sources)
	})
	if entry.err != nil {
		return nil, nil, entry.err
	}
	report := *entry.report
	report.Diagnostics = slices.Clone(report.Diagnostics)
	report.ExcludedContainerClusters = slices.Clone(report.ExcludedContainerClusters)
	report.ExcludedStorageClusters = slices.Clone(report.ExcludedStorageClusters)
	report.Advisories = slices.Clone(report.Advisories)
	return entry.state, &report, nil
}

func requireObject(t *testing.T, catalog api.Catalog, kind api.Kind, name string) api.Object {
	t.Helper()
	object, ok := catalog.Find(kind, name)
	if !ok {
		t.Fatalf("missing %s/%s", kind, name)
	}
	return object
}

// The reference includes later service families and stretch intent. Admission
// refuses those declarations explicitly rather than dropping them from input.
func TestActualCLIRefusesFutureReferenceFeatures(t *testing.T) {
	t.Parallel()
	sources := exampleSources(t)
	if len(sources.Files) != 109 {
		t.Fatalf("reference discovery: got %d files, want 109", len(sources.Files))
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"validate", "--input-dir", sources.Roots[0], "--output", "json"}, &out, &errOut)
	var result struct {
		OK          bool
		Diagnostics []diagnostics.Diagnostic
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err, out.String())
	}
	if code == 0 || errOut.Len() != 0 || result.OK {
		t.Fatalf("reference admission: code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	requireReferenceRefusals(t, result.Diagnostics, false)
}

// TestReferenceReadmeListsExactlyTheReferenceRefusals holds the reference
// README's expected-failure bullets to referenceRefusals: each bullet claims
// its diagnostics, every diagnostic belongs to exactly one bullet, and a bullet
// that claims none or a bullet outside the table fails.
func TestReferenceReadmeListsExactlyTheReferenceRefusals(t *testing.T) {
	t.Parallel()
	modules := func(d diagnosticTuple) bool {
		return d.field == "$.spec.mgrModules"
	}
	global := func(d diagnosticTuple) bool { return strings.HasPrefix(d.field, "$.spec.config.global.") }
	bullets := map[string]func(diagnosticTuple) bool{
		"External endpoint sources on the two baremetal OpenShiftClusters.": func(d diagnosticTuple) bool {
			return d.kind == "OpenShiftCluster" && strings.HasPrefix(d.field, "$.spec.install.endpoints.")
		},
		"Manager-module intent.": modules,
		"Proxy choices on RHEL Machines with no configured repositories.": func(d diagnosticTuple) bool {
			return d.code == "api.deferred" && d.kind == "Machine" && d.field == "$.spec.proxy"
		},
		"Unqualified global Ceph options, including missing members of the currently qualified pool-default pair.": global,
	}
	data, err := os.ReadFile(filepath.Join(examplePath(t, "multidc-platform"), "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, found := strings.Cut(string(data), "The expected result is failure with explicit diagnostics for:\n\n")
	if !found {
		t.Fatal("the reference README states no expected-failure list")
	}
	list, _, _ = strings.Cut(list, "\n\n")
	listed := map[string]bool{}
	for item := range strings.SplitSeq(strings.TrimPrefix(list, "- "), "\n- ") {
		item = strings.Join(strings.Fields(item), " ")
		if bullets[item] == nil {
			t.Errorf("the reference README expects %q, which no reference refusal raises", item)
		}
		listed[item] = true
	}
	for bullet, claims := range bullets {
		if !listed[bullet] {
			t.Errorf("the reference README omits %q", bullet)
		}
		if !slices.ContainsFunc(referenceRefusals(), claims) {
			t.Errorf("no reference refusal raises %q", bullet)
		}
	}
	for _, d := range referenceRefusals() {
		owners := 0
		for _, claims := range bullets {
			if claims(d) {
				owners++
			}
		}
		if owners != 1 {
			t.Errorf("the reference refusal %s belongs to %d README bullets", d, owners)
		}
	}
}

// diagnosticTuple names one diagnostic by what an author reads: its code, the
// object it is about and the field it points at.
type diagnosticTuple struct{ code, kind, name, field string }

func (d diagnosticTuple) String() string {
	return strings.Join([]string{d.code, d.kind, d.name, d.field}, " | ")
}

const (
	laterServiceRefusal = "$.spec"
	storageClusterKind  = string(api.CephCluster)
	multidcCluster      = "ceph-multidc-01"
)

// referenceRefusals is the complete set of diagnostics the unmodified
// reference raises: the managed Ceph cluster's per-field qualification
// refusals, and each storage family refused until its
// later slice. A diagnostic outside the set, or a missing one, fails.
func referenceRefusals() []diagnosticTuple {
	cluster := func(field string) diagnosticTuple {
		return diagnosticTuple{"api.invariant", storageClusterKind, multidcCluster, field}
	}
	result := []diagnosticTuple{
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-01", "$.spec.install.endpoints.api.source.type"},
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-01", "$.spec.install.endpoints.api-int.source.type"},
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-01", "$.spec.install.endpoints.ingress.source.type"},
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-02", "$.spec.install.endpoints.api.source.type"},
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-02", "$.spec.install.endpoints.api-int.source.type"},
		{"api.invariant", "OpenShiftCluster", "ocp-multidc-02", "$.spec.install.endpoints.ingress.source.type"},

		cluster("$.spec.config.global.mon_osd_down_out_subtree_limit"),
		cluster("$.spec.config.global.osd_pool_default_pg_autoscale_mode"),
		{"api.required", storageClusterKind, multidcCluster, "$.spec.config.global.osd_pool_default_min_size"},
		{"api.required", storageClusterKind, multidcCluster, "$.spec.config.global.osd_pool_default_size"},
		cluster("$.spec.mgrModules"),
	}
	for _, name := range []string{"storage-a-01", "storage-a-02", "storage-a-03", "storage-b-01", "storage-b-02", "storage-b-03"} {
		result = append(result, diagnosticTuple{"api.deferred", "Machine", name, "$.spec.proxy"})
	}
	return result
}

// expandedRefusals adds what the acceptance extras contribute to the
// reference's: one more refused storage family, the NVMe-oF subsystem whose
// gateway service only the admissible projection declares, the SMB resources
// a stretch cluster refuses, and the warning every CustomPlaybook raises
// because it cannot execute.
func expandedRefusals() []diagnosticTuple {
	return append(referenceRefusals(),
		diagnosticTuple{"api.invariant", "CephConsumer", "acceptance-external-export", laterServiceRefusal},
		diagnosticTuple{"api.reference", "CephNVMeoFSubsystem", "acceptance-nvmeof", "$.spec.serviceRef"},
		diagnosticTuple{"api.invariant", "CephSMBResource", "acceptance-smb-users", "$.spec.clusterRef"},
		diagnosticTuple{"api.invariant", "CephSMBResource", "acceptance-smb", "$.spec.clusterRef"},
		diagnosticTuple{"api.deferred", "CustomPlaybook", "acceptance-playbook", laterServiceRefusal},
		diagnosticTuple{"api.deferred", "Machine", "acceptance-clone-node", "$.spec.proxy"},
		diagnosticTuple{"api.unrealized", "LoadBalancer", "acceptance-load-balancer", "$.spec.management"},
		diagnosticTuple{"api.unrealized", "OpenShiftCluster", "acceptance-sno", "$.spec.distribution.type"},
	)
}

func requireReferenceRefusals(t *testing.T, sink []diagnostics.Diagnostic, expanded bool) {
	t.Helper()
	want := referenceRefusals()
	if expanded {
		want = expandedRefusals()
	}
	missing := map[diagnosticTuple]int{}
	for _, tuple := range want {
		missing[tuple]++
	}
	for _, d := range sink {
		tuple := diagnosticTuple{code: d.Code, field: d.Field}
		if d.Object != nil {
			tuple.kind, tuple.name = d.Object.Kind, d.Object.Name
		}
		if missing[tuple] == 0 {
			t.Errorf("unexpected diagnostic outside the reference's refusal set: %s: %s", tuple, d.Message)
			continue
		}
		missing[tuple]--
	}
	for tuple, count := range missing {
		if count != 0 {
			t.Errorf("expected refusal is missing: %s", tuple)
		}
	}
}

// Target tools are selected by the graph alone: the clusters and providers this
// supported example declares are what pull the OpenShift clients in, at the
// versions it declares, and nothing else contributes one.
func TestActualExampleSelectsTargetToolsFromItsClusters(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno"))
	tools, err := controller.SelectTools(state.Effective())
	want := []evidence.ToolRequest{
		defaultToolRequest(t, "helm"),
		{Kind: "openshift-clients", Version: "4.21.15", Compatibility: "openshift"},
		{Kind: "openshift-install", Version: "4.21.15", Compatibility: "openshift"},
	}
	if err != nil || !slices.Equal(tools, want) {
		t.Fatalf("target tools: %#v err=%v", tools, err)
	}
}

func TestActualCompilerRefusesFutureKindsAndAdditionalVariants(t *testing.T) {
	t.Parallel()
	sources := expandedExampleSources(t)
	state, report, err := wireCompiler().Compile(context.Background(), sources)
	if err == nil || state != nil || report != nil {
		t.Fatal("future reference unexpectedly compiled")
	}
	requireReferenceRefusals(t, diagnostics.Of(err), true)
	if len(api.Kinds()) != 39 {
		t.Fatalf("kind catalog changed: %d", len(api.Kinds()))
	}
}

// The projection is the full-wiring positive coverage the reference cannot
// give while it declares refused families: every kind but the refused ones
// reaches the effective graph from the reference, the replication profile or, for Network, the lab-networks example, for CephSignOn the observability example, and for TrustedSigner the release mirror example. A kind added to the
// catalog without coverage, or a family admitted without leaving the
// allow-list, fails here.
func TestActualAdmissibleProjectionAdmitsEveryKindButTheRefusedFamilies(t *testing.T) {
	t.Parallel()
	state, report := compileAcceptance(t, admissibleExampleSources(t, true))
	replication, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-2x4-nodes-ceph-multisite"))
	networks, _ := compileAcceptance(t, exampleDirectory(t, "lab-networks"))
	signOn, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-4-nodes-ceph-observability"))
	signers, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno-release-mirror"))
	kinds := api.Kinds()
	if len(kinds) != 39 {
		t.Fatalf("kind catalog changed: %d; cover the new kind in the reference or the extras", len(kinds))
	}
	for _, kind := range kinds {
		covered := len(state.Effective().OfKind(kind)) != 0 || kind == api.CephReplication && len(replication.Effective().OfKind(kind)) != 0 ||
			kind == api.Network && len(networks.Effective().OfKind(kind)) != 0 || kind == api.CephSignOn && len(signOn.Effective().OfKind(kind)) != 0 ||
			kind == api.TrustedSigner && len(signers.Effective().OfKind(kind)) != 0
		switch refused := slices.Contains(refusedKinds, kind); {
		case refused && covered:
			t.Errorf("kind %s is admitted now: remove it from refusedKinds and cover it", kind)
		case !refused && !covered:
			t.Errorf("kind %s has no full-wiring positive admission coverage", kind)
		}
	}
	if report.Counts != (compilation.Counts{FilesSeen: 97, ObjectsDecoded: 137}) {
		t.Errorf("projection counts: %#v", report.Counts)
	}
	wantAdvisories := map[diagnosticTuple]bool{}
	for _, issue := range expandedRefusals() {
		if issue.code == "api.deferred" {
			wantAdvisories[issue] = true
		}
	}
	for _, d := range report.Diagnostics {
		if d.Code == "api.unrealized" {
			continue
		}
		tuple := diagnosticTuple{code: d.Code, field: d.Field}
		if d.Object != nil {
			tuple.kind, tuple.name = d.Object.Kind, d.Object.Name
		}
		if !wantAdvisories[tuple] {
			t.Errorf("unexpected projection diagnostic: %s", tuple)
		}
		delete(wantAdvisories, tuple)
	}
	if len(wantAdvisories) != 0 {
		t.Errorf("missing projection advisories: %v", wantAdvisories)
	}
	installed := requireObject(t, state.Effective(), api.Machine, "storage-a-01")
	if installed.Spec().Get("access", "ssh", "user").Text() != "bootwright" || installed.Spec().Get("access", "ssh", "auth", "privateKeyRef").Text() != "bootwright-machine-key" {
		t.Fatal("installed Machine access was not derived")
	}
	if requireObject(t, state.Authored(), api.Machine, "storage-a-01").Spec().Has("access") {
		t.Fatal("authored Machine acquired effective access")
	}
}

func TestActualAdmissibleProjectionNormalizesAndDefaultsItsExtras(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, admissibleExampleSources(t, true))
	playbook := requireObject(t, state.Effective(), api.CustomPlaybook, "acceptance-playbook")
	if playbook.Spec().Get("enabled").Bool() || playbook.Spec().Get("extraVars", "literal").Type() != api.String || playbook.Spec().Get("extraVars", "fraction").Type() != api.Number {
		t.Fatal("reserved playbook declaration changed")
	}
	libvirt := requireObject(t, state.Effective(), api.InfraProvider, "acceptance-libvirt")
	if libvirt.Spec().Get("libvirt", "bmcEmulation", "port").Text() != "8000" || libvirt.Spec().Get("libvirt", "uri").Text() != "qemu:///system" {
		t.Fatal("libvirt emulated BMC defaults missing")
	}
	if libvirt.Spec().Get("libvirt", "bmcEmulation", "bindAddress").Text() != "192.0.2.60" {
		t.Fatal("the emulated BMC's authored listener address changed")
	}
	vsphere := requireObject(t, state.Effective(), api.InfraProvider, "acceptance-vsphere")
	if vsphere.Spec().Get("vsphere", "machineProfiles").Items()[0].Get("placementRef").Text() != "example-zone" {
		t.Fatal("vSphere domain default missing")
	}
	clone := requireObject(t, state.Effective(), api.MachineInstallProfile, "acceptance-clone")
	if !clone.Spec().Get("installer", "templateClone", "seed", "cloudInit", "growRootFilesystem").Bool() {
		t.Fatal("clone seed default missing")
	}
	for _, service := range []struct {
		kind       api.Kind
		name, port string
	}{{api.Proxy, "acceptance-proxy", "3128"}, {api.DNSServer, "acceptance-dns", "53"}, {api.NTPServer, "acceptance-ntp", "123"}, {api.Registry, "acceptance-registry", "5000"}} {
		component := requireObject(t, state.Effective(), service.kind, service.name)
		if component.Spec().Get("port").Text() != service.port {
			t.Errorf("service %s missing default port %s", service.name, service.port)
		}
	}
	if requireObject(t, state.Effective(), api.CephCluster, "acceptance-external-storage").Spec().Has("ceph") {
		t.Fatal("external storage acquired managed configuration")
	}
	sno := requireObject(t, state.Effective(), api.OpenShiftCluster, "acceptance-sno")
	if sno.Spec().Get("install", "endpoints", "api", "address").Text() != "192.0.2.220" || !sno.Spec().Has("install", "platform", "none") {
		t.Fatal("single-node endpoint/platform derivation missing")
	}
}

// The graph alone selects the target tools of the reference's clusters and
// providers, KubeVirt's client included. The extras are left out: their
// single-node cluster pins a release image, which tool selection refuses.
func TestActualAdmissibleProjectionSelectsKubeVirtTools(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, admissibleExampleSources(t, false))
	tools, err := controller.SelectTools(state.Effective())
	want := []evidence.ToolRequest{
		defaultToolRequest(t, "helm"),
		{Kind: "openshift-clients", Version: "4.21.15", Compatibility: "openshift"},
		{Kind: "openshift-install-fips", Version: "4.21.15", Compatibility: "openshift"},
		defaultToolRequest(t, "virtctl"),
	}
	if err != nil || !slices.Equal(tools, want) {
		t.Fatalf("target tools: %#v err=%v", tools, diagnostics.Of(err))
	}
}

func TestActualCompilerSourceOrderIndependence(t *testing.T) {
	t.Parallel()
	sources := exampleDirectory(t, "lab-rhel")
	before := make([][]byte, len(sources.Files))
	for i, file := range sources.Files {
		before[i] = file.Bytes()
	}
	state, report := compileAcceptance(t, sources)
	canonical, err := effectiveencoding.JSON(context.Background(), state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	reversed := sources
	reversed.Files = slices.Clone(sources.Files)
	slices.Reverse(reversed.Files)
	again, againReport := compileAcceptance(t, reversed)
	other, err := effectiveencoding.JSON(context.Background(), again.Effective())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, other) || report.Counts != againReport.Counts {
		t.Fatal("source ordering affected effective graph or counts")
	}
	for i, file := range sources.Files {
		if !bytes.Equal(before[i], file.Bytes()) {
			t.Fatal("compiler changed acquired source bytes")
		}
	}
	for _, object := range state.Effective().Objects() {
		peer, ok := again.Effective().Find(object.Kind(), object.Name())
		if !ok || !object.Value().Equal(peer.Value()) {
			t.Fatal("source order changed object", object.Identity())
		}
	}
}

func TestFutureReferenceRefusalsAreSourceOrderIndependent(t *testing.T) {
	t.Parallel()
	sources := exampleSources(t)
	before := admissionFingerprint(t, sources)
	reversed := sources
	reversed.Files = slices.Clone(sources.Files)
	slices.Reverse(reversed.Files)
	if !bytes.Equal(before, admissionFingerprint(t, reversed)) {
		t.Fatal("source order changed future-reference refusals")
	}
}

func TestActualCompilerDefaultPrecedencePreservesExplicitValues(t *testing.T) {
	t.Parallel()
	data := readAcceptanceFixture(t, "defaults.yaml")
	sources := desiredstate.Sources{Files: []desiredstate.SourceFile{desiredstate.NewSourceFile("/synthetic/environment.yaml", data)}, Roots: []string{"/synthetic"}}
	state, _ := compileAcceptance(t, sources)
	inherited := requireObject(t, state.Effective(), api.Machine, "inherited")
	explicit := requireObject(t, state.Effective(), api.Machine, "explicit")
	local := requireObject(t, state.Effective(), api.Machine, "local")
	if inherited.Spec().Get("access", "ssh", "port").Text() != "2200" || inherited.Spec().Get("access", "ssh", "addressRef").Text() != "ssh" {
		t.Fatal("Environment values did not precede conventional defaults")
	}
	if explicit.Spec().Get("access", "ssh", "port").Text() != "2222" || explicit.Spec().Get("access", "ssh", "addressRef").Text() != "fqdn" || explicit.Spec().Get("network", "addresses").Len() != 1 {
		t.Fatal("explicit scalar or empty list lost precedence")
	}
	if !local.Spec().Has("access", "local") || local.Spec().Has("access", "ssh") {
		t.Fatal("inactive access defaults crossed authored union choice")
	}
	playbook := requireObject(t, state.Effective(), api.CustomPlaybook, "disabled")
	if playbook.Spec().Get("enabled").Bool() || playbook.Spec().Get("order").Text() != "0" || playbook.Spec().Get("tags").Len() != 0 {
		t.Fatal("explicit false, zero, or empty collection changed")
	}
	if len(state.Effective().OfKind(api.Secret)) != 0 || len(state.Effective().OfKind(api.OpenShiftCluster)) != 0 {
		t.Fatal("unused defaults created objects or retention edges")
	}
}

func TestActualCompilerCanonicalEffectiveOutputIsInspectionOnly(t *testing.T) {
	t.Parallel()
	sources := exampleDirectory(t, "lab-rhel")
	state, _ := compileAcceptance(t, sources)
	data, err := effectiveencoding.YAML(context.Background(), state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("trustedMode")) || bytes.Contains(data, []byte("effectiveMode")) {
		t.Fatal("effective output contains a validation bypass marker")
	}
	copy := desiredstate.Sources{Files: []desiredstate.SourceFile{desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "effective.yaml"), data)}, Roots: slices.Clone(sources.Roots)}
	if state, _, err := wireCompiler().Compile(context.Background(), copy); err == nil || state != nil {
		t.Fatal("effective access incorrectly became ordinary authored input")
	} else {
		found := false
		for _, d := range diagnostics.Of(err) {
			found = found || d.Object != nil && d.Object.Kind == string(api.Machine) && d.Field == "$.spec.access"
		}
		if !found {
			t.Fatal("effective reload did not reject authored Machine access", diagnostics.Of(err))
		}
	}
	// Machine network declarations remain present; composed native addresses
	// belong to internal evidence rather than canonical template replacement.
	if !bytes.Contains(data, []byte("segmentRef: lab-guests")) || !bytes.Contains(data, []byte("nicRef: enp1s0")) || !bytes.Contains(data, []byte("configRef: lab-guests")) {
		t.Fatal("canonical output lost Machine declaration structure")
	}
}

func FuzzAdmissionCompiler(f *testing.F) {
	const environment = `apiVersion: bootwright.io/v1alpha1
kind: Environment
metadata:
  name: fuzz

spec:
  controller: {machineRef: service-host}

  domains:
    base: example.test
`
	for _, seed := range []string{
		"",
		"apiVersion: bootwright.io/v1alpha1\nkind: Proxy\nmetadata: {name: egress}\nspec: {management: external, connection: {httpProxy: 'http://proxy.example.test:3128'}}\n",
		"apiVersion: bootwright.io/v1alpha1\nkind: DNSServer\nmetadata: {name: resolver}\nspec: {management: external, address: '2001:0db8::53'}\n",
		"apiVersion: bootwright.io/v1alpha1\nkind: NTPServer\nmetadata: {name: clock}\nspec: {management: external, address: time.example.test}\n",
		"apiVersion: bootwright.io/v1alpha1\nkind: ArtifactServer\nmetadata: {name: artifacts}\nspec: {management: external, endpoints: [{name: media, url: 'https://artifacts.example.test'}]}\n",
		"apiVersion: bootwright.io/v1alpha1\nkind: Registry\nmetadata: {name: mirror}\nspec: {management: external, url: registry.example.test}\n",
		"apiVersion: bootwright.io/v1alpha1\nkind: LoadBalancer\nmetadata: {name: ingress}\nspec: {management: external, bindAddresses: [{address: '192.0.2.10'}]}\n",
		`apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: host

spec:
  os:
    provided: {}
`,
		`apiVersion: bootwright.io/v1alpha1
kind: NetworkConfig
metadata:
  name: net

spec:
  nmstate:
    interfaces:
      - name: eth0
        type: ethernet
        ipv4:
          address:
            - ip: 192.0.2.1
`,
		`apiVersion: bootwright.io/v1alpha1
kind: InfraProvider
metadata:
  name: host

spec:
  baremetal: {}

  libvirt:
    machineRef: missing
`,
		`apiVersion: bootwright.io/v1alpha1
kind: CephConsumer
metadata:
  name: export

spec:
  clusterRef: missing

  externalDetails:
    fromSecretRef: missing
`,
	} {
		f.Add([]byte(seed), false)
	}
	f.Add([]byte(environment+`
  defaults:
    OpenShiftCluster:
      install:
        platform:
          none: {}
          baremetal: {}
`), true)
	f.Fuzz(func(t *testing.T, body []byte, completeStream bool) {
		if len(body) > 32<<10 {
			t.Skip()
		}
		content := slices.Clone(body)
		if !completeStream {
			content = append([]byte(environment+"\n---\n"+serviceHost+"\n---\n"), content...)
		}
		sources := desiredstate.Sources{Files: []desiredstate.SourceFile{desiredstate.NewSourceFile("/synthetic/environment.yaml", content)}, Roots: []string{"/synthetic"}}
		before := sources.Files[0].Bytes()
		first := admissionFingerprint(t, sources)
		second := admissionFingerprint(t, sources)
		if !bytes.Equal(first, second) {
			t.Fatal("admission outcome depends on prior calls")
		}
		if !bytes.Equal(before, sources.Files[0].Bytes()) || !bytes.Equal(content, before) {
			t.Fatal("admission mutated its input")
		}
	})
}

func admissionFingerprint(t *testing.T, sources desiredstate.Sources) []byte {
	t.Helper()
	state, report, err := wireCompiler().Compile(context.Background(), sources)
	if err != nil {
		if state != nil || report != nil {
			t.Fatal("failed compilation returned partial successful state")
		}
		data, jsonErr := json.Marshal(diagnostics.Of(err))
		if jsonErr != nil {
			t.Fatal(jsonErr)
		}
		return append([]byte("failure:"), data...)
	}
	if state == nil || report == nil {
		t.Fatal("successful compilation omitted state or report")
	}
	data, encodeErr := effectiveencoding.JSON(context.Background(), state.Effective())
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	counts, countErr := json.Marshal(report)
	if countErr != nil {
		t.Fatal(countErr)
	}
	return []byte(strings.Join([]string{"success", string(counts), string(data)}, "\n"))
}
