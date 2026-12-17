package providers

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/toolpolicy"
)

const (
	openshiftInstaller = "openshift-install"
	openshiftClients   = "openshift-clients"
	ocMirror           = "oc-mirror"
	runningClients     = "running"
)

const releaseRepository = api.ReleaseRepository

var patchVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.[0-9]+$`)

func sameMinor(left, right string) bool {
	a, b := patchVersion.FindStringSubmatch(left), patchVersion.FindStringSubmatch(right)
	return a != nil && b != nil && a[1] == b[1]
}

// A running cluster's client may be an approved alternative of the same minor
// only while the exact release client is absent from the catalog.
func (p *runtime) runningClientChoice(policy toolpolicy.Policy, target string, prior engine.ToolPin) (string, string, toolpolicy.Client, error) {
	artifact := openshiftClients
	version := target
	var pair toolpolicy.Client
	if prior.Version != "" && prior.Version != target {
		pair = policy.RunningClients[target]
	} else if prior.Version == "" {
		if _, err := p.store.CatalogPin(artifact, target); os.IsNotExist(err) {
			pair = policy.RunningClients[target]
		}
	}
	if pair.Version != "" {
		if !sameMinor(target, pair.Version) || pair.SHA256 == "" {
			return "", "", toolpolicy.Client{}, unavailableTool
		}
		version = pair.Version
	}
	return artifact, version, pair, nil
}

func (p *runtime) openshiftToolKeys(keys map[string]bool, state *engine.State, object string, spec *api.OpenShiftClusterSpec) {
	name := p.index[object].Metadata.Name
	version := p.installationVersion(name, spec.Release.Version)
	keys[installerName(openshiftFIPS(spec))+"/"+version] = true
	keys[openshiftClients+"/"+version] = true
	if current := verifiedRelease(state.Records[object]); current != "" {
		keys[runningClients+"/"+current] = true
	}
	if target := p.releaseTarget(name); target.Version != "" {
		keys[openshiftClients+"/"+target.Version] = true
	}
	for _, hop := range p.op.Rebuilds[name].Steps {
		keys[openshiftClients+"/"+hop.To] = true
	}
	for release := range p.mirroredReleases(object, name, spec) {
		keys[ocMirror+"/"+release] = true
	}
}

func openshiftFIPS(spec *api.OpenShiftClusterSpec) bool {
	return spec.Security != nil && spec.Security.FIPS != nil && orDefault(spec.Security.FIPS.Enabled, false)
}

func (d installDocuments) fips() bool {
	return d.install["fips"] == true
}

func installerName(fips bool) string {
	if fips {
		return openshiftInstaller + "-fips"
	}
	return openshiftInstaller
}

var sourcePolicyUnsupported = errors.New("openshift.source-policy-unsupported")

var installerUnexplained = diagnostics.ErrContentUnavailable.Detail("the pinned installer did not describe installconfig.imageDigestSources")

// A field line of explain output names the field and its type in angle
// brackets. Read nothing else of the help text.
var explainField = regexp.MustCompile(`^\s+([A-Za-z][A-Za-z0-9]*) <([^<>\s]+)>`)

// The schema fields come from the pinned installer, never from its release
// version. The answer is cached by the artifact digest for this run only.
func (d clusterInstall) listsSourcePolicy(ctx context.Context, binary string, pin engine.ToolPin) (bool, error) {
	key := "explain/installconfig.imageDigestSources/" + pin.ArtifactSHA256
	if known, ok := d.tools.Load(key); ok {
		return known.(bool), nil
	}
	explain := d.explain
	if explain == nil {
		explain = runner.Offline
	}
	out, err := explain(ctx, binary, "explain", "installconfig.imageDigestSources")
	if err != nil {
		return false, installerUnexplained
	}
	listed, err := explainedSourcePolicy(out)
	if err != nil {
		return false, err
	}
	d.tools.Store(key, listed)
	return listed, nil
}

func explainedSourcePolicy(out []byte) (bool, error) {
	fields := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		if m := explainField.FindStringSubmatch(line); m != nil {
			fields[m[1]] = m[2]
		}
	}
	if fields["source"] != "string" {
		return false, installerUnexplained
	}
	return fields["sourcePolicy"] == "string", nil
}

// openshiftArtifacts names the catalog artifacts of one release.
func openshiftArtifacts(version string, fips bool) (installer, clients string) {
	return installerName(fips) + "-" + version, openshiftClients + "-" + version
}
