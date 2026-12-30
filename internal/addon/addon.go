package addon

import (
	"context"
	"io/fs"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
)

// Run is one add-on on one target.
type Run struct {
	*input.Run
	Values     map[string]any // each value input that has a value, also one that `from` names
	Facts      map[string]any // of the target
	Root       map[string]any // what the root reads that a step of it places (ADDONS-47), or nil
	Git        *input.Object  // its GitRepository; nil without `gitOps`
	Repository fs.FS          // the folder of this one in `gitops-repos/`
	Manager    string         // the field manager for content that goes to Git (ADDONS-31), or empty

	Build   fs.FS         // the files of the build, for the programs of extensions
	Mark    string        // the owner mark
	Cluster *kube.Cluster // the target, or the primary of a workload; nil when the target is no cluster
	// Members are the clusters that have an object of the run, by their ID: the target, or the members of a workload that get
	// its Secrets, and one that only still has some (GROUPS-7).
	Members map[string]*kube.Cluster
	Tools   Tools
	Last    store.Record // of the last try: its Steps and Objects count
}

// Tools are the paths of the two programs that render, and a folder for the copies that they work on. An empty Work is
// that of the system.
type Tools struct{ Kustomize, Helm, Work string }

// Keeper is what the caller does for a run. Objects and Done return when the record is on the disk.
type Keeper struct {
	// Step says what the run does now.
	Step func(text string)
	// Objects gets all objects for the record: before the first write of a step, after each write with its UID, and
	// after a deletion (ADDONS-34).
	Objects func(all []store.Object) error
	// Lost gets what goes with the objects that Apply deletes, as Drops gives it: once before the first effect, also when
	// that is nothing. A second time only when something goes with an object that a later step took out of the content. An
	// error stops the deletion (SAFETY-88).
	Lost func(lost []string) error
	// Done says that a step ended well.
	Done func(step string) error
	// Program is one call of a program step. Every output is kept when it returns (CALLS-17).
	Program func(ctx context.Context, p Program) (*call.Result, error)
	// Secret gives the parts of a secret input, or of a secret output of an earlier step. Only Input, or Step and
	// Output, count.
	Secret func(from definition.PlacedSecret) (map[string][]byte, error)
	// New says for Connect whether the value of a secret input comes from a unit that is new, or whether the member that gets
	// it is one: that has none of them (BUILD-22). Only a workload names a member.
	New func(input, member string) bool
}

// Program is one call of a program step. The caller adds the login of the cluster, the objects, the Secrets and the
// hosts.
type Program struct {
	Step      *definition.Step
	Operation string         // `program`, `read` or `remove`
	Inputs    map[string]any // `values`, `objects`, `config` and `target`
	Limit     time.Duration
}

// New fills in what the input says about a run. repositories is the input repository. facts gives the facts of an
// object or of another run by its ID.
func New(model *input.Model, run *input.Run, repository fs.FS, facts func(id string) map[string]any) *Run {
	r := &Run{Run: run, Values: map[string]any{}, Facts: facts(run.Target.ID())}
	for name, in := range run.Inputs {
		value := in.Value
		if in.From != nil {
			value = facts(in.From.ID())[in.Output]
		}
		if in.Group == "values" && value != nil {
			r.Values[name] = value
		}
	}
	if group := run.Places(); group != nil {
		r.Root = model.RootOf(group)
	}
	if r.Git = model.Object("GitRepository", run.Binding.Text("spec.gitOps.repositoryRef")); r.Git != nil {
		r.Repository, _ = fs.Sub(repository, "gitops-repos/"+r.Git.Name)
	}
	for _, engine := range model.Objects("GitOpsEngine") {
		if i := engine.Implementation("GitOpsEngine"); i != nil && slices.Contains(model.Targets(engine), run.Target.StandsFor()[0]) {
			r.Manager = i.FieldManager
		}
	}
	return r
}

// InGit gives the steps whose content goes to Git at the hand-over (ENGINE-61).
func (r *Run) InGit() []*definition.Step {
	return slices.DeleteFunc(slices.Clone(r.Addon.Flow), func(s *definition.Step) bool { return !r.inGit(s) })
}

func (r *Run) inGit(s *definition.Step) bool {
	return s.K8s != nil && !s.K8s.KeepOutOfGit && r.Git != nil
}

// Path gives the folder that the application of a step reads, in the repository.
func (r *Run) Path(s *definition.Step) string {
	switch {
	case !ofOperator(s):
		return r.Folder() + "/clusters/" + r.Target.Name + "/" + s.Name
	case r.Binding.Get("spec.gitOps.perCluster") == true:
		return r.Folder() + "/clusters/" + r.Target.Name
	}
	return r.Folder()
}

func (r *Run) common(s *definition.Step) string { return r.Folder() + "/common/" + s.Name }

// Folders gives the folders of a step in the repository: each one is taken or generated as a whole (GIT-32).
func (r *Run) Folders(s *definition.Step) []string {
	if ofOperator(s) {
		return []string{r.Folder()}
	}
	return []string{r.common(s), r.Path(s)}
}

// ofOperator says whether people wrote the content of a step, and only the engine applies it.
func ofOperator(s *definition.Step) bool { return s.K8s != nil && s.K8s.Source == "repository" }

// Limit is how long a step may take.
func Limit(s *definition.Step) time.Duration {
	if d, err := time.ParseDuration(s.Timeout); err == nil && d > 0 {
		return d
	}
	return 15 * time.Minute
}
