package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestComposedBaselineDryRunReadsSetupWithoutChangingIt(t *testing.T) {
	t.Parallel()
	host, err := (testLifecycleHost{}).Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ports, stores := &setupPorts{identity: host}, &controllerPorts{}
	services := assembleServices(serviceDependencies{Controller: ports.setupDependencies(stores, stores)})
	var out, errOut bytes.Buffer
	code := runServices(context.Background(), []string{"install", "--dry-run"}, &out, &errOut, services)
	if code != 0 || errOut.Len() != 0 || ports.reads == 0 || stores.reads != 1 || ports.effects != 0 || stores.effects != 0 || !strings.Contains(out.String(), "Scope     baseline") ||
		!strings.Contains(out.String(), "Outcome  planned") || !strings.Contains(out.String(), "Prepare the controller runtime") || strings.Contains(out.String(), "Checks") {
		t.Fatal(code, out.String(), errOut.String(), ports, stores)
	}
}

func TestTheDryRunJSONListsEveryLockedFileOfTheEmbeddedLock(t *testing.T) {
	t.Parallel()
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	host, err := (testLifecycleHost{}).Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ports, stores := &setupPorts{identity: host}, &controllerPorts{}
	deps := ports.setupDependencies(stores, stores)
	deps.Lock = runtimeLock(lock)
	var out, errOut bytes.Buffer
	if code := runServices(context.Background(), []string{"install", "--dry-run", "--output", "json"}, &out, &errOut, assembleServices(serviceDependencies{Controller: deps})); code != 0 || errOut.Len() != 0 {
		t.Fatal(code, out.String(), errOut.String())
	}
	var envelope struct {
		Result struct {
			Files []map[string]string `json:"files"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err, out.String())
	}
	want := 1
	for _, abi := range lock.PythonABIs() {
		files, _ := lock.Files(abi)
		want += len(files)
	}
	files := envelope.Result.Files
	if len(files) != want {
		t.Fatalf("the dry run lists %d files, the lock names %d", len(files), want)
	}
	installer := lock.Installer()
	for index, file := range files {
		last := index == len(files)-1
		if (file["abi"] == "") != last || len(file["sha256"]) != 64 || !strings.HasPrefix(file["url"], "https://files.pythonhosted.org/") || file["filename"] == "" {
			t.Fatalf("file %d is %v", index, file)
		}
		if last && (file["filename"] != installer.Filename || file["sha256"] != installer.SHA256 || file["url"] != installer.URL) {
			t.Fatalf("the last file %v is not the installer %+v", file, installer)
		}
	}
	for key := range files[0] {
		if !slices.Contains([]string{"abi", "filename", "url", "sha256"}, key) {
			t.Fatalf("a listed file carries the unexpected field %q", key)
		}
	}
}

type controllerPorts struct{ effects, reads int }

func (p *controllerPorts) ReadController(context.Context, string, func(prerequisites.StorageView) error) error {
	p.effects++
	return errors.New("unexpected controller read")
}
func (p *controllerPorts) ReadSetup(context.Context) (prerequisites.SetupView, error) {
	p.reads++
	return prerequisites.SetupView{}, nil
}
func (p *controllerPorts) MutateSetup(context.Context, func(prerequisites.SetupTransaction) error) error {
	p.effects++
	return errors.New("unexpected setup mutation")
}
func (p *controllerPorts) HoldRuntime(context.Context, string) (prerequisites.RuntimeHold, error) {
	p.effects++
	return nil, errors.New("unexpected runtime hold")
}

func TestComposedControllerSuppliesEveryPort(t *testing.T) {
	t.Parallel()
	presenter := cli.NewControllerPresenter(io.Discard, io.Discard, nil)
	process := processDependencies{Progress: presenter, Presenter: presenter}
	composed, release := localControllerDependencies(testRepository(t.TempDir()), process)
	defer release()
	deps := reflect.ValueOf(composed)
	fields := deps.Type()
	for index := range fields.NumField() {
		if deps.Field(index).IsNil() {
			t.Fatalf("composition left %s unsupplied", fields.Field(index).Name)
		}
	}
	if fields.NumField() != 14 {
		t.Fatalf("controller port count = %d; update this gate with the port it covers", fields.NumField())
	}
	if _, reports := composed.Storage.(prerequisites.StateRootInspector); !reports {
		t.Fatal("the composed storage reports no state-root inspection")
	}
	if _, reports := composed.Host.(prerequisites.FIPSInspector); !reports {
		t.Fatal("the composed host inspector reports no FIPS mode")
	}
	if _, releases := composed.Host.(prerequisites.ReleaseInspector); !releases {
		t.Fatal("the composed host inspector reads no OS release")
	}
	if composed.Lock.Digest == "" || len(composed.Lock.Files) == 0 {
		t.Fatal("the composed runtime lock is empty")
	}
	if _, reports := composed.Python.(lifecycle.RuntimePresence); !reports {
		t.Fatal("the composed runtime guard reports no runtime presence")
	}
}

func TestUnsuppliedControllerPortsRemainUnavailable(t *testing.T) {
	t.Parallel()
	services := assembleServices(serviceDependencies{})
	for _, args := range [][]string{{"install"}, {"install", "--dry-run"}, {"install", "--verify"}} {
		var out, errOut bytes.Buffer
		code := runServices(context.Background(), args, &out, &errOut, services)
		if code != 1 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "  error  cli.not-implemented\n    bootwright ") {
			t.Fatal(args, code, out.String(), errOut.String())
		}
	}
}
