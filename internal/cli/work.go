package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// place says where the programs of the extensions run for a context.
func (s *session) place() (*call.Place, error) {
	name := s.context.Name
	files, err := call.Unpack(s.Files, s.Host.Base()+"/runtime")
	return &call.Place{Context: name, Files: files, Private: s.Host.Private(name), Large: filepath.Join(s.Host.Base(), "contexts", name, "calls")}, err
}

// ownPlace is a place for `validate` without a context, and so perhaps without root. It goes at the end of the command.
func (s *session) ownPlace() (*call.Place, error) {
	private, err := os.MkdirTemp("/dev/shm", "bootwright-")
	large, err2 := os.MkdirTemp("", "bootwright-")
	s.atEnd = append(s.atEnd, func() { os.RemoveAll(private); os.RemoveAll(large) })
	if err := errors.Join(err, err2); err != nil {
		return nil, err
	}
	files, err := call.Unpack(s.Files, large+"/files")
	return &call.Place{Context: "validate", Files: files, Private: private, Large: large}, err
}

// worker is the part of a command that works on the platform: the package build, and the display of its progress.
type worker struct {
	*build.Builder
	s        *session
	model    *input.Model
	programs *controller.Programs
	display  *display // only while units run
}

// worker reads the records and the values of a context. The proxy is the one that the model names (CLI-38).
func (s *session) worker(place *call.Place, model *input.Model) (*worker, error) {
	ring, err := s.context.Keyring()
	if err != nil {
		return nil, err
	}
	proxy, authority, err := egress(model, ring)
	if err != nil {
		return nil, err
	}
	place.Proxy = proxy
	k := &worker{s: s, model: model, programs: &controller.Programs{Host: s.Host, Proxy: proxy, Authority: authority}}
	tools := k.programs.Get
	if s.name == "plan" {
		tools = k.programs.Kept
	}
	helm, err := controller.Unpacked(s.Render, "helm", s.Host.Base()+"/runtime")
	kustomize, err2 := controller.Unpacked(s.Render, "kustomize", s.Host.Base()+"/runtime")
	if err := errors.Join(err, err2); err != nil {
		return nil, err
	}
	var notes sync.Mutex // several units give them at once
	k.programs.Show = func(program string) func() {
		if k.display != nil {
			return k.display.downloads(program)
		}
		notes.Lock()
		defer notes.Unlock()
		fmt.Fprintf(s.err, "Downloading %s ...\n", program) // no unit runs: it is for a look
		return func() {}
	}
	k.Builder, err = build.New(build.Settings{
		Context: s.context, Writer: s.writer, Command: s.name, Check: s.has("--check"), Files: s.Files, Calls: place, Authority: authority, Tools: tools,
		Render:   addon.Tools{Kustomize: kustomize, Helm: helm},
		Services: s.Host.Base() + "/services/" + s.context.Name,
		Show: build.Show{
			Started: func(unit string) { k.display.started(unit) },
			Step:    func(unit, text string) { k.display.stepped(unit, text) },
			Ended:   func(unit string, err error) { k.display.ended(unit, err) },
			Note: func(note *fail.Error) {
				notes.Lock()
				defer notes.Unlock()
				s.notes = append(s.notes, note)
			},
		},
	})
	if err == nil {
		s.atEnd = append(s.atEnd, k.end)
	}
	return k, err
}

// end closes the logs. Those of a command that only reads the platform go when it ended well (CONTEXT-20).
func (k *worker) end() {
	if k.s.writer != nil || k.s.keepLogs {
		k.Close()
	} else {
		k.Drop()
	}
}

// run shows the progress of units while something works on them.
func (k *worker) run(units int, work func() ([]build.Outcome, error)) ([]build.Outcome, error) {
	k.display = k.s.display(units)
	defer k.display.close()
	return work()
}

// missing names the programs of vendors that `apply` has to fetch for a plan (CONTROLLER-84).
func (k *worker) missing(work *build.Work) ([]string, error) {
	names := []string{}
	for _, user := range work.Users() {
		missing, err := k.programs.Missing(user.Object, user.With)
		if err != nil {
			return nil, err
		}
		names = append(names, missing...)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
