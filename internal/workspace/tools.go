package workspace

import (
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

// The build's default pair is used only after checking the host.
const DefaultVirtctlVersion = "1.10.0"

// Families are an admission ceiling. The actual step must also render
// successfully with its declared inputs and destination capabilities.
var rendererPolicy = map[string]struct {
	preferred string
	families  []string
	probe     []string
}{
	"helm":      {"4.2.2", []string{"3.17", "3.18", "3.19", "3.20", "4.0", "4.1", "4.2"}, []string{"version", "--short"}},
	"kustomize": {"5.8.1", []string{"5.6", "5.7", "5.8"}, []string{"version"}},
}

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
	return engine.ToolPin{Version: version, Source: "catalog", Artifact: name, ArtifactSHA256: a.Digest}, nil
}

var reportedVersion = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.(?:0|[1-9][0-9]*))(?:\+[a-zA-Z0-9.-]+)?$`)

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
	if err != nil || cmd.Start() != nil {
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

// RendererError carries safe guidance for both readiness checks and execution.
// Never forward a subprocess error, its output or controller scratch paths.
type RendererError struct {
	Problem, Remedy string
}

func (e *RendererError) Error() string { return "trust.content-unavailable: " + e.Problem }

func (s Store) Renderer(ctx context.Context, tool, override string, prior engine.ToolPin, revoked []string) (string, engine.ToolPin, error) {
	policy, known := rendererPolicy[tool]
	fail := func(problem, remedy string) (string, engine.ToolPin, error) {
		return "", engine.ToolPin{}, &RendererError{problem, remedy}
	}
	if !known {
		return fail("Unknown renderer.", "Review the selected add-on and its renderer.")
	}
	version := policy.preferred
	if override != "" {
		version = override
	}
	if prior.Version != "" {
		version = prior.Version
	}
	families := strings.Join(policy.families, ", ")
	const restore = "Restore the approved pinned tool or review an operation replan."
	const review = "Review the approved tool and revocations before replanning."
	const verify = "Run bootwright catalog verify and check the approved archive and cached executable."
	match := reportedVersion.FindStringSubmatch(version)
	if match == nil || match[1] != version || !slices.Contains(policy.families, version[:strings.LastIndexByte(version, '.')]) {
		remedy := "Review Environment.spec.buildTools." + tool + "."
		if prior.Version != "" {
			remedy = restore
		}
		return fail("Unsupported "+tool+" selection. Accepted families are "+families+".", remedy)
	}
	artifact := tool + "-" + version
	remedy := "bootwright catalog artifact add --name " + artifact + " --from-file <archive.tar.gz> --sha256 <approved-hex>"
	if prior.Version != "" {
		remedy = restore
	}
	var pin engine.ToolPin
	var file string
	var err error
	if prior.Source != "system" {
		pin, err = s.CatalogPin(tool, version)
		switch {
		case err == nil:
			if slices.Contains(revoked, pin.ArtifactSHA256) {
				return fail(artifact+" archive digest is revoked.", review)
			}
			if prior.Version != "" && pin.ArtifactSHA256 != prior.ArtifactSHA256 {
				return fail(artifact+" archive differs from the operation pin.", restore)
			}
			file, err = s.Client(tool, version, pin.ArtifactSHA256)
			if err != nil {
				return fail(artifact+" archive or cached executable failed verification.", verify)
			}
			remedy = verify
		case !os.IsNotExist(err):
			return fail(artifact+" catalog metadata is invalid or unreadable.", verify)
		case prior.Source != "" || override != "":
			return fail("Required catalog artifact "+artifact+" is missing.", remedy)
		}
	}
	source := artifact
	if file == "" {
		if override != "" {
			return fail("The pinned system "+tool+" conflicts with the exact catalog override.", restore)
		}
		source = "/usr/bin/" + tool
		file, err = nativeexec.Qualify(source)
		if err != nil {
			reason := source + " must be an executable owned by root in protected directories."
			if _, statErr := os.Lstat(source); os.IsNotExist(statErr) {
				reason = source + " is missing."
			}
			if prior.Source == "" {
				reason = "Catalog artifact " + artifact + " is missing. " + reason + " Accepted system versions are " + families + "."
			}
			return fail(reason, remedy)
		}
		pin.Source = "system"
	}
	pin.SHA256, err = fileDigest(file)
	if err != nil {
		return fail("Cannot read the "+source+" executable digest.", remedy)
	}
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
	if pin.Version != "" && pin.Version != actual {
		return fail(artifact+" reports version "+actual+" instead of "+pin.Version+".", verify)
	}
	pin.Version = actual
	if !slices.Contains(policy.families, actual[:strings.LastIndexByte(actual, '.')]) {
		return fail(source+" reports unsupported version "+actual+". Accepted families are "+families+".", remedy)
	}
	if prior.Version != "" && prior != pin {
		return fail(source+" does not match the operation pin.", restore)
	}
	if override != "" && actual != override {
		return fail(source+" does not match the exact renderer override.", review)
	}
	return file, pin, nil
}
