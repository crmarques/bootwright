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

func (s Store) Renderer(ctx context.Context, tool, override string, prior engine.ToolPin, revoked []string) (string, engine.ToolPin, error) {
	policy, known := rendererPolicy[tool]
	var pin engine.ToolPin
	fail := func() (string, engine.ToolPin, error) {
		return "", engine.ToolPin{}, fmt.Errorf("trust.content-unavailable: verify %s version, source and digest", tool)
	}
	if !known {
		return fail()
	}
	version := policy.preferred
	if override != "" {
		version = override
	}
	if prior.Version != "" {
		version = prior.Version
	}
	if prior.Source != "system" {
		match := reportedVersion.FindStringSubmatch(version)
		if match == nil || match[1] != version || !slices.Contains(policy.families, version[:strings.LastIndexByte(version, '.')]) {
			return fail()
		}
	}
	var file string
	var err error
	if prior.Source != "system" {
		pin, err = s.CatalogPin(tool, version)
		if err == nil {
			if slices.Contains(revoked, pin.ArtifactSHA256) || prior.Version != "" && pin.ArtifactSHA256 != prior.ArtifactSHA256 {
				return fail()
			}
			file, err = s.Client(tool, version, pin.ArtifactSHA256)
			if err != nil {
				return fail()
			}
		} else if !os.IsNotExist(err) || prior.Source != "" || override != "" {
			return fail()
		}
	}
	if file == "" {
		if override != "" {
			return fail()
		}
		file, err = nativeexec.Qualify("/usr/bin/" + tool)
		if err != nil {
			return fail()
		}
		pin.Source = "system"
	}
	pin.SHA256, err = fileDigest(file)
	if err != nil || slices.Contains(revoked, pin.SHA256) || prior.Version != "" && prior.SHA256 != pin.SHA256 {
		return fail()
	}
	actual, err := probeVersion(ctx, file, policy.probe)
	if err != nil || pin.Version != "" && pin.Version != actual {
		return fail()
	}
	pin.Version = actual
	if !slices.Contains(policy.families, actual[:strings.LastIndexByte(actual, '.')]) || prior.Version != "" && prior != pin || override != "" && actual != override {
		return fail()
	}
	return file, pin, nil
}
