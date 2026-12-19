// Package renderer runs approved native renderers and checks the resulting resources.
package renderer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

var invalidRender = errors.New("engine.invalid: unsupported renderer input or resource outside the grant")

type Profile struct {
	Release, Version, Helm, Kustomize string
	APIs                              []string
	Access                            api.ProjectAccess
}

func Destination(a api.ProjectAccess) string {
	if a.Admin != nil && *a.Admin {
		return "default"
	}
	if len(a.Namespaces) == 1 {
		return a.Namespaces[0]
	}
	return a.DefaultNamespace
}

// A renderer may consume files from the candidate only. Reject remote
// loaders and executable extensions before invoking either tool.
func localReferences(file string, data []byte) error {
	var doc map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF {
		return invalidRender
	}
	local := func(value any) bool {
		s, ok := value.(string)
		return ok && s != "" && !path.IsAbs(s) && !strings.ContainsAny(s, ":?@#\\\x00") && !strings.Contains(s, "//") && fs.ValidPath(path.Join(path.Dir(file), s))
	}
	if path.Base(file) == "Chart.yaml" {
		deps, ok := doc["dependencies"].([]any)
		if doc["dependencies"] != nil && !ok {
			return invalidRender
		}
		for _, dep := range deps {
			m, _ := dep.(map[string]any)
			repo, _ := m["repository"].(string)
			sub, ok := strings.CutPrefix(repo, "file://")
			if !ok || !local(sub) {
				return invalidRender
			}
		}
		return nil
	}
	for key, v := range doc {
		switch key {
		case "resources", "components", "bases", "crds", "configurations":
			list, ok := v.([]any)
			if !ok {
				return invalidRender
			}
			for _, s := range list {
				if !local(s) {
					return invalidRender
				}
			}
		case "patches", "replacements", "patchesJson6902":
			list, ok := v.([]any)
			if !ok {
				return invalidRender
			}
			for _, item := range list {
				m, ok := item.(map[string]any)
				if !ok || m["path"] != nil && !local(m["path"]) {
					return invalidRender
				}
			}
		case "apiVersion", "kind", "metadata", "namespace", "namePrefix", "nameSuffix", "labels", "commonLabels", "commonAnnotations", "images", "replicas", "generatorOptions", "buildMetadata", "sortOptions", "nameReference", "vars":
		default:
			return invalidRender
		}
	}
	return nil
}

type renderBuffer struct{ buffer bytes.Buffer }

func (w *renderBuffer) Write(p []byte) (int, error) {
	if w.buffer.Len()+len(p) > 32<<20 {
		return 0, invalidRender
	}
	return w.buffer.Write(p)
}

func Render(ctx context.Context, c delivery.Candidate, p Profile) ([]map[string]any, error) {
	if !fs.ValidPath(c.Path) || c.Path == "." {
		return nil, invalidRender
	}
	root, err := os.MkdirTemp("", "bootwright-render-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	var result renderBuffer
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		data := c.Files[name]
		if !fs.ValidPath(name) || strings.Contains(name, "\\") {
			return nil, invalidRender
		}
		if c.Renderer == "directory" {
			if path.Dir(name) == c.Path && slices.Contains([]string{".yaml", ".yml", ".json"}, path.Ext(name)) {
				if _, err = result.Write(append([]byte("\n---\n"), data...)); err != nil {
					return nil, err
				}
			}
			continue
		}
		switch path.Base(name) {
		case "Chart.yaml", "kustomization.yaml", "Kustomization", "kustomization.yml":
			if err := localReferences(name, data); err != nil {
				return nil, err
			}
		case "Chart.lock", "requirements.lock", "requirements.yaml":
			return nil, invalidRender
		}
		f := filepath.Join(root, name)
		if err = os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			return nil, err
		}
		if err = os.WriteFile(f, data, 0600); err != nil {
			return nil, err
		}
	}
	run := func(binary string, args ...string) error {
		if !filepath.IsAbs(binary) {
			return invalidRender
		}
		result.buffer.Reset()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = filepath.Join(root, c.Path)
		cmd.Env = []string{"HOME=" + root, "PATH=/nonexistent", "TMPDIR=" + root, "HELM_NO_PLUGINS=1", "GIT_CONFIG_NOSYSTEM=1"}
		cmd.Stdout = &result
		if err := nativeexec.Marked(ctx, cmd).Run(); err != nil {
			return invalidRender
		}
		return nil
	}
	switch c.Renderer {
	case "kustomize":
		err = run(p.Kustomize, "build", ".")
	case "helm":
		if p.Version == "" || len(p.APIs) == 0 || p.Release == "" {
			return nil, invalidRender
		}
		if err = run(p.Helm, "dependency", "build", "--skip-refresh", "."); err != nil {
			return nil, err
		}
		args := []string{"template", p.Release, ".", "--include-crds", "--namespace", Destination(p.Access), "--kube-version", p.Version}
		for _, v := range p.APIs {
			args = append(args, "--api-versions", v)
		}
		err = run(p.Helm, args...)
	case "directory":
	default:
		return nil, invalidRender
	}
	if err != nil {
		return nil, err
	}
	return Manifests(result.buffer.Bytes(), p.Access)
}

// Blueprint objects and their API registrations cannot be cluster content.
// Native resources may carry passive annotations in the same domain.
func blueprintGroup(group string) bool {
	return group == "bootwright.io" || strings.HasSuffix(group, ".bootwright.io")
}

func Manifests(data []byte, a api.ProjectAccess) ([]map[string]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []map[string]any
	seen := map[string]bool{}
	for {
		var obj map[string]any
		err := dec.Decode(&obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalidRender
		}
		if obj == nil {
			continue
		}
		version, _ := obj["apiVersion"].(string)
		kind, _ := obj["kind"].(string)
		meta, _ := obj["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		ns, _ := meta["namespace"].(string)
		group, _, hasGroup := strings.Cut(version, "/")
		if !hasGroup {
			group = "core"
		}
		if version == "" || kind == "" || name == "" || strings.ContainsAny(version+kind+name+ns, " \t\r\n") || strings.ContainsAny(kind+name+ns, "/") || meta["uid"] != nil || meta["resourceVersion"] != nil || meta["generateName"] != nil || obj["status"] != nil || strings.HasSuffix(kind, "List") {
			return nil, invalidRender
		}
		if kind == "Secret" || kind == "SealedSecret" || blueprintGroup(group) {
			return nil, invalidRender
		}
		if kind == "CustomResourceDefinition" || kind == "APIService" {
			spec, _ := obj["spec"].(map[string]any)
			registered, _ := spec["group"].(string)
			if blueprintGroup(registered) {
				return nil, invalidRender
			}
		}
		if a.Admin == nil || !*a.Admin {
			resource := api.ResourceKind{Group: group, Kind: kind}
			if resource.DelegatedVersion() != version {
				return nil, invalidRender
			}
			if ns == "" {
				ns = Destination(a)
				meta["namespace"] = ns
			}
			if !slices.Contains(a.Namespaces, ns) || !slices.Contains(a.Kinds, resource) {
				return nil, invalidRender
			}
		}
		key := strings.Join([]string{group, kind, ns, name}, "/")
		if seen[key] {
			return nil, invalidRender
		}
		seen[key] = true
		out = append(out, obj)
	}
	return out, nil
}
