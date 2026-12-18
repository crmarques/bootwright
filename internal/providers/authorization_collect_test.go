package providers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type effectLog struct {
	sync.Mutex
	events []string
}

func (l *effectLog) add(event string) {
	l.Lock()
	l.events = append(l.events, event)
	l.Unlock()
}

// bootStep stands in for a long first step: absent until it acts.
type bootStep struct {
	log  *effectLog
	done bool
}

func (b *bootStep) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	if b.done {
		return engine.Observation{State: "present", Verified: true, Identity: "boot"}, nil
	}
	return engine.Observation{State: "absent", Stopped: true}, nil
}

func (b *bootStep) Act(context.Context, plan.Step, engine.Record) error {
	b.log.add("act:boot")
	b.done = true
	return nil
}

// lateObserver requests the login until it has one, then answers with the
// login's verdict.
type lateObserver struct {
	log     *effectLog
	verdict string
}

func (o *lateObserver) Package(_ context.Context, j runner.PackageJob) (map[string][]byte, error) {
	switch {
	case !j.Observe:
		o.log.add("act:late")
		o.verdict = "present"
		return map[string][]byte{}, nil
	case j.Secrets["login"] == nil:
		o.log.add("request:login")
		return map[string][]byte{"observation": []byte("credentials:login")}, nil
	}
	o.log.add("observe:with-login")
	return map[string][]byte{"observation": []byte(o.verdict)}, nil
}

func lateRun(t *testing.T, log *effectLog, verdict string) (*playStep, engine.Execution) {
	t.Helper()
	d := loginStep(t, "usernamePassword")
	d.runner = &lateObserver{log: log, verdict: verdict}
	d.op.ID = "op-1"
	d.jobs = func(_ context.Context, _ plan.Step, _ engine.Record, observe bool, _ map[string][]byte) (runner.PackageJob, error) {
		j := runner.PackageJob{Observe: observe, Secrets: map[string]map[string][]byte{}}
		login, ok, err := d.lent("login")
		if ok {
			j.Secrets["login"] = login
		}
		return j, err
	}
	steps := []plan.Step{{ID: "Machine/node/boot", Object: "Machine/node", Action: "create"},
		{ID: "AddonBinding/patch/update", Object: "AddonBinding/patch", Action: "ansible", Needs: []string{"Machine/node/boot"}}}
	op := &engine.Operation{ID: "op-1", Command: "apply", Plan: &plan.Plan{Steps: steps}}
	drivers := map[string]engine.Driver{steps[0].ID: &bootStep{log: log}, steps[1].ID: d}
	return d, engine.Execution{State: &engine.State{Records: map[string]engine.Record{}}, Operation: op, Drivers: drivers, Save: func(*engine.State) error { return nil }}
}

func bind(t *testing.T, drivers map[string]engine.Driver, prompt CredentialPrompt) *Logins {
	l := BindAuthorization(drivers, prompt)
	t.Cleanup(l.Close)
	return l
}

func prompter(log *effectLog, buffers *[][]byte) CredentialPrompt {
	return func(_ context.Context, label, part string) ([]byte, error) {
		log.add("prompt:" + label + ":" + part)
		value := []byte("synthetic-" + part)
		*buffers = append(*buffers, value)
		return value, nil
	}
}

// Proves: SECRETS-73, SECRETS-6
func TestLoginsAskedBeforeTheFirstEffect(t *testing.T) {
	log := &effectLog{}
	var logins *Logins
	_, run := lateRun(t, log, "absent")
	var buffers [][]byte
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	approved := []engine.Decision{{Step: "Machine/node/boot", Decision: "create"}, {Step: "AddonBinding/patch/update", Decision: "prepare"}}
	var announced []Login
	if err := logins.Collect(t.Context(), approved, func(l []Login) { announced = l; log.add("announce") }); err != nil {
		t.Fatal(err)
	}
	if err := run.Execute(t.Context(), approved); err != nil {
		t.Fatal(err)
	}
	want := []string{"announce", "prompt:Secret/access:username", "prompt:Secret/access:password", "act:boot", "request:login", "observe:with-login", "act:late", "observe:with-login"}
	if !slices.Equal(log.events, want) {
		t.Fatal(log.events)
	}
	if len(announced) != 1 || announced[0].Secret != "Secret/access" || len(announced[0].Consumers) != 1 || !strings.Contains(announced[0].Consumers[0], "(login)") {
		t.Fatal(announced)
	}
	if run.State.Records["AddonBinding/patch/update"].Outcome != "done" {
		t.Fatal(run.State.Records)
	}
	logins.Close()
	for _, b := range buffers {
		if strings.Trim(string(b), "\x00") != "" {
			t.Fatal("retained login")
		}
	}
}

// Proves: SECRETS-73
func TestLoginsShareOneSecretAndSkipUnchangedOrStored(t *testing.T) {
	log := &effectLog{}
	var logins *Logins
	first, run := lateRun(t, log, "present")
	pkg := *first.packageStep
	pkg.binding.BindingRef = "other"
	second := &playStep{packageStep: &pkg, runner: first.runner, jobs: first.jobs}
	run.Drivers["AddonBinding/other/update"] = second
	var buffers [][]byte
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	approved := []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "prepare"}, {Step: "AddonBinding/other/update", Decision: "create"}}
	var announced []Login
	if err := logins.Collect(t.Context(), approved, func(l []Login) { announced = l }); err != nil {
		t.Fatal(err)
	}
	if len(buffers) != 2 || len(announced) != 1 || len(announced[0].Consumers) != 2 {
		t.Fatal("one Secret must be asked once", len(buffers), announced)
	}

	log = &effectLog{}
	_, run = lateRun(t, log, "present")
	buffers = nil
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	if err := logins.Collect(t.Context(), []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "unchanged"}}, nil); err != nil || len(buffers) != 0 {
		t.Fatal("an unchanged step asks nothing", err)
	}

	stored := loginStep(t, "token")
	run.Drivers["AddonBinding/patch/update"] = stored
	id, err := stored.active.Set("access", &api.SecretSpec{Type: "token"}, "", "", []byte("fixture"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	stored.op.SecretVersions["access"] = id
	buffers = nil
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	if err := logins.Collect(t.Context(), []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "prepare"}}, nil); err != nil || len(buffers) != 0 {
		t.Fatal("a stored value needs no prompt", err)
	}
}

// Proves: SECRETS-73, SECRETS-6
func TestLoginsRefusedWithoutATerminalBeforeAnyEffect(t *testing.T) {
	log := &effectLog{}
	var logins *Logins
	_, run := lateRun(t, log, "present")
	logins = bind(t, run.Drivers, nil)
	approved := []engine.Decision{{Step: "Machine/node/boot", Decision: "create"}, {Step: "AddonBinding/patch/update", Decision: "prepare"}}
	err := logins.Collect(t.Context(), approved, nil)
	if !errors.Is(err, diagnostics.ErrInteractionRequired) || !strings.Contains(err.Error(), "Secret/access") || len(log.events) != 0 {
		t.Fatal(err, log.events)
	}
}

// Proves: SECRETS-73, PACKAGES-19
func TestLoginRequestedDuringTheRunNeverPrompts(t *testing.T) {
	log := &effectLog{}
	var logins *Logins
	d, run := lateRun(t, log, "present")
	var buffers [][]byte
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	approved := []engine.Decision{{Step: "Machine/node/boot", Decision: "create"}, {Step: "AddonBinding/patch/update", Decision: "unchanged"}}
	if err := logins.Collect(t.Context(), approved, nil); err != nil || len(buffers) != 0 {
		t.Fatal(err)
	}
	_, err := d.look(t.Context(), plan.Step{}, engine.Record{}, nil, false)
	var remedy engine.Remedy
	if !errors.Is(err, diagnostics.ErrInteractionRequired) || !errors.As(err, &remedy) || remedy.Next != "bootwright operation resume --context example --id op-1" || len(buffers) != 0 {
		t.Fatal("prompted during the run", err)
	}
}

// Proves: SECRETS-73, PACKAGES-19
func TestRefusedLoginBlocksTheStepAndNamesResume(t *testing.T) {
	log := &effectLog{}
	var logins *Logins
	d, run := lateRun(t, log, "credentials-refused:login")
	var buffers [][]byte
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	if err := logins.Collect(t.Context(), []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "prepare"}}, nil); err != nil {
		t.Fatal(err)
	}
	o, err := d.look(t.Context(), plan.Step{}, engine.Record{}, nil, false)
	var remedy engine.Remedy
	if code, _ := diagnostics.RefusalCode(err); code != "secrets.login-refused" || !errors.As(err, &remedy) || !strings.HasPrefix(remedy.Next, "bootwright operation resume") || !strings.Contains(o.Note, "Secret/access") {
		t.Fatal(o, err)
	}
	logins.Close()
	// Resume is a new invocation: nothing of the refused answer survives.
	buffers = nil
	logins = bind(t, run.Drivers, prompter(log, &buffers))
	if err := logins.Collect(t.Context(), []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "prepare"}}, nil); err != nil || len(buffers) != 2 {
		t.Fatal("resume must ask again", err, len(buffers))
	}
}

type sentLogins struct {
	sent    []string
	verdict string
}

func (r *sentLogins) Package(_ context.Context, j runner.PackageJob) (map[string][]byte, error) {
	if j.Secrets["login"] == nil {
		return map[string][]byte{"observation": []byte("credentials:login")}, nil
	}
	r.sent = append(r.sent, string(j.Secrets["login"]["password"]))
	return map[string][]byte{"observation": []byte(r.verdict)}, nil
}

// Proves: SECRETS-73, PACKAGES-19
func TestARefusedLoginIsNeverSentAgain(t *testing.T) {
	log := &effectLog{}
	first, run := lateRun(t, log, "")
	pkg := *first.packageStep
	pkg.binding.BindingRef = "other"
	refusing, accepting := &sentLogins{verdict: "credentials-refused:login"}, &sentLogins{verdict: "present"}
	first.runner = refusing
	second := &playStep{packageStep: &pkg, runner: accepting}
	second.jobs = func(_ context.Context, _ plan.Step, _ engine.Record, observe bool, _ map[string][]byte) (runner.PackageJob, error) {
		j := runner.PackageJob{Observe: observe, Secrets: map[string]map[string][]byte{}}
		login, ok, err := second.lent("login")
		if ok {
			j.Secrets["login"] = login
		}
		return j, err
	}
	run.Drivers["AddonBinding/other/update"] = second
	var buffers [][]byte
	logins := bind(t, run.Drivers, prompter(log, &buffers))
	approved := []engine.Decision{{Step: "AddonBinding/patch/update", Decision: "prepare"}, {Step: "AddonBinding/other/update", Decision: "prepare"}}
	if err := logins.Collect(t.Context(), approved, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := second.look(t.Context(), plan.Step{}, engine.Record{}, nil, false); err != nil || len(accepting.sent) != 1 {
		t.Fatal("the second consumer observes first with the login", err)
	}
	if _, err := first.look(t.Context(), plan.Step{}, engine.Record{}, nil, false); !errors.Is(err, diagnostics.ErrLoginRefused) {
		t.Fatal(err)
	}
	for _, consumer := range []*playStep{second, first} {
		_, err := consumer.look(t.Context(), plan.Step{}, engine.Record{}, nil, false)
		var remedy engine.Remedy
		if !errors.Is(err, diagnostics.ErrLoginRefused) || !errors.As(err, &remedy) || !strings.HasPrefix(remedy.Next, "bootwright operation resume") {
			t.Fatal("a refused login blocks every consumer", err)
		}
	}
	if len(accepting.sent) != 1 || len(refusing.sent) != 1 || len(buffers) != 2 {
		t.Fatal("the refused login was sent again", accepting.sent, refusing.sent, len(buffers))
	}
	for _, b := range buffers {
		if strings.Trim(string(b), "\x00") != "" {
			t.Fatal("a refused login stays in memory")
		}
	}
}

// Proves: SECRETS-73
func TestAnAcceptanceWithoutLoginsStillClosesPrompts(t *testing.T) {
	for name, close := range map[string]func(*Logins) error{
		"idle apply": func(l *Logins) error { return l.Collect(t.Context(), nil, nil) },
		"rotation":   func(l *Logins) error { l.Seal(); return nil },
	} {
		log := &effectLog{}
		d, run := lateRun(t, log, "present")
		var buffers [][]byte
		logins := bind(t, run.Drivers, prompter(log, &buffers))
		if err := close(logins); err != nil {
			t.Fatal(name, err)
		}
		_, err := d.look(t.Context(), plan.Step{}, engine.Record{}, nil, false)
		if !errors.Is(err, diagnostics.ErrInteractionRequired) || len(buffers) != 0 {
			t.Fatal(name, "prompted after acceptance", err)
		}
	}
}
