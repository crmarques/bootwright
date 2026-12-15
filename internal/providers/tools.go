package providers

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type approvedClient struct {
	Version       string `json:"version"`
	SHA256        string `json:"sha256"`
	ServerVersion string `json:"serverVersion,omitempty"`
}

type toolPolicy struct {
	Downloads      map[string]string         `json:"downloads"`
	ReleaseImages  map[string]string         `json:"releaseImages"`
	Running        map[string]approvedClient `json:"runningClients"`
	Virtualization map[string]approvedClient `json:"virtualization"`
	Revoked        []string                  `json:"revoked"`
}

var unavailableTool = errors.New("trust.content-unavailable: verify controller tool policy and catalog pins")

func approvedHash(hash string) bool {
	b, err := hex.DecodeString(hash)
	return err == nil && len(b) == 32 && hash == strings.ToLower(hash)
}

func readToolPolicy() (toolPolicy, error) {
	var policy toolPolicy
	const file = "/etc/bootwright/tools.json"
	if _, err := os.Lstat(file); os.IsNotExist(err) {
		return policy, nil
	}
	if protectedDocument(file, &policy) != nil {
		return policy, unavailableTool
	}
	for name, hash := range policy.Downloads {
		tool, version := splitDownload(name)
		if tool == "" || !patchVersion.MatchString(version) || !approvedHash(hash) {
			return policy, unavailableTool
		}
	}
	for version, hash := range policy.ReleaseImages {
		if !patchVersion.MatchString(version) || !approvedHash(hash) {
			return policy, unavailableTool
		}
	}
	for _, hash := range policy.Revoked {
		if !approvedHash(hash) {
			return policy, unavailableTool
		}
	}
	return policy, nil
}

func (p *runtime) rendererOverride(format string) string {
	var override string
	for _, obj := range p.index {
		if env, ok := obj.Spec.(*api.EnvironmentSpec); ok {
			override = workspace.RendererOverride(env, format)
			break
		}
	}
	return override
}

func (p *runtime) renderer(ctx context.Context, format string) (string, error) {
	policy, err := readToolPolicy()
	if err != nil {
		return "", err
	}
	if file, ok := p.tools.Load(format); ok {
		pin := p.op.Tools[format]
		if slices.Contains(policy.Revoked, pin.SHA256) || slices.Contains(policy.Revoked, pin.ArtifactSHA256) {
			return "", unavailableTool
		}
		return file.(string), nil
	}
	override := p.rendererOverride(format)
	prior := p.op.Tools[format]
	if (p.sealed || p.op.ContinuedFrom != "") && prior.Version == "" {
		return "", unavailableTool
	}
	file, pin, err := p.store.Renderer(ctx, format, override, prior, policy.Revoked)
	if err != nil {
		return "", err
	}
	if !p.sealed {
		if p.op.Tools == nil {
			p.op.Tools = map[string]engine.ToolPin{}
		}
		p.op.Tools[format] = pin
	}
	p.tools.Store(format, file)
	return file, nil
}

var patchVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.[0-9]+$`)

func sameMinor(left, right string) bool {
	a, b := patchVersion.FindStringSubmatch(left), patchVersion.FindStringSubmatch(right)
	return a != nil && b != nil && a[1] == b[1]
}

func (p *runtime) clientChoice(policy toolPolicy, key string, prior engine.ToolPin) (string, string, approvedClient, error) {
	artifact, target, ok := strings.Cut(key, "/")
	if !ok {
		return "", "", approvedClient{}, unavailableTool
	}
	version := target
	var pair approvedClient
	switch artifact {
	case "running":
		artifact = "openshift-clients"
		if prior.Version != "" && prior.Version != target {
			pair = policy.Running[target]
		} else if prior.Version == "" {
			if _, err := p.store.CatalogPin(artifact, target); os.IsNotExist(err) {
				pair = policy.Running[target]
			}
		}
		if pair.Version != "" {
			if !sameMinor(target, pair.Version) || pair.SHA256 == "" {
				return "", "", approvedClient{}, unavailableTool
			}
			version = pair.Version
		}
	case "virtctl":
		pair, ok = policy.Virtualization[target]
		if !ok {
			pair = approvedClient{Version: workspace.DefaultVirtctlVersion, ServerVersion: "v" + workspace.DefaultVirtctlVersion, SHA256: "a46a344917e7131c5bdebcc186804b16127b9b6606525e39beacfbb9e326e737"}
		}
		if pair.ServerVersion == "" || pair.SHA256 == "" {
			return "", "", approvedClient{}, unavailableTool
		}
		version = pair.Version
	}
	return artifact, version, pair, nil
}

func (p *runtime) clientPin(policy toolPolicy, key string, prior engine.ToolPin) (engine.ToolPin, error) {
	artifact, version, pair, err := p.clientChoice(policy, key, prior)
	if err != nil {
		return engine.ToolPin{}, err
	}
	pin, err := p.store.CatalogPin(artifact, version)
	if err != nil {
		return engine.ToolPin{}, err
	}
	pin.ServerVersion = pair.ServerVersion
	if pair.SHA256 != "" && pin.ArtifactSHA256 != pair.SHA256 || prior.Version != "" && pin != prior {
		return engine.ToolPin{}, unavailableTool
	}
	if slices.Contains(policy.Revoked, pin.ArtifactSHA256) ||
		slices.Contains(policy.Revoked, pin.SHA256) ||
		slices.Contains(policy.Revoked, pin.KubectlSHA256) {
		return engine.ToolPin{}, unavailableTool
	}
	return pin, nil
}

func (p *runtime) requiredTools(state *engine.State) ([]string, []string) {
	keys, renderers := map[string]bool{}, map[string]bool{}
	for _, s := range p.op.Plan.Steps {
		if c := s.Candidate; c != nil && (c.Renderer == "helm" || c.Renderer == "kustomize") {
			renderers[c.Renderer] = true
		}
		switch spec := p.index[s.Object].Spec.(type) {
		case *api.OpenShiftClusterSpec:
			name := p.index[s.Object].Metadata.Name
			version := p.installationVersion(name, spec.Release.Version)
			installer := "openshift-install"
			if spec.Security != nil && spec.Security.FIPS != nil && orDefault(spec.Security.FIPS.Enabled, false) {
				installer += "-fips"
			}
			keys[installer+"/"+version] = true
			keys["openshift-clients/"+version] = true
			if current := verifiedRelease(state.Records[s.Object]); current != "" {
				keys["running/"+current] = true
			}
			if target := p.releaseTarget(name); target.Version != "" {
				keys["openshift-clients/"+target.Version] = true
			}
			for _, hop := range p.op.Rebuilds[name].Steps {
				keys["openshift-clients/"+hop.To] = true
			}
			for _, node := range spec.Nodes {
				m, ok := p.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
				if !ok || m.Hardware == nil {
					continue
				}
				provider := m.Hardware.ProviderRef
				if host, ok := p.index["MachineProvider/"+provider].Spec.(*api.MachineProviderSpec); ok && host.KubeVirt != nil {
					keys["virtctl/"+provider] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(keys)), slices.Sorted(maps.Keys(renderers))
}

// Freeze selections before the scheduler can write the operation concurrently.
// Missing vendor archives block their consumer, never unrelated plan inspection.
func (p *runtime) prepareTools(ctx context.Context, state *engine.State) error {
	if p.op.Tools == nil {
		p.op.Tools = map[string]engine.ToolPin{}
	}
	keys, renderers := p.requiredTools(state)
	for _, format := range renderers {
		if _, err := p.renderer(ctx, format); err != nil {
			return err
		}
	}
	policy, err := readToolPolicy()
	if err != nil {
		return err
	}
	if p.op.ContinuedFrom != "" {
		for key, pin := range p.op.Tools {
			if key == "helm" || key == "kustomize" {
				continue
			}
			if _, err := p.clientPin(policy, key, pin); err != nil {
				return unavailableTool
			}
		}
	} else {
		for _, key := range keys {
			pin, err := p.clientPin(policy, key, engine.ToolPin{})
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return fmt.Errorf("%w (%s)", unavailableTool, key)
			}
			p.op.Tools[key] = pin
		}
	}
	p.sealed = true
	return nil
}

func verifiedRelease(rec engine.Record) string {
	if rec.Outcome != "done" || rec.Identity == "" {
		return ""
	}
	var version string
	for _, r := range rec.Receipts {
		if r.Kind == "OpenShiftRelease" {
			if r.Basis != rec.Identity || version != "" {
				return ""
			}
			version = r.Name
		}
	}
	return version
}

func (p *runtime) tool(name, version string) (string, error) {
	key := name + "/" + version
	if name == "oc" || name == "kubectl" {
		key = "openshift-clients/" + version
	}
	return p.selectedClient(name, key)
}

func (p *runtime) selectedClient(name, key string) (string, error) {
	cache := name + "/" + key
	if p.store.Root == "" {
		return "", missingSource
	}
	policy, err := readToolPolicy()
	if err != nil {
		return "", err
	}
	pin := p.op.Tools[key]
	if p.sealed && pin.Version == "" {
		return "", unavailableTool
	}
	pin, err = p.clientPin(policy, key, pin)
	if err != nil {
		return "", unavailableTool
	}
	if file, ok := p.tools.Load(cache + "/" + pin.ArtifactSHA256); ok {
		return file.(string), nil
	}
	file, err := p.store.Client(name, pin)
	if err != nil {
		return "", unavailableTool
	}
	p.tools.Store(cache+"/"+pin.ArtifactSHA256, file)
	return file, nil
}

var virtVersion = regexp.MustCompile(`(?m)^(Client|Server) Version: [^\n]*GitVersion:\s*"([^"]+)"`)

func matchesHost(output []byte, pin engine.ToolPin) bool {
	pair := virtVersion.FindAllSubmatch(output, 3)
	return len(pair) == 2 && string(pair[0][1]) == "Client" && string(pair[1][1]) == "Server" &&
		strings.TrimPrefix(string(pair[0][2]), "v") == pin.Version && string(pair[1][2]) == pin.ServerVersion
}

func (p *runtime) virtClient(ctx context.Context, provider string, config []byte) (string, error) {
	key := "virtctl/" + provider
	path, err := p.selectedClient("virtctl", key)
	if err != nil {
		return "", err
	}
	output, err := runner.VirtualizationVersion(ctx, config, path)
	if err != nil || !matchesHost(output, p.op.Tools[key]) {
		return "", unavailableTool
	}
	return path, nil
}
