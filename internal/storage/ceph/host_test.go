package ceph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

func plannedBlocks(t *testing.T) map[string]reconciliation.Block {
	t.Helper()
	blocks := map[string]reconciliation.Block{}
	for _, block := range plannedCephPlan(t, childOf(api.CephRBDImage, "disk", "poolRef", "volumes", "sizeBytes", 10737418240)).Blocks {
		blocks[block.ID] = block
	}
	return blocks
}

func plannedCephPlan(t *testing.T, extra ...api.Object) reconciliation.Plan {
	t.Helper()
	return plannedCephPlanWith(t, nil, extra...)
}

func plannedCephPlanWith(t *testing.T, change func(api.Value) api.Value, extra ...api.Object) reconciliation.Plan {
	t.Helper()
	catalog := api.NewCatalog(append(pinnedCatalog(t, change).Objects(), extra...))
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	runner := &recordingRunner{}
	var definitions []reconciliation.BlockDefinition
	for _, capability := range []lifecycle.Capability{NewImage(runner), NewHost(runner), New(api.CephCluster, runner), New(api.CephPool, runner), New(api.CephClient, runner), New(api.CephRBDImage, runner), New(api.CephFilesystem, runner), New(api.CephSubvolume, runner)} {
		plan, err := capability.Plan(context.Background(), input)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		definitions = append(definitions, plan.Definitions...)
	}
	for _, kind := range []string{"Machine", "MachineInstallProfile"} {
		for _, name := range []string{"node-1", "node-2", "node-3", "rhel"} {
			definitions = append(definitions, reconciliation.BlockDefinition{ID: strings.ToLower(kind) + "-" + name, Description: "synthetic " + name, Stage: reconciliation.StageMachines, Kind: kind, Object: name, Implementation: "synthetic", ContentDigest: strings.Repeat("f", 64), Request: json.RawMessage(`{}`)})
		}
	}
	plan, err := familyPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if runner.calls != 0 {
		t.Fatal("planning reached the runner")
	}
	return plan
}

func TestPlanGoldenCarriesHostBlocksTheirDependenciesAndExclusivity(t *testing.T) {
	blocks := plannedBlocks(t)
	type row struct {
		Dependencies   []string `json:"dependencies"`
		Exclusive      []string `json:"exclusive"`
		ID             string   `json:"id"`
		Implementation string   `json:"implementation"`
		Stage          string   `json:"stage"`
	}
	rows := []row{}
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range blocks {
			if strings.HasPrefix(id, "ceph-") && !yield(id) {
				return
			}
		}
	}) {
		block := blocks[id]
		rows = append(rows, row{Dependencies: block.Dependencies, Exclusive: append([]string{}, block.Exclusive...), ID: id, Implementation: block.Implementation, Stage: string(block.Stage)})
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "plan-blocks", data, false)
	hosts := []string{}
	for _, machineName := range []string{"node-1", "node-2", "node-3"} {
		id := HostBlockID("example", machineName)
		hosts = append(hosts, id)
		block, ok := blocks[id]
		if !ok || block.Implementation != HostImplementation || block.Stage != reconciliation.StageClusters || len(block.Exclusive) != 0 {
			t.Fatalf("host block %s: %+v", id, block)
		}
		for _, want := range []string{ImageBlockID("example"), "machine-" + machineName, "machineinstallprofile-rhel"} {
			if !slices.Contains(block.Dependencies, want) {
				t.Fatalf("%s does not depend on %s: %v", id, want, block.Dependencies)
			}
		}
		for _, other := range block.Dependencies {
			if strings.HasPrefix(other, "ceph-host-") || other == "ceph-cluster-example" {
				t.Fatalf("%s is serialized behind %s, so the hosts cannot run concurrently", id, other)
			}
		}
	}
	for _, id := range append([]string{ImageBlockID("example")}, hosts...) {
		if !slices.Contains(blocks["ceph-cluster-example"].Dependencies, id) {
			t.Fatalf("the cluster block does not depend on %s: %v", id, blocks["ceph-cluster-example"].Dependencies)
		}
	}
	request, err := DecodeRequest(blocks["ceph-cluster-example"].Request)
	if err != nil || request.Packages != nil {
		t.Fatalf("the cluster block still carries the package transaction: %+v %v", request.Packages, err)
	}
}

func TestHostPreparationReportsItsPlannedStepsAsGroupsOfItsMachine(t *testing.T) {
	catalog := pinnedCatalog(t, nil)
	plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"})
	if err != nil || len(plan.Definitions) != 3 {
		t.Fatalf("host plan %d blocks %v", len(plan.Definitions), diagnostics.Of(err))
	}
	want := []string{"install-packages", "pull-ceph-image", "prove-runtime", "prove-route", "identify-devices"}
	for _, definition := range plan.Definitions {
		r, err := DecodeHostRequest(definition.Request)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		host, _ := r.target()
		ids := []string{}
		for _, group := range definition.Groups {
			if group.Description == "" || !slices.Equal(group.Machines, []string{host.Machine}) {
				t.Fatalf("%s group %+v", definition.ID, group)
			}
			ids = append(ids, group.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s groups %v, want %v", definition.ID, ids, want)
		}
	}
	if groups := hostGroups(reconciliation.Destroy, "node-1", nil); groups != nil {
		t.Fatalf("a host release reports groups %+v", groups)
	}
	removal, err := NewHost(nil).Removal(context.Background(), reconciliation.Block{BlockDefinition: plan.Definitions[0]})
	if err != nil || removal.Groups != nil {
		t.Fatalf("host removal groups %+v %v", removal.Groups, diagnostics.Of(err))
	}
}

func TestHostPlanSecretsAreItsOwnHostsOnly(t *testing.T) {
	catalog := pinnedCatalog(t, nil)
	plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(plan.Definitions) != 3 || slices.Contains(plan.Secrets, "cluster-key") || !slices.Contains(plan.Secrets, "registry") {
		t.Fatalf("host secrets %v over %d blocks", plan.Secrets, len(plan.Definitions))
	}
	for _, definition := range plan.Definitions {
		r, err := DecodeHostRequest(definition.Request)
		if err != nil || r.Cluster.Owner != "" || r.Cluster.FSID != "" || r.Cluster.Image != PinnedRepository+":"+PinnedTag || len(definition.Consumes) != 0 {
			t.Fatalf("host request %+v %v", r, err)
		}
	}
}

func TestDeadlinesFitTheRunCeilingForThreeAndTheLargestAdmittedCluster(t *testing.T) {
	if hostDeadline("apply") != 9075*time.Second || hostDeadline("apply") > lifecycle.MaxDeadline {
		t.Fatalf("host block deadline %s", hostDeadline("apply"))
	}
	if hostDeadline("observe") > lifecycle.MaxDeadline || hostDeadline("destroy") > lifecycle.MaxDeadline {
		t.Fatal("a host read exceeds the run ceiling")
	}
	r := packageRequest(t)
	r.ClusterSSHTransport = PinnedTransport
	three, err := cephDeadline(r, "apply")
	if err != nil || three > lifecycle.MaxDeadline || three != time.Duration((16+3)*660+1860+2*900+60)*time.Second {
		t.Fatalf("three-host cluster deadline %s: %v", three, err)
	}
	maximum := r
	maximum.Hosts = slices.Repeat(r.Hosts[:1], maxClusterHosts)
	bound, err := coreBound(maximum, "apply")
	if err != nil || bound.Deadline() != 21540*time.Second || bound.Deadline() > bound.Ceiling || maxClusterHosts != 11 {
		t.Fatalf("the largest admitted cluster (%d hosts) takes %s against %s: %v", maxClusterHosts, bound.Deadline(), bound.Ceiling, err)
	}
	grown := r
	grown.Hosts = slices.Repeat(r.Hosts[:1], maxClusterHosts+1)
	bound, err = coreBound(grown, "apply")
	if err != nil || bound.Deadline() <= bound.Ceiling {
		t.Fatalf("adding one host yields %s against %s: %v", bound.Deadline(), bound.Ceiling, err)
	}
	for operation, want := range map[string]time.Duration{"observe": 9300 * time.Second, "destroy": 8640 * time.Second} {
		if deadline, err := cephDeadline(maximum, operation); err != nil || deadline != want {
			t.Fatalf("%s %s, want %s: %v", operation, deadline, want, err)
		}
	}
	for _, action := range []string{"pool", "client", "policy", "rbd", "settings"} {
		child := maximum
		child.Action = action
		if deadline, err := cephDeadline(child, "apply"); err != nil || deadline != 16560*time.Second {
			t.Fatalf("a %s block of the largest admitted cluster takes %s: %v", action, deadline, err)
		}
	}
}

// The cluster deadline counts the budgets the cluster worker holds its own
// calls to, so each one is read from ceph_transport.py and ceph_core.py rather
// than restated.
func TestTheClusterDeadlineCountsTheWorkersOwnBudgets(t *testing.T) {
	const root = "collections/ansible_collections/bootwright/core/plugins/module_utils/"
	for path, lines := range map[string][]string{
		root + "ceph_transport.py": {fmt.Sprintf("BOOTSTRAP_BUDGET = %d", bootstrapCall-60), "BOOTSTRAP_CALL = BOOTSTRAP_BUDGET + 60"},
		root + "ceph_core.py":      {fmt.Sprintf("READINESS_TIMEOUT = %d", readinessWait)},
	} {
		source := string(ansible.Assets()[path])
		for _, line := range lines {
			if !strings.Contains(source, "\n"+line+"\n") {
				t.Fatalf("%s does not declare %q", path, line)
			}
		}
	}
}

type capturingRunner struct {
	recordingRunner
	known, registry []byte
}

func (r *capturingRunner) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	known, _ := request.Material[knownHostsMaterial].Part(secrets.ValuePart)
	registry, _ := request.Material[registryMaterial].Part(secrets.ValuePart)
	r.known, r.registry = bytes.Clone(known), bytes.Clone(registry)
	return r.recordingRunner.Run(ctx, request)
}

type hostProofs struct {
	tree PackageTree
	disk bool
}

func (p hostProofs) DataDisk(reconciliation.Block, []byte, string, string, int64, bool) bool {
	return p.disk
}
func (hostProofs) HostKey([]lifecycle.BlockEvidence, string, string) (trust.HostKey, error) {
	return trust.HostKey{}, failure("lifecycle.state", "no installation proof in this test", "")
}
func (p hostProofs) PackageTree([]lifecycle.BlockEvidence, string) (PackageTree, error) {
	return p.tree, nil
}

func hostExecution(t *testing.T, host string) (lifecycle.Execution, HostRequest, hostProofs) {
	t.Helper()
	cluster := packageRequest(t)
	cluster.ClusterSSHTransport = PinnedTransport
	for i := range cluster.Hosts {
		cluster.Hosts[i].HostKeyRef = cluster.Hosts[i].Name + "-host-key"
	}
	r := HostRequest{Version: HostVersion, Cluster: scopeOf(cluster), Host: host, ImagesSeconds: hostImagesBudget, Pulls: []ImagePull{}}
	canonical, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	definition := reconciliation.BlockDefinition{ID: HostBlockID("example", host), Kind: string(api.CephCluster), Object: "example", Implementation: HostImplementation, ContentDigest: HostContentDigest(), Request: canonical}
	digest, err := reconciliation.RequestDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := r.target()
	proofs := []lifecycle.BlockEvidence{imageProof(t, "example", cluster.Image, resolvedDigest),
		{Kind: "Machine", Object: target.Machine, Implementation: "synthetic", Verb: reconciliation.Apply, State: reconciliation.BlockDone,
			Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: "Machine", Object: target.Machine, Implementation: "synthetic"}}}}
	e := withMaterial(lifecycle.Execution{ApplyOperation: "apply-original", Operation: "apply-original", Context: "example", ApplyProved: proofs,
		Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}, cluster)
	e.Material["serving-tls"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte("public-certificate"), secrets.PrivateKeyPart: []byte("private-tls-key")})
	source := cluster.Packages.Sources[0]
	return e, r, hostProofs{tree: PackageTree{Context: "synthetic", Media: source.Media, MediaSHA256: strings.Repeat("a", 64), MediaSize: 123456, Path: source.PublicationPath}, disk: true}
}

func preparedEvidence(t *testing.T, e lifecycle.Execution, r HostRequest, change func(*HostEvidence)) json.RawMessage {
	t.Helper()
	target, _ := r.target()
	evidence := HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, "example"),
		Image: PinnedRepository + "@" + resolvedDigest, Ready: true, ImageID: strings.Repeat("c", 64), UID: 167, GID: 167, Label: SharedLabel,
		PolicySHA256: strings.Repeat("f", 64), CephadmSHA256: PinnedCephadmSHA256, PlanDigest: strings.Repeat("a", 64), Route: true}
	for _, device := range target.Devices {
		evidence.Devices = append(evidence.Devices, HostDevice{Path: device.Path, Serial: device.Serial, DeviceID: "QEMU_QEMU_HARDDISK_" + device.Serial})
	}
	if change != nil {
		change(&evidence)
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestHostApplyLendsOnlyItsHostsMaterialAndTheRegistryAsAProtectedFile(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-2")
	runner := &capturingRunner{recordingRunner: recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: preparedEvidence(t, e, r, nil)}}}
	result, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || runner.calls != 1 {
		t.Fatalf("host apply %+v %v", result, diagnostics.Of(err))
	}
	sent := runner.request
	if !sent.NativeErrors {
		t.Fatal("Ceph invocation did not opt in to typed native errors")
	}
	if sent.Implementation != HostImplementation || sent.Operation != "apply" || sent.Variable != "bootwright_ceph_host" || sent.Deadline != 9075*time.Second ||
		sent.Placement != (machine.Placement{Connection: machine.ConnectionLocal, Machine: "controller"}) {
		t.Fatalf("host run %+v", sent)
	}
	variables := []string{}
	for _, file := range sent.Materials {
		variables = append(variables, file.Variable)
		if file.Secret == r.Cluster.ClusterKeyRef {
			t.Fatal("the host block was lent the cluster key")
		}
	}
	index, _ := r.source()
	if !slices.Equal(variables, []string{"sshKey", "knownHosts", packageCertificateVariable(index), "registryJSON"}) {
		t.Fatalf("host material %v", variables)
	}
	target, _ := r.target()
	if bytes.Count(runner.known, []byte("\n")) != 1 || !bytes.HasPrefix(runner.known, []byte(target.Address+" ")) {
		t.Fatalf("the host block trusts more than its own host: %q", runner.known)
	}
	if !bytes.Contains(runner.registry, []byte("registry-password")) {
		t.Fatal("the registry credential was not lent for the pull")
	}
	if bytes.Contains(sent.Canonical, []byte("registry-password")) || bytes.Contains(result.Evidence, []byte("registry-password")) {
		t.Fatal("the registry credential reached the request or the evidence")
	}
	loaned, _ := sent.Material[registryMaterial].Part(secrets.ValuePart)
	if bytes.ContainsFunc(loaned, func(r rune) bool { return r != 0 }) {
		t.Fatal("the registry loan outlived the run")
	}
	decoded, err := DecodeHostRequest(sent.Canonical)
	if err != nil || decoded.Cluster.Image != PinnedRepository+"@"+resolvedDigest || decoded.Cluster.Owner != "apply-original" || decoded.Cluster.Packages.Sources[0].MediaSHA256 == "" {
		t.Fatalf("the run request %+v %v", decoded, err)
	}
}

func TestHostApplyRefusesWithoutItsDependenciesEvidence(t *testing.T) {
	for name, damage := range map[string]func(*lifecycle.Execution, *hostProofs){
		"image":   func(e *lifecycle.Execution, _ *hostProofs) { e.ApplyProved = e.ApplyProved[1:] },
		"disk":    func(_ *lifecycle.Execution, p *hostProofs) { p.disk = false },
		"tree":    func(_ *lifecycle.Execution, p *hostProofs) { p.tree.Path += "/other" },
		"owner":   func(e *lifecycle.Execution, _ *hostProofs) { e.ApplyOperation = "" },
		"another": func(e *lifecycle.Execution, _ *hostProofs) { e.Block.Object = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			e, _, proofs := hostExecution(t, "node-1")
			damage(&e, &proofs)
			runner := &recordingRunner{}
			if result, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e); err == nil || runner.calls != 0 || result.Outcome != reconciliation.OutcomeFailed {
				t.Fatalf("host apply without evidence ran: %+v %v", result, err)
			}
		})
	}
}

func TestHostEvidenceEffects(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-3")
	for name, test := range map[string]struct {
		change func(*HostEvidence)
		want   reconciliation.EffectState
	}{
		"prepared": {nil, reconciliation.EffectCompleted},
		"absent": {func(v *HostEvidence) {
			*v = HostEvidence{Version: v.Version, Request: v.Request, Host: v.Host, Owner: v.Owner, FSID: v.FSID, Image: v.Image}
		}, reconciliation.EffectNoEffect},
		"packages only": {func(v *HostEvidence) {
			*v = HostEvidence{Version: v.Version, Request: v.Request, Host: v.Host, Owner: v.Owner, FSID: v.FSID, Image: v.Image, PlanDigest: v.PlanDigest}
		}, reconciliation.EffectPartial},
		"no route":          {func(v *HostEvidence) { v.Ready, v.Route = false, false }, reconciliation.EffectPartial},
		"another owner":     {func(v *HostEvidence) { v.Owner = "apply-other" }, reconciliation.EffectUnknown},
		"another image":     {func(v *HostEvidence) { v.Image = PinnedRepository + "@sha256:" + strings.Repeat("d", 64) }, reconciliation.EffectUnknown},
		"another host":      {func(v *HostEvidence) { v.Host = "node-1" }, reconciliation.EffectUnknown},
		"ready but unbound": {func(v *HostEvidence) { v.CephadmSHA256 = "" }, reconciliation.EffectUnknown},
		"foreign label":     {func(v *HostEvidence) { v.Label = "system_u:object_r:user_tmp_t:s0" }, reconciliation.EffectUnknown},
		"guessed device":    {func(v *HostEvidence) { v.Devices[0].Serial = "guessed" }, reconciliation.EffectUnknown},
		"removed":           {func(v *HostEvidence) { v.Removed = true }, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: preparedEvidence(t, e, r, test.change)}}
			observation, err := NewHost(runner).WithProofs(proofs).Observe(context.Background(), e)
			if err != nil || observation.Effect != test.want {
				t.Fatalf("observed %q, want %q: %v", observation.Effect, test.want, err)
			}
			if len(runner.request.Materials) != 2 || runner.request.Deadline != 720*time.Second {
				t.Fatalf("observation lent %+v within %s", runner.request.Materials, runner.request.Deadline)
			}
		})
	}
}

func TestHostReleaseMakesNoEffectAndItsRemovalContactsNothing(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-1")
	released := preparedEvidence(t, e, r, func(v *HostEvidence) {
		*v = HostEvidence{Version: v.Version, Request: v.Request, Host: v.Host, Owner: v.Owner, FSID: v.FSID, Image: v.Image, Removed: true, Devices: []HostDevice{}}
	})
	runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: released}}
	result, err := NewHost(runner).WithProofs(proofs).Destroy(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeUnchanged || runner.request.Operation != "destroy" || len(runner.request.Materials) != 0 {
		t.Fatalf("release %+v %v %+v", result, err, runner.request.Materials)
	}
	runner.result.Outcome = "changed"
	if _, err := NewHost(runner).WithProofs(proofs).Destroy(context.Background(), e); err == nil {
		t.Fatal("a release that reported an effect was accepted")
	}
	calls := runner.calls
	observation, err := NewHost(runner).ObserveRemoval(context.Background(), e)
	if err != nil || observation.Effect != reconciliation.EffectCompleted || runner.calls != calls {
		t.Fatalf("removal observation %+v %v", observation, err)
	}
	removal, err := NewHost(nil).Removal(context.Background(), e.Block)
	if err != nil || len(reconciliation.ConsumedBy(removal.Effects)) != 0 {
		t.Fatalf("host release consumes %v: %v", reconciliation.ConsumedBy(removal.Effects), err)
	}
	if q, err := (HostCapability{}).Quiescent(context.Background(), lifecycle.Probe{}); err != nil || q.State != lifecycle.Quiescent {
		t.Fatalf("host quiescence %+v %v", q, err)
	}
}

// A kept-root host and a sign-on whose hosts outlive the destroy refuse by
// design with the catalog's ceph.hosts-survive, which the removal gate reports.
func TestAHostAndASignOnWhoseHostsSurviveNameTheCatalogStop(t *testing.T) {
	e, r, _ := hostExecution(t, "node-1")
	for i := range r.Cluster.Hosts {
		r.Cluster.Hosts[i].RetainRoot = r.Cluster.Hosts[i].Name == "node-1"
	}
	canonical, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block.Request = canonical
	for name, answer := range map[string]func() (lifecycle.Quiescence, error){
		"host": func() (lifecycle.Quiescence, error) {
			return (HostCapability{}).Quiescent(context.Background(), lifecycle.Probe{Block: e.Block})
		},
		"sign-on": func() (lifecycle.Quiescence, error) {
			return (SignOnCapability{}).Quiescent(context.Background(), lifecycle.Probe{})
		},
	} {
		q, err := answer()
		if err != nil || q.State != lifecycle.Unproved || !q.Refused || q.Reason != survivingReason || q.Remedy != survivingRemedy || q.Refusal.Code != cephHostsSurvive.Code {
			t.Fatalf("the %s whose hosts survive = %+v (%v), want %s", name, q, err, cephHostsSurvive.Code)
		}
	}
}

func hostProof(t *testing.T, host string, change func(*HostEvidence)) lifecycle.BlockEvidence {
	t.Helper()
	e, r, _ := hostExecution(t, host)
	return lifecycle.BlockEvidence{Kind: string(api.CephCluster), Object: "example", Implementation: HostImplementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone,
		Evidence: preparedEvidence(t, e, r, change), Block: e.Block}
}

func TestProvedHostReadsOnlyTheOriginalPreparationOfThatMachine(t *testing.T) {
	image := PinnedRepository + "@" + resolvedDigest
	proofs := []lifecycle.BlockEvidence{hostProof(t, "node-1", nil), hostProof(t, "node-2", nil)}
	if evidence, err := ProvedHost(proofs, "example", "node-2", image); err != nil || evidence.Host != "node-2" {
		t.Fatalf("proved host %+v %v", evidence, err)
	}
	for name, test := range map[string]struct {
		proofs  []lifecycle.BlockEvidence
		machine string
		image   string
	}{
		"missing":       {proofs[:1], "node-2", image},
		"ambiguous":     {append(slices.Clone(proofs), proofs[1]), "node-2", image},
		"another image": {proofs, "node-2", PinnedRepository + "@sha256:" + strings.Repeat("d", 64)},
		"unprepared":    {[]lifecycle.BlockEvidence{hostProof(t, "node-2", func(v *HostEvidence) { v.Route = false })}, "node-2", image},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ProvedHost(test.proofs, "example", test.machine, test.image); err == nil {
				t.Fatal("an unproved host preparation was accepted")
			}
		})
	}
}

func TestHostReleaseImpactNamesTheRetainedRuntimeAndPackageRecords(t *testing.T) {
	catalog := pinnedCatalog(t, nil)
	input := lifecycle.PlanInput{Verb: reconciliation.Destroy, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	plan, err := NewHost(&recordingRunner{}).Plan(context.Background(), input)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(plan.Definitions) == 0 {
		t.Fatal("no host release was planned")
	}
	for _, definition := range plan.Definitions {
		if len(definition.Impacts) != 1 || !strings.HasPrefix(definition.Impacts[0], "release-host ") {
			t.Fatalf("%s impacts %q", definition.ID, definition.Impacts)
		}
		for _, want := range []string{"packages", "image", "host runtime and package records retained"} {
			if !strings.Contains(definition.Impacts[0], want) {
				t.Fatalf("%s impact %q does not name %q", definition.ID, definition.Impacts[0], want)
			}
		}
	}
}

func jsonNames(t reflect.Type) []string {
	names := []string{}
	for field := range t.Fields() {
		names = append(names, strings.Split(field.Tag.Get("json"), ",")[0])
	}
	slices.Sort(names)
	return names
}

func reachableTypes(t reflect.Type, seen map[reflect.Type]bool) {
	if seen[t] {
		return
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		reachableTypes(t.Elem(), seen)
	case reflect.Map:
		reachableTypes(t.Key(), seen)
		reachableTypes(t.Elem(), seen)
	case reflect.Struct:
		for field := range t.Fields() {
			reachableTypes(field.Type, seen)
		}
	}
}

func withoutMembers(t *testing.T, data []byte, drop ...string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range drop {
		delete(fields, name)
	}
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestHostRequestCarriesNoResourcePayload(t *testing.T) {
	blocks := plannedBlocks(t)
	for _, machineName := range []string{"node-1", "node-2", "node-3"} {
		block := blocks[HostBlockID("example", machineName)]
		var request, cluster map[string]json.RawMessage
		if err := json.Unmarshal(block.Request, &request); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(request["cluster"], &cluster); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"action", "pool", "client"} {
			if _, ok := cluster[name]; ok {
				t.Fatalf("%s: the host request carries the core request's %s", block.ID, name)
			}
		}
		if string(cluster["version"]) != `"`+Version+`"` || string(request["version"]) != `"`+HostVersion+`"` {
			t.Fatalf("%s: versions %s %s", block.ID, cluster["version"], request["version"])
		}
		if machineName == "node-1" {
			matchesGolden(t, "request-host", block.Request, false)
		}
	}
	for _, name := range jsonNames(reflect.TypeFor[ClusterScope]()) {
		if slices.Contains([]string{"action", "pool", "client"}, name) {
			t.Fatalf("ClusterScope has the resource member %s", name)
		}
	}
}

func TestRequestSchemaChangeLeavesHostDigest(t *testing.T) {
	seen := map[reflect.Type]bool{}
	reachableTypes(reflect.TypeFor[HostRequest](), seen)
	for _, forbidden := range []reflect.Type{reflect.TypeFor[Request](), reflect.TypeFor[Pool](), reflect.TypeFor[Client]()} {
		if seen[forbidden] {
			t.Fatalf("the host request reaches %s, so its schema moves the host contract", forbidden)
		}
	}
	want := []string{"ansiblePackageVersion", "auxiliary", "bootstrap", "budgets", "callHome", "callHomeProxy", "cephadm", "cluster", "clusterKeyRef", "clusterNetworks", "clusterSSHTransport", "clusterSSHUser",
		"config", "controller", "delegated", "fsid", "hosts", "image", "monIP", "nfsGaneshaPackageVersion", "owner", "packageRepository", "packages", "publicNetworks", "registry",
		"registryProxy", "registryRef", "registryTrustBundleRef", "release", "security", "services", "singleHostDefaults", "stretch", "version"}
	slices.Sort(want)
	if got := jsonNames(reflect.TypeFor[ClusterScope]()); !slices.Equal(got, want) {
		t.Fatalf("ClusterScope members %v, want %v", got, want)
	}
	r := packageRequest(t)
	r.Owner, r.FSID = "apply-original", FSIDFor("apply-original", r.Cluster)
	r.SingleHostDefaults = true
	r.Config = map[string]map[string]string{"global": {"osd_pool_default_size": "2"}}
	r.Cephadm = Tool{Path: "/usr/sbin/cephadm", PackageVersion: "synthetic-cephadm-1"}
	r.Release, r.AnsiblePackageVersion = "synthetic-release", "synthetic-ansible-1"
	r.Auxiliary = []AuxiliaryReference{{Name: "haproxy", Image: PinnedRegistry + "/cp/ibm-ceph/haproxy-synthetic@sha256:" + strings.Repeat("d", 64)}}
	r.PackageRepository, r.NFSGaneshaPackageVersion = "https://publisher.example.test/ceph", "synthetic-ganesha-1"
	r.MonIP, r.ClusterSSHUser, r.CallHome = "192.0.2.1", "operator", "enabled"
	r.RegistryTrustBundleRef, r.RegistryProxy, r.CallHomeProxy = "registry-ca", "http://proxy.example.test:3128", "http://proxy.example.test:3128"
	r.Security = &Security{FIPS: true, CephXKeyType: "aes256k"}
	r.PublicNetworks, r.ClusterNetworks = []string{"192.0.2.0/24"}, []string{"198.51.100.0/24"}
	r.Stretch = &Stretch{DataSites: []string{"site-a", "site-b"}, FailureDomain: "datacenter", Rule: "stretch-rule", Tiebreaker: "node-3", TiebreakerSite: "site-c"}
	r.Action, r.Pool, r.Client = "pool", &Pool{Name: "volumes"}, &Client{Name: "consumer", Pool: "volumes", Access: "readOnly"}
	scope := scopeOf(r)
	for field, value := range reflect.ValueOf(scope).Fields() {
		// Delegated placement is added to the private removal invocation
		// from the frozen cluster block, not projected by scopeOf.
		if value.IsZero() && field.Name != "Delegated" {
			t.Fatalf("the fixture leaves ClusterScope.%s unset", field.Name)
		}
	}
	scoped, err := reconciliation.Freeze(scope, "Ceph scope")
	if err != nil {
		t.Fatal(err)
	}
	full, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := withoutMembers(t, scoped), withoutMembers(t, full, "action", "pool", "client", "delegated"); got != want {
		t.Fatalf("scopeOf lost a member:\n%s\n%s", got, want)
	}
}

func TestHostApplyLendsThePackageRepositoryTrustBundle(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-2")
	r.Cluster.Packages.PackageRepositoryTrustBundleRef = "repository-ca"
	canonical, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block.Request = canonical
	if e.Block.RequestDigest, err = reconciliation.RequestDigest(e.Block.BlockDefinition); err != nil {
		t.Fatal(err)
	}
	runner := &capturingRunner{recordingRunner: recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: preparedEvidence(t, e, r, nil)}}}
	if _, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e); err == nil || runner.calls != 0 {
		t.Fatalf("host preparation ran without its bound repository trust bundle: %v", err)
	}
	e.Material["repository-ca"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte(gatewayCertificatePEM)})
	if _, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e); err != nil || runner.calls != 1 {
		t.Fatalf("host apply %v", diagnostics.Of(err))
	}
	index, _ := r.source()
	variables := []string{}
	var bundle lifecycle.MaterialFile
	for _, file := range runner.request.Materials {
		variables = append(variables, file.Variable)
		if file.Variable == "packageRepositoryCA" {
			bundle = file
		}
	}
	if !slices.Equal(variables, []string{"sshKey", "knownHosts", packageCertificateVariable(index), "packageRepositoryCA", "registryJSON"}) ||
		bundle != (lifecycle.MaterialFile{Name: "package-repository-ca", Secret: "repository-ca", Part: secrets.CertificatePart, Variable: "packageRepositoryCA"}) {
		t.Fatalf("host material %+v", runner.request.Materials)
	}
	observer := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: preparedEvidence(t, e, r, nil)}}
	if _, err := NewHost(observer).WithProofs(proofs).Observe(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	for _, file := range observer.request.Materials {
		if file.Secret == "repository-ca" {
			t.Fatalf("observation lent the repository bundle %+v", observer.request.Materials)
		}
	}
}

func TestHostRequestCarriesTheRegistryTrustBundle(t *testing.T) {
	catalog := withRegistryTrust(pinnedCatalog(t, nil))
	plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"})
	if err != nil || len(plan.Definitions) != 3 || !slices.Contains(plan.Secrets, "registry-ca") {
		t.Fatalf("host plan %v %v", plan.Secrets, diagnostics.Of(err))
	}
	for _, definition := range plan.Definitions {
		if r, err := DecodeHostRequest(definition.Request); err != nil || r.Cluster.RegistryTrustBundleRef != "registry-ca" {
			t.Fatalf("host request %q %v", r.Cluster.RegistryTrustBundleRef, err)
		}
	}
	e, r, proofs := hostExecution(t, "node-2")
	r.Cluster.RegistryTrustBundleRef = "registry-ca"
	canonical, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block.Request = canonical
	if e.Block.RequestDigest, err = reconciliation.RequestDigest(e.Block.BlockDefinition); err != nil {
		t.Fatal(err)
	}
	runner := &capturingRunner{recordingRunner: recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: preparedEvidence(t, e, r, nil)}}}
	if _, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e); err == nil || runner.calls != 0 {
		t.Fatalf("host preparation ran without its bound trust bundle: %v", err)
	}
	e.Material["registry-ca"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte(gatewayCertificatePEM)})
	if _, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e); err != nil || runner.calls != 1 {
		t.Fatalf("host apply %v", diagnostics.Of(err))
	}
	index, _ := r.source()
	variables := []string{}
	for _, file := range runner.request.Materials {
		variables = append(variables, file.Variable)
	}
	last := runner.request.Materials[len(runner.request.Materials)-1]
	if !slices.Equal(variables, []string{"sshKey", "knownHosts", packageCertificateVariable(index), "registryJSON", "registryCA"}) || last.Secret != "registry-ca" || last.Part != secrets.CertificatePart {
		t.Fatalf("host material %+v", runner.request.Materials)
	}
}

func (hostProofs) FIPS([]lifecycle.BlockEvidence, string, string) error { return nil }

func (hostProofs) PhysicalMachine(reconciliation.Block, []byte) (PhysicalIdentity, bool, error) {
	return PhysicalIdentity{}, false, failure("lifecycle.state", "physical proof unavailable", "")
}

func TestAPhysicalBindingHoldsEachSelectionToItsOwnShape(t *testing.T) {
	serial := Device{Path: "/dev/disk/by-serial/SER-2", Serial: "SER-2", SizeBytes: 1 << 40}
	wwn := Device{Path: "/dev/disk/by-id/wwn-0x5000000000000001", WWN: "0x5000000000000001"}
	bound := HostDevice{Path: serial.Path, Serial: serial.Serial, SizeBytes: serial.SizeBytes, KernelPath: "/dev/nvme0n1", DeviceID: "SYNTHETIC_SER-2",
		Alias: "/dev/disk/by-id/nvme-SYNTHETIC_SER-2"}
	byWWN := HostDevice{Path: wwn.Path, WWN: wwn.WWN, Serial: "S-1", SizeBytes: 1 << 40, KernelPath: "/dev/sdb", DeviceID: "SYNTHETIC_S-1"}
	observed := bound
	observed.WWN = "eui.0000000000000001"
	if !physicalBinding(bound, serial) || !physicalBinding(observed, serial) || !physicalBinding(byWWN, wwn) {
		t.Fatal("a bound serial or WWN selection was refused")
	}
	for name, change := range map[string]func(*HostDevice){
		"no alias":       func(d *HostDevice) { d.Alias = "" },
		"kernel alias":   func(d *HostDevice) { d.Alias = "/dev/nvme0n1" },
		"serial alias":   func(d *HostDevice) { d.Alias = serial.Path },
		"other serial":   func(d *HostDevice) { d.Serial = "SER-3" },
		"other size":     func(d *HostDevice) { d.SizeBytes += 4096 },
		"malformed wwn":  func(d *HostDevice) { d.WWN = "eui 1" },
		"virtual kernel": func(d *HostDevice) { d.KernelPath = "/dev/vda" },
	} {
		changed := bound
		change(&changed)
		if physicalBinding(changed, serial) {
			t.Errorf("%s: a serial binding was admitted", name)
		}
	}
	aliased := byWWN
	aliased.Alias = "/dev/disk/by-id/scsi-SYNTHETIC"
	if physicalBinding(aliased, wwn) {
		t.Error("a WWN binding carried an alias")
	}
}

func TestARootSerialRefusalNamesTheMachineAndItsSerialOnlyOnAPhysicalHostThatDeclaresOne(t *testing.T) {
	host := Host{Name: "ceph-2", Machine: "node-2", Physical: true, RootSerial: "ROOT-2"}
	refusedStop(t, rootDeviceRefusals(host)["device-root"], cephDeviceRefused, "Ceph host ceph-2 of Machine node-2 selects a data, DB or WAL disk that reports the serial number ROOT-2, which Machine node-2 declares for its root disk",
		"select another disk for the OSD services on Machine node-2; the root disk, whatever path names it, is never an OSD, DB or WAL device")
	host.RootSerial = ""
	if len(rootDeviceRefusals(host)) != 0 {
		t.Fatal("a host without a declared root serial names a root refusal")
	}
	host.RootSerial, host.Physical = "ROOT-2", false
	if len(rootDeviceRefusals(host)) != 0 {
		t.Fatal("a virtual host names a root refusal")
	}
}

func TestSerialDeviceRefusalsNameTheMachineAndEverySerialItsHostSelects(t *testing.T) {
	host := Host{Name: "ceph-2", Machine: "node-2", Physical: true, Devices: []Device{{Path: "/dev/disk/by-id/wwn-0x5000000000000001", WWN: "0x5000000000000001"},
		{Path: "/dev/disk/by-serial/SER-2", Serial: "SER-2", SizeBytes: 1 << 40}, {Path: "/dev/disk/by-serial/SER-3", Serial: "SER-3", SizeBytes: 1 << 40}}}
	refusals := serialDeviceRefusals(host)
	refusedStop(t, refusals["device-serial-absent"], cephDeviceRefused, "Ceph host ceph-2 of Machine node-2 presents no whole disk whose serial number is one its OSD services select by serial (SER-2, SER-3)",
		"compare each selected serial number with the disk's sysfs serial attribute or VPD page 0x80 on Machine node-2, and its exact size with the sizeBytes of its hardware.dataDisks entry")
	refusedStop(t, refusals["device-serial-ambiguous"], cephDeviceRefused, "Ceph host ceph-2 of Machine node-2 presents more than one whole disk with a serial number its OSD services select (SER-2, SER-3), such as two paths of one multipath disk, two namespaces of one NVMe controller or a cloned serial",
		"select that disk by its /dev/disk/by-id/wwn-0x path, or detach the duplicate path; Bootwright never chooses between disks that share a serial number")
	refusedStop(t, refusals["device-serial-mismatch"], cephDeviceRefused, "the disk with a serial number that Ceph host ceph-2 of Machine node-2 selects (SER-2, SER-3) is not a fixed, writable sd or nvme disk of the size its hardware.dataDisks entry declares",
		"correct that entry's sizeBytes on Machine node-2 to the disk's exact capacity, as blockdev --getsize64 reports it, or select another disk")
	refusedStop(t, refusals["device-alias"], cephDeviceRefused, "the disk with a serial number that Ceph host ceph-2 of Machine node-2 selects (SER-2, SER-3) has no stable /dev/disk/by-id link to give cephadm",
		"select that disk by its /dev/disk/by-id/wwn-0x path if it has one")
	host.Devices = host.Devices[:1]
	if len(serialDeviceRefusals(host)) != 0 {
		t.Fatal("a host without serial selections names serial refusals")
	}
}

func TestAHostRequestFreezesTheImagesBudgetItsDeadlineCovers(t *testing.T) {
	_, r, _ := hostExecution(t, "node-1")
	if r.ImagesSeconds != hostImagesBudget || hostDeadline("apply") < time.Duration(hostPackagesCall+r.ImagesSeconds)*time.Second {
		t.Fatalf("the frozen images budget %d is not the one the apply deadline covers", r.ImagesSeconds)
	}
	canonical, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeHostRequest(canonical); err != nil {
		t.Fatalf("the frozen request does not decode: %v", diagnostics.Of(err))
	}
	r.ImagesSeconds++
	if canonical, err = r.canonical(); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeHostRequest(canonical); err == nil {
		t.Fatal("a host request frozen with another images budget decodes")
	}
}
