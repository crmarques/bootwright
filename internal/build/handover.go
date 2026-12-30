package build

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// repository makes the project, and pushes the content of each run that is not handed over yet. One that is done only gets
// the push: an operator can have replaced its login since (BUILD-20). The first commit has the content of every run (GIT-90):
// a run outlives the server that had its content.
func (t *try) repository(ctx context.Context) error {
	if t.Action != plan.Extend && !ofOthers(t.model, t.Object) {
		if err := t.own().do(ctx, "project", in{"repository": t.describe(t.Object)}); err != nil {
			return err
		}
	}
	var copied string
	var stands []string
	r, _ := t.record(t.ID)
	first, err := r.Outputs["commit"] == nil, error(nil)
	if first {
		copied, stands, err = t.first(ctx)
	} else {
		err = t.somewhere(ctx)
	}
	if err != nil {
		return err
	}
	stays := func(run *input.Run) bool {
		return !slices.ContainsFunc(t.paths(run), func(path string) bool { return !slices.Contains(stands, path) })
	}
	tries, runs, err := t.finished(ctx, func(run *input.Run, inGit bool) bool {
		return plan.Repository(t.model, run) == t.Object && (!inGit || first && !stays(run))
	})
	if err != nil {
		return err
	}
	push := handover.Push{Parts: map[string]map[string][]byte{}, Copy: copied, Stands: stands}
	for i, run := range runs {
		parts, err := handover.Parts(run)
		if err != nil {
			return err
		}
		maps.Copy(push.Parts, parts)
		push.Runs = append(push.Runs, tries[i].ID)
	}
	_, err = t.push(ctx, t.Object, push)
	return err
}

// first gets a repository ready for its first commit, which has the whole content. It goes on top of this commit of the
// copy, and takes stands from there.
func (t *try) first(ctx context.Context) (copied string, stands []string, err error) {
	one, late, err := t.older(ctx, t.Object) // again: much time has passed, and only now there can be a login
	if err != nil {
		return "", nil, err
	}
	if copied = one.Commit; copied != "" {
		if copied != one.Input && !late { // people changed it, and the input has the same
			if err := t.Context.InputHas(ctx, one.Name, copied); err != nil {
				return "", nil, err
			}
		}
		files, err := t.Context.CopyFiles(ctx, copied)
		if err != nil {
			return "", nil, err
		}
		stands = t.fromCopy(files, late)
	}
	commit, _, err := t.branch(ctx, t.Object)
	if err == nil && (commit == "" || commit == copied) {
		err = t.undefined(stands)
	}
	return copied, stands, err
}

// fromCopy gives the folders and files that the first commit takes from the copy as they are, because their run stands
// (COPIES-10). Only what `capture` took after a late copy is newer in the input.
func (t *try) fromCopy(copied fs.FS, late bool) (stands []string) {
	input := t.repositoryFolder(t.Object)
	for _, run := range t.model.Runs {
		if r, _ := t.record(run.ID()); r.State == store.Done && (r.Offered || !r.HandedOver.IsZero()) {
			gone := func(path string) bool { return !exists(copied, path) || late && exists(input, path) }
			stands = append(stands, slices.DeleteFunc(t.paths(run), gone)...)
		}
	}
	return stands
}

// somewhere refuses to go on with a repository whose content nobody has any more. The next push would have only new runs.
func (t *try) somewhere(ctx context.Context) error {
	copied, _, broken := t.copyOf(ctx, t.Object.Name)
	if copied.Commit != "" {
		return nil
	}
	commit, _, err := t.branch(ctx, t.Object)
	if err != nil || commit != "" {
		return err
	}
	if broken != nil {
		return broken
	}
	return gone(t.Object, ", and this controller has no copy of it")
}

func gone(o *input.Object, also string) error {
	e := fail.New("git.refused", "The branch of %s does not exist on the server any more%s.", o.ID(), also)
	e.Next = "Run `bootwright forget --name " + o.ID() + "`, then `apply`. It makes the content of every run again."
	return e
}

func exists(files fs.FS, path string) bool {
	if files == nil {
		return false
	}
	_, err := fs.Stat(files, path)
	return err == nil
}

// paths gives what this repository has of a run: its folders, and its engine files.
func (t *try) paths(run *input.Run) (paths []string) {
	one := t.resolved(run)
	for _, s := range one.InGit() {
		if one.Git == t.Object {
			paths = append(paths, one.Folders(s)...)
		}
		if t.engineOf(run) {
			paths = append(paths, handover.EngineFile(one, s))
		}
	}
	return paths
}

// engineOf says whether this repository has the engine files of a run.
func (t *try) engineOf(run *input.Run) bool {
	engine := engineOn(t.model, run.Primary())
	return engine != nil && engine.Object.Text("spec.repositoryRef") == t.Object.Name
}

// undefined notes the runs whose engine files went away with the former engine repository, because neither the copy nor the
// input has them. Their engine still has the applications, and defines them again as those of a new run (ENGINE-69).
func (t *try) undefined(stands []string) error {
	for _, run := range t.model.Runs {
		if r, _ := t.record(run.ID()); r.HandedOver.IsZero() || !t.engineOf(run) {
			continue
		}
		one := t.resolved(run)
		lost := func(s *definition.Step) bool {
			file := handover.EngineFile(one, s)
			return !slices.Contains(stands, file) && !exists(t.repositoryFolder(t.Object), file)
		}
		if slices.ContainsFunc(one.InGit(), lost) {
			if err := t.back(run.ID(), true); err != nil {
				return err
			}
		}
	}
	return nil
}

// forGit gives the runs with content for Git that are done, as far as wanted takes them. inGit says that a run is handed over
// already. Of a workload, only the primary has content, so no other member holds it up.
func (t *try) forGit(wanted func(run *input.Run, inGit bool) bool) (tries []*try) {
	for _, run := range t.model.Runs {
		r, _ := t.record(run.ID())
		if r.State == store.Done && plan.Repository(t.model, run) != nil && wanted(run, inGit(r)) {
			one := t.try(t.source, plan.Find(t.model, run.ID()))
			one.spares = true
			tries = append(tries, one)
		}
	}
	return tries
}

// finished gives these runs with what their clusters say. A repository leaves out one whose cluster cannot be asked now: the
// others go on, and the next `apply` pushes it.
func (t *try) finished(ctx context.Context, wanted func(run *input.Run, inGit bool) bool) (tries []*try, runs []*addon.Run, err error) {
	for _, one := range t.forGit(wanted) {
		prepared, _, err := one.prepared(ctx)
		switch {
		case err == nil:
			tries, runs = append(tries, one), append(runs, prepared)
		case ctx.Err() == nil && t.Object.Kind.Name == "GitRepository":
			e := reason(one.ID, err)
			e.Message = "The content of " + one.ID + " does not go to Git now: " + e.Message
			t.note(e)
			if r, _ := t.record(one.ID); !r.HandedOver.IsZero() { // this Git is new, and does not have the content
				if err := t.back(one.ID, true); err != nil {
					return nil, nil, err
				}
			}
		default:
			return nil, nil, err
		}
	}
	return tries, runs, nil
}

// remote gives a GitRepository with its logins as private files. The caller removes them with the function.
func (t *try) remote(o *input.Object) (*handover.Repository, func(), error) {
	r, read, write := t.address(o)
	if err := os.MkdirAll(t.Calls.Private, 0o700); err != nil {
		return nil, nil, err
	}
	folder, err := os.MkdirTemp(t.Calls.Private, privateFolder)
	if err != nil {
		return nil, nil, err
	}
	login := func(name string, value keyring.Value) handover.Login {
		user, password := userOf(value)
		file := filepath.Join(folder, name)
		err = errors.Join(err, os.WriteFile(file, password, 0o600))
		return handover.Login{User: user, File: file}
	}
	r.Read, r.Write = login("read", read), login("write", write)
	if err != nil {
		os.RemoveAll(folder)
		return nil, nil, err
	}
	return r, func() { os.RemoveAll(folder) }, nil
}

// branch gives the branch of a GitRepository as its server has it now. The commit is empty when there is none.
func (t *try) branch(ctx context.Context, o *input.Object) (commit string, files fs.FS, err error) {
	return t.fetched(ctx, o, nil, nil)
}

// fetched does the same with the objects that the copies have already, and gives what it got to keep.
func (t *try) fetched(ctx context.Context, o *input.Object, copies *git.Repo, keep func(string, *git.Repo)) (commit string, files fs.FS, err error) {
	remote, done, err := t.remote(o)
	if err != nil {
		return "", nil, err
	}
	defer done()
	return remote.Look(ctx, copies, keep)
}

// address gives a GitRepository, with the value of the login that only reads and of the one that pushes.
func (t *try) address(o *input.Object) (r *handover.Repository, read, write keyring.Value) {
	server := t.model.Object("GitServer", o.Text("spec.serverRef"))
	value := func(path string) keyring.Value { return t.value(keyring.Name(server.Text(path))) }
	r = handover.New(t.model, o)
	r.Proxy, r.Authority = t.proxy(), t.Authority // NETWORKS-42
	r.Trust = value("spec.trustBundleRef").Parts["ca.crt"]
	if server.Get("spec.managed") == false {
		return r, value("spec.readCredentialsRef"), value("spec.writeCredentialsRef")
	}
	return r, t.value(o.ID() + "/readCredentials"), value("spec.managementTokenRef")
}

// userOf gives the user and the password of a login for Git (GIT-85).
func userOf(v keyring.Value) (string, []byte) {
	if v.Type == "token" {
		return "git", v.Parts["token"]
	}
	return string(v.Parts["username"]), v.Parts["password"]
}

// push brings content to the branch of a GitRepository. Its record knows each commit before the server does.
func (t *try) push(ctx context.Context, o *input.Object, p handover.Push) (string, error) {
	remote, done, err := t.remote(o)
	if err != nil {
		return "", err
	}
	defer done()
	r, _ := t.record(o.ID())
	p.Context, p.Commit, p.Base, p.Known = t.Context.Name, t.commit, t.repositoryFolder(o), Pushed(r)
	if p.Date, err = t.Context.Date(ctx, t.commit); err != nil {
		return "", err
	}
	p.Announce = func(commit string) error {
		return t.change(o.ID(), func(r *store.Record) {
			commits, _ := r.Outputs["commits"].([]any)
			r.Outputs["commits"] = append(slices.Clone(commits), commit)
		})
	}
	var copied store.Copy
	copied, p.Copies, p.NoCopy = t.copyOf(ctx, o.Name)
	if p.First = r.Outputs["commit"] == nil; p.First {
		copied.Commit = p.Copy // that `first` looked at. A fetch can be faster, and then it has a change of people
	}
	p.Copy = copied.Commit
	p.Older = func(ctx context.Context, head string) error { return t.restored(ctx, o, copied, p.Copies, head) }
	var history []string
	var broken error
	p.Keep = func(commit string, from *git.Repo) {
		t.keepCopy(ctx, copied, commit, from)
		history, broken = from.History(ctx, commit, "")
	}
	t.step("pushes to " + remote.URL)
	commit, err := remote.Push(ctx, p)
	err = cmp.Or(err, broken)
	if e, is := errors.AsType[*fail.Error](err); is && e.Code == "handover.not-empty" && p.Copy != "" {
		e.Next = "This controller also has the copy of " + copied.Fetched.Format(time.RFC3339) + ". When the copy is right, delete the branch on the server, " +
			"and the next `apply` goes on from the copy. When the branch is right, delete the copy with `" + t.Context.OnCopies("tag -d "+o.Name) +
			"`, then run `bootwright capture` and `apply` again. Or name an empty project."
	}
	if err != nil {
		return "", err
	}
	return commit, t.change(o.ID(), func(r *store.Record) { // GIT-94
		commits, _ := r.Outputs["commits"].([]any) // one whose push never arrived goes
		r.Outputs["commits"] = slices.DeleteFunc(slices.Clone(commits), func(one any) bool { return !slices.Contains(history, text(one)) })
		r.Outputs["commit"], r.Outputs["address"] = commit, remote.URL
	})
}

// HasPush says whether something was pushed to a repository, or was announced and can have arrived.
func HasPush(r store.Record) bool { return r.Outputs["commit"] != nil || len(Pushed(r)) > 0 }

// Pushed gives the commits of a repository whose content the input has: Bootwright made or announced them, or `capture`
// took them (GIT-89, COPIES-9). The one that the last push found on the branch can be a commit of people.
func Pushed(r store.Record) (commits []string) {
	all, _ := r.Outputs["commits"].([]any)
	for _, one := range all {
		if commit, ok := one.(string); ok {
			commits = append(commits, commit)
		}
	}
	return commits
}

// engine gives the finished runs of a cluster to its engine, with what only Git has (ENGINE-78). One that is connected
// again gets every login that it reads with, also when no run is new (BUILD-22). The engine of every other member of a group
// gets the logins of a new workload, and the primary has its applications (GROUPS-9).
func (t *try) engine(ctx context.Context) error {
	c, err := t.cluster(ctx, t.Target)
	if err != nil {
		return err
	}
	tries, runs, err := t.finished(ctx, t.takes)
	if err != nil {
		return err
	}
	commit, applications, added, others, err := t.offers(ctx, runs)
	if err != nil {
		return err
	}
	t.applications = slices.Concat(applications, added)

	// The engine will read each branch as it is now. So the comparison is about this commit, and not about the one that
	// Bootwright pushed (ENGINE-66).
	engine := t.model.Object("GitRepository", t.Object.Text("spec.repositoryRef"))
	commits, plain, repositories := in{engine.Name: commit}, []any{t.entry(engine, true, false)}, []any{t.entry(engine, true, true)}
	named, _ := json.Marshal(slices.Concat(added, others))
	last, _ := t.record(t.ID)
	reads := func(run *input.Run, o *input.Object) bool { // also without an application of it now
		return run.On(t.Target) && plan.Repository(t.model, run) == o && (t.Action == plan.Connect || last.Uses[o.ID()] == "")
	}
	for _, o := range t.model.Objects("GitRepository") {
		address, _, _ := t.address(o)
		ofRun := slices.ContainsFunc(runs, func(run *addon.Run) bool { return run.Git == o }) ||
			slices.ContainsFunc(t.model.Runs, func(run *input.Run) bool { return reads(run, o) })
		if o == engine || !ofRun && !bytes.Contains(named, []byte(address.URL)) {
			continue
		}
		if commits[o.Name], _, err = t.branch(ctx, o); err == nil && commits[o.Name] == "" {
			err = gone(o, "") // nothing here would push to it, and the engine would wait for it
		}
		if err != nil {
			return err
		}
		plain, repositories = append(plain, t.entry(o, false, false)), append(repositories, t.entry(o, false, true))
	}
	if len(added) > 0 {
		e := fail.New("engine.added", "%d engine files of %s are only in Git. Their applications are handed over too.", len(added), t.Target.ID())
		for _, one := range added {
			e.Detail = append(e.Detail, text(asMap(one)["name"]))
		}
		t.note(e)
	}

	inputs := t.standing(c)
	inputs["cluster"], inputs["applications"], inputs["repositories"] = in{"name": c.name}, applications, plain
	rendered, err := t.own().call(ctx, "render", inputs)
	if err != nil {
		return err
	}
	inputs["cluster"], inputs["applications"], inputs["repositories"], inputs["commits"] = c.input(), t.applications, repositories, commits
	for _, run := range tries { // with the first thing of the group, the look does not say `again` any more (GROUPS-11)
		if r, _ := t.record(run.ID); owned(r) {
			if err := t.back(run.ID, true); err != nil {
				return err
			}
		}
	}
	if err := t.own().do(ctx, "create", inputs, c); err != nil {
		return err
	}
	compared, err := t.own().call(ctx, "compare", inputs, c)
	if err != nil {
		return err
	}
	if err := differs(compared); err != nil {
		return err
	}
	push := handover.Push{Parts: map[string]map[string][]byte{}}
	for name, content := range asMap(rendered.Outputs["files"]) {
		push.Parts[name] = map[string][]byte{name: []byte(text(content))}
	}
	for _, run := range tries { // from the push on, an engine that works already can have it (DESTROY-84)
		push.Runs = append(push.Runs, run.ID)
		if err := t.change(run.ID, func(r *store.Record) { r.Offered = true }); err != nil {
			return err
		}
	}
	if commits[engine.Name], err = t.push(ctx, engine, push); err != nil {
		return err
	}
	return t.own().do(ctx, "activate", inputs, c)
}

// takes says whether the engine still has to take a run over. That of the primary takes a workload (GROUPS-9), once more when
// its root is lost (GROUPS-11).
func (t *try) takes(run *input.Run, inGit bool) bool {
	return run.Primary() == t.Target && (!inGit || t.roots[run.Target.ID()].again)
}

// offers gives the applications of runs as the engine of their cluster gets them, those that only Git has, and the commit
// on the branch of its repository. others are those of its group on another member.
func (t *try) offers(ctx context.Context, runs []*addon.Run) (commit string, applications, added, others []any, err error) {
	commit, files, err := t.branch(ctx, t.model.Object("GitRepository", t.Object.Text("spec.repositoryRef")))
	if err != nil {
		return "", nil, nil, nil, err
	}
	careful := handover.Careful(t.model, func(id string) []string { r, _ := t.record(id); return r.Needs })
	applications, err = handover.Applications(runs, careful, files, func(run *addon.Run, s *definition.Step) (any, error) { return run.Applied(ctx, s) })
	if err != nil {
		return "", nil, nil, nil, err
	}
	added, others, err = handover.Added(t.model, t.Target, files)
	return commit, applications, added, others, err
}

// differs refuses the hand-over when the engine would change anything (HANDOVER-7, ENGINE-68).
func differs(compared *call.Result) error {
	found, _ := compared.Outputs["differences"].([]any)
	if len(found) == 0 {
		return nil
	}
	e := fail.New("handover.differs", "The engine would change what Bootwright installed, in %d places.", len(found))
	for _, one := range found {
		d, _ := one.(in)
		line := fmt.Sprintf("%v: %v", d["application"], d["message"])
		if d["object"] != nil {
			line = fmt.Sprintf("%v: %v: %v", d["application"], d["object"], d["message"])
		}
		if d["path"] != nil {
			line += fmt.Sprintf(" (%v: %v on the cluster, %v in Git)", d["path"], d["cluster"], d["git"])
		}
		e.Detail = append(e.Detail, line)
	}
	return e
}

// entry gives a repository as the calls of an engine get it. login is false for a pure one.
func (t *try) entry(o *input.Object, engine, login bool) in {
	r, read, _ := t.address(o)
	entry := r.Input(engine)
	if login {
		user, password := userOf(read)
		entry["login"] = in{"username": user, "password": call.Private{Value: password, Hide: call.Always}}
	}
	return entry
}

// installer is the binding whose add-on installs an engine or a Git server.
func (t *try) installer() *input.Object {
	return t.model.Object("AddonBinding", t.Object.Text("spec.addonBindingRef"))
}

// namespace is where the engine or the Git server runs in a cluster, as its add-on says (ENGINE-5, GIT-4).
func (t *try) namespace(target *input.Object) any {
	r, _ := t.record(input.UnitID(t.installer(), target))
	return r.Facts["namespace"]
}

// takenOver looks at each run once more, and then notes that Git owns it (HANDOVER-8, HANDOVER-9).
func (t *try) takenOver(ctx context.Context) error {
	runs := t.forGit(t.takes)
	for _, run := range runs {
		err := t.settled(ctx, run.ID, func() error {
			found, err := run.readAddon(ctx)
			if err == nil && found.Answer != "present" {
				err = fail.New("handover.not-ready", "After the hand-over, %s does not stand any more: %v.", run.ID, notPresent(found))
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, run := range runs {
		err := t.change(run.ID, func(r *store.Record) {
			if r.Offered = false; r.HandedOver.IsZero() { // a workload that went through it once more was one of Git all the time
				r.HandedOver = now()
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Settle is the time between two looks at what does not stand, or gives no answer, right after the hand-over.
var Settle = time.Minute

// settled gives a unit three looks right after the hand-over. More of them could lock an account whose login is refused.
func (t *try) settled(ctx context.Context, unit string, look func() error) error {
	for left := 2; ; left-- {
		err := look()
		if code := fail.Code(err); left == 0 || code != "handover.not-ready" && code != "safety.unknown" {
			return err
		}
		t.step("Waiting: " + unit + " stands")
		select {
		case <-time.After(Settle):
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// standing are the inputs of `read` and `remove`. Only at the end of a flow is it known which applications must be there.
func (t *try) standing(c *cluster) in {
	inputs, group := in{"cluster": c.input(), "namespace": t.namespace(t.Target), "applications": append([]any{}, t.applications...)}, t.group
	for _, run := range t.model.Runs { // the root of a group comes with its first workload
		r, _ := t.record(run.ID())
		now := func(one any) bool { return asMap(one)["group"] == run.Target.Name }
		if group == "" && run.Target != t.Target && run.Primary() == t.Target && (r.Offered || !r.HandedOver.IsZero() || slices.ContainsFunc(t.applications, now)) {
			group = run.Target.ID()
		}
	}
	if group == "" {
		return inputs
	}
	about, m := in{"name": strings.TrimPrefix(group, "ClusterGroup/"), "mark": t.mark(group)}, t.model
	if t.asRecorded { // what placed the root went before
		m = nil
	}
	if placed := plan.Placing(m, t.known(), group) != ""; placed && t.cleans { // what the group has here stays (GROUPS-13)
		return inputs
	} else if placed {
		about["placed"] = true
	}
	inputs["group"] = about
	return inputs
}

func (t *try) readEngine(ctx context.Context) (*call.Result, error) {
	c, err := t.cluster(ctx, t.Target)
	if err != nil {
		return nil, err
	}
	return t.own().call(ctx, "read", t.standing(c), c)
}

// removeEngine takes the engine away. Then Git owns no add-on of the cluster any more (ENGINE-77). The records say so
// before: the next engine must get all of them, also when this command is killed in the middle.
func (t *try) removeEngine(ctx context.Context) error {
	c, err := t.cluster(ctx, t.Target)
	if err == nil {
		err = t.takenBack(true)
	}
	if err == nil {
		err = t.own().do(ctx, "remove", t.standing(c), c)
	}
	if err == nil {
		err = t.takenBack(false)
	}
	return err
}

// takenBack notes that no run of the cluster is handed over any more, and whether the engine can still have them.
func (t *try) takenBack(offered bool) error {
	for _, run := range t.model.Runs {
		if r, _ := t.record(run.ID()); run.Primary() != t.Target || r.HandedOver.IsZero() && !r.Offered {
			continue
		}
		if err := t.back(run.ID(), offered); err != nil {
			return err
		}
	}
	return nil
}

func (t *try) back(run string, offered bool) error {
	return t.change(run, func(r *store.Record) { takeBack(r, offered) })
}

// inGit says whether Git owns a run and has its content.
func inGit(r store.Record) bool { return !r.HandedOver.IsZero() && !r.Offered }

// owned says whether Git owns a workload.
func owned(r store.Record) bool {
	return strings.Contains(r.Unit, " on ClusterGroup/") && !r.HandedOver.IsZero()
}

// takeBack notes that a run has to be handed over again. offered says that an engine can have it already. A workload stays one
// of Git until it goes itself (GROUPS-10): it only goes through the hand-over once more, where the look finds its root.
func takeBack(r *store.Record, offered bool) {
	if owned(*r) {
		offered = true
	} else {
		r.HandedOver = time.Time{}
	}
	r.Offered = offered
}
