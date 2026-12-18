package plan

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func example(t *testing.T, name string) *blueprint.Admission {
	t.Helper()
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/"+name+"/input-files")
	if err != nil {
		t.Fatal(err)
	}
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, packages)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestServiceScope(t *testing.T) {
	b := example(t, "standalone")
	p, err := Build(b, &api.TargetSet{Kind: api.NTPServer, Names: []string{"time"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 2 || p.Steps[0].Object != "Machine/controller" || p.Steps[1].Object != "NTPServer/time" || !slices.Contains(p.Steps[1].Needs, p.Steps[0].ID) {
		t.Fatal(p)
	}
}

func TestUnsupportedChartVersion(t *testing.T) {
	b := example(t, "cloud-platform")
	for _, run := range b.Runs {
		if run.Binding.Addon.Name == "gitlab" {
			run.Binding.Inputs.Values["chartVersion"] = "99.9.9"
		}
	}
	if _, err := Build(b, nil, false); err == nil || !strings.Contains(err.Error(), "chartVersion") || !strings.Contains(err.Error(), "hub-east") {
		t.Fatal("missing target or chart diagnostic", err)
	}
}

func TestCloud(t *testing.T) {
	b := example(t, "cloud-platform")
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	modes := map[string]bool{}
	for _, step := range p.Steps {
		for _, need := range step.Needs {
			if !seen[need] {
				t.Fatalf("%s before %s", step.ID, need)
			}
		}
		if seen[step.ID] || step.Request == "" {
			t.Fatal(step.ID)
		}
		seen[step.ID] = true
		modes[step.Action] = true
	}
	for _, action := range []string{"bootstrap", "adopt", "reconcile", "publish", "authorize", "ansible", "placeSecrets"} {
		if !modes[action] {
			t.Error("missing " + action)
		}
	}
	scope := &api.TargetSet{Kind: api.OpenShiftCluster, Names: []string{"ocp-east"}}
	single, err := Build(b, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range single.Steps {
		if s.Action == "publish" || s.Action == "adopt" || s.Binding != nil {
			t.Fatal(s.ID)
		}
	}
	expanded, err := Build(b, scope, true)
	if err != nil || !slices.ContainsFunc(expanded.Steps, func(s Step) bool { return s.Action == "publish" }) {
		t.Fatalf("missing publication: %v", err)
	}
}

// Proves: NETWORKS-36
func TestNetworkOwnership(t *testing.T) {
	b := example(t, "cloud-platform")
	var network *api.NetworkSpec
	var name string
	for _, o := range b.Objects {
		if n, ok := o.Spec.(*api.NetworkSpec); ok && n.Libvirt == nil {
			network = n
			name = o.Metadata.Name
			break
		}
	}
	if network == nil {
		t.Fatal("missing external network")
	}
	step := func() Step {
		p, err := Build(b, &api.TargetSet{Kind: api.Network, Names: []string{name}}, false)
		if err != nil || len(p.Steps) != 1 {
			t.Fatalf("network plan %v: %v", p, err)
		}
		return p.Steps[0]
	}
	a := step()
	if a.Action != "declare" || a.Ownership != "external" || a.Immutable == "" {
		t.Fatal(a)
	}
	vlan := 3011
	network.VLAN = &vlan
	if b := step(); b.Request == a.Request || b.Immutable != a.Immutable {
		t.Fatal("external VLAN change")
	}
	network.Libvirt = &api.LibvirtNetwork{Bridge: "br0", ProviderRef: "local"}
	managed := step()
	if managed.Action != "provision" || managed.Ownership != "managed" || managed.Immutable == a.Immutable {
		t.Fatal(managed)
	}
	network.SiteRefs = []string{"other"}
	if step().Immutable != managed.Immutable {
		t.Fatal("site reachability must stay live")
	}
	vlan++
	if step().Immutable == managed.Immutable {
		t.Fatal("retagging a managed bridge")
	}
	vlan--
	network.Libvirt.HostAddressing = "static"
	if step().Immutable != managed.Immutable {
		t.Fatal("an absent host addressing and static are one identity")
	}
	network.Libvirt.HostAddressing = "none"
	if step().Immutable == managed.Immutable {
		t.Fatal("dropping the host address of a managed bridge")
	}
}

func TestRegistrationIsAPrerequisiteOfInstall(t *testing.T) {
	b := example(t, "cloud-platform")
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var entitlement *api.EntitlementSpec
	for _, o := range b.Objects {
		if e, ok := o.Spec.(*api.EntitlementSpec); ok {
			entitlement = e
			break
		}
	}
	if entitlement == nil {
		t.Fatal("no registration")
	}
	found := false
	for _, s := range p.Steps {
		if strings.HasPrefix(s.ID, "Entitlement/") {
			t.Fatal("standalone registration step")
		}
		if strings.HasPrefix(s.ID, "Machine/") && slices.Contains(s.Needs, "Secret/"+entitlement.RHSM.ActivationKeyRef) {
			if !slices.Contains(s.Needs, "Secret/"+entitlement.RHSM.OrganizationRef) {
				t.Fatal(s)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing registration credentials")
	}
}

func TestInventoryPins(t *testing.T) {
	b := example(t, "cloud-platform")
	index := map[string]api.Object{}
	for _, o := range b.Objects {
		index[o.Identity()] = o
	}
	steps := func() map[string]Step {
		p, err := Build(b, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Step{}
		for _, s := range p.Steps {
			out[s.ID] = s
		}
		return out
	}
	first := steps()
	host := index["BareMetalHost/ocp-east-01"].Spec.(*api.BareMetalHostSpec)
	host.SerialNumber = "another-system"
	index["EgressProfile/platform"].Spec.(*api.EgressProfileSpec).NoProxy = []string{"new.example.test"}
	ceph := index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec)
	ceph.Access.AllowedSources = append(ceph.Access.AllowedSources, "192.0.2.0/24")
	second := steps()
	cluster := "OpenShiftCluster/ocp-east"
	if first[cluster].Initial == "" || first[cluster].Initial == second[cluster].Initial || first[cluster].Immutable != second[cluster].Immutable || first[cluster].Request != second[cluster].Request {
		t.Fatal("install-only egress change classified incorrectly")
	}
	id := "Machine/ocp-east-01"
	if first[id].Immutable == "" || first[id].Immutable == second[id].Immutable {
		t.Errorf("%s lost initial identity", id)
	}
	spec := index[cluster].Spec.(*api.OpenShiftClusterSpec)
	slices.Reverse(spec.Nodes)
	reversed := steps()[cluster]
	if reversed.Request != second[cluster].Request || reversed.Initial != second[cluster].Initial {
		t.Fatal("reordering nodes changed the plan")
	}
	spec.Nodes[0].Labels = map[string]string{"custom": "changed"}
	settings := steps()[cluster]
	if settings.Initial == reversed.Initial || settings.Request != reversed.Request {
		t.Fatal("initial node labels changed the live request")
	}
	spec.Nodes[0].FQDN = "different.example.test"
	if steps()[cluster].Immutable == settings.Immutable {
		t.Fatal("changed node retained cluster identity")
	}
	if first["Machine/ocp-east-02"].Request != second["Machine/ocp-east-02"].Request {
		t.Fatal("unrelated host changed")
	}
	for _, id := range []string{"CephCluster/ceph-stretch", "Machine/controller"} {
		if first[id].Immutable != second[id].Immutable || first[id].Request == second[id].Request {
			t.Errorf("%s lost live change", id)
		}
	}
}

func TestDeclaredIdentityFacts(t *testing.T) {
	g := graph{index: map[string]api.Object{
		"LDAPServer/directory": {Metadata: api.Metadata{Name: "directory"}, Spec: &api.LDAPServerSpec{URLs: []string{"ldaps://ldap.example.test"}, TrustBundleRef: "private", ActiveDirectory: &api.ActiveDirectory{Realm: "EXAMPLE.TEST"}}},
		"OIDCProvider/login":   {Metadata: api.Metadata{Name: "login"}, Spec: &api.OIDCProviderSpec{IssuerURL: "https://id.example.test", TrustBundleRef: "private"}},
	}}
	run := api.Run{Binding: api.AddonBindingSpec{Inputs: &api.BindingInputs{Objects: map[string]string{"ldap": "directory", "oidc": "login", "other": "directory"}}},
		Package: &api.AddonSpec{Inputs: &api.AddonInputs{Objects: []api.ObjectInput{
			{InputDefinition: api.InputDefinition{Name: "ldap"}, Kind: api.LDAPServer},
			{InputDefinition: api.InputDefinition{Name: "oidc"}, Kind: api.OIDCProvider},
		}}}}
	inputs := g.stepInputs(api.Step{Ansible: &api.AnsibleStep{Objects: []string{"ldap", "oidc"}}}, run)
	ldap, oidc := inputs["ldap"].(map[string]any), inputs["oidc"].(map[string]any)
	if len(inputs) != 2 || len(ldap) != 3 || ldap["realm"] != "EXAMPLE.TEST" || ldap["name"] != "directory" || ldap["urls"] == nil || len(oidc) != 2 || oidc["name"] != "login" || oidc["issuerURL"] != "https://id.example.test" {
		t.Fatal(inputs)
	}
}

func TestMachineIdentityBoundaries(t *testing.T) {
	b := example(t, "cloud-platform")
	g := graph{index: map[string]api.Object{}}
	for _, o := range b.Objects {
		g.index[o.Identity()] = o
	}
	m := g.index["Machine/ceph-dc1-01"]
	spec := m.Spec.(*api.MachineSpec)
	key := func() string {
		t.Helper()
		value, err := g.immutable(m)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	accepted := key()
	spec.Hardware.RootDisk.OnRemoval = "retain"
	spec.Hardware.DataDisks[0].OnRemoval = "retain"
	slices.Reverse(spec.Hardware.DataDisks)
	slices.Reverse(spec.Network.Addresses)
	if key() != accepted {
		t.Fatal("reordering or removal policy changed identity")
	}
	spec.Hardware.DataDisks[0].SerialNumber = "replacement"
	if key() == accepted {
		t.Fatal("replaced disk kept accepted identity")
	}
	g.index["Machine/guest"] = api.Object{Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: "virtual", ProfileRef: "small"}, OS: api.MachineOS{Uninstalled: &struct{}{}}}}
	m = g.index["Machine/guest"]
	accepted = key()
	m.Spec.(*api.MachineSpec).Hardware.ProfileRef = "large"
	if key() == accepted {
		t.Fatal("changed VM profile kept accepted identity")
	}
}

func TestManagedNetworkOrder(t *testing.T) {
	b := example(t, "libvirt-lab")
	p, err := Build(b, &api.TargetSet{Kind: api.Machine, Names: []string{"guest"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 6 || p.Steps[0].ID != "Machine/controller" || p.Steps[1].ID != "MachineProvider/virtualization" || p.Steps[5].ID != "Machine/guest" {
		t.Fatal(p.Steps)
	}
	for _, net := range p.Steps[2:5] {
		if net.Ownership != "managed" || !slices.Contains(net.Needs, p.Steps[1].ID) || !slices.Contains(p.Steps[5].Needs, net.ID) {
			t.Fatal(net)
		}
	}
}

func TestManagedGitBootstrap(t *testing.T) {
	t.Run("gitlab", func(t *testing.T) { checkGitBootstrap(t, example(t, "cloud-platform"), "gitlab-owner-token") })
	t.Run("gitea", func(t *testing.T) {
		src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
		if err != nil {
			t.Fatal(err)
		}
		files := slices.DeleteFunc(src.Files, func(f desiredstate.SourceFile) bool {
			return strings.HasPrefix(f.Path(), "clusters/ceph-stretch/gitlab-buckets/") || slices.Contains([]string{"addon-bindings/git-server.yaml", "addon-bindings/gitlab-services.yaml", "git/servers/platform-git.yaml", "secrets/git.yaml"}, f.Path())
		})
		replacement, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/git-servers/gitea")
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, replacement.Files...)
		catalog, err := addons.Catalog()
		if err != nil {
			t.Fatal(err)
		}
		b, err := blueprint.Resolve(t.Context(), files, catalog)
		if err != nil {
			t.Fatalf("%#v", err)
		}
		checkGitBootstrap(t, b, "gitea-management")
		for i, p := range catalog {
			if p.Ref.Name == "gitea" {
				catalog[i].Digest = strings.Repeat("0", 64)
			}
		}
		var f *diagnostics.Failure
		if _, err = blueprint.Resolve(t.Context(), files, catalog); !errors.As(err, &f) || len(f.Diagnostics) != 1 || f.Diagnostics[0].Code != "git.invalid" || f.Diagnostics[0].Field != "spec.managed.addonBindingRef" {
			t.Fatal("untrusted package", err)
		}
	})
}

func checkGitBootstrap(t *testing.T, b *blueprint.Admission, token string) {
	t.Helper()
	scope := func(k api.Kind, name string) *Plan {
		t.Helper()
		p, err := Build(b, &api.TargetSet{Kind: k, Names: []string{name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	install := scope(api.AddonBinding, "git-server")
	if token == "gitlab-owner-token" {
		for _, id := range []string{"CephObjectUser/gitlab", "CephObjectBucket/cloud-gitlab-backups", "CephObjectBucket/cloud-gitlab-restore", "Secret/gitlab-redis-tls"} {
			if !slices.ContainsFunc(install.Steps, func(s Step) bool { return s.Object == id }) {
				t.Errorf("missing bootstrap prerequisite %s", id)
			}
		}
	}
	last := install.Steps[len(install.Steps)-1]
	if last.FlowStep != "instance" || last.Action != "bootstrap" {
		t.Errorf("bootstrap ends at %s", last.ID)
	}
	for _, s := range install.Steps {
		if s.ID == "Secret/"+token || s.Action == "publish" || s.Action == "adopt" || s.Action == "configure" && s.Object == "GitServer/platform-git" {
			t.Fatalf("premature Git dependency %s", s.ID)
		}
	}
	server := scope(api.GitServer, "platform-git")
	step := server.Steps[len(server.Steps)-1]
	if step.ID != "GitServer/platform-git" || step.Action != "configure" || !slices.Contains(step.Needs, "Secret/"+token) || !slices.Contains(step.Needs, last.ID) {
		t.Fatalf("missing Git prerequisite %v", step.Needs)
	}
	full, err := Build(b, nil, false)
	if err != nil || !slices.ContainsFunc(full.Steps, func(s Step) bool { return s.ID == last.ID+"/adopt" }) {
		t.Fatal("full plan lost transfer", err)
	}
}

func TestToolVersionIsNotDesiredState(t *testing.T) {
	b := example(t, "cloud-platform")
	before, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range b.Objects {
		if env, ok := o.Spec.(*api.EnvironmentSpec); ok {
			env.BuildTools = &api.BuildTools{Helm: "3.17.1", Kustomize: "5.6.0"}
		}
	}
	after, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range before.Steps {
		if next := after.Steps[i]; next.ID != s.ID || s.Request != next.Request || s.Initial != next.Initial || s.Immutable != next.Immutable {
			t.Fatal("tool-only change invalidated", s.ID)
		}
	}
}

// Proves: GIT-6
func TestOwnerOrdering(t *testing.T) {
	b := example(t, "cloud-platform")
	for _, run := range b.Runs {
		if run.Binding.Addon.Name == "gitlab" {
			run.Binding.Inputs.Values["management"] = map[string]any{"enrollment": "automatic", "account": map[string]any{"username": "gitops-manager", "email": "example@example.test", "displayName": "GitOps Manager"}, "token": map[string]any{"lifetimeDays": 90}}
		}
	}
	for _, service := range []bool{false, true} {
		var scope *api.TargetSet
		if service {
			scope = &api.TargetSet{Kind: api.AddonBinding, Names: []string{"git-server"}}
		}
		p, err := Build(b, scope, false)
		if err != nil {
			t.Fatal(err)
		}
		instance := ""
		issued, server := false, false
		for _, s := range p.Steps {
			if s.Object == "AddonBinding/git-server" && s.FlowStep == "instance" && s.Action == "bootstrap" {
				instance = s.ID
			}
			if s.Object == "Secret/gitlab-owner-token" {
				if instance == "" || s.Action != "enroll" || !slices.Contains(s.Needs, instance) {
					t.Fatal("unverified enrollment order")
				}
				issued = true
			}
			if s.Object == "GitServer/platform-git" {
				if !issued {
					t.Fatal("server before enrollment")
				}
				server = true
			}
		}
		if instance == "" || server == service || issued == service {
			t.Fatal("scope crossed enrollment boundary")
		}
	}
}

// Proves: SECRETS-6, SECRETS-28
func TestOptionalSecretEdges(t *testing.T) {
	b := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "patch", TargetKind: api.Machine, TargetName: "node"}}
	run := api.Run{Package: &api.AddonSpec{Inputs: &api.AddonInputs{Secrets: []api.SecretInput{{InputDefinition: api.InputDefinition{Name: "login"}, Type: "token", OnMissing: "prompt"}}}},
		Binding: api.AddonBindingSpec{Inputs: &api.BindingInputs{Secrets: map[string]string{"login": "user"}}}}
	g := graph{index: map[string]api.Object{"Secret/user": {Kind: api.Secret, Metadata: api.Metadata{Name: "user"}}}, b: &blueprint.Admission{Dependencies: &api.Dependencies{Runs: map[string]api.Run{b.ID(): run}}}}
	p := &Plan{Steps: []Step{{ID: "Secret/user", Action: "verify"}, {Binding: b, Needs: []string{"Secret/user"}}}}
	for _, policy := range []string{"prompt", "skip", "fail", ""} {
		p.Steps[0].OptionalSecret = false
		run.Package.Inputs.Secrets[0].OnMissing = policy
		g.markOptionalSecrets(p)
		if p.Steps[0].OptionalSecret != (policy == "prompt" || policy == "skip") {
			t.Fatal(policy)
		}
	}
	run.Package.Inputs.Secrets[0].OnMissing = "prompt"
	p.Steps = append(p.Steps, Step{Needs: []string{"Secret/user"}})
	g.markOptionalSecrets(p)
	if p.Steps[0].OptionalSecret {
		t.Fatal("relaxed a required dependency")
	}
}

// Proves: SECRETS-6, PACKAGES-19, OS-61.
func TestAuthorizationInSelectedPlan(t *testing.T) {
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	src.Files = append(src.Files, desiredstate.NewSourceFile("login.yaml", []byte(`apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: view-login

spec:
  type: usernamePassword
`)), desiredstate.NewSourceFile("patch.yaml", []byte(`apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: patch

spec:
  addon:
    name: rhel-update
    version: 0.4.0

  targets:
    kind: Machine
    names:
      - ceph-dc3-arbiter

  inputs:
    values:
      release: "9.8"
      allowEarlierMinor: true
      contentBaseURL: https://content.example.test
      contentView: minor
      lifecycleEnvironment: lab

    secrets:
      satellite: view-login
`)))
	b, err := blueprint.Resolve(t.Context(), src.Files, packages)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []api.Kind{api.AddonBinding, api.Secret} {
		name := "patch"
		if kind == api.Secret {
			name = "view-login"
		}
		p, err := Build(b, &api.TargetSet{Kind: kind, Names: []string{name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(p.Steps, func(s Step) bool {
			return s.ID == "Secret/view-login" && s.OptionalSecret == (kind == api.AddonBinding)
		}) {
			t.Fatalf("wrong login policy in %s plan", kind)
		}
	}
}
