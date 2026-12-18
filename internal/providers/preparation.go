package providers

import (
	"context"
	"errors"
	"io"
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
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Approval says what approves a planned download: a digest of tools.json,
// or a signer whose check runs at acquisition (CONTROLLER-39).
type Acquisition struct {
	Name            string `json:"name"`
	Action          string `json:"action"`
	Source          string `json:"source"`
	SHA256          string `json:"sha256,omitempty"`
	Approval        string `json:"approval"`
	Signer          string `json:"signer,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
	PullSecret      string `json:"pullSecretRef,omitempty"`
	TrustBundle     string `json:"trustBundleRef,omitempty"`
	EgressProfile   string `json:"egressProfileRef,omitempty"`
	family, version string
	proxy, noProxy  string
	origins         string
}

// Reached refuses the URL that a fetch of a signer-approved download, or of
// one of its layout files, ended on after redirects when the signer's
// origins do not list its host (CONTROLLER-47). A fetch calls it before it
// reads the body.
func (a Acquisition) Reached(u *url.URL) error {
	if a.Approval != toolpolicy.ApprovalSigner || u.Hostname() != "" && slices.Contains(strings.Split(a.origins, ","), u.Hostname()) {
		return nil
	}
	return diagnostics.ErrSignatureFailed.Detailf("%s, signer %s: the fetch was redirected to %s, which the signer's origins do not list", a.Name, a.Signer, u.Hostname())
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

func (p *runtime) acquisition(policy toolpolicy.Policy, tool, version, expected string) (Acquisition, bool) {
	name := tool + "-" + version
	a := Acquisition{Name: name, Action: "download", Approval: toolpolicy.ApprovalDigest, family: tool, version: version}
	if !patchVersion.MatchString(version) || !p.toolRoute(&a) {
		return a, false
	}
	if tool == installerName(true) {
		a.Action = "extract"
		a.Source = releaseRepository
		a.PullSecret = p.pullRef(version)
		if sha, explicit := policy.ReleaseImages[version]; explicit {
			a.Source += "@sha256:" + sha
			return a, a.PullSecret != "" && approvedHash(sha) && !policy.IsRevoked(sha)
		}
		signer, s, covered := policy.ReleaseSigner(version)
		if !covered {
			return a, false
		}
		a.Approval, a.Signer, a.Fingerprint, a.origins = toolpolicy.ApprovalSigner, signer, s.Fingerprint, strings.Join(s.Origins, ",")
		return a, a.PullSecret != ""
	}
	source, located := toolpolicy.VendorURL(tool, version)
	a.Source = source
	if !located {
		return a, false
	}
	approved, listed := policy.Downloads[name]
	switch {
	case listed:
		a.SHA256 = approved
		return a, (expected == "" || expected == approved) && !policy.IsRevoked(approved)
	case expected != "":
		a.SHA256 = expected
		return a, approvedHash(expected) && !policy.IsRevoked(expected)
	}
	signer, s, covered := policy.SignerFor(tool, toolpolicy.Host(source))
	if !covered || !toolpolicy.Signable(tool) {
		return a, false
	}
	a.Approval, a.Signer, a.Fingerprint, a.origins = toolpolicy.ApprovalSigner, signer, s.Fingerprint, strings.Join(s.Origins, ",")
	return a, true
}

// releaseApproval names what approves the release image digest of an
// extraction (CONTROLLER-40).
func (a Acquisition) releaseApproval() string {
	switch {
	case a.Action != "extract":
		return ""
	case a.Approval == toolpolicy.ApprovalSigner:
		return " from the release image that the release.txt signed by signer " + a.Signer + " names"
	}
	return " from the release image that releaseImages approves"
}

// unapprovedRemedy names what CONTROLLER-39 step 5 asks for: the artifact, its
// family, its origin and the three remedies.
func unapprovedRemedy(policy toolpolicy.Policy, tool, version string) string {
	name := tool + "-" + version
	source, _ := toolpolicy.VendorURL(tool, version)
	origin := toolpolicy.Host(source)
	switch {
	case tool == installerName(true):
		if approved, ok := policy.ReleaseImages[version]; ok && policy.IsRevoked(approved) {
			return "The approved release image of " + version + " is revoked. Approve another release image, or import " + name + " with bootwright catalog artifact add --name " + name + " --from-file <file>."
		}
		return "Approve the release image of " + version + " with bootwright controller trust release-image set, declare a signer that covers " + toolpolicy.ReleaseFamily + " with a signed or checksum list layout with bootwright controller trust signer add, or import " + name + " with bootwright catalog artifact add --name " + name + " --from-file <file>."
	case !toolpolicy.Signable(tool):
		return "Approve " + name + " for its provider with bootwright controller trust client set, or import it with bootwright catalog artifact add --name " + name + " --from-file <file> after verifying its SHA-256."
	}
	if approved, ok := policy.Downloads[name]; ok && policy.IsRevoked(approved) {
		return "The approved digest of " + name + " is revoked. Approve another release, or import a verified file with bootwright catalog artifact add --name " + name + " --from-file <file>."
	}
	return "Approve " + name + " (family " + tool + ", origin " + origin + ") with bootwright controller trust approve, declare its vendor's key with bootwright controller trust signer add, or import it with bootwright catalog artifact add --name " + name + " --from-file <file>."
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

// FetchTool downloads the source of an acquisition into w and returns the
// URL it finally read after redirects. It calls Acquisition.Reached before
// it reads the body.
type FetchTool func(context.Context, Acquisition, []byte, io.Writer) (string, error)

func (plan Preparation) Acquire(ctx context.Context, store workspace.Store, active workspace.Context, fetch FetchTool, track engine.StepTracker) error {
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
	return parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) (err error) {
		a := plan.Artifacts[i]
		if track != nil {
			var finish func(bool)
			ctx, finish = track(ctx, i, a.Name, false)
			defer func() { finish(err == nil) }()
		}
		policy, err := toolpolicy.Read()
		if err != nil {
			return err
		}
		if err = a.acquire(ctx, store, active, policy, fetch, runner.ExtractFIPS); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, diagnostics.ErrSignatureFailed) {
				return err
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

func (a Acquisition) acquire(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, fetch FetchTool, extract extractFIPS) error {
	if a.Approval == toolpolicy.ApprovalSigner {
		if a.Action == "extract" {
			return a.acquireRelease(ctx, store, active, policy, fetch, extract)
		}
		return a.acquireSigned(ctx, store, active, policy, fetch)
	}
	if a.Approval != toolpolicy.ApprovalDigest {
		return unavailableTool
	}
	release, digested := strings.CutPrefix(a.Source, releaseRepository+"@sha256:")
	provenance := toolpolicy.Provenance{Approval: toolpolicy.ApprovalDigest, SHA256: a.SHA256}
	source := func(w io.Writer) error {
		access, err := a.access(active)
		if err != nil {
			return err
		}
		if !approvedHash(a.SHA256) || policy.IsRevoked(a.SHA256) {
			return unavailableTool
		}
		_, err = fetch(ctx, a, access.CA, w)
		return err
	}
	switch {
	case a.Action == "extract" && digested:
		if policy.ReleaseImages[a.version] != release {
			return diagnostics.ErrContentUnavailable.Detail("the releaseImages entry of " + a.version + " changed since the review; review the preparation again")
		}
		provenance.SHA256 = release
		source = a.extraction(ctx, store, active, policy, release, extract)
	case a.Action != "download":
		return unavailableTool
	}
	_, err := store.AdmitArtifact(ctx, a.Name, a.Source, a.SHA256, workspace.Packaging{}, source, func(artifact workspace.Artifact) (*toolpolicy.Provenance, error) {
		if err := admissible(policy, artifact, provenance); err != nil {
			return nil, err
		}
		return &provenance, nil
	})
	return err
}

// extraction writes the FIPS installer that the verified oc of the version
// extracts from the release image pulled by release, its approved digest
// (CONTROLLER-40).
func (a Acquisition) extraction(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, release string, extract extractFIPS) func(io.Writer) error {
	return func(w io.Writer) error {
		access, err := a.access(active)
		if err != nil {
			return err
		}
		if !approvedHash(release) || policy.IsRevoked(release) {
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
		return extract(ctx, oc, releaseRepository+"@sha256:"+release, access, w)
	}
}

// A revoked digest refuses the bytes whatever approved them (CONTROLLER-39
// step 1).
func admissible(policy toolpolicy.Policy, artifact workspace.Artifact, approval toolpolicy.Provenance) error {
	if policy.IsRevoked(artifact.Digest) {
		return diagnostics.ErrContentUnavailable.Detail(artifact.Name + " has a revoked SHA-256")
	}
	if image := approval.ApprovedDigest(artifact.Digest); policy.IsRevoked(image) {
		return diagnostics.ErrContentUnavailable.Detail(artifact.Name + " comes from a revoked release image " + image)
	}
	for _, m := range artifact.Members {
		if policy.IsRevoked(m.Digest) {
			return diagnostics.ErrContentUnavailable.Detail(artifact.Name + " holds a revoked executable")
		}
	}
	return nil
}
