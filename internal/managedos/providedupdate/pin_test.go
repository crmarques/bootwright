package providedupdate

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const (
	treeProfile = "rhel-9-8-dvd"
	treeMedia   = "rhel-9.8-x86_64-dvd.iso"
	treePath    = "/var/lib/bootwright-hosted/example/services/artifact-server/artifacts/public/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"
)

func TestPackageTreePinFreezesTheLentDVDAndWaitsForItsPublication(t *testing.T) {
	capability := New(nil)
	plan, err := capability.Plan(t.Context(), treePinInput(t, nil))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	definition := plan.Definitions[0]
	request, err := decodeBlock(reconciliation.Block{BlockDefinition: definition})
	if err != nil {
		t.Fatal(err)
	}
	want := PackageTreePin{CertificateRef: "artifacts-tls", Media: treeMedia, Profile: treeProfile,
		PublicationPath: treePath, URL: "https://192.0.2.1:8443/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"}
	if request.Pin == nil || request.Pin.SubscriptionManager != nil || request.Pin.PackageTree == nil || *request.Pin.PackageTree != want {
		t.Fatalf("frozen pin = %+v", request.Pin)
	}
	tree := reconciliation.ObjectRef{Kind: string(api.MachineInstallProfile), Object: treeProfile, Family: "os-package-tree"}
	if !slices.Contains(definition.Requires, tree) {
		t.Fatalf("requires = %v, want the hosted DVD publication", definition.Requires)
	}
	if definition.Description != "pin RHEL 9.8 with the hosted DVD of rhel-9-8-dvd and update witness to RHEL 9.8" ||
		definition.Impacts[0] != "set the persistent RHEL release lock on witness" {
		t.Fatalf("description = %q, impacts = %v", definition.Description, definition.Impacts)
	}
	if !slices.Contains(plan.Secrets, "artifacts-tls") {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
	block := reconciliation.Block{BlockDefinition: definition}
	references, err := capability.SecretReferences(block)
	if err != nil || !slices.Contains(references, "artifacts-tls") {
		t.Fatalf("secret references = %v, %v", references, err)
	}
	classes, err := capability.SecretClasses(block)
	if err != nil || classes.Of("artifacts-tls") != secrets.TrustAnchor {
		t.Fatalf("secret classes = %+v, %v", classes, err)
	}
}

func TestPackageTreePinRefusesADVDItCannotLendOverVerifiedTLS(t *testing.T) {
	for name, edit := range map[string]func(map[string]api.Object){
		"no certificate": func(objects map[string]api.Object) {
			objects["artifacts"] = artifactServer(false, true)
		},
		"no https endpoint": func(objects map[string]api.Object) {
			objects["artifacts"] = artifactServer(true, false)
		},
		"not a store image": func(objects map[string]api.Object) {
			objects[treeProfile] = dvdProfile("https://images.example.test/rhel.iso")
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New(nil).Plan(t.Context(), treePinInput(t, edit))
			if got := diagnostics.Of(err); len(got) != 1 || got[0].Code != "osupdate.pin-source-unsupported" || !strings.Contains(got[0].Message, "MachineInstallProfile/"+treeProfile) {
				t.Fatalf("refusal = %+v", got)
			}
		})
	}
}

func TestPackageTreePinFrozenRequestRequiresTheWholeLentSource(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), treePinInput(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Request){
		"both arms": func(r *Request) { r.Pin.SubscriptionManager = &struct{}{} },
		"http": func(r *Request) {
			r.Pin.PackageTree.URL = "http://192.0.2.1:8080/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"
		},
		"another path":    func(r *Request) { r.Pin.PackageTree.URL = "https://192.0.2.1:8443/os/other/tree" },
		"no certificate":  func(r *Request) { r.Pin.PackageTree.CertificateRef = "" },
		"invalid media":   func(r *Request) { r.Pin.PackageTree.Media = "../dvd" },
		"publication off": func(r *Request) { r.Pin.PackageTree.PublicationPath = "/srv/tree" },
	} {
		t.Run(name, func(t *testing.T) {
			request, err := decodeRequest(plan.Definitions[0].Request)
			if err != nil {
				t.Fatal(err)
			}
			edit(&request)
			data, err := reconciliation.Freeze(request, "provided OS update test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeRequest(data); err == nil {
				t.Fatal("decoded")
			}
		})
	}
}

func TestPackageTreePinBindsTheOriginalPublicationBeforeItsAdapterRuns(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), treePinInput(t, nil))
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
	for name, tc := range map[string]struct {
		proof TreeProof
		err   error
		ran   bool
	}{
		"matching":      {proof: TreeProof{Media: treeMedia, Path: treePath}, ran: true},
		"another image": {proof: TreeProof{Media: "rhel-9.9-x86_64-dvd.iso", Path: treePath}},
		"another path":  {proof: TreeProof{Media: treeMedia, Path: treePath + "2"}},
		"unproved":      {err: errors.New("no completed DVD publication")},
	} {
		t.Run(name, func(t *testing.T) {
			var materials []lifecycle.MaterialFile
			ran := false
			capability := New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
				ran, materials = true, r.Materials
				evidence, err := json.Marshal(Evidence{Release: "9.8", Request: r.Digest, State: "absent", Version: EvidenceVersion})
				return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: evidence}, err
			})).WithTreeProofs(func(_ []lifecycle.BlockEvidence, profile string) (TreeProof, error) {
				if profile != treeProfile {
					t.Fatalf("proof read for %q", profile)
				}
				return tc.proof, tc.err
			})
			_, err := capability.Apply(t.Context(), execution)
			if ran != tc.ran || !tc.ran && err == nil {
				t.Fatalf("ran = %t, err = %v", ran, err)
			}
			if name == "another image" && diagnostics.Of(err)[0].Code != "osupdate.pin-source-changed" {
				t.Fatalf("mismatch = %+v", diagnostics.Of(err))
			}
			ca := lifecycle.MaterialFile{Name: "tree-ca", Secret: "artifacts-tls", Part: secrets.CertificatePart, Variable: "treeCA"}
			if tc.ran && !slices.Contains(materials, ca) {
				t.Fatalf("materials = %+v", materials)
			}
		})
	}
}

func treePinInput(t *testing.T, edit func(map[string]api.Object)) lifecycle.PlanInput {
	t.Helper()
	input := providedUpdateInput(PolicyToRelease)
	objects := map[string]api.Object{"artifacts": artifactServer(true, true), treeProfile: dvdProfile("local-media:" + treeMedia),
		"controller": api.NewObject(api.Machine, "controller", api.Value{}, api.MapValue(
			mapField("os", api.MapValue(mapField("provided", api.MapValue()))),
			mapField("network", api.MapValue(mapField("addresses", api.ListValue(api.MapValue(textField("name", "lab"), textField("address", "192.0.2.1")))))),
		))}
	pin := api.MapValue(mapField("packageTree", api.MapValue(textField("profileRef", treeProfile))))
	for _, object := range input.State.Effective().Objects() {
		if object.Name() == "witness" {
			object = api.NewObject(api.Machine, object.Name(), api.Value{}, object.Spec().WithPath(pin, "os", "provided", "updates", "pin"))
		}
		objects["machine/"+object.Name()] = object
	}
	if edit != nil {
		edit(objects)
	}
	var list []api.Object
	for _, object := range objects {
		list = append(list, object)
	}
	catalog := api.NewCatalog(list)
	input.State = compilation.NewState(catalog, catalog, nil)
	return input
}

func artifactServer(certificate, https bool) api.Object {
	listener := func(name, protocol, port string) api.Value {
		return api.MapValue(textField("name", name), textField("protocol", protocol), mapField("port", api.IntegerValue(port)))
	}
	endpoint := func(name, listener string) api.Value {
		return api.MapValue(textField("name", name), textField("listenerRef", listener), textField("addressRef", "lab"))
	}
	listeners, endpoints := []api.Value{listener("http", "http", "8080")}, []api.Value{endpoint("ip-http", "http")}
	if https {
		listeners, endpoints = append(listeners, listener("https", "https", "8443")), append(endpoints, endpoint("ip-https", "https"))
	}
	fields := []api.FieldValue{textField("management", "managed"), textField("machineRef", "controller"),
		mapField("listeners", api.ListValue(listeners...)), mapField("endpoints", api.ListValue(endpoints...))}
	if certificate {
		fields = append(fields, mapField("tls", api.MapValue(textField("secretRef", "artifacts-tls"))))
	}
	return api.NewObject(api.ArtifactServer, "artifacts", api.Value{}, api.MapValue(fields...))
}

func dvdProfile(media string) api.Object {
	tree := api.MapValue(textField("fromMedia", media),
		mapField("artifactServerEndpoint", api.MapValue(textField("serverRef", "artifacts"), textField("endpointRef", "ip-http"))))
	return api.NewObject(api.MachineInstallProfile, treeProfile, api.Value{}, api.MapValue(
		mapField("os", api.MapValue(textField("family", "rhel"), textField("version", "9.8"), textField("architecture", "x86_64"))),
		mapField("installer", api.MapValue(mapField("anaconda", api.MapValue(mapField("packageSource", api.MapValue(mapField("hostedTree", tree))))))),
	))
}

func mapField(name string, value api.Value) api.FieldValue {
	return api.FieldValue{Name: name, Value: value}
}

func textField(name, value string) api.FieldValue { return mapField(name, api.StringValue(value)) }
