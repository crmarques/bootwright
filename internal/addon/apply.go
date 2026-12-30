package addon

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/yamltext"
)

const ownManager = "bootwright"

// try is a run while it works.
type try struct {
	*Run
	Keeper
	stands  bool                      // the add-on is finished, and only its links are made once more
	objects []store.Object            // what the record names now, in the order of the steps
	wanted  map[string][]store.Object // the objects of each step: first as rendered before any effect, then as applied
}

// Apply goes through all steps from the first one (ADDONS-41), and gives the outputs of the add-on that are no secret.
func (r *Run) Apply(ctx context.Context, k Keeper) (map[string]any, error) {
	// Every step is rendered before anything changes. So a mistake in the last one shows now, and it is known which
	// objects of the last try nobody wants any more.
	t, err := r.start(ctx, k)
	if err == nil {
		err = within(ctx, r.Addon.Flow[0], t.absent)
	}
	if err == nil {
		err = t.appeared(ctx)
	}
	if err == nil {
		err = t.drop(ctx, t.wants, true)
	}
	if err != nil {
		return nil, err
	}
	outputs := map[string]map[string]any{}
	for _, s := range r.Addon.Flow {
		err := within(ctx, s, func(ctx context.Context) error {
			var err error
			outputs[s.Name], err = t.step(ctx, s)
			return err
		})
		if made := t.appeared(ctx); err == nil {
			err = made
		}
		if err == nil {
			err = t.Done(s.Name)
		}
		if err != nil {
			return nil, err
		}
	}
	// What another step has now, and what a chart does not give any more since an earlier step changed the cluster.
	applied := func(o store.Object) bool { return has(t.wanted[o.Step], o) }
	return r.Given(outputs), t.drop(ctx, applied, false)
}

// Connect makes the links of a finished add-on once more: it runs its programs and places the Secrets that can have a new
// value, each step behind the one before it (BUILD-22). Git or a person can have changed all else. So it only waits until
// that is ready. It gives the same as Apply.
func (r *Run) Connect(ctx context.Context, k Keeper) (map[string]any, error) {
	t, outputs := &try{r, k, true, slices.Clone(r.Last.Objects), map[string][]store.Object{}}, map[string]map[string]any{}
	for _, s := range r.Addon.Flow {
		err := within(ctx, s, func(ctx context.Context) (err error) {
			if s.Program == nil && !slices.ContainsFunc(t.places(s), func(cluster string) bool { return len(t.toWrite(s, cluster)) > 0 }) {
				return t.wait(ctx, s, t.checks(s))
			}
			if t.wanted[s.Name], err = t.names(ctx, s); err != nil {
				return err
			}
			outputs[s.Name], err = t.step(ctx, s)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return r.Given(outputs), nil
}

// start gives a try that knows which objects each step will have.
func (r *Run) start(ctx context.Context, k Keeper) (*try, error) {
	t := &try{r, k, false, slices.Clone(r.Last.Objects), map[string][]store.Object{}}
	for _, s := range r.Addon.Flow {
		err := within(ctx, s, func(ctx context.Context) (err error) { t.wanted[s.Name], err = t.names(ctx, s); return err })
		if err != nil {
			return nil, err
		}
	}
	return t, nil
}

// wants says whether any step has an object.
func (t *try) wants(o store.Object) bool {
	return has(slices.Concat(slices.Collect(maps.Values(t.wanted))...), o)
}

// within gives a step its time. An interrupt of the caller counts more than what went wrong because of it.
func within(ctx context.Context, s *definition.Step, work func(context.Context) error) error {
	short, cancel := context.WithTimeout(ctx, Limit(s))
	defer cancel()
	err := work(short)
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fail.New("addons.not-ready", "The step `%s` did not end within %s.", s.Name, Limit(s))
	}
	return err
}

// names gives the objects that a step will have.
func (t *try) names(ctx context.Context, s *definition.Step) (names []store.Object, err error) {
	var objects []kube.Object
	if s.K8s != nil && !ofOperator(s) {
		if objects, err = t.content(ctx, s, t.Secret); err != nil {
			return nil, err
		}
	}
	for _, cluster := range t.places(s) {
		for _, o := range objects {
			names = append(names, recorded(s, cluster, kube.RefOf(o), nil))
		}
		for _, p := range t.toPlace(s) {
			secret := kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: p.Namespace, Name: p.Name}
			names = append(names, recorded(s, cluster, namespace(p.Namespace), nil), recorded(s, cluster, secret, nil))
		}
	}
	return names, nil
}

// Places gives the clusters that get the objects of a step, as these name them. A workload has its Secrets on every member,
// and everything else on the primary (GROUPS-7). Any other run has only its target, which no object names.
func Places(run *input.Run, s *definition.Step) (all []string) {
	if run.Target.Kind.Name != "ClusterGroup" {
		return []string{""}
	}
	for i, member := range run.Target.StandsFor() {
		if i == 0 || s.Secrets != nil {
			all = append(all, member.ID())
		}
	}
	return all
}

// places is Places without a member that was left out.
func (r *Run) places(s *definition.Step) []string {
	all := Places(r.Run, s)
	return append(all[:1:1], slices.DeleteFunc(all[1:], func(id string) bool { return r.Members[id] == nil })...)
}

// on gives the cluster that has an object.
func (r *Run) on(o store.Object) *kube.Cluster {
	if o.Cluster == "" {
		return r.Cluster
	}
	return r.Members[o.Cluster]
}

// toPlace gives the Secrets of a step with their names, without an optional one that the binding does not give.
func (r *Run) toPlace(s *definition.Step) []definition.PlacedSecret {
	all := slices.DeleteFunc(slices.Clone(s.Secrets), func(p definition.PlacedSecret) bool { return p.Input != "" && r.Inputs[p.Input] == nil })
	for i, p := range all {
		if p.NameFrom != "" { // ADDONS-46
			all[i].Name = fmt.Sprint(r.Values[p.NameFrom])
		}
	}
	return all
}

// toWrite gives those of toPlace that this try writes to a cluster. For a finished add-on, they come from a step of it or from
// a new unit, or the cluster is a new member.
func (t *try) toWrite(s *definition.Step, cluster string) []definition.PlacedSecret {
	return slices.DeleteFunc(t.toPlace(s), func(p definition.PlacedSecret) bool { return t.stands && p.Input != "" && !t.New(p.Input, cluster) })
}

func namespace(name string) kube.Ref {
	return kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: name}
}

// existing gives the entry of an object that a product or the cluster makes, or nil (ADDONS-29).
func existing(ref kube.Ref, steps ...*definition.Step) *definition.Existing {
	for _, s := range steps {
		if s.K8s == nil {
			continue
		}
		for i, one := range s.K8s.Existing {
			if kube.Ref(one.Resource).Same(ref) {
				return &s.K8s.Existing[i]
			}
		}
	}
	return nil
}

// isClaim says whether an object of a content stands for data: it is made when it is missing, else taken as it is, and never
// deleted (ADDONS-48).
func isClaim(ref kube.Ref) bool { return ref.APIVersion == "v1" && ref.Kind == "PersistentVolumeClaim" }

// fromRun says whether an entry of the record is that of an object which a product makes because of the run.
func (r *Run) fromRun(o store.Object) bool {
	return slices.ContainsFunc(r.Addon.Flow, func(s *definition.Step) bool {
		entry := existing(refOf(o), s)
		return s.Name == o.Step && entry != nil && entry.FromRun
	})
}

// absent proves that nobody else has what a product will make because of this run, and names it in the record without a
// UID. So one that is there later was made because of the run, also when the run is cut in between (ADDONS-29).
func (t *try) absent(ctx context.Context) error {
	all := slices.Clone(t.objects)
	for _, s := range t.Addon.Flow {
		var foreign []string
		for _, one := range t.wanted[s.Name] {
			if !t.fromRun(one) || slices.ContainsFunc(t.objects, func(o store.Object) bool { return o.Step == s.Name && same(o, one) }) {
				continue
			}
			if live, err := t.get(ctx, one); err != nil {
				return err
			} else if live != nil {
				foreign = append(foreign, one.Title())
			}
			all = append(all, one)
		}
		if foreign != nil {
			return isForeign(s.Name, foreign, false)
		}
	}
	if len(all) == len(t.objects) {
		return nil
	}
	t.objects = all
	return t.Objects(slices.Clone(all))
}

// appeared records the UID of what a product made until now because of the run, and of a volume claim that a cut try made. What
// this look does not see is seen later.
func (t *try) appeared(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for i, o := range t.objects {
		if o.UID != "" || !t.fromRun(o) && !isClaim(refOf(o)) {
			continue
		}
		if live, _ := t.get(ctx, o); live != nil {
			t.objects[i].UID = kube.Text(live, "metadata.uid")
			if err := t.Objects(slices.Clone(t.objects)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *try) step(ctx context.Context, s *definition.Step) (map[string]any, error) {
	var outputs map[string]any
	var err error
	switch {
	case ofOperator(s): // ADDONS-42
		_, err = t.Files(s, nil)
	case s.K8s != nil:
		manager := ownManager
		if t.inGit(s) && t.Manager != "" {
			manager = t.Manager
		}
		err = t.write(ctx, s, manager, func(string) ([]kube.Object, error) { return t.content(ctx, s, t.Secret) })
	case s.Secrets != nil:
		err = t.write(ctx, s, ownManager, func(cluster string) ([]kube.Object, error) { return t.placed(ctx, s, cluster) })
	default:
		t.Step(fmt.Sprintf("%s: runs `%s`", s.Name, s.Program.Path))
		var result *call.Result
		if result, err = t.Program(ctx, t.program(ctx, s, "program")); err == nil {
			outputs = result.Outputs
		}
	}
	if err == nil {
		err = t.wait(ctx, s, t.checks(s))
	}
	return outputs, err
}

// program makes the call of a program step, with the time that is left.
func (r *Run) program(ctx context.Context, s *definition.Step, operation string) Program {
	objects, config := map[string]any{}, s.Program.Config
	for name, in := range r.Inputs {
		if in.Group == "objects" && in.Object != nil {
			objects[name] = in.Object.ID()
		}
	}
	if config == nil {
		config = map[string]any{}
	}
	p := Program{Step: s, Operation: operation, Limit: Limit(s),
		Inputs: map[string]any{"values": r.Values, "objects": objects, "config": config, "target": r.Target.ID()}}
	if end, ok := ctx.Deadline(); ok {
		p.Limit = time.Until(end)
	}
	return p
}

// Given gives the outputs of the capabilities that are no secret. outputs has those of the programs, by step.
func (r *Run) Given(outputs map[string]map[string]any) map[string]any {
	given := map[string]any{}
	for _, c := range r.Addon.Delivers {
		for _, o := range c.Outputs {
			if about, _ := r.Addon.Output(o.Name); about.Type != "value" {
				continue
			}
			value := any(o.Value)
			if o.Input != "" {
				value = r.Values[o.Input]
			} else if o.Step != "" {
				value = outputs[o.Step][o.Output]
			}
			if value != nil {
				given[o.Name] = value
			}
		}
	}
	return given
}

// Kept gives the same from the outputs of a record. So one that repeats an input has the value of now.
func (r *Run) Kept(record map[string]any) map[string]any {
	outputs := map[string]map[string]any{}
	for name, value := range record {
		step, output, _ := strings.Cut(name, "/")
		if outputs[step] == nil {
			outputs[step] = map[string]any{}
		}
		outputs[step][output] = value
	}
	return r.Given(outputs)
}

// kubernetesTypes are those of specs/trust/secrets.md. Any other one is `Opaque`.
var kubernetesTypes = map[string]string{"usernamePassword": "kubernetes.io/basic-auth", "tlsCertificate": "kubernetes.io/tls",
	"sshKeyPair": "kubernetes.io/ssh-auth", "dockerConfigJson": "kubernetes.io/dockerconfigjson"}

// placed makes the objects of a `secrets` step for a cluster: each Secret, and before it its Namespace when that is missing
// or ours (ADDONS-35, ADDONS-36).
func (t *try) placed(ctx context.Context, s *definition.Step, cluster string) ([]kube.Object, error) {
	var spaces, objects []kube.Object
	asked := map[string]bool{}
	for _, p := range t.toWrite(s, cluster) {
		if ref := namespace(p.Namespace); !asked[p.Namespace] {
			asked[p.Namespace] = true
			space := recorded(s, cluster, ref, nil)
			live, err := t.get(ctx, space)
			if err != nil {
				return nil, err
			}
			// One that a product made is ours by its UID, and still gets no mark. That of a finished add-on can belong to Git,
			// when the record names it.
			if live == nil || !(t.stands && has(t.objects, space)) && t.owns(space, live) && (hasMark(live, t.Mark) || existing(ref, t.Addon.Flow...) == nil) {
				spaces = append(spaces, kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": p.Namespace}})
			}
		}
		parts, err := t.Secret(p)
		if err != nil {
			return nil, err
		}
		kind := kubernetesTypes[t.secretType(p)]
		if p.Key != "" {
			if len(parts) != 1 {
				return nil, fail.New("addons.invalid", "The step `%s`: `key` for the Secret `%s` needs a value with a single part.", s.Name, p.Name)
			}
			for _, value := range parts {
				kind, parts = "", map[string][]byte{p.Key: value}
			}
		}
		if kind == "" {
			kind = "Opaque"
		}
		data := map[string]any{}
		for name, value := range parts {
			data[name] = base64.StdEncoding.EncodeToString(value)
		}
		objects = append(objects, kube.Object{"apiVersion": "v1", "kind": "Secret", "type": kind, "data": data,
			"metadata": map[string]any{"name": p.Name, "namespace": p.Namespace}})
	}
	return append(spaces, objects...), nil
}

func (r *Run) secretType(p definition.PlacedSecret) string {
	for _, in := range r.Addon.Inputs.Secrets {
		if in.Name == p.Input {
			return in.Type
		}
	}
	for _, s := range r.Addon.Flow {
		if s.Name == p.Step && s.Program != nil {
			for _, o := range s.Program.Outputs {
				if o.Name == p.Output {
					return o.Type
				}
			}
		}
	}
	return ""
}

// write applies the objects of a step, which content gives for each cluster.
func (t *try) write(ctx context.Context, s *definition.Step, manager string, content func(cluster string) ([]kube.Object, error)) error {
	var objects []kube.Object
	var named []store.Object
	for _, cluster := range t.places(s) {
		all, err := content(cluster)
		if err != nil {
			return err
		}
		for _, o := range all {
			objects, named = append(objects, o), append(named, recorded(s, cluster, kube.RefOf(o), nil))
		}
	}
	t.Step(fmt.Sprintf("%s: applies %d objects", s.Name, len(objects)))
	var foreign []string
	marked := false
	for i, o := range named { // ADDONS-28
		live, err := t.get(ctx, o)
		if err != nil {
			return err
		}
		if live != nil && !o.Existing && existing(refOf(o), s) == nil && !t.owns(o, live) {
			foreign, marked = append(foreign, o.Title()), marked || hasMark(live, t.Mark)
		}
		named[i].UID = kube.Text(live, "metadata.uid")
	}
	if foreign != nil {
		return isForeign(s.Name, foreign, marked)
	}
	t.wanted[s.Name] = slices.Clone(named)
	if err := t.record(s.Name, named); err != nil {
		return err
	}
	var crds []check
	for i, o := range objects {
		if rank(o) == 2 {
			if err := t.wait(ctx, s, crds); err != nil {
				return err
			}
			crds = nil
		}
		if err := t.writeOne(ctx, s, o, &named[i], manager); err != nil {
			return err
		}
		if rank(o) == 1 {
			crds = append(crds, check{kube.RefOf(o), func(o kube.Object) string { return kube.Condition(o, "Established", "True") }})
		}
	}
	return t.wait(ctx, s, crds)
}

// isForeign refuses objects that the record does not name. marked says that one has the mark of this run (SAFETY-83).
func isForeign(step string, names []string, marked bool) error {
	e := fail.New("safety.foreign", "The step `%s` needs %s, which is there already and does not belong to this add-on.", step, names[0])
	if marked {
		e = fail.New("safety.foreign", "The step `%s` needs %s, which is there already with the mark of this context, but no record knows it.", step, names[0])
		e.Next = "Look whether a former export of this context knows it, and export what the context has now before you import that one. Only when nobody needs the object, delete it."
	}
	e.Detail = names[1:]
	return e
}

// recorded gives an object of a step for the record. live is nil when it is not there.
func recorded(s *definition.Step, cluster string, ref kube.Ref, live kube.Object) store.Object {
	entry := existing(ref, s)
	return store.Object{Step: s.Name, Cluster: cluster, APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name,
		UID: kube.Text(live, "metadata.uid"), Existing: entry != nil && !entry.FromRun || entry == nil && isClaim(ref)}
}

// record names objects of a step in the record before they are written (ADDONS-34). What the record has besides stays, in
// the order of the flow and of ADDONS-30: a removal goes backwards, and a Namespace is the last to go.
func (t *try) record(step string, named []store.Object) error {
	rest := slices.DeleteFunc(slices.Clone(t.objects), func(old store.Object) bool {
		return old.Step == step && has(named, old)
	})
	t.objects = append(slices.Clone(named), rest...)
	at := func(o store.Object) int {
		return slices.IndexFunc(t.Addon.Flow, func(s *definition.Step) bool { return s.Name == o.Step })
	}
	kind := func(o store.Object) int { return rank(kube.Object{"apiVersion": o.APIVersion, "kind": o.Kind}) }
	slices.SortStableFunc(t.objects, func(a, b store.Object) int { return cmp.Or(at(a)-at(b), kind(a)-kind(b)) })
	return t.Objects(slices.Clone(t.objects))
}

// writeOne makes one object as declared, and records its UID.
func (t *try) writeOne(ctx context.Context, s *definition.Step, o kube.Object, named *store.Object, manager string) error {
	ref, cluster := kube.RefOf(o), t.on(*named)
	ofProduct := existing(ref, s) != nil
	claim := !ofProduct && isClaim(ref)
	keep := func(uid string) error {
		if named.UID == uid {
			return nil
		}
		named.UID = uid
		at := slices.IndexFunc(t.objects, func(o store.Object) bool { return o.Step == s.Name && same(o, *named) })
		t.objects[at].UID = uid
		return t.Objects(slices.Clone(t.objects))
	}
	err := kube.Retry(ctx, func() error {
		live, err := cluster.Get(ctx, ref) // right before each effect (SAFETY-1)
		if err != nil {
			return err
		}
		uid := kube.Text(live, "metadata.uid")
		switch {
		case live == nil && ofProduct:
			return kube.NotYet("the cluster has not made it yet")
		case kube.Text(live, "metadata.deletionTimestamp") != "":
			return kube.NotYet("it is on its way out: " + finalizers(live))
		case live != nil && !ofProduct && !claim && !t.owns(*named, live):
			return isForeign(s.Name, []string{named.Title()}, hasMark(live, t.Mark))
		}
		// An object that is made now must not be taken for the one that the record knew.
		if err := keep(uid); err != nil || claim && live != nil {
			return err
		}
		if live, err = cluster.Apply(ctx, t.marked(o, uid, ofProduct || claim), manager); err != nil {
			return err
		}
		return keep(kube.Text(live, "metadata.uid"))
	})
	return refusal(named.Title(), err)
}

// marked gives the object that is sent: with the owner mark (ADDONS-32), but not when it is unowned, and with the UID of
// the one that it changes. Without one, it may only make a new object. No object ever has the version 1, so with it
// the API refuses to change one that appeared after the look (SAFETY-1).
func (t *try) marked(o kube.Object, uid string, unowned bool) kube.Object {
	o = maps.Clone(o)
	metadata := maps.Clone(o["metadata"].(map[string]any))
	if uid != "" {
		metadata["uid"] = uid
	} else {
		metadata["resourceVersion"] = "1"
	}
	if !unowned {
		labels, _ := metadata["labels"].(map[string]any)
		labels = maps.Clone(labels)
		if labels == nil {
			labels = map[string]any{}
		}
		labels[call.OwnerLabelName] = call.OwnerLabel(t.Mark)
		metadata["labels"] = labels
	}
	o["metadata"] = metadata
	return o
}

// owns says whether a live object belongs to this run: the record names it. A mark alone proves nothing, except for what a
// `secrets` step of a workload writes: that is on each member, also when the record is gone (SAFETY-83).
func (t *try) owns(o store.Object, live kube.Object) bool {
	onEach := func(s *definition.Step) bool { return s.Secrets != nil && has(t.wanted[s.Name], o) }
	return slices.ContainsFunc(t.objects, func(one store.Object) bool { return !one.Existing && same(one, o) && t.is(one, live) }) ||
		o.Cluster != "" && hasMark(live, t.Mark) && slices.ContainsFunc(t.Addon.Flow, onEach)
}

func hasMark(o kube.Object, mark string) bool {
	labels, _ := yamltext.Lookup(o, "metadata.labels")
	all, _ := labels.(map[string]any)
	return all[call.OwnerLabelName] == call.OwnerLabel(mark)
}

func refOf(o store.Object) kube.Ref {
	return kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name}
}

// same says whether two entries are for one object, also when two steps have it.
func same(a, b store.Object) bool { return a.Cluster == b.Cluster && refOf(a).Same(refOf(b)) }

func has(all []store.Object, o store.Object) bool {
	return slices.ContainsFunc(all, func(one store.Object) bool { return same(one, o) })
}

func (r *Run) get(ctx context.Context, o store.Object) (live kube.Object, err error) {
	err = kube.Retry(ctx, func() error { live, err = r.on(o).Get(ctx, refOf(o)); return err })
	return live, refusal(o.Title(), err)
}

// Follow gives an object of a workload on the primary of now, with its UID there, because a person moved the workload
// (GROUPS-12). Without a UID it is not there, and Read says so.
func Follow(ctx context.Context, o store.Object, primary string, on *kube.Cluster) (store.Object, error) {
	o.Cluster = primary
	err := kube.Retry(ctx, func() error {
		live, err := on.Get(ctx, refOf(o))
		o.UID = kube.Text(live, "metadata.uid")
		return err
	})
	return o, refusal(o.Title(), err)
}

const theCluster = "The cluster"

// refusal makes an error for the operator from an answer of the API about a thing. Any other error stays as it is.
func refusal(what string, err error) error {
	answer, ok := errors.AsType[*kube.Error](err)
	if !ok {
		return err
	}
	switch {
	case answer.Reason == "NotYet":
		return fail.New("addons.not-ready", "%s: the time limit passed: %s.", what, answer.Message)
	case answer.Status == 0 || answer.Status == 401: // SAFETY-3
		return fail.New("safety.unknown", "%s: %s.", what, answer.Message)
	}
	return fail.New("addons.refused", "%s: the cluster refuses it: %s.", what, strings.TrimSuffix(answer.Message, "."))
}

// check is one that must hold on the live cluster. missing says what is there instead.
type check struct {
	ref     kube.Ref
	missing func(kube.Object) string
}

// checks gives those of `ready`.
func (r *Run) checks(s *definition.Step) []check {
	var checks []check
	for _, one := range s.Ready {
		switch {
		case one.Condition != nil:
			checks = append(checks, check{kube.Ref(one.Condition.Resource), func(o kube.Object) string {
				return kube.Condition(o, one.Condition.Type, one.Condition.Status)
			}})
		case one.Field != nil:
			wanted := one.Field.Values
			if from := one.Field.ValueFrom; from != "" {
				wanted = []string{yamltext.Text(r.Values[from])}
			}
			checks = append(checks, check{kube.Ref(one.Field.Resource), func(o kube.Object) string { return kube.Field(o, one.Field.Path, wanted...) }})
		default:
			checks = append(checks, check{kube.Ref(*one.Exists), func(kube.Object) string { return "" }})
		}
	}
	return checks
}

// open gives each check that does not hold, with what was found.
func (r *Run) open(ctx context.Context, checks []check) ([]string, error) {
	var open []string
	for _, one := range checks {
		live, err := r.Cluster.Get(ctx, one.ref)
		if err != nil {
			return nil, err
		}
		found := "it does not exist"
		if live != nil {
			found = one.missing(live)
		}
		if found != "" {
			open = append(open, one.ref.String()+": "+found)
		}
	}
	return open, nil
}

// wait returns when all checks hold at the same time (ADDONS-38).
func (t *try) wait(ctx context.Context, s *definition.Step, checks []check) error {
	if len(checks) == 0 {
		return nil
	}
	t.Step(fmt.Sprintf("%s: waits until it is ready", s.Name))
	var open []string
	err := kube.Retry(ctx, func() error {
		now, err := t.open(ctx, checks)
		if err != nil {
			return err
		}
		open = now
		return kube.NotYet(strings.Join(now, "; "))
	})
	if answer, ok := errors.AsType[*kube.Error](err); ok && answer.Reason == "NotYet" {
		e := fail.New("addons.not-ready", "The step `%s` was not ready within %s.", s.Name, Limit(s))
		e.Detail = open
		return e
	}
	return refusal(theCluster, err)
}

func finalizers(o kube.Object) string {
	found, _ := yamltext.Lookup(o, "metadata.finalizers")
	if names, _ := found.([]any); len(names) > 0 {
		return "it waits for the finalizers " + strings.Trim(fmt.Sprint(names), "[]")
	}
	return "it has no finalizer"
}
