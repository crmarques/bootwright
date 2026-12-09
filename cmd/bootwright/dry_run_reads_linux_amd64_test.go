//go:build linux && amd64

package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

type credentialReads struct {
	lifecycle.SecretBinder
	calls *[]string
}

func (r credentialReads) Bind(ctx context.Context, request custody.BindRequest) (secretstore.Binding, error) {
	*r.calls = append(*r.calls, "bind")
	return r.SecretBinder.Bind(ctx, request)
}

func (r credentialReads) Reopen(ctx context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	*r.calls = append(*r.calls, "reopen")
	return r.SecretBinder.Reopen(ctx, request)
}

func (r credentialReads) ReadCurrent(ctx context.Context, request custody.ReadCurrentRequest) ([]secretstore.BoundMaterial, error) {
	*r.calls = append(*r.calls, "read current")
	return r.SecretBinder.ReadCurrent(ctx, request)
}

func (r credentialReads) ReadProduced(ctx context.Context, request custody.ReadProducedRequest) (secretstore.ProducedMaterial, bool, error) {
	*r.calls = append(*r.calls, "read produced")
	return r.SecretBinder.ReadProduced(ctx, request)
}

func (r credentialReads) ReadProducedInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (secretstore.ProducedMaterial, bool, error) {
	*r.calls = append(*r.calls, "read produced in area")
	return r.SecretBinder.ReadProducedInArea(ctx, selected, area, block, name)
}

type remoteObservations struct{ calls *[]string }

func (r remoteObservations) Check(_ context.Context, allocations []capacity.Allocation, _ []capacity.Write, _ bool) ([]capacity.Check, error) {
	for _, allocation := range allocations {
		*r.calls = append(*r.calls, "observe "+allocation.Host)
	}
	return nil, nil
}

func remoteAllocations(catalog api.Catalog, contextName string) ([]capacity.Allocation, error) {
	allocations, err := libvirt.CapacityAllocations(catalog, contextName)
	for index := range allocations {
		allocations[index].Local, allocations[index].Host = false, "provider-"+allocations[index].Host
	}
	return allocations, err
}

// A dry run binds no credential and reads no remote host (OD26): over a
// libvirt example whose guests sit on a remote provider host, apply
// --dry-run through this build's composition and admission list reads no
// Secret material and observes no host, and shows the capacity row deferred.
func TestADryRunReadsNoCredentialAndNoRemoteHost(t *testing.T) {
	t.Parallel()
	const name = "libvirt-3-nodes-ceph"
	_, _, deps := productionSourcesWiring(t, name, name, exampleDirectory(t, name))
	compiler := wireCompiler()
	secrets := wireSecrets(deps, compiler)
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, secrets.binder)
	var calls []string
	options.Admissions = lifecycleAdmissions(deps.Controller, remoteObservations{calls: &calls}, nil, nil)
	for index, admission := range options.Admissions {
		if admission.ID == capacityAdmissionID {
			options.Admissions[index].Check = capacityAdmission{checker: remoteObservations{calls: &calls}, project: remoteAllocations}
		}
	}
	binder := credentialReads{SecretBinder: secrets.binder, calls: &calls}
	service := lifecycle.New(deps.Lifecycle.Workspace, compiler, binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
	result, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply})
	if err != nil {
		t.Fatalf("the dry run refused: %v", refusalCodes(err))
	}
	if len(calls) != 0 {
		t.Fatalf("the dry run made credentialed or remote reads: %v", calls)
	}
	deferred := false
	for _, check := range result.Checks {
		deferred = deferred || check.ID == capacityAdmissionID && check.Status == lifecycle.CheckDeferred
	}
	if !deferred {
		t.Fatalf("the dry run shows no deferred capacity row: %+v", result.Checks)
	}
}

type recordedRuns struct{ calls *[]string }

func (r recordedRuns) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	*r.calls = append(*r.calls, "run "+request.Implementation+" "+request.Operation)
	return lifecycle.RunResult{}, nil
}

type preparedController struct{ lifecycle.Workspace }

func (w preparedController) ReadLifecycle(ctx context.Context, name string, read func(lifecycle.View) error) error {
	return w.Workspace.ReadLifecycle(ctx, name, func(view lifecycle.View) error { return read(preparedView{view}) })
}

type preparedView struct{ lifecycle.View }

func (v preparedView) Controller() prerequisites.StorageView {
	controller := v.View.Controller()
	controller.Exists, controller.Prepared = true, true
	return controller
}

type preparedSetup struct{}

func (preparedSetup) ReadSetup(context.Context) (prerequisites.SetupView, error) {
	return prerequisites.SetupView{Exists: true, State: prerequisites.SetupState{Receipt: &prerequisites.HostReceipt{
		Runtime: prerequisites.ReceiptRuntime{Interpreter: "/usr/bin/python3.12", ABI: "cp312"},
	}}}, nil
}

const remoteLibvirtAddress = "192.0.2.30"

const remoteLibvirtHost = `apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata: {name: kvm-host}
spec:
  os: {provided: {}}
  firewall: {management: managed}
  network:
    addresses: [{name: ip, address: ` + remoteLibvirtAddress + `}]
  access:
    ssh:
      addressRef: ip
      knownHostsRef: kvm-host-known-hosts
      auth: {privateKeyRef: kvm-host-key}
    lifecycle:
      user: bootwright
      knownHostsRef: kvm-host-known-hosts
      privateKeyRef: kvm-host-lifecycle-key
      privilege: sudo
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata: {name: kvm-host-key}
spec: {type: sshKeyPair}
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata: {name: kvm-host-lifecycle-key}
spec:
  type: sshKeyPair
  source: {generated: {keyType: rsa}}
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata: {name: kvm-host-known-hosts}
spec: {type: opaque}
`

// remoteLibvirtSources moves an example's libvirt guests, which install no
// managed OS, onto a provider host
// the controller reaches over SSH under that host's managed login.
func remoteLibvirtSources(example string) func(*testing.T) desiredstate.Sources {
	return func(t *testing.T) desiredstate.Sources {
		t.Helper()
		sources := exampleDirectory(t, example)
		index := slices.IndexFunc(sources.Files, func(source desiredstate.SourceFile) bool { return filepath.Base(source.Path()) == "lab-libvirt.yaml" })
		if index < 0 || strings.Count(string(sources.Files[index].Bytes()), "machineRef: controller") != 1 {
			t.Fatalf("%s's libvirt provider no longer names the controller as its host", example)
		}
		body := strings.Replace(string(sources.Files[index].Bytes()), "machineRef: controller", "machineRef: kvm-host", 1)
		body = strings.Replace(body, "bindAddress: 127.0.0.1", "bindAddress: "+remoteLibvirtAddress, 1)
		sources.Files[index] = desiredstate.NewSourceFile(sources.Files[index].Path(), []byte(body))
		for i, source := range sources.Files {
			if filepath.Base(source.Path()) == "lab-bmc-tls.yaml" {
				body := strings.Replace(string(source.Bytes()), "127.0.0.1", remoteLibvirtAddress, 1)
				sources.Files[i] = desiredstate.NewSourceFile(source.Path(), []byte(body))
			}
		}
		host := filepath.Join(filepath.Dir(filepath.Dir(sources.Files[index].Path())), "machines", "kvm-host.yaml")
		sources.Files = append(sources.Files, desiredstate.NewSourceFile(host, []byte(remoteLibvirtHost)))
		return sources
	}
}

// A dry run binds no credential and contacts no host to read start power
// (OD26): over a bare-metal, a vSphere and a remote libvirt context, apply
// --dry-run with its readiness checks reads no Secret material, runs no power
// reading through the automation runner, and shows initial-power deferred.
func TestADryRunReadsNoMachinePowerThroughACredential(t *testing.T) {
	t.Parallel()
	for name, sources := range map[string]func(*testing.T) desiredstate.Sources{
		"lab-baremetal":          func(t *testing.T) desiredstate.Sources { return exampleDirectory(t, "lab-baremetal") },
		"lab-vsphere-standalone": func(t *testing.T) desiredstate.Sources { return exampleDirectory(t, "lab-vsphere-standalone") },
		"lab-sno":                remoteLibvirtSources("lab-sno"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls []string
			_, _, deps := productionSourcesWiring(t, name, name, sources(t))
			deps.Lifecycle.Capabilities = buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), recordedRuns{calls: &calls}, exampleMediaRecords{})
			compiler := wireCompiler()
			secrets := wireSecrets(deps, compiler)
			capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, secrets.binder)
			for index, admission := range options.Admissions {
				if admission.ID == capacityAdmissionID {
					options.Admissions[index].Check = capacityAdmission{checker: remoteObservations{calls: &calls}, project: remoteAllocations}
				}
			}
			options.Setup, options.Lock = preparedSetup{}, lifecycle.RuntimeLock{Digest: strings.Repeat("a", 64)}
			binder := credentialReads{SecretBinder: secrets.binder, calls: &calls}
			service := lifecycle.New(preparedController{deps.Lifecycle.Workspace}, compiler, binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
			result, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply, Readiness: true})
			if len(calls) != 0 {
				t.Fatalf("the dry run made credentialed or remote reads: %v", calls)
			}
			if err != nil {
				t.Fatalf("the dry run refused: %+v", diagnostics.Of(err))
			}
			index := slices.IndexFunc(result.Checks, func(check lifecycle.PlanCheck) bool { return check.ID == "initial-power" })
			if index < 0 || result.Checks[index].Status != lifecycle.CheckDeferred {
				t.Fatalf("the dry run shows no deferred initial-power row: %+v", result.Checks)
			}
		})
	}
}

// A dry run reads a Machine's start power only when the reading binds no
// Secret, so a reading that binds none must stay on the controller: in every
// example, and with a libvirt provider moved onto an SSH host, the only such
// Machine is a libvirt guest whose provider host is the controller.
func TestEveryStartPowerReadingThatBindsNoSecretStaysOnTheController(t *testing.T) {
	t.Parallel()
	type example struct {
		name    string
		sources func(*testing.T) desiredstate.Sources
	}
	examples := map[string]example{"lab-sno-remote": {"lab-sno", remoteLibvirtSources("lab-sno")}}
	for name := range exampleDirectories(t) {
		if name != refusedExample {
			examples[name] = example{name, func(t *testing.T) desiredstate.Sources { return exampleDirectory(t, name) }}
		}
	}
	for name, input := range examples {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, deps := productionSourcesWiring(t, name, input.name, input.sources(t))
			compiler := wireCompiler()
			secrets := wireSecrets(deps, compiler)
			capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, secrets.binder)
			var calls []string
			var plan reconciliation.Plan
			var starting []reconciliation.Block
			options.Admissions = []lifecycle.Admission{{ID: "plan", Point: lifecycle.AdmitInvocation, Check: recordedRow{id: "plan", calls: &calls, plan: &plan, started: &starting}}}
			service := lifecycle.New(deps.Lifecycle.Workspace, compiler, secrets.binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
			if _, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply}); err != nil || len(plan.Blocks) == 0 {
				t.Fatalf("the preview refuses before its checks: %+v", diagnostics.Of(err))
			}
			for _, block := range plan.Blocks {
				capability, _ := capabilities.Resolve(block.Kind, block.Implementation)
				reader, reads := capability.(lifecycle.MachineStartPower)
				if !reads {
					continue
				}
				if contained, contains := capability.(lifecycle.PowerContainment); contains {
					host, err := contained.PowerContainer(block)
					if err != nil {
						t.Fatal(err)
					}
					if host.Object != "" {
						continue
					}
				}
				references, err := reader.StartPowerSecrets(block)
				if err != nil {
					t.Fatal(err)
				}
				if len(references) != 0 {
					continue
				}
				request, err := libvirt.DecodeMachineRequest(block.Request)
				if block.Implementation != libvirt.MachineImplementation || err != nil || !request.Placement.Local() {
					t.Fatalf("Machine/%s (%s) reads its start power with no Secret away from the controller", block.Object, block.Implementation)
				}
			}
		})
	}
}
