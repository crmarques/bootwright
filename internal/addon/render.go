package addon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"go.yaml.in/yaml/v3"
)

// content renders a step and checks the result. It gives the objects in the order in which they are applied.
func (r *Run) content(ctx context.Context, s *definition.Step, secret secrets) ([]kube.Object, error) {
	files, err := r.Files(s, secret)
	if err != nil {
		return nil, err
	}
	text, err := r.render(ctx, s, files)
	if err != nil {
		return nil, err
	}
	objects, err := parse(text)
	if err != nil {
		return nil, wrong(s, "the result cannot be read: %v", err)
	}
	if err := r.check(ctx, s, objects); err != nil {
		return nil, err
	}
	slices.SortStableFunc(objects, func(a, b kube.Object) int { return rank(a) - rank(b) })
	return objects, nil
}

// rank is the order of ADDONS-30.
func rank(o kube.Object) int {
	switch ref := kube.RefOf(o); {
	case ref.Kind == "Namespace" && ref.Group() == "":
		return 0
	case ref.Kind == "CustomResourceDefinition":
		return 1
	}
	return 2
}

// upwards refuses a kustomization that names a path outside of the repository: Kustomize would follow it to a folder of
// this host. It looks at the decoded values, because YAML can write one path in many ways.
func upwards(s *definition.Step, name string, data []byte) error {
	for documents := yaml.NewDecoder(bytes.NewReader(data)); ; {
		var content any
		if err := documents.Decode(&content); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return wrong(s, "`%s` cannot be read: %v", name, err)
		}
		for _, text := range texts(content) {
			if strings.HasPrefix(path.Join(path.Dir(name), text), "..") {
				return wrong(s, "`%s` names `%s`, which is outside of the repository", name, text)
			}
		}
	}
}

// texts gives each text in a decoded value.
func texts(value any) (all []string) {
	switch value := value.(type) {
	case string:
		return []string{value}
	case []any:
		for _, one := range value {
			all = append(all, texts(one)...)
		}
	case map[string]any:
		for _, one := range value {
			all = append(all, texts(one)...)
		}
	case map[any]any:
		for _, one := range value {
			all = append(all, texts(one)...)
		}
	}
	return all
}

// render runs Helm or Kustomize on a copy of the files.
func (r *Run) render(ctx context.Context, s *definition.Step, files map[string][]byte) ([]byte, error) {
	work, err := os.MkdirTemp(r.Tools.Work, "render-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	folder := filepath.Join(work, "files")
	for name, data := range files {
		if strings.HasPrefix(strings.ToLower(path.Base(name)), "kustomization") {
			if err := upwards(s, name, data); err != nil {
				return nil, err
			}
		}
		name = filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(name, data, 0o600); err != nil {
			return nil, err
		}
	}
	own, tool, args := filepath.Join(folder, r.Path(s)), r.Tools.Kustomize, []string{"build", "."}
	if files[r.Path(s)+"/Chart.yaml"] != nil {
		if err := vendor(s, files, r.Path(s)+"/Chart.yaml", own); err != nil {
			return nil, err
		}
		if args, err = r.helm(ctx, s); err != nil {
			return nil, err
		}
		tool = r.Tools.Helm
	}
	var out, complaint bytes.Buffer
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = own, &out, &complaint
	cmd.Env = []string{"HOME=" + work, "TMPDIR=" + work, "PATH=/nonexistent", "LANG=C.UTF-8"}
	// Its own network without a way out: whatever a file names, the tool cannot fetch it (ADDONS-25). Its own process
	// group: Ctrl-C ends Bootwright, which then ends the tool.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Cloneflags: syscall.CLONE_NEWNET}
	if uid, gid := os.Geteuid(), os.Getegid(); uid != 0 {
		cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUSER
		cmd.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
		cmd.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}}
	}
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err != nil {
		e := wrong(s, "`%s` cannot render it. It sees only the folders of this step, and no network", filepath.Base(tool))
		words := strings.TrimSpace(strings.ReplaceAll(complaint.String(), folder+"/", ""))
		e.Detail = append(strings.Split(words[max(0, len(words)-4000):], "\n"), err.Error())
		return nil, e
	}
	return out.Bytes(), nil
}

// vendor puts the chart of the step into the folder `charts/` of the main one, where Helm looks for it, and refuses any
// other chart that is not there. So nothing is ever downloaded (ADDONS-25).
func vendor(s *definition.Step, files map[string][]byte, main, own string) error {
	for name, data := range files {
		if path.Base(name) != "Chart.yaml" {
			continue
		}
		var about chart
		if err := yaml.Unmarshal(data, &about); err != nil {
			return wrong(s, "`%s` cannot be read: %v", name, err)
		}
		for _, d := range about.Dependencies {
			inside := strings.TrimSuffix(name, "Chart.yaml") + "charts/" + d.Name
			switch {
			case name == main && d.Repository == local(s):
				if err := errors.Join(os.MkdirAll(own+"/charts", 0o700), os.Symlink("../../../../common/"+s.Name, own+"/charts/"+s.Name)); err != nil {
					return err
				}
			case !slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(one string) bool {
				return strings.HasPrefix(one, inside+"/") || strings.HasPrefix(one, inside+"-")
			}):
				return wrong(s, "`%s` names the chart `%s`, which is not in the folders of this step", name, d.Name)
			}
		}
	}
	return nil
}

// helm gives the arguments that render a chart as the engine does it later (ADDONS-26).
func (r *Run) helm(ctx context.Context, s *definition.Step) ([]string, error) {
	args := []string{"template", r.Application(s.Name), ".", "--include-crds"}
	if r.inGit(s) && r.Git.Get("spec.access.namespaces") != nil {
		args = append(args, "--namespace", r.Git.Text("spec.access.namespaces[0]"))
	}
	err := kube.Retry(ctx, func() error {
		version, err := r.Cluster.Version(ctx)
		if err != nil {
			return err
		}
		served, err := r.Cluster.Kinds(ctx)
		if err != nil {
			return err
		}
		args = append(args, "--kube-version", version)
		known := map[string]bool{}
		for _, one := range served {
			for _, name := range []string{one.APIVersion, one.APIVersion + "/" + one.Kind} {
				if !known[name] {
					known[name], args = true, append(args, "--api-versions", name)
				}
			}
		}
		return nil
	})
	return args, refusal(theCluster, err)
}

// parse reads the documents of a rendered result as the API of Kubernetes would.
func parse(text []byte) ([]kube.Object, error) {
	var objects []kube.Object
	for documents := yaml.NewDecoder(bytes.NewReader(text)); ; {
		var root yaml.Node
		err := documents.Decode(&root)
		if errors.Is(err, io.EOF) {
			return objects, nil
		}
		if err != nil {
			return nil, err
		}
		older(&root)
		var o kube.Object
		if err := root.Decode(&o); err != nil {
			return nil, err
		}
		if len(o) > 0 {
			objects = append(objects, o)
		}
	}
}

// older gives plain values the meaning that they have in Kubernetes, Helm and Kustomize, which all read YAML 1.1: `on` is
// true, a date is a text, and so is every key.
func older(n *yaml.Node) {
	for i, inner := range n.Content {
		older(inner)
		if n.Kind == yaml.MappingNode && i%2 == 0 && inner.Kind == yaml.ScalarNode && inner.Tag != "!!merge" {
			inner.Tag = "!!str"
		}
	}
	if n.Kind != yaml.ScalarNode || n.Style != 0 {
		return
	}
	switch n.Value {
	case "yes", "Yes", "YES", "on", "On", "ON":
		n.Tag, n.Value = "!!bool", "true"
	case "no", "No", "NO", "off", "Off", "OFF":
		n.Tag, n.Value = "!!bool", "false"
	}
	if n.Tag == "!!timestamp" {
		n.Tag = "!!str"
	}
}

// check refuses what ADDONS-27 names, and what the limits of the repository do not allow (ENGINE-62).
func (r *Run) check(ctx context.Context, s *definition.Step, objects []kube.Object) error {
	var found fail.List
	say := func(ref kube.Ref, format string, args ...any) {
		found = append(found, wrong(s, "%s %s", ref, fmt.Sprintf(format, args...)))
	}
	scopes := map[[2]string]bool{} // group and kind: whether it is namespaced
	for _, o := range objects {
		if kube.Text(o, "kind") == "CustomResourceDefinition" {
			scopes[[2]string{kube.Text(o, "spec.group"), kube.Text(o, "spec.names.kind")}] = kube.Text(o, "spec.scope") == "Namespaced"
		}
	}
	seen := map[kube.Ref]bool{}
	for i, o := range objects {
		ref := kube.RefOf(o)
		if ref.APIVersion == "" || ref.Kind == "" || ref.Name == "" || o["items"] != nil {
			found = append(found, wrong(s, "the result number %d is no single object with `apiVersion`, `kind` and a name", i+1))
			continue
		}
		namespaced, known := scopes[[2]string{ref.Group(), ref.Kind}]
		if !known {
			var served *kube.Resource
			err := kube.Retry(ctx, func() (err error) { served, err = r.Cluster.Find(ctx, ref.APIVersion, ref.Kind); return err })
			if err != nil {
				return refusal(ref.String(), err)
			}
			if known = served != nil; known {
				namespaced = served.Namespaced
			}
		}
		if known && !namespaced && ref.Namespace != "" { // the API and the engine leave it out too
			delete(o["metadata"].(map[string]any), "namespace")
			ref.Namespace = ""
		}
		key := ref
		key.APIVersion = ref.Group()
		annotations, _ := o["metadata"].(map[string]any)["annotations"].(map[string]any)
		switch {
		case ref.Kind == "Secret" && ref.Group() == "":
			say(ref, "is a Secret, which never comes from a file")
		case annotations["helm.sh/hook"] != nil:
			say(ref, "is a hook of Helm, and the engine would treat it in another way")
		case seen[key]:
			say(ref, "is there twice")
		case known && namespaced && ref.Namespace == "":
			say(ref, "has no namespace")
		case r.inGit(s) && !r.allowed(ref):
			e := fail.New("engine.not-allowed", "The step `%s`: `access` of the repository does not allow %s.", s.Name, ref)
			found = append(found, e)
		}
		seen[key] = true
	}
	for _, e := range found {
		e.Object = r.ID()
	}
	return found.Err()
}

// allowed says whether `access` of the repository allows an object.
func (r *Run) allowed(ref kube.Ref) bool {
	if r.Git.Get("spec.access.admin") == true {
		return true
	}
	kinds, _ := r.Git.Get("spec.access.kinds").([]any)
	spaces, _ := r.Git.Get("spec.access.namespaces").([]any)
	return slices.Contains(spaces, any(ref.Namespace)) && slices.ContainsFunc(kinds, func(one any) bool {
		kind := one.(map[string]any)
		return kind["kind"] == ref.Kind && (kind["group"] == ref.Group() || kind["group"] == "core" && ref.Group() == "")
	})
}
