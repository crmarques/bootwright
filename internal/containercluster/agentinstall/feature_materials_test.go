package agentinstall

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/material"
)

func TestFeatureCredentialsAreLentOnlyForMediaApply(t *testing.T) {
	for _, kind := range []string{"usernamePassword", "dockerConfigJson"} {
		t.Run(kind, func(t *testing.T) {
			execution, request := mediaExecution(t, testDigest)
			request.RegistryMirror = &RegistryMirror{Host: "mirror.example.test", CredentialsRef: "mirror-auth", CredentialsType: kind}
			request.InstallProxy = &InstallProxy{HTTPProxy: "http://proxy.example.test:3128", HTTPSProxy: "http://proxy.example.test:3128", CredentialsRef: "proxy-auth"}
			execution.Material["mirror-auth"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("mirror-user"), secrets.PasswordPart: []byte("sensitive-sentinel"), secrets.ValuePart: []byte(`{"auths":{"mirror.example.test":{"auth":"sensitive-sentinel"}}}`)})
			execution.Material["proxy-auth"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("proxy-user"), secrets.PasswordPart: []byte("sensitive-sentinel")})
			canonical, err := request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			execution.Block.Request = canonical
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
			capability := NewMedia(runner, material.AuthorizedKey)
			if _, err := capability.Apply(context.Background(), execution); err != nil {
				t.Fatal(err)
			}
			run := runner.requests[0]
			if strings.Contains(string(run.Canonical), "sensitive-sentinel") {
				t.Fatal("secret frozen")
			}

			want := map[string][]secrets.Part{"proxy-auth": {secrets.PasswordPart, secrets.UsernamePart}}
			if kind == "usernamePassword" {
				want["mirror-auth"] = []secrets.Part{secrets.PasswordPart, secrets.UsernamePart}
			} else {
				want["mirror-auth"] = []secrets.Part{secrets.ValuePart}
			}
			for name, parts := range want {
				got := run.Material[name].Parts()
				if len(got) != len(parts) {
					t.Fatalf("lent %s = %v", name, got)
				}
				for i := range parts {
					if got[i] != parts[i] {
						t.Fatalf("lent %s = %v", name, got)
					}
				}
			}
			if _, err := capability.run(context.Background(), execution, "observe", request); err != nil {
				t.Fatal(err)
			}
			if len(runner.requests[1].Materials) != 0 {
				t.Fatal("observation reads private feature material")
			}
		})
	}
}

func TestRegistryCredentialsAreLentByIndexForMediaApply(t *testing.T) {
	execution, request := mediaExecution(t, testDigest)
	request.RegistryCredentials = []RegistryCredential{
		{CredentialsRef: "ibm-login", CredentialsType: "usernamePassword", Host: "cp.icr.io"},
		{CredentialsRef: "quay-login", CredentialsType: "dockerConfigJson", Host: "quay.example.test"},
	}
	execution.Material["ibm-login"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("cp"), secrets.PasswordPart: []byte("sensitive-sentinel")})
	execution.Material["quay-login"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(`{"auths":{"quay.example.test":{"auth":"sensitive-sentinel"}}}`)})
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	execution.Block.Request = canonical
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, nil)}}
	capability := NewMedia(runner, material.AuthorizedKey)
	if _, err := capability.Apply(context.Background(), execution); err != nil {
		t.Fatal(err)
	}
	run := runner.requests[0]
	if strings.Contains(string(run.Canonical), "sensitive-sentinel") {
		t.Fatal("secret frozen")
	}
	lent := map[string]lifecycle.MaterialFile{}
	for _, file := range run.Materials {
		lent[file.Variable] = file
	}
	for variable, want := range map[string]lifecycle.MaterialFile{
		"registryCredential0Username": {Name: "registry-0-username", Part: secrets.UsernamePart, Secret: "ibm-login", Variable: "registryCredential0Username"},
		"registryCredential0Password": {Name: "registry-0-password", Part: secrets.PasswordPart, Secret: "ibm-login", Variable: "registryCredential0Password"},
		"registryCredential1Auth":     {Name: "registry-1-auth", Part: secrets.ValuePart, Secret: "quay-login", Variable: "registryCredential1Auth"},
	} {
		if lent[variable] != want {
			t.Fatalf("lent %s = %+v, want %+v", variable, lent[variable], want)
		}
	}
	if _, found := lent["registryCredential1Username"]; found {
		t.Fatal("a Docker configuration credential lent a username")
	}
}
