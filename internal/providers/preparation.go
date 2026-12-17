package providers

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The build approves specific vendor bytes, never a URL from a blueprint.
var vendorDigests = buildVendorDigests()

func buildVendorDigests() map[string]string {
	digests := maps.Clone(openshiftVendorDigests)
	for _, tool := range []string{"helm", "kustomize"} {
		version, sum := workspace.ClientDefault(tool)
		digests[tool+"-"+version] = sum
	}
	return digests
}

func splitDownload(name string) (string, string) {
	for _, tool := range []string{"helm", "kustomize", "openshift-clients", "openshift-install", ocMirror} {
		if v, ok := strings.CutPrefix(name, tool+"-"); ok {
			return tool, v
		}
	}
	return "", ""
}

func vendorURL(tool, v string) string {
	switch tool {
	case "helm":
		return "https://get.helm.sh/helm-v" + v + "-linux-amd64.tar.gz"
	case "kustomize":
		return "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv" + v + "/kustomize_v" + v + "_linux_amd64.tar.gz"
	case "virtctl":
		return "https://github.com/kubevirt/kubevirt/releases/download/v" + v + "/virtctl-v" + v + "-linux-amd64"
	case ocMirror:
		return ocMirrorURL(v)
	case "openshift-clients", "openshift-install":
		return "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/" + v + "/" + strings.TrimSuffix(tool, "s") + "-linux-" + v + ".tar.gz"
	}
	return ""
}

type Acquisition struct {
	Name                    string `json:"name"`
	Action                  string `json:"action"`
	Source                  string `json:"source"`
	SHA256                  string `json:"sha256,omitempty"`
	PullSecret              string `json:"pullSecretRef,omitempty"`
	TrustBundle             string `json:"trustBundleRef,omitempty"`
	EgressProfile           string `json:"egressProfileRef,omitempty"`
	version, proxy, noProxy string
}

type Preparation struct {
	preparable []string
	Context    string        `json:"context"`
	Packages   []string      `json:"packages,omitempty"`
	Artifacts  []Acquisition `json:"artifacts,omitempty"`
	Blocked    []string      `json:"blocked,omitempty"`
}

func (p Preparation) CanPrepare(item string) bool { return slices.Contains(p.preparable, item) }

func (p Preparation) Empty() bool { return len(p.Packages)+len(p.Artifacts)+len(p.Blocked) == 0 }

// Remaining describes the outstanding checks without exposing acquisition sources.
func (p Preparation) Remaining() []string {
	var items []string
	for _, name := range p.Packages {
		items = append(items, name+" requires "+strings.Join(hostToolPaths(name), " or "))
	}
	for _, artifact := range p.Artifacts {
		items = append(items, "missing catalog artifact "+artifact.Name)
	}
	return append(items, p.Blocked...)
}

// All consumers of a shared FIPS artifact must allow this direct source.
// Mirrored and private paths require an operator-supplied catalog entry.
func (p *runtime) pullRef(version string) string {
	var ref string
	for _, step := range p.op.Plan.Steps {
		o := p.index[step.Object]
		s, ok := o.Spec.(*api.OpenShiftClusterSpec)
		if !ok || s.Security == nil || s.Security.FIPS == nil || !orDefault(s.Security.FIPS.Enabled, false) || p.installationVersion(o.Metadata.Name, s.Release.Version) != version {
			continue
		}
		pull := s.Install.PullSecretRef
		if pull == "" {
			return ""
		}
		routes := p.b.ImageSources[step.Object]
		allowed := len(routes) == 0
		for _, route := range routes {
			if route.Origin != "quay.io" && route.Origin != "quay.io/openshift-release-dev" && route.Origin != releaseRepository {
				continue
			}
			if len(route.Attempts) != 1 {
				return ""
			}
			where := route.Attempts[0]
			if where.Repository != route.Origin || where.Verification != "verified" || where.TrustBundleRef != "" || where.CredentialsRef != "" && where.CredentialsRef != pull {
				return ""
			}
			allowed = true
		}
		if !allowed {
			return ""
		}
		if ref != "" && ref != pull {
			return ""
		}
		ref = pull
	}
	return ref
}

// Resolve shared downloads only when the selected clusters agree on a
// route. Redirects must also respect the profile's exclusions.
func (p *runtime) toolRoute(a *Acquisition) bool {
	chosen := false
	for _, step := range p.op.Plan.Steps {
		cluster, ok := p.index[step.Object].Spec.(*api.OpenShiftClusterSpec)
		if !ok {
			continue
		}
		ref := cluster.Install.EgressProfileRef
		if chosen && ref != a.EgressProfile {
			return false
		}
		chosen = true
		a.EgressProfile = ref
	}
	if a.EgressProfile == "" {
		return true
	}
	_, build, ca, err := p.proxy(a.EgressProfile)
	a.TrustBundle = ca
	if err != nil {
		return false
	}
	a.proxy = textField(build, "HTTPS_PROXY")
	a.noProxy = textField(build, "NO_PROXY")
	u, err := url.Parse(a.proxy)
	return err == nil && u.Scheme == "http" && u.User == nil && u.Hostname() != "" && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

func (a Acquisition) Proxy(req *http.Request) (*url.URL, error) {
	if a.proxy == "" || directDestination(req.URL.Hostname(), strings.Split(a.noProxy, ",")) {
		return nil, nil
	}
	return url.Parse(a.proxy)
}

func (p *runtime) acquisition(policy toolPolicy, tool, version, expected string) (Acquisition, bool) {
	name := tool + "-" + version
	a := Acquisition{Name: name, Action: "download", version: version}
	if !patchVersion.MatchString(version) || !p.toolRoute(&a) {
		return a, false
	}
	if tool == installerName(true) {
		sha := policy.ReleaseImages[version]
		if sha == "" && version == "4.22.22" {
			sha = release42222
		}
		a.Action = "extract"
		a.Source = releaseRepository + "@sha256:" + sha
		a.PullSecret = p.pullRef(version)
		return a, a.PullSecret != "" && approvedHash(sha) && !slices.Contains(policy.Revoked, sha)
	}
	a.Source = vendorURL(tool, version)
	a.SHA256 = policy.Downloads[name]
	if a.SHA256 == "" {
		a.SHA256 = vendorDigests[name]
	}
	if tool == "virtctl" || a.SHA256 == "" {
		a.SHA256 = expected
	}
	return a, a.Source != "" && approvedHash(a.SHA256) && (expected == "" || expected == a.SHA256) && !slices.Contains(policy.Revoked, a.SHA256)
}

func (plan *Preparation) add(a Acquisition) bool {
	for _, prior := range plan.Artifacts {
		if prior.Name == a.Name {
			return prior == a
		}
	}
	plan.Artifacts = append(plan.Artifacts, a)
	return true
}

type FetchTool func(context.Context, Acquisition, []byte, io.Writer) error

func (plan Preparation) Acquire(ctx context.Context, store workspace.Store, active workspace.Context, fetch FetchTool) error {
	if len(plan.Blocked) > 0 || active.Name != plan.Context {
		return unavailableTool
	}
	tasks := make([]parallel.Task, len(plan.Artifacts))
	for i, a := range plan.Artifacts {
		if a.Action == "extract" {
			for j, client := range plan.Artifacts {
				if _, clients := openshiftArtifacts(a.version, false); client.Name == clients {
					tasks[i].Needs = []int{j}
					break
				}
			}
		}
	}
	return parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		a := plan.Artifacts[i]
		policy, err := readToolPolicy()
		if err != nil {
			return err
		}
		if err = a.acquire(ctx, store, active, policy, fetch, runner.ExtractFIPS); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if a.Action == "extract" {
				return diagnostics.ErrContentUnavailable.Detailf("cannot extract %s: %w", a.Name, err)
			}
			return diagnostics.ErrContentUnavailable.Detailf("%s %s failed, verify the approved source or import it with bootwright catalog artifact add --name %s --from-file <file>: %w", a.Action, a.Name, a.Name, err)
		}
		return nil
	})
}

type extractFIPS func(context.Context, string, string, runner.ReleaseAccess, io.Writer) error

// Check all declared inputs after consent and before the first host change.
// Read them again at use so the review never holds credential material.
func (plan Preparation) CheckAccess(active workspace.Context) error {
	for _, a := range plan.Artifacts {
		if _, err := a.access(active); err != nil {
			return err
		}
	}
	return nil
}

func (a Acquisition) access(active workspace.Context) (runner.ReleaseAccess, error) {
	access := runner.ReleaseAccess{Proxy: a.proxy, NoProxy: a.noProxy}
	if a.TrustBundle == "" && a.PullSecret == "" {
		return access, nil
	}
	ring, err := active.Keyring()
	if err != nil {
		return access, err
	}
	if a.TrustBundle != "" {
		trust := ring.Current(a.TrustBundle)
		access.CA = trust.Parts["ca.crt"]
		if trust.Type != "caBundle" || len(access.CA) == 0 || trust.Expired(time.Now()) {
			return access, diagnostics.ErrContentUnavailable.Detailf("provide a valid proxy CA bundle %s", a.TrustBundle)
		}
	}
	if a.PullSecret != "" {
		secret := ring.Current(a.PullSecret)
		access.Pull = secret.Parts[".dockerconfigjson"]
		if secret.Type != "dockerConfigJson" || len(access.Pull) == 0 || secret.Expired(time.Now()) {
			return access, diagnostics.ErrContentUnavailable.Detailf("provide a valid pull secret %s before extraction", a.PullSecret)
		}
	}
	return access, nil
}

func (a Acquisition) acquire(ctx context.Context, store workspace.Store, active workspace.Context, policy toolPolicy, fetch FetchTool, extract extractFIPS) error {
	source := func(w io.Writer) error {
		access, err := a.access(active)
		if err != nil {
			return err
		}
		if a.Action == "download" {
			if !approvedHash(a.SHA256) || slices.Contains(policy.Revoked, a.SHA256) {
				return unavailableTool
			}
			return fetch(ctx, a, access.CA, w)
		}
		if a.Action != "extract" || slices.Contains(policy.Revoked, strings.TrimPrefix(a.Source, releaseRepository+"@sha256:")) {
			return unavailableTool
		}
		rt := runtime{store: store}
		pin, err := rt.clientPin(policy, "openshift-clients/"+a.version, engine.ToolPin{})
		if err != nil {
			return unavailableTool
		}
		oc, err := store.Client("oc", pin)
		if err != nil {
			return err
		}
		return extract(ctx, oc, a.Source, access, w)
	}
	_, err := store.AddArtifact(ctx, a.Name, a.Source, a.SHA256, source, func(artifact workspace.Artifact) (bool, error) {
		if slices.Contains(policy.Revoked, artifact.Digest) {
			return false, unavailableTool
		}
		for _, m := range artifact.Members {
			if slices.Contains(policy.Revoked, m.Digest) {
				return false, errors.New("revoked executable")
			}
		}
		return true, nil
	})
	return err
}
