package providers

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/renderer"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestClientAdmissionAndContinuation(t *testing.T) {
	p := runtime{store: workspace.Store{Root: t.TempDir()}}
	add := func(name string) string {
		t.Helper()
		artifact, err := p.store.AddArtifact(t.Context(), name, "fixture", "", func(out io.Writer) error {
			data, err := os.ReadFile("/usr/bin/true")
			if err != nil {
				return err
			}
			z := gzip.NewWriter(out)
			a := tar.NewWriter(z)
			for _, tool := range []string{"oc", "kubectl"} {
				b := append(data, tool+name...)
				if err = a.WriteHeader(&tar.Header{Name: tool, Mode: 0755, Size: int64(len(b))}); err != nil {
					return err
				}
				if _, err = a.Write(b); err != nil {
					return err
				}
			}
			if err = a.Close(); err != nil {
				return err
			}
			return z.Close()
		}, func(workspace.Artifact) (bool, error) { return true, nil })
		if err != nil {
			t.Fatal(err)
		}
		return artifact.Digest
	}
	hash := add("openshift-clients-4.21.1")
	policy := toolpolicy.Policy{RunningClients: map[string]toolpolicy.Client{"4.21.2": {Version: "4.21.1", SHA256: hash}, "4.22.1": {Version: "4.21.1", SHA256: hash}}}
	for _, key := range []string{"openshift-clients/4.21.2", "running/4.22.1", "openshift-install/4.21.2"} {
		if _, err := p.clientPin(policy, key, engine.ToolPin{}); err == nil {
			t.Fatalf("unexpected alternative %s", key)
		}
	}
	pin, err := p.clientPin(policy, "running/4.21.2", engine.ToolPin{})
	if err != nil || pin.ArtifactSHA256 != hash {
		t.Fatal(err, pin)
	}
	add("openshift-clients-4.21.2")
	next, err := p.clientPin(policy, "running/4.21.2", engine.ToolPin{})
	if err != nil || next.Version != "4.21.2" {
		t.Fatal(err, next)
	}
	same, err := p.clientPin(policy, "running/4.21.2", pin)
	if err != nil || same != pin {
		t.Fatal(err, same)
	}
	for _, sum := range []string{pin.SHA256, pin.KubectlSHA256} {
		policy.Revoked = []string{sum}
		if sum == "" {
			t.Fatal("unbound executable")
		}
		if _, err = p.clientPin(policy, "running/4.21.2", pin); err == nil {
			t.Fatal("revoked executable")
		}
	}
	policy.Revoked = []string{hash}
	if _, err = p.clientPin(policy, "running/4.21.2", pin); err == nil {
		t.Fatal("revoked pin")
	}
	if _, err = p.clientPin(toolpolicy.Policy{}, "running/4.21.2", pin); err == nil {
		t.Fatal("withdrawn pair")
	}
}

func TestVirtClientHostPair(t *testing.T) {
	output := []byte("Client Version: version.Info{GitVersion:\"v1.10.0\"}\nServer Version: version.Info{GitVersion:\"v1.10.1\"}\n")
	pin := engine.ToolPin{Version: "1.10.0", ServerVersion: "v1.10.1"}
	if !matchesHost(output, pin) || matchesHost(nil, pin) {
		t.Fatal("host verification")
	}
	pin.ServerVersion = "v1.10.0"
	if matchesHost(output, pin) {
		t.Fatal("wrong host accepted")
	}
}

func TestRenderParityAtHandover(t *testing.T) {
	deployment := object{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": object{"namespace": "gitops", "name": "repo-server", "uid": "deployment", "generation": 3}, "spec": object{"replicas": 2}, "status": object{"replicas": 2, "readyReplicas": 2, "availableReplicas": 2, "updatedReplicas": 2, "observedGeneration": 3}}
	c := &testCluster{objects: map[string]object{keyOf(resource(deployment)): deployment}}
	s := plan.Step{ID: "transfer", Action: "adopt", Candidate: &plan.Content{Renderer: "helm", Digest: "folder"}, Binding: &api.BindingPlan{RepositoryRef: "base"}}
	p := &plan.Plan{Steps: []plan.Step{s}}
	profile := renderer.Profile{Release: "app", Version: "1.35.0", APIs: []string{"v1"}}
	pins := map[string]engine.ToolPin{"helm": {Version: "4.2.2", SHA256: "binary"}}
	objects := []object{{"a": "one"}, {"b": []string{"two", "three"}}}
	e, err := evidence(s, profile, pins, objects)
	if err != nil {
		t.Fatal(err)
	}
	checks := CopyReport{Renders: map[string]RenderEvidence{s.ID: e}}
	proof := publicationReview{Expires: time.Now().Add(time.Minute), Renders: map[string]renderReview{}}
	if proof.matchesCopies("base", p, checks) {
		t.Fatal("no independent render")
	}
	r := renderReview{Controller: e, Engine: e.Resources, InstanceUID: "argo", Deployment: "repo-server", DeploymentUID: "deployment", Generation: 3}
	proof.Renders[s.ID] = r
	a := routeAccess{cluster: cluster{c, "cluster"}, instance: engine.Receipt{UID: "argo"}, reviewedRepository: reviewedRepository{proof: proof}}
	d := childStep{route: gitRoute{namespace: "gitops"}}
	if !proof.matchesCopies("base", p, checks) || d.parity(t.Context(), a, s, e) != nil {
		t.Fatal("matching review refused")
	}
	swapped, err := renderer.Digest([]object{objects[1], objects[0]})
	if err != nil || swapped != e.Resources {
		t.Fatal("document order")
	}
	objects[1]["b"] = []string{"three", "two"}
	if changed, err := renderer.Digest(objects); err != nil || changed == e.Resources {
		t.Fatal("ignored list order")
	}
	profile.Version = "1.36.0"
	changed, err := evidence(s, profile, pins, objects)
	if err != nil || changed.Profile == e.Profile || d.parity(t.Context(), a, s, changed) == nil {
		t.Fatal("changed capabilities")
	}
	metadata(deployment)["generation"] = 4
	if d.parity(t.Context(), a, s, e) == nil {
		t.Fatal("stale rollout")
	}
	r.Engine = "different"
	proof.Renders[s.ID] = r
	if proof.matchesCopies("base", p, checks) || c.writes != 0 {
		t.Fatal("divergent render or unexpected write")
	}
}

func TestCurrentReleaseForRendering(t *testing.T) {
	rec := engine.Record{Outcome: "done", Identity: "current", Receipts: []engine.Receipt{
		{Kind: "OpenShiftRelease", Name: "4.21.1", Basis: "current"},
		{Kind: "KubernetesAPI", Name: "v1", UID: "v1.34.0", Basis: "current"},
	}}
	if _, _, err := recordedCapabilities(rec, verifiedRelease(rec)); err != nil {
		t.Fatal(err)
	}
	rec.Receipts[0].Basis = "another"
	if _, _, err := recordedCapabilities(rec, verifiedRelease(rec)); err == nil {
		t.Fatal("unverified profile accepted")
	}
}

// Proves: CONTROLLER-36, CONTROLLER-37
func TestCheckPendingToolPins(t *testing.T) {
	rt := platformRuntime(t)
	rt.store = workspace.Store{Root: t.TempDir()}
	state := &engine.State{Last: rt.op}
	rt.op.Tools = map[string]engine.ToolPin{"openshift-clients/4.21.1": {Version: "4.21.1", ArtifactSHA256: "frozen"}}
	before := digest(state)
	var missing, pinned bool
	CheckTools(t.Context(), rt.store, rt.active, rt.b, rt.op, state, func(item string, ok bool, problem, remedy string) {
		if ok {
			return
		}
		if problem == "unfinished operation has no tool pin" {
			missing = true
		}
		if item == "openshift-clients/4.21.1 (oc, kubectl)" && problem == "catalog artifact missing" {
			pinned = true
		}
	})
	if !missing || !pinned || digest(state) != before {
		t.Fatal("failed to inspect the frozen operation", missing, pinned)
	}
}

// Proves: CONTROLLER-38, CONTROLLER-39
func TestInventoryHostToolPaths(t *testing.T) {
	const bin, sbin = "/usr/bin/unsquashfs", "/usr/sbin/unsquashfs"
	for _, tc := range []struct {
		name          string
		first, second error
		want          string
		err           error
	}{
		{"bin", nil, os.ErrNotExist, bin, nil},
		{"sbin", os.ErrNotExist, nil, sbin, nil},
		{"unsafe first", os.ErrPermission, nil, bin, os.ErrPermission},
		{"unsafe second", os.ErrNotExist, os.ErrPermission, sbin, os.ErrPermission},
		{"missing", os.ErrNotExist, os.ErrNotExist, bin + " or " + sbin, os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, err := checkHostTool("squashfs-tools", func(path string) error {
				switch path {
				case bin:
					return tc.first
				case sbin:
					if tc.first == os.ErrNotExist {
						return tc.second
					}
				}
				t.Fatalf("unexpected probe %s", path)
				return nil
			})
			if path != tc.want || err != tc.err {
				t.Fatalf("got %s, %v", path, err)
			}
		})
	}
}

// Proves: CONTROLLER-2, CONTROLLER-38, MACHINES-58.
func TestInventoryHostTools(t *testing.T) {
	h := &api.MachineHardware{HostRef: "host", RootDisk: &api.RootDisk{}}
	m := api.Object{Kind: api.Machine, Metadata: api.Metadata{Name: "node"}, Spec: &api.MachineSpec{Hardware: h}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{Objects: []api.Object{m}}}
	p := newRuntime(workspace.Context{}, b, &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{{Object: m.Identity()}}}})
	if got := p.hostTools(); len(got) != 0 {
		t.Fatal(got)
	}
	h.MaintenanceImageRef = "inventory"
	if got := p.hostTools(); !slices.Equal(got, []string{"binutils", "dracut", "e2fsprogs", "lorax", "squashfs-tools", "xorriso"}) {
		t.Fatal(got)
	}
}

// Proves: CONTROLLER-2, CONTROLLER-38, SERVICES-4.
func TestServiceHostTools(t *testing.T) {
	m := &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}, Network: &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.5"}}}}
	m.OS.Provided = &struct{}{}
	svc := api.Object{Kind: api.ArtifactServer, Metadata: api.Metadata{Name: "media"}, Spec: &api.ArtifactServerSpec{Image: "registry.example.test/demo:1", MachineRef: "host", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{Objects: []api.Object{
		{Kind: api.Machine, Metadata: api.Metadata{Name: "host"}, Spec: m},
		{Kind: api.MachineInstallProfile, Metadata: api.Metadata{Name: "standard"}, Spec: &api.MachineInstallProfileSpec{}},
		svc}}}
	p := newRuntime(workspace.Context{}, b, &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{{Object: svc.Identity()}}}})
	for _, remote := range []bool{false, true} {
		if remote {
			m.Access = nil
			m.OS = api.MachineOS{Install: &api.MachineInstall{ProfileRef: "standard"}}
		}
		if got := p.hostTools(); len(got) != 1 || got[0] != "skopeo" {
			t.Fatal(remote, got)
		}
	}
}
