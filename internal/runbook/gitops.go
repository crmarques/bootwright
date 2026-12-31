package runbook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store/keyring"
	"github.com/crmarques/bootwright/internal/yamlformat"
	"go.yaml.in/yaml/v3"
)

func (p *page) gitServer(o *input.Object) {
	binding := p.Model.Object("AddonBinding", o.Text("spec.addonBindingRef"))
	if binding == nil { // others run it
		trust := ""
		if o.Get("spec.trustBundleRef") != nil {
			trust = " --cacert " + quote(pathOf(string(p.hands.Value(keyring.Name(o.Text("spec.trustBundleRef"))).Parts[authority])))
		}
		p.does = "Looks for the Git server. Others run it."
		p.do(step{Title: "See that the server answers", About: "The first page that pushes to it proves its logins.",
			Run: "curl --silent --show-error --output /dev/null" + trust + " " + quote(p.specs[o.ID()]["url"].(string))}, "curl")
		return
	}
	p.does = "Prepares the Git server for the repositories of the platform."
	target := p.Model.Targets(binding)[0]
	p.own("create", in{"cluster": p.login(target.StandsFor()[0]), "namespace": p.hands.Record(input.UnitID(binding, target)).Facts["namespace"]})
	p.own("read", nil)
}

// login is the input `cluster` of a call.
func (p *page) login(cluster *input.Object) in {
	return in{"name": cluster.Name, "kubeconfig": p.hand.Login(cluster)}
}

// remote gives a GitRepository with variables.
func (p *page) remote(o *input.Object) *handover.Repository {
	r, shown := p.hand.Remote(o), p.hidden(o)
	address := variable{name: p.prefix(o.ID()) + "_ADDRESS", of: o.ID(), value: r.URL, about: "the address of the repository"}
	p.declare(address)
	r.URL, r.Branch, r.Access = quoted(address.name), shown.Text("spec.branch"), shown.Get("spec.access")
	r.Read.File, r.Write.File = pathOf(r.Read.File), pathOf(r.Write.File)
	return r
}

// push brings the files below $FILES/files to a repository, and gives the variable with the commit that it has then. known
// is a commit that an earlier page pushed there.
func (p *page) push(s step, o *input.Object, runs []*addon.Run, known string) string {
	if s.Files == nil {
		s.Files = map[string]string{}
	}
	s.Files["message"] = "Hand over the content of ${CONTEXT}\n\nInput: ${COMMIT}\n"
	for _, run := range runs {
		s.Files["message"] += "Run: " + run.ID() + "\n"
	}
	r, commit := p.remote(o), p.prefix(p.unit.ID)+"_COMMIT"
	words := []string{"remote", quote(r.URL), quote(r.Branch), quote(pathOf(string(r.Trust)))}
	for _, login := range []handover.Login{r.Read, r.Write} {
		user := login.User
		if name := bare(user); name != user { // the user of a login with two parts is in a file too
			user = "\"$(cat " + quote(pathOf(user)) + ")\""
		}
		words = append(words, user, quote(login.File))
	}
	s.Makes = []string{commit}
	s.Run = "mkdir -p -- \"$FILES/files\"\n" + s.Run + wrapped(words...) + "\n" + strings.TrimSpace("push "+commit+" \"$FILES/files\" \"$FILES/message\" "+known)
	p.do(s, "git")
	p.pushed = append(p.pushed, push{o.ID(), quoted(commit)})
	return quoted(commit)
}

// gitRepository gives a repository its first commit: the folder of the input, and the folders of every run (GIT-90).
func (p *page) gitRepository(o *input.Object) {
	managed := p.Model.Object("GitServer", o.Text("spec.serverRef")).Get("spec.managed") != false
	if managed {
		given := p.own("project", in{"repository": in{"kind": o.Kind.Name, "metadata": in{"name": o.Name}, "spec": p.specs[o.ID()], "facts": p.known(o.ID(), p.hands.Facts(o))}})
		if given["readCredentials"] == nil { // only a repeated call can leave it out (CALLS-17)
			p.fail(fail.New("calls.no-result", "`runbook` for `project`: the output `readCredentials` is missing."))
		}
	}
	p.does = "Gives the Git repository its first content."
	s := step{Title: "Push the content", About: "The branch must be new. From now on, a change of this content goes through Git."}
	if from := "gitops-repos/" + o.Name; exists(p.Files, from) {
		s.Run = content(from, "files") + "\n"
	}
	var runs []*addon.Run
	for _, of := range p.Model.Runs {
		if plan.Repository(p.Model, of) != o {
			continue
		}
		run := p.run(of)
		runs = append(runs, run)
		for _, step := range run.InGit() {
			if step.K8s.Source == "repository" {
				continue
			}
			if _, err := p.folders(&s, run, step, "files/"); err != nil {
				p.fail(err)
				return
			}
		}
	}
	p.push(s, o, runs, "")
	if managed {
		p.own("read", nil)
	}
}

// engine lets the engine of a cluster take the runs over, with what only Git has (ENGINE-78). That of the primary takes the
// workloads of its group, and every member gets the logins that they need (GROUPS-9).
func (p *page) engine(o *input.Object) {
	p.does = "Hands the add-ons of the cluster over to its engine. From then on, it applies them from Git."
	target, repository := p.unit.Target, p.Model.Object("GitRepository", o.Text("spec.repositoryRef"))
	var runs []*addon.Run
	var reads []*input.Object
	inputs := in{}
	for _, run := range p.Model.Runs {
		repository := plan.Repository(p.Model, run)
		if repository == nil || !run.On(target) {
			continue
		}
		if reads = append(reads, repository); run.Primary() == target {
			runs = append(runs, p.run(run))
			if run.Target != target {
				group := in{"name": run.Target.Name, "mark": "${OWNER}/" + run.Target.ID()}
				if plan.Placing(p.Model, nil, run.Target.ID()) != "" {
					group["placed"] = true
				}
				inputs["group"] = group
			}
		}
	}
	files, _ := fs.Sub(p.Files, "gitops-repos/"+repository.Name)
	careful := handover.Careful(p.Model, func(id string) []string { return p.pages[id].unit.Needs })
	applications, err := handover.Applications(runs, careful, files, func(run *addon.Run, s *definition.Step) (any, error) {
		return quoted(p.objects(run.Run, s)), nil
	})
	if err != nil {
		p.fail(err)
		return
	}
	added, others, err := handover.Added(p.Model, target, files)
	if err != nil {
		p.fail(err)
		return
	}
	named, _ := json.Marshal(slices.Concat(added, others))
	commits, entries, plain := in{}, []any{}, []any{}
	for _, git := range append([]*input.Object{repository}, p.Model.Objects("GitRepository")...) {
		if commits[git.Name] != nil || git != repository && !slices.Contains(reads, git) && !bytes.Contains(named, []byte(p.hand.Remote(git).URL)) {
			continue
		}
		entry := p.remote(git).Input(git == repository)
		without := maps.Clone(entry)
		delete(without, "login")
		commits[git.Name], entries, plain = quoted(p.prefix(git.ID())+"_COMMIT"), append(entries, entry), append(plain, without)
	}
	all := slices.Concat(applications, added)
	for _, one := range all { // the engine files of the input
		if file := one.(in)["file"]; file != nil {
			one.(in)["file"] = p.mask(p.unit.ID, nil, "file", p.prefix(p.unit.ID)+"_"+upper(one.(in)["name"].(string)), file)
		}
	}
	binding := input.UnitID(p.Model.Object("AddonBinding", o.Text("spec.addonBindingRef")), target)
	inputs["cluster"], inputs["namespace"] = in{"name": target.Name}, p.hands.Record(binding).Facts["namespace"]
	inputs["applications"], inputs["repositories"] = applications, plain
	s := step{Title: "Push the files of the engine", About: "The engine finds in them what it keeps from now on. A file that the branch has stays as it is."}
	if s.Files, err = p.render(o, maps.Clone(inputs)); err != nil {
		p.fail(err)
		return
	}
	inputs["cluster"], inputs["applications"], inputs["repositories"], inputs["commits"] = p.login(target), all, entries, commits
	p.own("create", maps.Clone(inputs))
	p.own("compare", maps.Clone(inputs))
	commits[repository.Name] = p.push(s, repository, runs, quote(commits[repository.Name].(string)))
	p.own("activate", maps.Clone(inputs))
	delete(inputs, "repositories")
	delete(inputs, "commits")
	p.own("read", inputs)
}

// render gives the engine files, with double quotes around each text with a variable.
func (p *page) render(o *input.Object, inputs in) (map[string]string, error) {
	c := p.hand.Request("GitOpsEngine", o, "render", inputs)
	p.cover(c)
	result, err := p.call(c)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	all, _ := result.Outputs["files"].(in)
	for name, text := range all {
		if !strings.HasSuffix(name, ".yaml") {
			files["files/"+name] = fmt.Sprint(text)
			continue
		}
		var content any
		if err := yaml.Unmarshal([]byte(fmt.Sprint(text)), &content); err != nil {
			return nil, err
		}
		data, err := yamlformat.Marshal(mark(content))
		if err != nil {
			return nil, err
		}
		files["files/"+name] = p.unmarked(name, string(data))
	}
	return files, nil
}
