package build

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

type in = map[string]any

// flow builds the unit. Each function is one row of the table "Flows" in calls.md.
func (t *try) flow(ctx context.Context) error {
	switch t.Object.Kind.Name {
	case "Machine":
		return t.machine(ctx)
	case "KubernetesCluster":
		return t.kubernetes(ctx)
	case "ArtifactServer":
		return t.artifactServer(ctx)
	case "GitServer":
		return t.gitServer(ctx)
	case "GitRepository":
		return t.repository(ctx)
	case "GitOpsEngine":
		return t.engine(ctx)
	case "AddonBinding":
		return t.addon(ctx)
	}
	return t.own().do(ctx, "create", nil)
}

func (t *try) machine(ctx context.Context) (err error) {
	provider, system := t.service("MachineProvider", t.Object), t.service("MachineOS", t.Object)
	if provider.with == nil {
		return nil // others installed it, and `read` proves the login
	}
	if err := provider.do(ctx, "create", t.spread()); err != nil || system.with == nil {
		return err
	}
	p, err := t.publication(t.model.Object("MachineOS", t.Object.Text("spec.os.install.osRef")))
	if err != nil {
		return err
	}
	defer p.remove(ctx, &err)
	inputs := in{}
	for _, name := range []string{"nativeID", "macAddresses"} {
		if value := t.output(name); value != nil {
			inputs[name] = value
		}
	}
	media, err := p.media(ctx, system, inputs)
	if err != nil {
		return err
	}
	if err := provider.insert(ctx, media[t.Object.Name]); err != nil {
		return p.told(ctx, err)
	}
	if err := t.installed(ctx, system, p.report()); err != nil {
		return p.told(ctx, err)
	}
	if err := provider.off(ctx); err != nil {
		return err
	}
	if err := provider.do(ctx, "eject", nil); err != nil {
		return err
	}
	if err := provider.do(ctx, "power", in{"state": "on"}); err != nil {
		return err
	}
	return system.do(ctx, "create", in{"hostKey": t.output("hostKey")})
}

// spread is what `create` of a machine gets from its cluster.
func (t *try) spread() in {
	if spread := plan.Spread(t.model, t.Object); spread != nil {
		return in{"spread": spread}
	}
	return nil
}

// insert puts a medium in and turns the machine on. One hardware controller can serve several machines with one drive, so
// only one of them starts at a time. The next one then finds the medium of the first, and stops (MACHINES-104).
func (s service) insert(ctx context.Context, medium in) error {
	if host := s.model.Object("BareMetalHost", s.object.Text("spec.hardware.hostRef")); host != nil {
		at, _ := url.Parse(host.Text("spec.bmc.address"))
		one, _ := s.drives.LoadOrStore(strings.ToLower(at.Hostname()), &sync.Mutex{})
		drive := one.(*sync.Mutex)
		drive.Lock()
		defer drive.Unlock()
	}
	if err := s.alone(); err != nil {
		return err
	}
	return s.do(ctx, "start", in{"medium": medium})
}

// alone refuses a physical machine that somebody else has recorded too (SAFETY-12). Two contexts can begin with one at the
// same moment. When they come here, both records name it, so at least one of them stops.
func (s service) alone() error {
	if !plan.Physical(s.object) {
		return nil
	}
	r, _ := s.record(s.unit)
	return s.elsewhere(s.object, r.Outputs)
}

// Look is the time between two looks at the power of a machine while its installer works.
var Look = 5 * time.Minute

// installed waits until the installer of a system told its end, or until the machine is off without that (OS-101).
func (t *try) installed(ctx context.Context, system service, report in) error {
	ctx, stop := context.WithCancelCause(ctx)
	beside := *t // with a log of its own, so a failure names that of `wait`
	var looks sync.WaitGroup
	looks.Go(func() {
		if beside.service("MachineProvider", t.Object).dark(ctx) {
			stop(fail.New("os.installer-unfinished", "The machine is off, and its installer did not report an end."))
		}
	})
	err := system.do(ctx, "wait", report)
	stop(nil)
	looks.Wait()
	return err
}

// dark looks until the machine was off twice in a row, or until nothing more can be learned.
func (s service) dark(ctx context.Context) bool {
	for off := 0; off < 2; {
		select {
		case <-time.After(Look):
		case <-ctx.Done():
			return false
		}
		found, err := s.call(ctx, "read", nil)
		if err != nil || !there(found) && !silent(found) {
			return false // a refused login that is repeated locks the account
		}
		if off++; found.Outputs["power"] != "off" {
			off = 0
		}
	}
	return true
}

func there(found *call.Result) bool { return found.Answer == "present" || found.Answer == "partial" }

// Pause is the time between two looks at a machine that turns itself off.
var Pause = 10 * time.Second

// off waits until the installer has turned the machine off. A provider that only gives no answer is asked again. Any
// other answer ends the wait: a refused login that is repeated locks the account.
func (s service) off(ctx context.Context) error {
	for end := time.Now().Add(15 * time.Minute); ; {
		found, err := s.call(ctx, "read", nil)
		if err != nil {
			return err
		}
		switch {
		case there(found) && found.Outputs["power"] == "off":
			return nil
		case !there(found) && (!silent(found) || time.Now().After(end)):
			return notPresent(found)
		case time.Now().After(end):
			return fail.New("build.failed", "The installer ended, but the machine is still on after 15 minutes.")
		}
		select {
		case <-time.After(Pause):
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// silent says whether nothing answered. An extension gives this a code of its own that ends with `.no-answer`.
func silent(found *call.Result) bool {
	if found.Answer != "unknown" {
		return false
	}
	code := found.Reason.Code
	return code == "safety.unknown" || code == "calls.time-limit" || strings.HasSuffix(code, ".no-answer")
}

func (t *try) kubernetes(ctx context.Context) (err error) {
	cluster, members := t.own(), t.members()
	p, err := t.publication(t.Object)
	if err != nil {
		return err
	}
	defer p.remove(ctx, &err)
	media, err := p.media(ctx, cluster, in{"members": t.addresses()})
	if err != nil {
		return err
	}
	err = each(ctx, members, func(m service, ctx context.Context) error {
		found, err := m.stands(ctx)
		if err == nil {
			err = unused(m.object, found) // somebody may use it since its own unit was done
		}
		if err == nil {
			err = m.insert(ctx, media[m.object.Name])
		}
		return err
	})
	if err != nil {
		return p.told(ctx, err)
	}
	inputs := p.report()
	inputs["members"] = t.addresses()
	if inputs["folder"], err = p.private(); err != nil {
		return err
	}
	if err := cluster.do(ctx, "wait", inputs); fail.Code(err) == "calls.medium-not-read" {
		return p.told(ctx, err)
	} else if err != nil { // the installer itself says how far the members came
		return err
	}
	// They stay in until the cluster is complete, because its installer starts a member again from them (MACHINES-107).
	if err := each(ctx, members, service.ejected); err != nil {
		return err
	}
	return cluster.do(ctx, "create", nil)
}

// ejected takes the medium of an install out of a member, when its record has one.
func (s service) ejected(ctx context.Context) error {
	if r, _ := s.record(s.unit); r.Outputs["medium"] == nil {
		return nil
	}
	return s.proven(ctx, "eject", nil)
}

// proven changes a member of a cluster, right after its provider proved that it is the recorded machine. One that is gone
// needs nothing.
func (s service) proven(ctx context.Context, operation string, inputs in) error {
	found, err := s.proved(ctx)
	if err != nil || found.Answer == "absent" {
		return err
	}
	return s.do(ctx, operation, inputs)
}

// proved is what `read` says about a machine right before something changes on it (SAFETY-1).
func (s service) proved(ctx context.Context) (*call.Result, error) {
	found, err := s.call(ctx, "read", nil)
	if err == nil && (found.Answer == "foreign" || found.Answer == "unknown") {
		err = about(s.unit, notPresent(found))
	}
	return found, err
}

// members gives the provider of each member of a cluster.
func (t *try) members() []service {
	var all []service
	for _, machine := range plan.Members(t.model, t.Object) {
		all = append(all, t.service("MachineProvider", machine))
	}
	return all
}

// addresses gives the members with the MAC addresses that their providers gave.
func (t *try) addresses() []any {
	var all []any
	for _, m := range t.members() {
		r, _ := t.record(m.unit)
		all = append(all, in{"machine": m.object.Name, "macAddresses": r.Outputs["macAddresses"]})
	}
	return all
}

// each does the same for all members at once, and lets each one end. An error names the member.
func each(ctx context.Context, members []service, work func(service, context.Context) error) error {
	return parallel.Each(ctx, len(members), func(ctx context.Context, i int) error {
		return about(members[i].unit, work(members[i], ctx)).Err()
	})
}

func (t *try) gitServer(ctx context.Context) error {
	if ofOthers(t.model, t.Object) {
		return nil // the first push proves both logins (GIT-86)
	}
	target := t.model.Targets(t.installer())[0]
	c, err := t.cluster(ctx, target.StandsFor()[0]) // of a workload, the primary (GROUPS-7)
	if err != nil {
		return err
	}
	return t.own().do(ctx, "create", in{"cluster": c.input(), "namespace": t.namespace(target)}, c)
}

// removal takes the unit away: its row of the second table in calls.md. found is what `read` said right before. An
// answer `absent` ends nothing: work can still go on that nobody sees yet (BUILD-16).
func (t *try) removal(ctx context.Context, found *call.Result) error {
	switch kind := t.Object.Kind.Name; {
	case ofOthers(t.model, t.Object): // DESTROY-87
		return nil
	case kind == "AddonBinding":
		return t.removeAddon(ctx)
	case kind == "Machine":
		return t.removeMachine(ctx, found)
	case kind == "KubernetesCluster":
		return t.removeKubernetes(ctx, found)
	case kind == "GitOpsEngine":
		return t.removeEngine(ctx)
	case kind == "ArtifactServer":
		return t.removeArtifactServer(ctx)
	}
	return t.own().do(ctx, "remove", nil)
}

func (t *try) removeMachine(ctx context.Context, found *call.Result) error {
	var inputs in
	switch found.Outputs[systemAnswer] {
	case "unknown":
		inputs = in{"reason": strings.TrimSuffix(found.Reason.Message, ".")}
	case "present", "partial":
		if err := t.service("MachineOS", t.Object).do(ctx, "remove", in{"hostKey": t.output("hostKey")}); err != nil {
			return err
		}
		// The system is gone now. The next look must not take it for one that is only silent, or that stays on its disk.
		if err := t.change(t.ID, func(r *store.Record) { delete(r.Outputs, "hostKey"); delete(r.Outputs, "rootDisk") }); err != nil {
			return err
		}
	}
	return t.service("MachineProvider", t.Object).do(ctx, "remove", inputs) // also without its system (OS-99)
}

func (t *try) removeKubernetes(ctx context.Context, found *call.Result) error {
	if found.Answer == "present" || found.Answer == "partial" { // it shuts the members down from inside
		if err := t.own().do(ctx, "remove", nil); err != nil {
			return err
		}
	}
	members := slices.DeleteFunc(t.members(), func(m service) bool { _, known := t.record(m.unit); return !known }) // `forget` took it
	return each(ctx, members, func(m service, ctx context.Context) error {
		if err := m.alone(); err != nil {
			return err
		}
		if r, _ := t.record(m.unit); text(r.Outputs["started"]) != "" { // MACHINES-106
			if err := m.proven(ctx, "power", in{"state": "off"}); err != nil {
				return err
			}
		}
		if err := m.ejected(ctx); err != nil {
			return err
		}
		if err := m.idle(ctx, true); err != nil { // CLUSTERS-22
			return err
		}
		// The mark of the medium stays: a killed insert can still end, and is ours then too.
		return t.change(m.unit, func(r *store.Record) { delete(r.Outputs, "started") })
	})
}

// idle proves that a machine of a finished removal holds no medium of Bootwright and, when off is set, that it is off.
func (s service) idle(ctx context.Context, off bool) error {
	found, err := s.proved(ctx)
	switch {
	case err != nil || found.Answer == "absent":
		return err
	case found.Outputs["medium"] == "ours":
		return about(s.unit, fail.New("build.failed", "The install medium of Bootwright is still in the machine."))
	case off && found.Outputs["power"] != "off":
		return machineOn(s.object, "The machine is on, and Bootwright did not turn it on.")
	}
	return nil
}

// machineOn stops before a machine that runs (SAFETY-26, MACHINES-106).
func machineOn(machine *input.Object, message string) error {
	e := fail.New("safety.machine-on", "%s", message)
	e.Object = machine.ID()
	e.Next = "Look what runs there. When others use the machine now, run `bootwright forget --name " + machine.ID() +
		"`. When nobody needs it, shut it down, or run `bootwright machine power --name " + machine.Name + " --off`."
	return e
}

// systemAnswer is where read keeps what the installed system said.
const systemAnswer = "system"

// read looks at the whole unit. It changes nothing.
func (t *try) read(ctx context.Context) (*call.Result, error) {
	switch kind := t.Object.Kind.Name; {
	case kind == "Machine" && ofOthers(t.model, t.Object):
		return t.login(ctx)
	case ofOthers(t.model, t.Object):
		return &call.Result{Answer: "present"}, nil
	case kind == "AddonBinding":
		return t.readAddon(ctx)
	case kind == "Machine":
		return t.readMachine(ctx)
	case kind == "GitOpsEngine":
		return t.readEngine(ctx)
	}
	return t.own().call(ctx, "read", nil)
}

// readMachine joins what the provider says with what the installed system says. The provider proves whose machine it is.
// So a system that does not answer is no obstacle for its removal (OS-98).
func (t *try) readMachine(ctx context.Context) (*call.Result, error) {
	machine, err := t.service("MachineProvider", t.Object).call(ctx, "read", nil)
	system := t.service("MachineOS", t.Object)
	if err != nil || system.with == nil || machine.Answer != "present" && machine.Answer != "partial" {
		return machine, err
	}
	if machine.Outputs == nil {
		machine.Outputs = in{}
	}
	found := &call.Result{Answer: "absent"} // without a host key nothing was installed (OS-97)
	if hostKey := t.output("hostKey"); hostKey != nil {
		if found, err = system.call(ctx, "read", in{"hostKey": hostKey}); err != nil {
			return nil, err
		}
	}
	machine.Outputs[systemAnswer] = found.Answer
	switch {
	case found.Answer == "present":
		declared := in{}
		for _, from := range []*call.Result{machine, found} {
			maps.Copy(declared, asMap(from.Outputs["declared"]))
		}
		machine.Outputs["declared"] = declared
	case found.Answer == "foreign" || found.Reason != nil && found.Reason.Code == "calls.host-key":
		machine.Answer, machine.Reason = "foreign", found.Reason // another system than ours
	default:
		machine.Answer = "partial"
		if found.Reason != nil {
			machine.Reason = found.Reason
		}
	}
	return machine, nil
}

// gone proves that nothing of the unit is left (DESTROY-85). started says whether the record said, before the removal,
// that Bootwright turned the machine on.
func (t *try) gone(ctx context.Context, started bool) error {
	switch kind := t.Object.Kind.Name; {
	case ofOthers(t.model, t.Object), kind == "KubernetesCluster", kind == "GitServer", kind == "GitRepository":
		return nil // the removal proved each member, and the place of a Git server stays with its projects
	case plan.Physical(t.Object):
		return t.service("MachineProvider", t.Object).idle(ctx, started) // MACHINES-108
	}
	found, err := t.read(ctx)
	if err != nil || found.Answer == "absent" {
		return err
	}
	if found.Answer == "present" {
		return fail.New("build.failed", "Its removal ended well, but it is still there.")
	}
	return notPresent(found)
}

// own is the service of a unit that needs only one.
func (t *try) own() service { return t.service(t.Object.Kind.ServedBy[0].Interface, t.Object) }

func (t *try) output(name string) any {
	r, _ := t.record(t.ID)
	return r.Outputs[name]
}

func (t *try) note(e *fail.Error) {
	if e.Object == "" {
		e.Object = t.ID
	}
	if t.cleans { // the same command can build there next, and then the usual advice is wrong (BUILD-15)
		e.Message = "From the clean-up of the earlier try: " + e.Message
		hold := t.repeated // the next try takes the same disk and the same entry
		switch {
		case e.Code == "destroy.not-cleared":
			e.Next = "Nothing to do when `" + t.ID + "` is built again with the named disk. Else clear it before its machine is used elsewhere."
		case e.Code == "os.left" && plan.Physical(t.Object):
			e.Next = "Nothing to do when `" + t.ID + "` is built on the same host again and registers with the same server. Else delete the named entry there."
		default:
			hold = false
		}
		if hold {
			t.mu.Lock() // the members of a cluster give notes at the same time
			defer t.mu.Unlock()
			t.held = append(t.held, e)
			return
		}
	}
	if t.Show.Note != nil {
		t.Show.Note(e)
	}
}

// ofOthers says whether others made the thing of a unit, so that Bootwright only uses it.
func ofOthers(m *input.Model, o *input.Object) bool {
	switch o.Kind.Name {
	case "Machine":
		return o.Get("spec.os.provided") != nil
	case "GitServer":
		return o.Get("spec.managed") == false
	case "GitRepository":
		return m.Object("GitServer", o.Text("spec.serverRef")).Get("spec.managed") == false
	}
	return false
}
