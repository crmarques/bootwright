package workspace

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

// Families are an admission ceiling. The actual step must also render
// successfully with its declared inputs and destination capabilities.
var rendererPolicy = map[string]struct {
	families []string
	probe    []string
}{
	"helm":      {[]string{"3.17", "3.18", "3.19", "3.20", "4.0", "4.1", "4.2", "4.3"}, []string{"version", "--short"}},
	"kustomize": {[]string{"5.6", "5.7", "5.8"}, []string{"version"}},
}

func preferredRenderer(tool string) string { return clientTools[tool].defaultVersion }

func RendererOverride(env *api.EnvironmentSpec, tool string) string {
	if env == nil || env.BuildTools == nil {
		return ""
	}
	switch tool {
	case "helm":
		return env.BuildTools.Helm
	case "kustomize":
		return env.BuildTools.Kustomize
	}
	return ""
}

// CatalogPin distinguishes absence (eligible for a policy alternative)
// from damaged catalog metadata (never eligible).
func (s Store) CatalogPin(artifact, version string) (engine.ToolPin, error) {
	name := artifact + "-" + version
	if !artifactName.MatchString(name) {
		return engine.ToolPin{}, badArtifact
	}
	if _, err := os.Lstat(filepath.Join(s.artifactDir(), name)); os.IsNotExist(err) {
		return engine.ToolPin{}, os.ErrNotExist
	}
	a, err := s.artifact(name, false)
	if err != nil {
		return engine.ToolPin{}, badArtifact
	}
	return a.toolPin(artifact, version)
}

func (a Artifact) toolPin(artifact, version string) (engine.ToolPin, error) {
	target := artifact
	if artifact == "openshift-clients" {
		target = "oc"
	}
	m, ok := a.Members[target]
	if !ok {
		return engine.ToolPin{}, badArtifact
	}
	sibling := a.Members["kubectl"]
	pin := engine.ToolPin{
		Version: version, Source: "catalog", Artifact: a.Name, ArtifactSHA256: a.Digest,
		Format: a.Format, Member: m.Member, SHA256: m.Digest,
		KubectlMember: sibling.Member, KubectlSHA256: sibling.Digest,
	}
	if a.Provenance != nil {
		pin.ApprovedSHA256 = a.Provenance.ApprovedDigest(a.Digest)
	}
	return pin, nil
}

var reportedVersion = regexp.MustCompile(`^v?((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))(?:\+[a-zA-Z0-9.-]+)?$`)

func probeVersion(ctx context.Context, file string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "tool-version-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/nonexistent", "KUBECONFIG=/dev/null", "HELM_NO_PLUGINS=1"}
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil || nativeexec.Marked(ctx, cmd).Start() != nil {
		return "", badArtifact
	}
	data, err := io.ReadAll(io.LimitReader(out, 4097))
	out.Close()
	if cmd.Wait() != nil || err != nil || len(data) > 4096 {
		return "", badArtifact
	}
	match := reportedVersion.FindStringSubmatch(strings.TrimSpace(string(data)))
	if match == nil {
		return "", badArtifact
	}
	return match[1], nil
}

func fileDigest(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Compare canonical decimal components without integer overflow. A matching
// prefix sorts before a more specific name, e.g. 4.3 < 4.3.9 < 4.3.10.
func compareToolVersions(a, b string) int {
	return slices.CompareFunc(strings.Split(a, "."), strings.Split(b, "."), func(x, y string) int {
		if n := cmp.Compare(len(x), len(y)); n != 0 {
			return n
		}
		return strings.Compare(x, y)
	})
}

func matchesToolVersion(version, selector string) bool {
	return version == selector || strings.HasPrefix(version, selector+".")
}

func acceptedToolVersion(version string, families []string) bool {
	return api.ValidBuildToolSelector(version) && slices.ContainsFunc(families, func(family string) bool {
		return matchesToolVersion(version, family) || matchesToolVersion(family, version)
	})
}

// RendererDownload selects an approved exact version only after normal
// catalog and system resolution has reported a missing renderer.
func RendererDownload(tool, selector string, approvals map[string]string) string {
	policy, ok := rendererPolicy[tool]
	if !ok || selector == "" {
		return ""
	}
	best := ""
	for name := range approvals {
		version, found := strings.CutPrefix(name, tool+"-")
		if !found || strings.Count(version, ".") != 2 || !matchesToolVersion(version, selector) || !acceptedToolVersion(version, policy.families) {
			continue
		}
		if best == "" || compareToolVersions(version, best) > 0 {
			best = version
		}
	}
	return best
}

// Select by name before opening any content. Never run candidate binaries to
// rank them, and never skip a broken winner in favor of an older release.
func (s Store) selectCatalogVersion(tool, selector string, families []string) (string, error) {
	if strings.Count(selector, ".") == 2 {
		return selector, nil
	}
	entries, err := os.ReadDir(s.artifactDir())
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	var best string
	for _, entry := range entries {
		version, ok := strings.CutPrefix(entry.Name(), tool+"-")
		if !ok || !matchesToolVersion(version, selector) || !acceptedToolVersion(version, families) {
			continue
		}
		if best == "" || compareToolVersions(version, best) > 0 {
			best = version
		}
	}
	return best, nil
}

// RendererError carries safe guidance for both readiness checks and execution.
// Never forward a subprocess error, its output or controller scratch paths.
type RendererError struct {
	MissingVersion, Tool string
	Problem, Remedy      string
}

func (e *RendererError) Error() string { return "trust.content-unavailable: " + e.Problem }

func (s Store) Renderer(ctx context.Context, tool, override string, prior engine.ToolPin, revoked []string) (string, engine.ToolPin, error) {
	policy, known := rendererPolicy[tool]
	fail := func(problem, remedy string) (string, engine.ToolPin, error) {
		return "", engine.ToolPin{}, &RendererError{Tool: tool, Problem: problem, Remedy: remedy}
	}
	if !known {
		return fail("Unknown renderer.", "Review the selected add-on and its renderer.")
	}
	families := strings.Join(policy.families, ", ")
	const restore = "Restore the approved pinned tool or review an operation replan."
	const review = "Review the approved tool and revocations before replanning."
	const verify = "Run bootwright catalog verify and check the approved download and cached executable."
	selector := override
	if selector == "" {
		selector, _, _ = strings.Cut(preferredRenderer(tool), ".")
	}
	var version string
	var err error
	if prior.Version != "" {
		if !acceptedToolVersion(prior.Version, policy.families) || strings.Count(prior.Version, ".") != 2 {
			return fail("Unsupported pinned "+tool+" version.", restore)
		}
		switch prior.Source {
		case "system":
			version = prior.Version
		case "catalog":
			var ok bool
			version, ok = strings.CutPrefix(prior.Artifact, tool+"-")
			if !ok || !acceptedToolVersion(version, policy.families) || !matchesToolVersion(prior.Version, version) {
				return fail("Invalid "+tool+" artifact pin.", restore)
			}
		default:
			return fail("Invalid "+tool+" source pin.", restore)
		}
	} else {
		if !acceptedToolVersion(selector, policy.families) {
			return fail("Unsupported "+tool+" selection. Accepted families are "+families+".", "Review Environment.spec.buildTools."+tool+".")
		}
		version, err = s.selectCatalogVersion(tool, selector, policy.families)
		if err != nil {
			return fail("Cannot inspect catalog for "+tool+".", verify)
		}
	}
	selected := version != ""
	if !selected {
		version = preferredRenderer(tool)
		if override != "" && !matchesToolVersion(version, selector) {
			version = selector
		}
	}
	artifact := tool + "-" + version
	remedy := "bootwright catalog artifact add --name " + artifact + " --from-file <file> --sha256 <approved-hex>"
	if prior.Version != "" {
		remedy = restore
	}
	var pin engine.ToolPin
	var file string
	if prior.Source != "system" {
		pin, err = s.CatalogPin(tool, version)
		switch {
		case err == nil:
			if slices.Contains(revoked, pin.ArtifactSHA256) {
				return fail(artifact+" download digest is revoked.", review)
			}
			if prior.Version != "" && pin.ArtifactSHA256 != prior.ArtifactSHA256 {
				return fail(artifact+" download differs from the operation pin.", restore)
			}
			file, err = s.Client(tool, pin)
			if err != nil {
				return fail(artifact+" download or cached executable failed verification.", verify)
			}
			remedy = verify
		case !os.IsNotExist(err):
			return fail(artifact+" catalog metadata is invalid or unreadable.", verify)
		case selected || override != "":
			return "", engine.ToolPin{}, &RendererError{Tool: tool, Problem: "Required catalog artifact " + artifact + " is missing.", Remedy: remedy, MissingVersion: version}
		}
	}
	source := artifact
	if file == "" {
		if override != "" {
			return fail("The pinned system "+tool+" conflicts with the catalog selector.", restore)
		}
		source = "/usr/bin/" + tool
		file, err = nativeexec.Qualify(source)
		if err != nil {
			var missing string
			reason := source + " must be an executable owned by root in protected directories."
			if _, statErr := os.Lstat(source); os.IsNotExist(statErr) {
				reason = source + " is missing."
				if prior.Version == "" {
					missing = version
				}
			}
			if prior.Source == "" {
				reason = "Catalog artifact " + artifact + " is missing. " + reason + " Accepted system versions are " + families + "."
			}
			return "", engine.ToolPin{}, &RendererError{Tool: tool, Problem: reason, Remedy: remedy, MissingVersion: missing}
		}
		pin.Source = "system"
	}
	actualDigest, err := fileDigest(file)
	if err != nil {
		return fail("Cannot read the "+source+" executable digest.", remedy)
	}
	if pin.SHA256 != "" && pin.SHA256 != actualDigest {
		return fail(source+" executable differs from the catalog.", verify)
	}
	pin.SHA256 = actualDigest
	if slices.Contains(revoked, pin.SHA256) {
		return fail(source+" executable digest is revoked.", review)
	}
	if prior.Version != "" && prior.SHA256 != pin.SHA256 {
		return fail(source+" executable differs from the operation pin.", restore)
	}
	actual, err := probeVersion(ctx, file, policy.probe)
	if err != nil {
		return fail(source+" did not report a usable version. Accepted families are "+families+".", remedy)
	}
	if pin.Version != "" && !matchesToolVersion(actual, pin.Version) {
		return fail(artifact+" reports version "+actual+" instead of "+pin.Version+".", verify)
	}
	pin.Version = actual
	if !slices.Contains(policy.families, actual[:strings.LastIndexByte(actual, '.')]) {
		return fail(source+" reports unsupported version "+actual+". Accepted families are "+families+".", remedy)
	}
	if prior.Version != "" && prior != pin {
		return fail(source+" does not match the operation pin.", restore)
	}
	if override != "" && !matchesToolVersion(actual, override) {
		return fail(source+" does not match the renderer selector.", review)
	}
	return file, pin, nil
}
