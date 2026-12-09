package agentinstall

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/secrets/material"
	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/ansible"
	controllerscope "github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type fakeRunner struct {
	requests []lifecycle.RunRequest
	result   lifecycle.RunResult
	err      error
}

func (r *fakeRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.requests = append(r.requests, request)
	return r.result, r.err
}

type fakeArea struct {
	entries []prerequisites.BundleEntry
	path    string
}

func (a fakeArea) Read(context.Context, string, int) ([]byte, error) { return nil, nil }
func (a fakeArea) Write(context.Context, string, []byte, bool) error { return nil }
func (a fakeArea) EnsureDirectory(context.Context, string) error     { return nil }
func (a fakeArea) Verify(context.Context) error                      { return nil }
func (a fakeArea) Entries(context.Context) ([]prerequisites.BundleEntry, error) {
	return a.entries, nil
}
func (a fakeArea) Location(context.Context) (prerequisites.BundleLocation, error) {
	return prerequisites.BundleLocation{Path: a.path}, nil
}

func planInput(verb reconciliation.Verb) lifecycle.PlanInput {
	catalog := singleNodeCatalog()
	return lifecycle.PlanInput{
		Verb: verb, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	}
}

func onlyBlock(t *testing.T, verb reconciliation.Verb) (reconciliation.BlockDefinition, lifecycle.CapabilityPlan) {
	t.Helper()
	plan, err := NewMedia(nil, material.AuthorizedKey).Plan(context.Background(), planInput(verb))
	if err != nil {
		t.Fatalf("planning: %v", err)
	}
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %d", len(plan.Definitions))
	}
	return plan.Definitions[0], plan
}

func mediaExecution(t *testing.T, digest string) (lifecycle.Execution, MediaRequest) {
	t.Helper()
	request, _, _ := onlyRequests(t, singleNodeCatalog())
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Execution{
		Block: reconciliation.Block{
			BlockDefinition: reconciliation.BlockDefinition{ID: MediaBlockID("sno"), Request: canonical},
			RequestDigest:   digest,
		},
		Material: map[string]secrets.Material{
			"artifact-server-tls": secrets.NewMaterial(map[secrets.Part][]byte{
				secrets.CertificatePart: []byte("-----BEGIN CERTIFICATE-----\nSERVING\n-----END CERTIFICATE-----\n"),
			}),
			"openshift-pull-secret": secrets.NewMaterial(nil),
			"sno-cluster-admin-ssh-key": secrets.NewMaterial(map[secrets.Part][]byte{
				secrets.PublicKeyPart: []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA cluster\n"),
			}),
		},
		LocateTool: locatorOver(retainedClients()),
	}, request
}

// locatorOver is the tool locator composition binds over one host's retained
// controller evidence and the closure its controller stage selects, so a
// capability test exercises the production lookup rather than a substitute for
// it.
func locatorOver(view prerequisites.StorageView, tools []prerequisites.ToolDefinition) func(context.Context, evidence.InstalledTool) (string, error) {
	return func(ctx context.Context, tool evidence.InstalledTool) (string, error) {
		return prerequisites.LocateInstalledTool(ctx, view, tools, tool)
	}
}

// retainedController is a host the controller stage has already prepared: it
// can reopen the sealed area of the exact closure that stage selects.
func retainedController() (prerequisites.StorageView, []prerequisites.ToolDefinition) {
	tools := []prerequisites.ToolDefinition{{
		Kind: "openshift-install", Compatibility: "openshift", Version: "4.21.15",
		Files: []prerequisites.ToolFile{{
			Member: "openshift-install",
			Path:   "tools/openshift-install/openshift/4.21.15/openshift-install",
		}},
	}}
	return prerequisites.StorageView{
		OpenBundle: func(_ context.Context, id string) (prerequisites.BundleArea, error) {
			if id != prerequisites.ToolsDigest(tools) {
				return nil, nil
			}
			return fakeArea{
				path: "/var/lib/bootwright/controller/clients/" + id,
				entries: []prerequisites.BundleEntry{{
					Path: "tools/openshift-install/openshift/4.21.15/openshift-install", Executable: true,
				}},
			}, nil
		},
	}, tools
}

func mediaEvidence(t *testing.T, digest string, mutate func(*MediaEvidence)) json.RawMessage {
	t.Helper()
	evidence := MediaEvidence{
		Image: true, Inputs: digest, Installer: "4.21.15",
		Postcondition: true, Request: digest, Work: true,
	}
	if mutate != nil {
		mutate(&evidence)
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const testDigest = "1111111111111111111111111111111111111111111111111111111111111111"

// One block is planned per cluster, in the stage that installs clusters, and
// it waits for the server it publishes beneath rather than for a block
// identity it would have to learn.
func TestMediaPlanContributesOneBlockPerCluster(t *testing.T) {
	definition, plan := onlyBlock(t, reconciliation.Apply)
	if definition.ID != "cluster-media-sno" || definition.Stage != reconciliation.StageClusters {
		t.Fatalf("definition = %+v", definition)
	}
	if definition.Kind != Kind || definition.Object != "sno" || definition.Implementation != MediaImplementation {
		t.Fatalf("identity = %+v", definition)
	}
	if !slices.Equal(definition.Requires, []reconciliation.ObjectRef{{Kind: "ArtifactServer", Object: "lab-artifacts", Family: infrastructureservices.ManagedServiceFamily}}) {
		t.Fatalf("requires = %+v", definition.Requires)
	}
	if len(definition.Consumes) != 0 {
		t.Fatalf("building an image consumes %v", definition.Consumes)
	}
	for _, impact := range definition.Impacts {
		if strings.HasPrefix(impact, "remove-") {
			t.Fatalf("an apply plans %q", impact)
		}
	}
	if !slices.Equal(plan.Secrets, []string{"artifact-server-tls", "openshift-pull-secret", "sno-cluster-admin-ssh-key"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
	if len(plan.Reservations) != 1 || plan.Reservations[0].Service != "sno" || plan.Reservations[0].ObjectKind != "OpenShiftCluster" {
		t.Fatalf("reservations = %+v", plan.Reservations)
	}
}

// A destroy block says what the removal does and lists only effects it
// performs, because that plan is what an operator reads before authorizing it.
func TestMediaDestroyPlanDescribesOnlyRemoval(t *testing.T) {
	definition, _ := onlyBlock(t, reconciliation.Destroy)
	if definition.Description != "remove the boot media of sno" {
		t.Fatalf("description = %q", definition.Description)
	}
	for _, impact := range definition.Impacts {
		if !strings.HasPrefix(impact, "remove-") {
			t.Fatalf("a destroy plans %q", impact)
		}
	}
	block := reconciliation.Block{BlockDefinition: definition}
	removal, err := NewMedia(nil, material.AuthorizedKey).Removal(context.Background(), applyRequest(t))
	if err != nil {
		t.Fatalf("removal: %v", err)
	}
	if removal.Description != definition.Description || len(reconciliation.ConsumedBy(removal.Effects)) != 0 {
		t.Fatalf("removal = %+v", removal)
	}
	if len(block.Impacts) != len(removal.Impacts) {
		t.Fatalf("removal impacts = %v", removal.Impacts)
	}
}

// applyRequest is the frozen apply block a removal is planned from.
func applyRequest(t *testing.T) reconciliation.Block {
	t.Helper()
	definition, _ := onlyBlock(t, reconciliation.Apply)
	return reconciliation.Block{BlockDefinition: definition, RequestDigest: testDigest}
}

// An apply crosses the adapter with its frozen request, the exact installer the
// controller stage published with the client of its release, and the public
// half of the cluster key. No private material becomes a value.
func TestAnApplyCrossesTheAdapterWithItsInstallerAndBoundMaterial(t *testing.T) {
	execution, _ := mediaExecution(t, testDigest)
	execution.Incarnation = "64769:4242"
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
	result, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("outcome = %q", result.Outcome)
	}
	if len(runner.requests) != 1 {
		t.Fatalf("requests = %d", len(runner.requests))
	}
	request := runner.requests[0]
	if request.Implementation != MediaImplementation || request.Operation != "apply" {
		t.Fatalf("invocation = %+v", request)
	}
	const installer = "/var/lib/bootwright/controller/clients/" +
		"" // the digest is computed from the retained closure
	if !strings.HasPrefix(request.MaterialValues["installer"], installer) ||
		!strings.HasSuffix(request.MaterialValues["installer"], "/tools/openshift-install/openshift/4.21.15/openshift-install") {
		t.Fatalf("installer = %q", request.MaterialValues["installer"])
	}
	if !strings.HasSuffix(request.MaterialValues["oc"], "/tools/openshift-clients/openshift/4.21.15/oc") {
		t.Fatalf("client = %q, want the release's own oc the installer reads the payload with", request.MaterialValues["oc"])
	}
	if request.MaterialValues["incarnation"] != "64769:4242" {
		t.Fatalf("incarnation = %q, want the context's directory identity the receipt records", request.MaterialValues["incarnation"])
	}
	if request.MaterialValues["sshKey"] != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA cluster" {
		t.Fatalf("cluster key = %q", request.MaterialValues["sshKey"])
	}
	if !slices.ContainsFunc(request.Materials, func(file lifecycle.MaterialFile) bool {
		return file.Secret == "openshift-pull-secret" && file.Part == secrets.ValuePart
	}) {
		t.Fatalf("materials = %+v", request.Materials)
	}
}

// The fetch that proves the publication verifies the listener against the
// serving certificate bound from the selected server's Secret: the apply hands
// exactly that Secret's certificate part to the adapter, and the role's probe
// names the file it lands in as its one authority, never the copy the server
// installed beneath its content root.
func TestTheProbeVerifiesTheListenerAgainstTheBoundServingCertificate(t *testing.T) {
	execution, request := mediaExecution(t, testDigest)
	if request.TLSCertificateRef != "artifact-server-tls" {
		t.Fatalf("the request binds serving certificate %q", request.TLSCertificateRef)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
	if _, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var bound []lifecycle.MaterialFile
	for _, file := range runner.requests[0].Materials {
		if file.Secret == request.TLSCertificateRef {
			bound = append(bound, file)
		}
	}
	want := lifecycle.MaterialFile{Name: "artifact-ca", Part: secrets.CertificatePart, Secret: "artifact-server-tls", Variable: "artifactCertificate"}
	if len(bound) != 1 || bound[0] != want {
		t.Fatalf("the serving certificate Secret reaches the adapter as %+v", bound)
	}
	const path = "collections/ansible_collections/bootwright/core/roles/containercluster_media_agent/tasks/publish.yml"
	var tasks []map[string]any
	if err := yaml.Unmarshal(ansible.Assets()[path], &tasks); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var proofs []map[string]any
	for _, task := range tasks {
		include, ok := task["ansible.builtin.include_role"].(map[string]any)
		if ok && include["name"] == "bootwright.core.infrastructureservices_artifact_listener" && include["tasks_from"] == "proof" {
			vars, _ := task["vars"].(map[string]any)
			proofs = append(proofs, vars)
		}
	}
	if len(proofs) != 1 {
		t.Fatalf("publish.yml proves the listener %d times", len(proofs))
	}
	authority := "{{ " + mediaVariablePrefix + "_material." + want.Variable + " }}"
	if proofs[0]["infrastructureservices_artifact_listener_ca"] != authority {
		t.Fatalf("the proof verifies against %v, not %s", proofs[0]["infrastructureservices_artifact_listener_ca"], authority)
	}
	const proof = "collections/ansible_collections/bootwright/core/roles/infrastructureservices_artifact_listener/tasks/proof.yml"
	var steps []map[string]any
	if err := yaml.Unmarshal(ansible.Assets()[proof], &steps); err != nil {
		t.Fatalf("%s: %v", proof, err)
	}
	var fetches []map[string]any
	for _, step := range steps {
		if uri, ok := step["ansible.builtin.uri"].(map[string]any); ok {
			fetches = append(fetches, uri)
		}
	}
	if len(fetches) != 1 || fetches[0]["validate_certs"] != true || !strings.Contains(stringOf(fetches[0]["ca_path"]), "infrastructureservices_artifact_listener_ca") {
		t.Fatalf("the shared proof does not verify the listener against its caller's certificate: %v", fetches)
	}
}

// The operation binds the server's serving certificate Secret whole, because
// the server's own block writes its key, but the media block's run is lent
// only the certificate it verifies against. The cluster key reaches the run as
// its public half, a value, so no part of that Secret is lent at all.
func TestTheMediaRunIsLentOnlyTheServingCertificateOfTheServersSecret(t *testing.T) {
	execution, request := mediaExecution(t, testDigest)
	execution.Material = map[string]secrets.Material{
		request.TLSCertificateRef: secrets.NewMaterial(map[secrets.Part][]byte{
			secrets.CertificatePart: []byte("-----BEGIN CERTIFICATE-----\nSERVING\n-----END CERTIFICATE-----\n"),
			secrets.PrivateKeyPart:  []byte("-----BEGIN PRIVATE KEY-----\nSERVING KEY\n-----END PRIVATE KEY-----\n"),
		}),
		request.PullSecretRef: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(`{"auths":{}}`)}),
		request.SSHKeyRef: secrets.NewMaterial(map[secrets.Part][]byte{
			secrets.PublicKeyPart:  []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA cluster\n"),
			secrets.PrivateKeyPart: []byte("CLUSTER KEY"),
		}),
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
	if _, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution); err != nil {
		t.Fatalf("apply: %v", err)
	}
	lent := map[string][]secrets.Part{}
	for name, material := range runner.requests[0].Material {
		lent[name] = material.Parts()
	}
	want := map[string][]secrets.Part{
		request.TLSCertificateRef: {secrets.CertificatePart},
		request.PullSecretRef:     {secrets.ValuePart},
	}
	if !reflect.DeepEqual(lent, want) {
		t.Fatalf("the media run is lent %v, want %v", lent, want)
	}
}

// Each additional trust bundle the cluster selects reaches the adapter as the
// certificate part of its Secret, bound as trustBundle<index> in the order the
// cluster selects them, which is the name and order the role's install
// configuration joins them in
// (tests/unit/test_containercluster_install_config.py).
func TestEachTrustBundleReachesTheAdapterInTheOrderTheClusterSelects(t *testing.T) {
	execution, _ := mediaExecution(t, testDigest)
	request, _, _ := onlyRequests(t, externalCatalog())
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	execution.Block.ID, execution.Block.Request = MediaBlockID("ocp"), canonical
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
	if _, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var bound []lifecycle.MaterialFile
	for _, file := range runner.requests[0].Materials {
		if strings.HasPrefix(file.Variable, "trustBundle") {
			bound = append(bound, file)
		}
	}
	want := []lifecycle.MaterialFile{
		{Name: "trust-0", Part: secrets.CertificatePart, Secret: "lab-root-ca", Variable: "trustBundle0"},
		{Name: "trust-1", Part: secrets.CertificatePart, Secret: "corp-proxy-ca", Variable: "trustBundle1"},
	}
	if !slices.Equal(bound, want) {
		t.Fatalf("the trust bundles reach the adapter as %+v", bound)
	}
	if request.InstallConfig["additionalTrustBundle"] != "" {
		t.Fatalf("the install configuration names the trust bundles as %#v", request.InstallConfig["additionalTrustBundle"])
	}
}

// An installer the controller stage never published refuses before anything is
// built, and names the command that publishes it.
func TestAnAbsentInstallerRefusesBeforeBuilding(t *testing.T) {
	execution, _ := mediaExecution(t, testDigest)
	_, selected := retainedController()
	execution.LocateTool = locatorOver(prerequisites.StorageView{
		State:      prerequisites.HostState{},
		OpenBundle: func(context.Context, string) (prerequisites.BundleArea, error) { return nil, nil },
	}, selected)
	runner := &fakeRunner{}
	if _, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution); err == nil {
		t.Fatal("an apply ran without the installer its release names")
	} else if code := refusalCode(t, err); code != "controller.state" {
		t.Fatalf("refusal = %s", code)
	}
	if len(runner.requests) != 0 {
		t.Fatal("the adapter was invoked without an installer")
	}
}

// Evidence that does not prove the published image is this request's is never
// completion, whatever outcome the adapter reported.
func TestEvidenceThatProvesAnotherBuildIsRefused(t *testing.T) {
	for name, mutate := range map[string]func(*MediaEvidence){
		"another request's inputs": func(e *MediaEvidence) { e.Inputs = testDigest[:63] + "0" },
		"another release":          func(e *MediaEvidence) { e.Installer = "4.20.0" },
		"no image":                 func(e *MediaEvidence) { e.Image = false },
		"no postcondition":         func(e *MediaEvidence) { e.Postcondition = false },
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := mediaExecution(t, testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, mutate)}}
			result, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution)
			if err == nil {
				t.Fatal("unproved evidence was accepted")
			}
			if result.Outcome != reconciliation.OutcomeUnknown {
				t.Fatalf("outcome = %q", result.Outcome)
			}
		})
	}
}

// An observation classifies what it found: a published image built from this
// request is completion, nothing published is no effect, and this block's own
// unfinished work is a partial realization the next attempt converges.
func TestObservationClassifiesWhatItFound(t *testing.T) {
	for name, expectation := range map[string]struct {
		mutate func(*MediaEvidence)
		effect reconciliation.EffectState
	}{
		"completed": {nil, reconciliation.EffectCompleted},
		"no effect": {func(e *MediaEvidence) {
			*e = MediaEvidence{Request: testDigest}
		}, reconciliation.EffectNoEffect},
		"partial": {func(e *MediaEvidence) {
			e.Postcondition, e.Inputs = false, ""
		}, reconciliation.EffectPartial},
		"another build": {func(e *MediaEvidence) {
			e.Postcondition, e.Inputs = false, testDigest[:63]+"0"
		}, reconciliation.EffectPartial},
		"another block's evidence": {func(e *MediaEvidence) {
			e.Request = testDigest[:63] + "0"
		}, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := mediaExecution(t, testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mediaEvidence(t, testDigest, expectation.mutate)}}
			observation, err := NewMedia(runner, material.AuthorizedKey).Observe(context.Background(), execution)
			if err != nil {
				t.Fatalf("observe: %v", err)
			}
			if observation.Effect != expectation.effect {
				t.Fatalf("effect = %q, want %q", observation.Effect, expectation.effect)
			}
		})
	}
}

// A removal's resolution reads the same observation for what the removal
// proves. The observation never reports the absence form, so neither the
// image nor the work area is the removal's completion, and the image this
// request describes is a removal that had no effect rather than one that
// completed.
func TestAMediaRemovalObservationReadsWhatTheRemovalProves(t *testing.T) {
	for name, expectation := range map[string]struct {
		mutate func(*MediaEvidence)
		err    error
		effect reconciliation.EffectState
	}{
		"absent": {func(e *MediaEvidence) {
			*e = MediaEvidence{Absent: true, Postcondition: true, Request: testDigest}
		}, nil, reconciliation.EffectCompleted},
		"nothing published": {func(e *MediaEvidence) {
			*e = MediaEvidence{Request: testDigest}
		}, nil, reconciliation.EffectCompleted},
		"published": {nil, nil, reconciliation.EffectNoEffect},
		"partial": {func(e *MediaEvidence) {
			e.Postcondition, e.Inputs = false, ""
		}, nil, reconciliation.EffectPartial},
		"work area left": {func(e *MediaEvidence) {
			*e = MediaEvidence{Request: testDigest, Work: true}
		}, nil, reconciliation.EffectPartial},
		"another block's evidence": {func(e *MediaEvidence) {
			*e = MediaEvidence{Request: testDigest[:63] + "0"}
		}, nil, reconciliation.EffectUnknown},
		"adapter failed": {nil, errors.New("unreachable"), reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			execution, _ := mediaExecution(t, testDigest)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mediaEvidence(t, testDigest, expectation.mutate)}, err: expectation.err}
			observation, err := NewMedia(runner, material.AuthorizedKey).ObserveRemoval(context.Background(), execution)
			if !errors.Is(err, expectation.err) || observation.Effect != expectation.effect {
				t.Fatalf("removal observation = %+v (%v), want %q", observation, err, expectation.effect)
			}
			if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" {
				t.Fatalf("adapter invocation = %+v", runner.requests)
			}
		})
	}
}

// The media block's removal deletes the work area the installation keeps its
// administrator kubeconfig in, so it names the custody entry a completed
// installation's capture fills, and its keep is the read-only observation with
// that one output declared, handing over whatever the adapter left there. No
// other run of this block declares an output (D124).
func TestTheMediaRemovalKeepsTheInstallationsKubeconfig(t *testing.T) {
	execution, _ := mediaExecution(t, testDigest)
	entry, keeps, err := NewMedia(nil, material.AuthorizedKey).Keeps(execution.Block)
	if err != nil || !keeps || entry != (lifecycle.KeptEntry{Block: InstallBlockID("sno"), Name: KubeconfigOutput}) {
		t.Fatalf("keeps = %+v, %t (%v)", entry, keeps, err)
	}
	access := []lifecycle.Produced{{Name: KubeconfigOutput, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("apiVersion: v1\n")})}}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mediaEvidence(t, testDigest, nil), Produced: access}}
	copied, err := NewMedia(runner, material.AuthorizedKey).Keep(context.Background(), execution)
	produced := copied.Produced
	defer lifecycle.ClearProduced(produced)
	if err != nil || copied.State != lifecycle.KeptOffered || len(produced) != 1 || produced[0].Name != KubeconfigOutput {
		t.Fatalf("keep = %+v (%v)", copied, err)
	}
	if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" ||
		!slices.Equal(runner.requests[0].Outputs, []lifecycle.OutputFile{{Name: KubeconfigOutput, Variable: KubeconfigOutput}}) {
		t.Fatalf("adapter invocation = %+v", runner.requests)
	}
	failing := &fakeRunner{err: errors.New("unreachable")}
	if copied, err := NewMedia(failing, material.AuthorizedKey).Keep(context.Background(), execution); err == nil || len(copied.Produced) != 0 {
		t.Fatalf("a failed keep = %+v (%v)", copied, err)
	}
	empty := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mediaEvidence(t, testDigest, nil)}}
	if copied, err := NewMedia(empty, material.AuthorizedKey).Keep(context.Background(), execution); err != nil || copied.State != lifecycle.KeptAbsent {
		t.Fatalf("a keep of no copy = %+v (%v)", copied, err)
	}
	unreadable := &fakeRunner{err: keptUnreadable{detail: "not-regular"}}
	if copied, err := NewMedia(unreadable, material.AuthorizedKey).Keep(context.Background(), execution); err != nil || copied.State != lifecycle.KeptUnofferable || copied.Reason != "not-regular" {
		t.Fatalf("a keep of an unreadable copy = %+v (%v)", copied, err)
	}
	other := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mediaEvidence(t, testDigest, nil)}}
	if _, err := NewMedia(other, material.AuthorizedKey).ObserveRemoval(context.Background(), execution); err != nil || len(other.requests[0].Outputs) != 0 {
		t.Fatalf("the removal observation declared %+v (%v)", other.requests, err)
	}
	if _, err := NewMedia(other, material.AuthorizedKey).Destroy(context.Background(), execution); len(other.requests) != 2 || len(other.requests[1].Outputs) != 0 {
		t.Fatalf("the removal declared %+v (%v)", other.requests, err)
	}
}

// Removing this block takes back only what it published, so nothing it owns is
// still in use when the gate asks.
func TestTheBootMediaIsAlwaysQuiescent(t *testing.T) {
	quiescence, err := NewMedia(nil, material.AuthorizedKey).Quiescent(context.Background(), lifecycle.Probe{})
	if err != nil || !quiescence.Settled() {
		t.Fatalf("quiescence = %+v (%v)", quiescence, err)
	}
}

// The clients the graph selects are the release the cluster declares, so the
// controller stage publishes exactly the installer this block then runs.
func TestTheSelectedClientsMatchTheDeclaredRelease(t *testing.T) {
	tools, err := controllerscope.SelectTools(singleNodeCatalog())
	if err != nil {
		t.Fatalf("tool selection: %v", err)
	}
	if !slices.ContainsFunc(tools, func(request evidence.ToolRequest) bool {
		return request.Kind == "openshift-install" && request.Version == "4.21.15" && request.Compatibility == "openshift"
	}) {
		t.Fatalf("tools = %+v", tools)
	}
}

func TestPublicAdministrationKeyFormsReachInstaller(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA cluster"
	for _, part := range []secrets.Part{secrets.PublicKeyPart, secrets.ValuePart} {
		t.Run(string(part), func(t *testing.T) {
			execution, request := mediaExecution(t, testDigest)
			execution.Material[request.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{part: []byte(key + "\n"), secrets.PrivateKeyPart: []byte("must-not-leave")})
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
			if _, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution); err != nil {
				t.Fatal(err)
			}
			if len(runner.requests) != 1 || runner.requests[0].MaterialValues["sshKey"] != key {
				t.Fatalf("key projection = %#v", runner.requests)
			}
		})
	}
}

func TestMalformedAdministrationKeyRefusesBeforeAdapter(t *testing.T) {
	for _, value := range []string{"not a key", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "command=\"bad\" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		execution, request := mediaExecution(t, testDigest)
		execution.Material[request.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})
		runner := &fakeRunner{}
		_, err := NewMedia(runner, material.AuthorizedKey).Apply(context.Background(), execution)
		got := diagnostics.Of(err)
		if len(got) != 1 || got[0].Object == nil || got[0].Object.Kind != "Secret" || got[0].Object.Name != request.SSHKeyRef || !strings.Contains(got[0].Remediation, "Secret/"+request.SSHKeyRef) || len(runner.requests) != 0 {
			t.Fatalf("refusal = %#v, runs = %d", got, len(runner.requests))
		}
	}
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}
