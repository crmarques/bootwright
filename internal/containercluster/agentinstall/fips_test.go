package agentinstall

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/material"

	"golang.org/x/crypto/ssh"
)

func TestFIPSProjectionAndBoundEd25519RefuseBeforeNativeExecution(t *testing.T) {
	objects := singleNodeCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.BoolValue(true), "security", "fips", "enabled"))
		}
	}
	media, install, _ := onlyRequests(t, api.NewCatalog(objects))
	if media.InstallConfig["fips"] != true || media.Tool.Kind != "openshift-install-fips" || install.Tool.Kind != "openshift-install-fips" {
		t.Fatalf("FIPS projection missing: %#v %#v", media.Tool, install.Tool)
	}
	canonical, err := media.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "media-request-fips", canonical, false)
	execution, _ := mediaExecution(t, testDigest)
	execution.Block.Request = canonical
	declared := (MediaCapability{}).ClientTools(execution.Block)
	execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
		if !slices.Contains(declared, tool.Kind) {
			t.Fatalf("media looks up %s but declares %v", tool.Kind, declared)
		}
		if tool.Kind == "openshift-clients" && tool.Executable == "oc" {
			return "/synthetic/oc", nil
		}
		if tool.Kind != "openshift-install-fips" || tool.Executable != "openshift-install-fips" {
			t.Fatalf("wrong native tool: %#v", tool)
		}
		return "/synthetic/openshift-install-fips", nil
	}
	runner := &fakeRunner{}
	bound := NewMedia(runner, material.AuthorizedKey).ProveBinding(t.Context(), "lab", execution.Block, execution.Material)
	if ds := diagnostics.Of(bound); len(ds) != 1 || ds[0].Code != "secret.part" || !strings.Contains(ds[0].Message, "Secret/"+media.SSHKeyRef) {
		t.Fatalf("a bound Ed25519 key of a FIPS cluster was not refused at binding: %v", bound)
	}
	_, err = NewMedia(runner, material.AuthorizedKey).Apply(t.Context(), execution)
	ds := diagnostics.Of(err)
	if len(ds) != 1 || ds[0].Code != "controller.unsupported" || !strings.Contains(ds[0].Message, "Secret/"+media.SSHKeyRef) || len(runner.requests) != 0 {
		t.Fatalf("FIPS key refusal did not precede native execution: %v, calls=%d", err, len(runner.requests))
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	execution.Material[media.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: ssh.MarshalAuthorizedKey(public)})
	if err := NewMedia(runner, material.AuthorizedKey).ProveBinding(t.Context(), "lab", execution.Block, execution.Material); err != nil {
		t.Fatalf("a bound ECDSA key of a FIPS cluster was refused at binding: %v", err)
	}
	_, err = NewMedia(runner, material.AuthorizedKey).run(t.Context(), execution, "apply", media)
	if err != nil || len(runner.requests) != 1 {
		t.Fatalf("FIPS ECDSA key did not reach native runner: %v", err)
	}
}

func TestFIPSInstallWaitsResolveTheFIPSExecutable(t *testing.T) {
	_, request, _ := onlyRequests(t, singleNodeCatalog())
	request.Tool.Kind = "openshift-install-fips"
	execution, _ := mediaExecution(t, testDigest)
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	execution.Block.Request = canonical
	declared := (InstallCapability{}).ClientTools(execution.Block)
	executables := []string{}
	execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
		if !slices.Contains(declared, tool.Kind) {
			t.Fatalf("install looks up %s but declares %v", tool.Kind, declared)
		}
		executables = append(executables, tool.Executable)
		return "/synthetic/" + tool.Executable, nil
	}
	runner := &fakeRunner{}
	_, err = NewInstall(runner).run(t.Context(), execution, "apply", request)
	if err != nil || len(executables) != 2 || executables[0] != "openshift-install-fips" || executables[1] != "oc" || len(runner.requests) != 1 {
		t.Fatalf("wrong wait tools: %v %v", executables, err)
	}
}

func TestAFIPSClusterRefusesAGeneratedEd25519NodeKeyAtAdmission(t *testing.T) {
	for _, test := range []struct {
		keyType string
		refused bool
	}{{"", true}, {"ed25519", true}, {"rsa", false}, {"ecdsaP256", false}} {
		t.Run("keyType="+test.keyType, func(t *testing.T) {
			generated := api.MapValue()
			if test.keyType != "" {
				generated = api.MapValue(text("keyType", test.keyType))
			}
			objects := append(singleNodeCatalog().Objects(), api.NewObject(api.Secret, "sno-cluster-admin-ssh-key", api.Value{},
				api.MapValue(text("type", "sshKeyPair"), field("source", api.MapValue(field("generated", generated))))))
			for i, object := range objects {
				if object.Kind() == api.OpenShiftCluster {
					objects[i] = object.WithSpec(object.Spec().WithPath(api.BoolValue(true), "security", "fips", "enabled"))
				}
			}
			refusals := Refusals(api.NewCatalog(objects))
			found := len(refusals) == 1 && refusals[0].Field == "$.spec.install.nodeSSH" &&
				strings.Contains(refusals[0].Reason, "Secret/sno-cluster-admin-ssh-key generates one") && strings.Contains(refusals[0].Remediation, secrets.FIPSKeyTypes)
			if found != test.refused || !test.refused && len(refusals) != 0 {
				t.Fatalf("refusals = %+v, want refused %v", refusals, test.refused)
			}
		})
	}
}
