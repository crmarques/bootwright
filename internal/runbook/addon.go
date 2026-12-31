package runbook

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// hidden gives an object with variables in the place of its values.
func (b *book) hidden(o *input.Object) *input.Object {
	shown := *o
	shown.Spec = b.specs[o.ID()]
	return &shown
}

// run gives a run with variables in the place of its values.
func (p *page) run(of *input.Run) *addon.Run {
	r, shown := p.hand.Run(of), *of
	shown.Binding = p.hidden(of.Binding)
	r.Run, r.Facts, r.Build = &shown, p.known(of.Target.ID(), r.Facts), os.DirFS(p.Calls.Files)
	maps.Copy(r.Values, p.runs[of.ID()])
	if r.Git != nil {
		r.Git = p.hidden(r.Git)
	}
	if group := of.Places(); group != nil {
		engines := p.remote(p.Model.EnginesOf(group))
		r.Root["repository"], r.Root["branch"] = engines.URL, engines.Branch
	}
	return r
}

// addon does the steps of an add-on in their order.
func (p *page) addon() {
	run, results, own := p.run(p.unit.Run), map[string]map[string]any{}, ""
	p.does = run.Addon.Description
	if run.Addon.Own {
		var err error
		if own, err = call.Unpack(p.Files, filepath.Dir(p.Calls.Files)); err != nil {
			p.fail(err)
		}
	}
	program := func(s *definition.Step, operation string) in {
		if about, ok := run.Call(s, operation); ok {
			return p.describe(p.unit.Object, p.hand.Program(about, own))
		}
		return nil
	}
	p.alone(run)
	for _, s := range run.Addon.Flow {
		switch {
		case s.Program != nil:
			results[s.Name] = program(s, "program")
			p.hand.GiveStep(s, results[s.Name])
		case s.Secrets != nil:
			p.secrets(run, s)
		case s.K8s.Source == "repository": // ADDONS-42
			p.do(step{Title: "Look at the content in the input files",
				About: "Nothing changes here. The engine of the cluster applies this content at the end, from Git.",
				Run:   content("gitops-repos/"+run.Git.Name+"/"+run.Path(s), "content") + "\nls -R \"$FILES/content\""})
		default:
			p.k8s(run, s)
		}
		p.ready(run, s)
	}
	for _, s := range run.Addon.Flow {
		if s.Program != nil {
			program(s, "read")
		}
	}
	p.hand.Given(run.Given(results))
}

// cluster is the variable with the login of the target, or of the primary of a group (GROUPS-7).
func (p *page) cluster() string { return p.kubeconfig(p.unit.Target.StandsFor()[0]) }

func (p *page) kubeconfig(o *input.Object) string {
	return quote(pathOf(string(p.hand.Login(o).Value)))
}

// applies gives the first words of a command that applies objects. Each object of a workload is noted with its cluster.
func (p *page) applies(cluster *input.Object) []string {
	words := []string{"apply", p.kubeconfig(cluster), quote("${OWNER}/" + p.unit.ID)}
	if cluster != p.unit.Target {
		words = append([]string{"runbook_cluster=" + cluster.ID()}, words...)
	}
	return words
}

// objects is the variable with the objects that a step applied: a list in JSON.
func (b *book) objects(run *input.Run, s *definition.Step) string {
	return b.prefix(run.ID()) + "_" + upper(s.Name) + "_OBJECTS"
}

// alone proves that nobody else has what a product will make because of this run (ADDONS-29).
func (p *page) alone(run *addon.Run) {
	var made strings.Builder
	for _, s := range run.Addon.Flow {
		if s.K8s == nil {
			continue
		}
		for _, one := range s.K8s.Existing {
			if !one.FromRun {
				continue
			}
			metadata := in{"name": one.Name}
			if one.Namespace != "" {
				metadata["namespace"] = one.Namespace
			}
			object, _ := json.Marshal(in{"apiVersion": one.APIVersion, "kind": one.Kind, "metadata": metadata})
			made.Write(append(object, '\n'))
		}
	}
	if name := p.prefix(p.unit.ID) + "_ALONE"; made.Len() > 0 {
		p.do(step{Title: "See that nobody else has this product", About: "The product makes some objects itself. When one of them is there already, somebody else installed it.",
			Files: map[string]string{"made.json": made.String()}, Makes: []string{name}, Run: "absent " + name + " " + p.cluster() + " \"$FILES/made.json\""},
			"kubectl", "jq")
	}
}

// k8s applies the content of a step.
func (p *page) k8s(run *addon.Run, s *definition.Step) {
	one := step{Title: "Apply `" + s.Name + "`", About: "When one of these objects is there already and belongs to somebody else, the block changes nothing.",
		Makes: []string{p.objects(run.Run, s)}}
	isChart, err := p.folders(&one, run, s, "")
	if err != nil {
		p.fail(err)
		return
	}
	inGit := slices.Contains(run.InGit(), s)
	from, manager := quote("$FILES/"+run.Path(s)), "bootwright"
	if inGit && run.Manager != "" {
		manager = run.Manager
	}
	words := append(p.applies(p.unit.Target.StandsFor()[0]), "\"$FILES/objects.yaml\"", manager)
	for _, e := range s.K8s.Existing {
		name := e.Kind + " " + e.Name
		if e.Namespace != "" {
			name += " in " + e.Namespace
		}
		if words = append(words, shell(name)); e.FromRun {
			one.Run += "grep -qxF -- " + shell(name) + " <<< \"${" + p.prefix(p.unit.ID) + "_ALONE}\" || stop 'First paste the first block of this page.'\n"
		}
	}
	render, programs := "kubectl kustomize "+from, []string{"kubectl", "jq"}
	if isChart {
		render, programs = "chart "+p.cluster()+" "+from+" "+run.Application(s.Name), append(programs, "helm")
	}
	if isChart && inGit && run.Git.Text("spec.access.namespaces[0]") != "" { // ADDONS-26
		render += " " + quote(run.Git.Text("spec.access.namespaces[0]"))
	}
	one.Run += render + " > \"$FILES/objects.yaml\"\n" + wrapped(words...) + "\n" + one.Makes[0] + "=$(applied)"
	p.do(one, programs...)
}

// folders puts the folders of a step below $FILES, with the paths that they have in the repository. What the input files
// have comes from their commit (GIT-32). The content of a shipped add-on lies beside the page, and so do the files of the
// cluster, with variables. It says whether the step is a chart.
func (p *page) folders(one *step, run *addon.Run, s *definition.Step, to string) (isChart bool, err error) {
	marked := *run
	marked.Values, marked.Facts, marked.Root = mark(run.Values).(in), mark(run.Facts).(in), mark(run.Root).(in)
	files, err := marked.Files(s, func(from definition.PlacedSecret) (map[string][]byte, error) {
		parts := map[string][]byte{}
		for name, value := range p.hand.Secret(from) {
			parts[name] = []byte(mark(string(value)).(string))
		}
		return parts, nil
	})
	if err != nil {
		return false, err
	}
	if one.Files == nil {
		one.Files, one.copies = map[string]string{}, map[string][]byte{}
	}
	for i, folder := range run.Folders(s) {
		from := ""
		if run.Git != nil && !s.K8s.KeepOutOfGit && exists(p.Files, "gitops-repos/"+run.Git.Name+"/"+folder) {
			from = "gitops-repos/" + run.Git.Name + "/" + folder
		} else if i == 0 && run.Addon.Own {
			from = "addons/" + run.Addon.Name + "/k8s/" + s.Name
		}
		if from != "" {
			one.Run += content(from, to+folder) + "\n"
			continue
		}
		for name, data := range files {
			switch {
			case !strings.HasPrefix(name, folder+"/"):
			case i == 0:
				one.copies[to+name] = data
			default:
				one.Files[to+name] = p.unmarked(name, string(data))
			}
		}
	}
	return files[run.Path(s)+"/Chart.yaml"] != nil, nil
}

func content(from, to string) string { return "content " + quote(from) + " " + quote("$FILES/"+to) }

func exists(files fs.FS, name string) bool { _, err := fs.Stat(files, name); return err == nil }

// mark lets YAML put double quotes around each text with a variable: it needs them for this character, and unmarked takes
// it away again. So a value can never change what a file means.
func mark(value any) any {
	return replaced(value, func(one any) any {
		if text, ok := one.(string); ok && strings.Contains(text, "${") {
			return "\x01" + text
		}
		return one
	})
}

func (n *names) unmarked(name, text string) string {
	text = strings.ReplaceAll(text, `\x01`, "")
	if !strings.HasSuffix(name, "/inputs.yaml") {
		return text
	}
	return alone.ReplaceAllStringFunc(text, func(one string) string { // a ConfigMap has only texts, also for a number
		if n.unquoted(one) == one {
			return one
		}
		return "'" + strings.Trim(one, `"`) + "'"
	})
}

// secrets places the Secrets of a step, those of a workload on every member (GROUPS-7).
func (p *page) secrets(run *addon.Run, s *definition.Step) {
	var spaces, lines []string
	for _, one := range run.Place(s) {
		parts := p.hand.Secret(one.PlacedSecret)
		if one.Key != "" && len(parts) != 1 {
			p.fail(fail.New("addons.invalid", "The step `%s`: `key` for the Secret `%s` needs a value with a single part.", s.Name, one.Name))
			return
		}
		words := []string{"  kube_secret", one.Namespace, quote(one.Name), cmp.Or(one.Type, "Opaque")}
		for _, part := range slices.Sorted(maps.Keys(parts)) {
			words = append(words, quote(cmp.Or(one.Key, part)+"="+pathOf(string(parts[part]))))
		}
		if lines = append(lines, wrapped(words...)); !slices.Contains(spaces, one.Namespace) {
			spaces = append(spaces, one.Namespace)
		}
	}
	if len(lines) == 0 { // the binding gives none of its optional inputs
		return
	}
	owner, objects := quote("${OWNER}/"+p.unit.ID), p.objects(run.Run, s)
	one := step{Title: "Place the Secrets of `" + s.Name + "`", About: "Each value goes from its private file to the cluster.", Makes: []string{objects}}
	for _, cluster := range run.Target.StandsFor() {
		first := wrapped(append([]string{"  kube_namespace", p.kubeconfig(cluster), owner}, spaces...)...)
		last := wrapped(append(p.applies(cluster), "\"$FILES/objects.json\"")...)
		one.Run += fmt.Sprintf("{\n%s\n%s\n} > \"$FILES/objects.json\"\n%s\n", first, strings.Join(lines, "\n"), last)
	}
	one.Run += objects + "=$(applied)"
	p.do(one, "kubectl", "jq")
}

// ready waits until every check of a step holds at the same time (ADDONS-38).
func (p *page) ready(run *addon.Run, s *definition.Step) {
	if s.Ready == nil {
		return
	}
	text := "cluster() { kubectl --kubeconfig " + p.cluster() + " \"$@\"; }\nchecks() {\n"
	for _, one := range s.Ready {
		var of definition.Resource
		var tries []string // one of them must do
		var wanted string
		switch {
		case one.Condition != nil:
			wanted = "needs the condition " + one.Condition.Type + "=" + one.Condition.Status
			of, tries = one.Condition.Resource, []string{"wait --timeout 0 --for condition=" + one.Condition.Type + "=" + one.Condition.Status}
		case one.Field != nil:
			path, err := jsonpath(one.Field.Path)
			if err != nil {
				p.fail(err)
				return
			}
			values := one.Field.Values
			if from := one.Field.ValueFrom; from != "" {
				values = []string{yamltext.Text(run.Values[from])}
			}
			for _, value := range values {
				tries = append(tries, "wait --timeout 0 --for "+quote("jsonpath={"+path+"}="+value))
			}
			wanted = "needs " + strings.Join(values, " or ") + " in " + strings.ReplaceAll(one.Field.Path, `"`, "'")
			of = one.Field.Resource
		default:
			wanted = "is not there"
			of, tries = *one.Exists, []string{"get --output name"}
		}
		group, version, ok := strings.Cut(of.APIVersion, "/")
		if !ok {
			group, version = "", group
		}
		missing := of.Kind + " " + of.Name + " " + wanted + "."
		for i, try := range tries {
			if of.Namespace != "" {
				try += " --namespace " + of.Namespace
			}
			tries[i] = "cluster " + try + " \\\n    " + of.Kind + "." + version + "." + group + "/" + of.Name
		}
		text += "  " + strings.Join(tries, " ||\n    ") + " ||\n    { echo " + quote(missing) + "; return 1; }\n"
	}
	p.do(step{Title: "Wait until `" + s.Name + "` is ready", About: "The block looks again and again, and says what is still missing.",
		Run: fmt.Sprintf("%s}\nretry %d checks", text, int(addon.Limit(s).Seconds()))}, "kubectl")
}

// jsonpath gives a path of the specs in the form of kubectl, for a text between double quotes.
func jsonpath(path string) (text string, err error) {
	steps, err := yamltext.Split(path)
	for _, s := range steps {
		switch {
		case len(s.Match) > 1:
			return "", fail.New("runbook.unsupported", "`kubectl` cannot look for an entry with two fields, as in `%s`.", path)
		case s.Match != nil:
			text += fmt.Sprintf(`[?(@.%s==\"%s\")]`, s.Match[0].Field, s.Match[0].Value)
		case s.List:
			text += fmt.Sprintf("[%d]", s.Index)
		default:
			text += "." + strings.ReplaceAll(s.Key, ".", `\.`)
		}
	}
	return text, err
}
