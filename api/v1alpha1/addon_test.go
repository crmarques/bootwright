package v1alpha1

import (
	"strings"
	"testing"
)

// PACKAGES-2, PACKAGES-5. All references below resolve within one descriptor.
func TestAddonReferences(t *testing.T) {
	const descriptor = `apiVersion: bootwright.io/v1alpha1
kind: Addon
metadata:
  name: example

spec:
  version: "1"

  target:
    kind: OpenShiftCluster

  inputs:
    values:
      - name: csv
        type: string

      - name: catalog
        type: string

    objects:
      - name: host
        kind: Machine

    secrets:
      - name: key
        type: token

  requires:
    - capability: prepared
      onInput: host

  flow:
    - name: install
      k8s:
        path: k8s/install

        values:
          - csv
          - catalog
      approve:
        - namespace: demo
          subscription: example
          expect:
            startingCSV: csv
            catalogSource: catalog

    - name: issue
      ansible:
        playbook: ansible/issue.yaml
        observe: ansible/read.yaml
        retry: manual

        hosts:
          - group: server
            inputRef: host

        secrets:
          - key

        outputs:
          - name: result
            type: token

          - name: expiry
            type: string
            expiryOf: key

    - name: place
      placeSecrets:
        - namespace: demo
          name: example
          fromStep:
            stepRef: issue
            outputRef: result

  delivers:
    - capability: configured
      outputs:
        - name: expiration
          fromStep:
            stepRef: issue
            outputRef: expiry
`
	docs, err := Decode([]byte(descriptor))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("catalog selection requires a string", func(t *testing.T) {
		bad := strings.Replace(descriptor, "name: catalog\n        type: string", "name: catalog\n        type: object", 1)
		if _, err := Decode([]byte(bad)); err == nil {
			t.Fatal("accepted a structured catalog name")
		}
	})
	t.Run("plain value consumed by Git and playbook", func(t *testing.T) {
		shared := strings.Replace(descriptor, "- key", "- key\n\n        values:\n          - csv", 1)
		if _, err := Decode([]byte(shared)); err != nil {
			t.Fatal(err)
		}
	})
	// SECRETS-S10. Even a single consumer may never seed a Secret part.
	for _, typ := range []string{"caBundle", "usernamePassword", "tlsCertificate", "sshKeyPair", "token"} {
		t.Run("reject Git input "+typ, func(t *testing.T) {
			spec := strings.Replace(descriptor, "type: token", "type: "+typ, 1)
			spec = strings.Replace(spec, "- catalog", "- catalog\n\n        secrets:\n          - key", 1)
			spec = strings.Replace(spec, "        secrets:\n          - key\n\n        outputs:", "        outputs:", 1)
			spec = strings.Replace(spec, "            expiryOf: key\n", "", 1)
			if _, err := Decode([]byte(spec)); err == nil || !strings.Contains(err.Error(), "k8s.secrets") {
				t.Fatalf("expected Secret refusal, got %v", err)
			}
		})
	}
	t.Run("placement before producer", func(t *testing.T) {
		addon := docs[0].Spec.(*AddonSpec)
		addon.Flow[1], addon.Flow[2] = addon.Flow[2], addon.Flow[1]
		if err := addon.validate(); err == nil || !strings.Contains(err.Error(), "earlier step") {
			t.Fatalf("expected a forward reference error, got %v", err)
		}
	})
	for _, tc := range []struct{ name, before, after, want string }{
		{"duplicate across groups", "name: key", "name: csv", "unique across groups"},
		{"unknown input", "- catalog", "- catalog\n          - missing", "undeclared input"},
		{"wrong group", "- key", "- host", "wrong input group"},

		{"multipart placement", "name: result\n            type: token", "name: result\n            type: opaque", "opaque part"},
		{"unknown approval", "startingCSV: csv", "startingCSV: other", "approval must use"},
		{"wrong dependency", "onInput: host", "onInput: key", "object input"},
		{"wrong host", "inputRef: host", "inputRef: key", "host selection"},
		{"duplicate output", "name: expiry", "name: result", "step output names"},
		{"unknown expiry", "expiryOf: key", "expiryOf: other", "expiryOf"},
		{"nonsecret placement", "name: result\n            type: token", "name: result\n            type: string", "secret output of an earlier step"},
		{"unknown capability output", "outputRef: expiry", "outputRef: other", "unknown step output"},
		{"Git input exported", `name: expiration
          fromStep:
            stepRef: issue
            outputRef: expiry`, "name: expiration\n          inputRef: catalog", "outside Git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(strings.Replace(descriptor, tc.before, tc.after, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestAddonRequiredOutputs(t *testing.T) {
	for _, tc := range []struct{ pkg, field, expected string }{
		{"openshift-gitops", "namespace", "gitOpsEngine requires"},
		{"gitlab", "trustBundle", "gitServer requires"},
		{"gitea", "trustBundle", "gitServer requires"},
	} {
		t.Run(tc.pkg+"/"+tc.field, func(t *testing.T) {
			docs, err := Decode(readFixture(t, "../../addons/"+tc.pkg+"/addon.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			addon := docs[0].Spec.(*AddonSpec)
			for i, out := range addon.Delivers[0].Outputs {
				if out.Name == tc.field {
					addon.Delivers[0].Outputs[i].Name = "other"
				}
			}
			if err := addon.validate(); err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Fatalf("want %q, got %v", tc.expected, err)
			}
		})
	}
}

// Proves: PACKAGES-56
func TestAddonReverts(t *testing.T) {
	shipped := readFixture(t, "../../addons/node-networks/addon.yaml")
	if _, err := Decode(shipped); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, before, after, want string }{
		{"no undo", "        undo: ansible/undo.yaml\n", "", "reverts requires"},
		{"no target access", "access: true", "access: false", "reverts requires"},
		{"unknown step", "reverts: bridges", "reverts: other", "reverts must name"},
		{"itself", "reverts: bridges", "reverts: policies", "reverts must name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(strings.Replace(string(shipped), tc.before, tc.after, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	docs, _ := Decode(shipped)
	addon := docs[0].Spec.(*AddonSpec)
	addon.Flow[0].K8s.Source, addon.Flow[0].K8s.Path, addon.Flow[0].K8s.Values, addon.Flow[0].K8s.Sync = "repository", "", nil, nil
	addon.SupportsDirect = nil
	if err := addon.validate(); err == nil || !strings.Contains(err.Error(), "reverts must name") {
		t.Fatalf("accepted a repository step, got %v", err)
	}
}

// Proves: PACKAGES-58, OS-67
func TestAddonInputTrust(t *testing.T) {
	shipped := readFixture(t, "../../addons/rhel-update/addon.yaml")
	docs, err := Decode(shipped)
	if err != nil {
		t.Fatal(err)
	}
	trust := docs[0].Spec.(*AddonSpec).Flow[0].Ansible.Trust
	if trust == nil || trust.Action != "re-register" || trust.InputRef != "reregisterFrom" {
		t.Fatal("rhel-update does not ask for consent to re-register", trust)
	}
	for _, tc := range []struct{ name, before, after, want string }{
		{"bad action", "action: re-register", "action: Re Register", "trust requires"},
		{"no input", "inputRef: reregisterFrom", "inputRef: \"\"", "trust.inputRef"},
		{"repeated", "            - contentBaseURL\n", "            - reregisterFrom\n", "trust requires"},
		{"duplicate shows", "            - contentBaseURL\n", "            - contentBaseURL\n            - contentBaseURL\n", "shows distinct"},
		{"other step input", "inputRef: reregisterFrom", "inputRef: satellite", "value inputs of its own step"},
		{"unlisted show", "            - contentBaseURL\n", "            - missing\n", "value inputs of its own step"},
		{"required input", "name: reregisterFrom\n        type: string\n        required: false", "name: reregisterFrom\n        type: string", "optional string or boolean"},
		{"list input", "inputRef: reregisterFrom", "inputRef: repositories", "optional string or boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := strings.Replace(string(shipped), tc.before, tc.after, 1)
			if edited == string(shipped) {
				t.Fatal("fixture edit did not apply")
			}
			_, err := Decode([]byte(edited))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

// VERSIONS-S6. Reject malformed pins before rendering a binding.
func TestCatalogImageInput(t *testing.T) {
	a := AddonSpec{
		Inputs: &AddonInputs{Values: []ValueInput{{InputDefinition: InputDefinition{Name: "index"}, Type: "string"}}},
		Flow:   []Step{{Approve: []Approval{{Expect: SubscriptionInputs{CatalogImage: "index"}}}}},
	}
	digest := "@sha256:" + strings.Repeat("a", 64)
	for image, wantValid := range map[string]bool{
		"registry.example.test/repo" + digest:       true,
		"registry.example.test/repo:latest":         false,
		"registry.example.test/../repo" + digest:    false,
		"registry.example.test:70000/repo" + digest: false,
	} {
		b := AddonBindingSpec{Inputs: &BindingInputs{Values: map[string]any{"index": image}}}
		valid := true
		a.checkInputs(b, func(group, name string, err error) { valid = false })
		if valid != wantValid {
			t.Errorf("unexpected admission result for %s", image)
		}
	}
}

// BINDINGS-30 and BINDINGS-33 apply after selecting a target and its override.
func TestCheckBinding(t *testing.T) {
	yes := true
	a := AddonSpec{Version: "1", Target: AddonTarget{Kind: OpenShiftCluster}, SupportsDirect: &yes,
		Flow:                 []Step{{Name: "install", K8s: &KubernetesStep{Path: "k8s/install"}}},
		Inputs:               &AddonInputs{Values: []ValueInput{{InputDefinition: InputDefinition{Name: "host"}, Type: "string"}}},
		ExternalRequirements: []ExternalRequirement{{Name: "dns", InputRef: "host", Check: "dnsTLS"}}}
	b := AddonBindingSpec{Addon: AddonRef{Name: "example", Version: "1"}, Targets: TargetSet{Kind: OpenShiftCluster, Names: []string{"cluster"}},
		Inputs:           &BindingInputs{Values: map[string]any{"host": "example.test"}},
		Direct:           &DirectPlacement{Access: ProjectAccess{Admin: &yes}},
		ExternalServices: map[string]ExternalService{"dns": {Owner: "ops", Recovery: "restore-dns"}}}
	if err := a.CheckBinding(b); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*AddonSpec, *AddonBindingSpec){
		func(a *AddonSpec, b *AddonBindingSpec) { a.SupportsDirect = nil },
		func(a *AddonSpec, b *AddonBindingSpec) { b.Direct = nil },
		func(a *AddonSpec, b *AddonBindingSpec) { b.Direct = &DirectPlacement{} },
		func(a *AddonSpec, b *AddonBindingSpec) { b.GitOps = &GitPlacement{RepositoryRef: "layer"} },
		func(a *AddonSpec, b *AddonBindingSpec) { b.ExternalServices = nil },
		func(a *AddonSpec, b *AddonBindingSpec) {
			b.Inputs = &BindingInputs{Values: map[string]any{"host": false}}
		},
		func(a *AddonSpec, b *AddonBindingSpec) { b.Inputs = nil },
		func(a *AddonSpec, b *AddonBindingSpec) {
			b.Inputs = &BindingInputs{Values: map[string]any{"host": "x", "missing": "x"}}
		},
	} {
		ac, bc := a, b
		change(&ac, &bc)
		if err := ac.CheckBinding(bc); err == nil {
			t.Error("accepted invalid direct binding")
		}
	}
	b.Direct = nil
	b.GitOps = &GitPlacement{RepositoryRef: "layer"}
	b.ExternalServices = nil
	b.Inputs = &BindingInputs{From: map[string]BindingOutput{"host": {BindingRef: "provider", OutputRef: "endpoint"}}}
	if err := a.CheckBinding(b); err != nil {
		t.Fatal(err)
	}
}

// PACKAGES-43, PACKAGES-44. Outputs use one binding-wide namespace and exact types.
func TestCheckOutput(t *testing.T) {
	in := InputDefinition{Name: "source"}
	a := AddonSpec{Inputs: &AddonInputs{Secrets: []SecretInput{{InputDefinition: in, Type: "opaque", Parts: []string{"a", "b"}}}}}
	producer := AddonSpec{Version: "1", Target: AddonTarget{Kind: Machine},
		Flow:     []Step{{Name: "issue", Ansible: &AnsibleStep{Outputs: []StepOutput{{Name: "data", Type: "opaque", Parts: []string{"b", "a"}}}}}},
		Delivers: []Capability{{Capability: "identity", Outputs: []CapabilityOutput{{Name: "result", FromStep: &OutputRef{StepRef: "issue", OutputRef: "data"}}}}}}
	if err := a.CheckOutput("source", producer, "result"); err != nil {
		t.Fatal(err)
	}
	if err := a.CheckOutput("source", producer, "data"); err == nil {
		t.Error("accepted private step output")
	}
	a.Inputs.Secrets[0].Parts = []string{"a"}
	if err := a.CheckOutput("source", producer, "result"); err == nil {
		t.Error("accepted different parts")
	}
	a.Inputs = &AddonInputs{Values: []ValueInput{{InputDefinition: in, Type: "string"}}}
	if err := a.CheckOutput("source", producer, "result"); err == nil {
		t.Error("accepted Secret as public input")
	}
	producer.Delivers = append(producer.Delivers, Capability{Capability: "other", Outputs: producer.Delivers[0].Outputs})
	if err := producer.validate(); err == nil {
		t.Error("accepted duplicate exported output name")
	}
}

// Proves: PACKAGES-19, SECRETS-6
func TestAuthorizationPolicy(t *testing.T) {
	in := SecretInput{InputDefinition: InputDefinition{Name: "login", Required: new(false)}, Type: "usernamePassword", OnMissing: "prompt"}
	play := &AnsibleStep{Secrets: []string{"login"}, Hosts: []HostGroup{{Target: new(true)}}}
	a := AddonSpec{Target: AddonTarget{Kind: Machine}, Inputs: &AddonInputs{Secrets: []SecretInput{in}}, Flow: []Step{{Ansible: play}}}
	for _, tc := range []struct {
		policy, kind string
		ok           bool
	}{
		{"prompt", "usernamePassword", true}, {"prompt", "token", true}, {"prompt", "caBundle", false}, {"skip", "token", true}, {"other", "token", false},
	} {
		in.OnMissing, in.Type = tc.policy, tc.kind
		if (a.validateMissingPolicy(in) == nil) != tc.ok {
			t.Fatal(tc)
		}
	}
	play.Hosts[0] = HostGroup{InputRef: "other"}
	if _, err := a.exports(); err == nil {
		t.Fatal("granted credentials to an indirect target")
	}
	play.Hosts[0] = HostGroup{Target: new(true)}
	a.Target.Kind = OpenShiftCluster
	if _, err := a.exports(); err == nil {
		t.Fatal("granted credentials to a cluster")
	}
}
