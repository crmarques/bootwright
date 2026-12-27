package build

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/kube"
)

// state tells what a test compares between two worlds: the records, the names in the keyring, every real thing, what is
// in the clusters and in Git, and the files that Bootwright left. What is another one in each world, such as an id, has a
// number instead: that of its first place in the text.
func (w *world) state() []string {
	w.Helper()
	var all []string
	add := func(name string, value any) {
		text, ok := value.(string)
		if !ok {
			data, err := json.Marshal(value)
			w.must(err)
			text = string(data)
		}
		for cluster := range w.APIs {
			if strings.Contains(name, " KubernetesCluster/"+cluster) || strings.HasPrefix(name, "object "+cluster+" ") {
				text = strings.ReplaceAll(text, "uid-", cluster+"-uid-") // each API counts from 1
			}
		}
		all = append(all, name+": "+text)
	}
	records, err := w.Store().Records()
	w.must(err)
	for unit, r := range records {
		data, err := json.Marshal(r)
		w.must(err)
		var plain in
		w.must(json.Unmarshal(data, &plain))
		for _, name := range []string{"started", "ended", "log", "format"} {
			delete(plain, name)
		}
		for _, name := range []string{"built", "known"} {
			delete(plain[name].(in), "commit")
		}
		if uses := asMap(plain["uses"]); strings.HasPrefix(unit, "AddonBinding/") || strings.HasPrefix(unit, "GitOpsEngine/") {
			for need, made := range uses { // whether it still has what stands now (BUILD-21)
				if !strings.HasPrefix(need, "ClusterGroup/") {
					uses[need] = made == records[need].Made
				}
			}
		} else {
			delete(plain, "uses") // nobody reads it
		}
		plain["made"] = r.Made != ""
		if plain["handedOver"] != nil {
			plain["handedOver"] = "yes"
		}
		if outputs, ok := plain["outputs"].(in); ok {
			for _, name := range []string{"started", "expires"} { // the test can go over midnight
				if outputs[name] != nil {
					outputs[name] = "yes"
				}
			}
			delete(outputs, "commits")                         // one for each push
			if strings.HasPrefix(unit, "KubernetesCluster/") { // an install can end by itself, and then only its identity is saved
				delete(outputs, "appsDomain")
				delete(plain, "facts")
			}
		}
		add("record "+unit, plain)
	}
	ring, err := w.Store().Keyring()
	w.must(err)
	for name, value := range ring {
		text := value.Type + " from " + value.From
		for _, part := range slices.Sorted(maps.Keys(value.Parts)) {
			text += " " + part
			if one := string(value.Parts[part]); strings.HasPrefix(one, "~") {
				text += "=" + one
			}
		}
		add("keyring "+name, text)
	}
	w.must(filepath.WalkDir(w.path("things"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		var plain any
		w.must(json.Unmarshal(data, &plain))
		add("thing "+entry.Name(), plain)
		return err
	}))
	for _, folder := range []string{"services", "large", "private"} {
		err := filepath.WalkDir(w.path(folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() && !strings.Contains(path, "/served/") {
				return err
			}
			about, err := entry.Info()
			if err == nil {
				add("file "+strings.TrimPrefix(path, w.path()), fmt.Sprint(about.Size()))
			}
			return err
		})
		w.must(missing(err))
	}
	for name, api := range w.APIs {
		if w.Thing("cluster/"+name) == nil {
			continue
		}
		for _, one := range api.Names() {
			ref := kube.Ref{APIVersion: "v1"}
			one, ref.Namespace, _ = strings.Cut(one, " in ")
			ref.Kind, ref.Name, _ = strings.Cut(one, "/")
			o := api.Get(ref)
			for _, field := range []string{"resourceVersion", "creationTimestamp", "managedFields", "generation"} {
				delete(o["metadata"].(in), field)
			}
			if values, ok := o["data"].(in); ok && ref.Kind == "Secret" {
				o["data"] = slices.Sorted(maps.Keys(values))
			}
			add("object "+name+" "+ref.String(), o)
			add("object "+name+" "+ref.String()+" owners", strings.Join(api.Owners(ref), ","))
		}
	}
	projects, err := filepath.Glob(w.path("git/*/*.git"))
	w.must(err)
	for _, project := range projects {
		for name, text := range w.branch(project) {
			add("git "+filepath.Base(project)+" "+name, text)
		}
	}
	slices.Sort(all)
	seen := map[string]string{}
	return strings.Split(changing.ReplaceAllStringFunc(strings.Join(all, "\n"), func(one string) string {
		if seen[one] == "" {
			seen[one] = fmt.Sprintf("#%d", len(seen)+1)
		}
		return seen[one]
	}), "\n")
}

var changing = regexp.MustCompile(`[0-9a-f]{32}-[A-Za-z]+--[0-9a-f]{16}|~?[0-9a-f]{32,64}|[a-z]+-uid-[0-9]+|(127\.0\.0\.1|localhost):[0-9]+|/dev/shm/[^/]+/worlds/world-[0-9]+|world-[0-9]+`)

// branch gives the files of the branch `main` of a bare repository.
func (w *world) branch(project string) map[string]string {
	files := map[string]string{}
	cmd := exec.Command("git", "-C", project, "archive", "main")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1"}
	packed, err := cmd.Output()
	if err != nil {
		return files // it has no branch yet
	}
	for r := tar.NewReader(bytes.NewReader(packed)); ; {
		head, err := r.Next()
		if err == io.EOF {
			return files
		}
		w.must(err)
		if head.Typeflag == tar.TypeReg {
			text, err := io.ReadAll(r)
			w.must(err)
			files[head.Name] = strings.ReplaceAll(string(text), "\n", "\\n")
		}
	}
}

// same compares two states.
func (w *world) same(got, want []string) {
	w.Helper()
	for _, line := range want {
		if !slices.Contains(got, line) {
			w.Errorf("missing: %s", line)
		}
	}
	for _, line := range got {
		// A project stays, also that of a wrong input (GIT-97), but no login for it.
		if !slices.Contains(want, line) && (!strings.Contains(line, "wrong") || strings.Contains(line, `"reader":"`)) {
			w.Errorf("too much: %s", line)
		}
	}
}

// fresh gives what a log of the world got since the last time.
func (w *world) fresh(name string) []string {
	w.Helper()
	lines := w.lines(name)
	w.must(os.WriteFile(w.path(name), nil, 0o600))
	return lines
}

// lines gives a log of the world: `calls`, `requests`, `effects`, `disturbed` or `broken`.
func (w *world) lines(name string) []string {
	data, err := os.ReadFile(w.path(name))
	w.must(missing(err))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}
