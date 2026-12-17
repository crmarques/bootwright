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
)

const (
	openshiftInstaller = "openshift-install"
	openshiftClients   = "openshift-clients"
	ocMirror           = "oc-mirror"
	runningClients     = "running"
)

// Archive hashes are from the vendor release checksums. The release image
// digest is from the Red Hat stable-4.22 amd64 upgrade graph.
var openshiftVendorDigests = map[string]string{
	"openshift-clients-4.22.22": "dafaca983ff4a1de782fc0f281552789955a2020cdbddd8f505d16f0f7d879aa",
	"openshift-install-4.22.22": "4d7246474b54c041add1a88c99c41b26d5e0e016e0d7e395d74b61f0810445e0",
}

func ocMirrorURL(version string) string {
	return "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/" + version + "/oc-mirror.tar.gz"
}

const releaseRepository = api.ReleaseRepository
const release42222 = "03bc1715c33a8a6de571bb9845ac07f93eebcc03a5ff6182494fcbb6dfeb49a5"

var patchVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.[0-9]+$`)

func sameMinor(left, right string) bool {
	a, b := patchVersion.FindStringSubmatch(left), patchVersion.FindStringSubmatch(right)
	return a != nil && b != nil && a[1] == b[1]
}

// A running cluster's client may be an approved alternative of the same minor
// only while the exact release client is absent from the catalog.
func (p *runtime) runningClientChoice(policy toolPolicy, target string, prior engine.ToolPin) (string, string, approvedClient, error) {
	artifact := openshiftClients
	version := target
	var pair approvedClient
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
