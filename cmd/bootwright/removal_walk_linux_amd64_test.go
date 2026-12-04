//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/providedhostname"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
)

// walkRunner answers every adapter run of a walk from the contract suite's
// fixtures, keyed by the run's implementation: an apply proves the frozen
// block realized, a removal proves it gone.
type walkRunner struct {
	t        *testing.T
	mutex    sync.Mutex
	rows     map[string]contractRow
	plan     reconciliation.Plan
	apply    string
	evidence map[string]json.RawMessage
	stopped  map[string]bool
	entropy  *walkEntropy
	fault    func(lifecycle.RunRequest) (lifecycle.RunResult, error, bool)
	sent     []lifecycle.RunRequest
}

// walkPowerOff is what each Machine implementation's observation reports of a
// Machine its operator stopped.
var walkPowerOff = map[string]map[string]any{
	libvirt.MachineImplementation:  {"state": "shut off", "power": "Off"},
	baremetal.Implementation:       {"power": "Off"},
	kubevirt.MachineImplementation: {"instance": ""},
	vsphere.Implementation:         {"power": "poweredOff"},
}

// walkPresenceOf adjusts a contract row's presence fixture, built for the
// row's own example, to what its adapter reports of the same request in
// another input.
var walkPresenceOf = map[string]func(*testing.T, lifecycle.Execution, map[string]any){
	providedhostname.Implementation: walkRequestFields("hostname"),
	providedtime.Implementation:     walkRequestFields("servers"),
	ceph.HostImplementation: func(t *testing.T, execution lifecycle.Execution, fields map[string]any) {
		request, err := ceph.DecodeHostRequest(execution.Block.Request)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range request.Cluster.Hosts {
			if host.Name == request.Host && host.Provided && request.Cluster.Security != nil && request.Cluster.Security.FIPS {
				fields["fips"] = ceph.HostFIPS{Kernel: ceph.FIPSKernelEnabled, Policy: ceph.FIPSPolicy}
			}
		}
	},
	hostfirewall.FirewallImplementation: func(t *testing.T, execution lifecycle.Execution, fields map[string]any) {
		if len(walkFirewall(t, execution).SSHSources) != 0 {
			fields["sshPolicy"] = "ready"
		}
	},
	installation.Implementation: func(t *testing.T, execution lifecycle.Execution, fields map[string]any) {
		request, err := installation.DecodeRequest(execution.Block.Request)
		if err != nil {
			t.Fatal(err)
		}
		if request.Private != nil || request.CloudInit != nil {
			fields["image"] = false
		}
		fields["fips"], fields["tpm2"], fields["rootEncryption"] = request.Requires.FIPS, request.Target.TPM2 || request.Requires.TPM2, request.Requires.RootEncryption
		if request.Requires.Registration {
			fields["registration"] = map[string]any{"consumer": "5a1b2c3d-0000-4000-8000-0000000000aa", "state": "owned"}
		}
	},
}

func walkFirewall(t *testing.T, execution lifecycle.Execution) hostfirewall.FirewallRequest {
	t.Helper()
	request, err := hostfirewall.DecodeFirewallRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// walkAbsenceOf builds a removal's absence where a contract row's absence
// fixture names its own example's objects.
var walkAbsenceOf = map[string]func(*testing.T, lifecycle.Execution) map[string]any{
	ceph.HostImplementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		fields := contractCephHostAbsence(t, execution)
		request, err := ceph.DecodeHostRequest(execution.Block.Request)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range request.Cluster.Hosts {
			if host.Name == request.Host && host.RetainRoot {
				fields["nativeRemoved"] = true
			}
		}
		return fields
	},
	hostfirewall.FirewallImplementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		request := walkFirewall(t, execution)
		services := []any{}
		for _, service := range request.Services {
			services = append(services, map[string]any{"name": service.Name, "state": "absent", "digest": "", "covered": false, "memberships": []any{}})
		}
		fields := map[string]any{"absent": true, "postcondition": true, "ready": true, "services": services, "version": hostfirewall.FirewallEvidenceVersion}
		if len(request.SSHSources) != 0 {
			fields["sshPolicy"] = "absent"
		}
		return fields
	},
}

func (r *walkRunner) absence(row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	build, found := walkAbsenceOf[row.implementation]
	if !found {
		return contractAbsence(r.t, row, execution, digest)
	}
	fields := build(r.t, execution)
	fields["request"] = digest
	data, err := json.Marshal(fields)
	if err != nil {
		r.t.Fatal(err)
	}
	return data
}

// walkCrossed are the implementations whose fixtures read the request the
// capability completed before it crossed the boundary, not the frozen one.
var walkCrossed = map[string]bool{hostfirewall.FirewallImplementation: true}

// walkRequestFields copies the named members of the frozen request into the
// evidence, which a provided Machine's adapter reports as it found them.
func walkRequestFields(members ...string) func(*testing.T, lifecycle.Execution, map[string]any) {
	return func(t *testing.T, execution lifecycle.Execution, fields map[string]any) {
		var request map[string]any
		if err := json.Unmarshal(execution.Block.Request, &request); err != nil {
			t.Fatal(err)
		}
		for _, member := range members {
			fields[member] = request[member]
		}
	}
}

func (r *walkRunner) presenceFor(row contractRow, execution lifecycle.Execution, digest string, over map[string]any) json.RawMessage {
	fields := row.presence(r.t, execution)
	if adjust, found := walkPresenceOf[row.implementation]; found {
		adjust(r.t, execution, fields)
	}
	maps.Copy(fields, over)
	fields["request"] = digest
	data, err := json.Marshal(fields)
	if err != nil {
		r.t.Fatal(err)
	}
	return data
}

// stop has the walk's Machines read powered off, as an operator who stopped
// them leaves them.
func (r *walkRunner) stop(blocks []reconciliation.Block) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for _, block := range blocks {
		r.stopped[block.ID] = true
	}
}

func newWalkRunner(t *testing.T) *walkRunner {
	rows := map[string]contractRow{}
	for _, row := range contractRows() {
		rows[row.kind+"/"+row.implementation] = row
	}
	return &walkRunner{t: t, rows: rows, evidence: map[string]json.RawMessage{}, stopped: map[string]bool{}, entropy: &walkEntropy{}}
}

func (r *walkRunner) block(id string) (reconciliation.Block, bool) {
	for _, block := range r.plan.Blocks {
		if block.ID == id {
			return block, true
		}
	}
	return reconciliation.Block{}, false
}

func (r *walkRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.sent = append(r.sent, request)
	if r.fault != nil {
		if result, err, faulted := r.fault(request); faulted {
			return result, err
		}
	}
	var result lifecycle.RunResult
	var err error
	finished, done := false, make(chan struct{})
	go func() {
		defer close(done)
		result, err = r.respond(request)
		finished = true
	}()
	<-done
	if !finished {
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "the walk built no evidence for "+request.Block, "")
	}
	return result, err
}

// applied is the apply evidence the walk recorded for a block, or, for a
// block whose apply runs no adapter, its row's presence fixture.
func (r *walkRunner) applied(block reconciliation.Block) json.RawMessage {
	if evidence, found := r.evidence[block.ID]; found {
		return evidence
	}
	row, found := r.rows[block.Kind+"/"+block.Implementation]
	if !found || row.presence == nil {
		return nil
	}
	return r.presenceFor(row, lifecycle.Execution{ApplyOperation: r.apply, Block: block, ApplyProved: r.applyProved(block)}, block.RequestDigest, nil)
}

func (r *walkRunner) applyProved(block reconciliation.Block) []lifecycle.BlockEvidence {
	applied, err := lifecycle.ApplyEvidence(r.plan, block.ID, func(dependency reconciliation.Block) (lifecycle.BlockEvidence, error) {
		return lifecycle.BlockEvidence{Operation: r.apply, Block: dependency, Kind: dependency.Kind, Object: dependency.Object,
			Implementation: dependency.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Attempts: 1, Evidence: r.applied(dependency)}, nil
	})
	if err != nil {
		r.t.Errorf("%s: %v", block.ID, err)
	}
	return applied
}

func (r *walkRunner) respond(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	block, found := r.block(request.Block)
	if !found {
		r.t.Errorf("a run names %s, which the walk's plan does not freeze (%s %s)", request.Block, request.Implementation, request.Operation)
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "unknown block", "")
	}
	row, found := r.rows[block.Kind+"/"+block.Implementation]
	if !found {
		r.t.Errorf("%s: no contract row for %s/%s", block.ID, block.Kind, block.Implementation)
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "no row", "")
	}
	if request.Operation == "apply" {
		r.apply = r.entropy.operation()
	}
	crossed := block
	if walkCrossed[block.Implementation] {
		crossed.Request = slices.Clone(request.Canonical)
	}
	execution := lifecycle.Execution{ApplyOperation: r.apply, Operation: r.entropy.operation(), Context: request.Context, Block: crossed, Material: request.Material}
	execution.ApplyProved = r.applyProved(block)
	var evidence json.RawMessage
	switch retirement := request.MaterialValues["retirement"]; {
	case retirement == "tiebreaker":
		return r.tiebreaker(execution, request)
	case retirement == "managers":
		core := contractCephCore(r.t, execution)
		evidence, err := json.Marshal(ceph.ManagersEvidence{FSID: core.FSID, Owner: core.Owner, Request: request.Digest, Stopped: true, Version: ceph.ManagersEvidenceVersion})
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, err
	case retirement != "":
		r.t.Errorf("%s: the walk answers no %s retirement", block.ID, retirement)
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "unanswered retirement", "")
	}
	switch request.Operation {
	case "apply":
		evidence = r.presenceFor(row, execution, request.Digest, nil)
		r.evidence[block.ID] = evidence
		delete(r.stopped, block.ID)
	case lifecycle.ObserveOperation:
		off, powered := walkPowerOff[block.Implementation]
		_, applied := r.evidence[block.ID]
		switch {
		case powered && (r.stopped[block.ID] || !applied && block.Implementation == baremetal.Implementation):
			evidence = r.presenceFor(row, execution, request.Digest, off)
		case applied:
			evidence = r.presenceFor(row, execution, request.Digest, nil)
		default:
			evidence = r.absence(row, execution, request.Digest)
		}
	case "destroy":
		evidence = r.absence(row, execution, request.Digest)
		delete(r.evidence, block.ID)
	default:
		r.t.Errorf("%s: the walk answers no %s run", block.ID, request.Operation)
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "unanswered operation", "")
	}
	var produced []lifecycle.Produced
	for _, output := range request.Outputs {
		material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("left by " + output.Name)})
		if row.produced != nil {
			material = row.produced(r.t, execution, output.Name)
		}
		produced = append(produced, lifecycle.Produced{Name: output.Name, Material: material})
	}
	outcome := reconciliation.OutcomeChanged
	switch {
	case request.Operation == "destroy" && row.destroyOutcome != "":
		outcome = row.destroyOutcome
	case request.Operation == "apply" && row.applyOutcome != "":
		outcome = row.applyOutcome
	case request.Operation == lifecycle.ObserveOperation:
		outcome = reconciliation.OutcomeUnchanged
	}
	return lifecycle.RunResult{Outcome: outcome, Evidence: evidence, Produced: produced}, nil
}

// tiebreaker proves a provided tiebreaker's footprint removed, as the cluster
// block's retirement reads it (specs/ceph.md, A provided tiebreaker's removal).
func (r *walkRunner) tiebreaker(execution lifecycle.Execution, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	core := contractCephCore(r.t, execution)
	if core.Stretch == nil {
		r.t.Errorf("%s: a tiebreaker removal of a cluster with no stretch", execution.Block.ID)
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "no tiebreaker", "")
	}
	evidence, err := json.Marshal(ceph.TiebreakerEvidence{Attempted: request.Operation == "destroy", FSID: core.FSID, Host: core.Stretch.Tiebreaker, Owner: core.Owner,
		Removed: true, Request: request.Digest, Version: ceph.TiebreakerEvidenceVersion})
	return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, err
}

// walkInput writes an input's sources under one input directory, each file at
// its path under the root it was read from.
func walkInput(t *testing.T, sources desiredstate.Sources, roots []string) string {
	t.Helper()
	input := filepath.Join(t.TempDir(), "input")
	for _, file := range sources.Files {
		var relative string
		for _, root := range roots {
			if rest, inside := strings.CutPrefix(file.Path(), root+string(filepath.Separator)); inside {
				relative = rest
			}
		}
		if relative == "" {
			t.Fatalf("%s lies under no root of %v", file.Path(), roots)
		}
		if err := os.MkdirAll(filepath.Join(input, filepath.Dir(relative)), 0700); err != nil {
			t.Fatal(err)
		}
		addSecretInput(t, filepath.Join(input, filepath.Dir(relative)), filepath.Base(relative), string(file.Bytes()))
	}
	return input
}

type walkEntropy struct {
	mutex sync.Mutex
	last  []byte
	reads int
}

func (e *walkEntropy) draw(buffer []byte) (int, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for index := range buffer {
		buffer[index] = byte(e.reads*len(buffer) + index)
	}
	e.last, e.reads = slices.Clone(buffer), e.reads+1
	return len(buffer), nil
}

func (e *walkEntropy) operation() string {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return "op-" + hex.EncodeToString(e.last)
}

// walkAuthority is a CA certificate valid now.
func walkAuthority(t *testing.T) secrets.Material {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "walk-ca"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})})
}

// walkSecretPart is what the walk stores for each placeholder a secret set
// remedy names, by the flag before it.
func walkSecretPart(t *testing.T, flag, kind string, served, pair secrets.Material) []byte {
	t.Helper()
	var part secrets.Part
	var from secrets.Material
	switch flag {
	case "--certificate-file":
		part, from = secrets.CertificatePart, served
	case "--private-key-file":
		part, from = secrets.PrivateKeyPart, served
	case "--public-key-file":
		part, from = secrets.PublicKeyPart, pair
	case "--password-file":
		return []byte("walk-synthetic-password")
	case "--value-file":
		if kind == "dockerConfigJson" {
			return []byte(`{"auths":{"registry.example.test":{"auth":"d2FsazpzeW50aGV0aWM="}}}`)
		}
		return []byte("walk-synthetic-value")
	default:
		t.Fatalf("the walk stores nothing for %s", flag)
	}
	value, _ := from.Part(part)
	return value
}

func walkFlag(args []string, flag string) string {
	if index := slices.Index(args, flag); index >= 0 && index+1 < len(args) {
		return args[index+1]
	}
	return ""
}

// walkSecretTypes reads each declared Secret's type from the input.
func walkSecretTypes(t *testing.T, sources desiredstate.Sources) map[string]string {
	t.Helper()
	types := map[string]string{}
	for _, file := range sources.Files {
		decoder := yaml.NewDecoder(bytes.NewReader(file.Bytes()))
		for {
			var document struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name string `yaml:"name"`
				} `yaml:"metadata"`
				Spec struct {
					Type string `yaml:"type"`
				} `yaml:"spec"`
			}
			if decoder.Decode(&document) != nil {
				break
			}
			if document.Kind == "Secret" {
				types[document.Metadata.Name] = document.Spec.Type
			}
		}
	}
	return types
}

// provideSecrets stores synthetic material for every Secret a refusal names
// as missing, through the remedy the refusal names.
func (e *walkEngine) provideSecrets(err error) bool {
	e.t.Helper()
	provided := false
	for _, reported := range diagnostics.Of(err) {
		if match := walkKnownHosts.FindStringSubmatch(reported.Message); reported.Code == "trust.identity" && match != nil {
			line := addSecretInput(e.t, e.t.TempDir(), "known_hosts", match[1]+" "+walkHostKey(e.t)+"\n")
			contextRun(e.t, e.services, 0, "secret", "set", "--context", e.name, "--name", match[2], "--value-file", line, "--yes")
			provided = true
			continue
		}
		remedy, found := strings.CutPrefix(reported.Remediation, "bootwright secret set ")
		if reported.Code != "secret.input" || !found {
			continue
		}
		args := append([]string{"secret", "set"}, strings.Fields(remedy)...)
		served, pair := contractServingCertificate(e.t, []string{"walk.example.test"}), contractKeyPair(e.t, "walk")
		switch {
		case slices.Contains(args, "--public-key-file") || slices.Contains(args, "--private-key-file") && !slices.Contains(args, "--certificate-file"):
			served = pair
		case !slices.Contains(args, "--private-key-file"):
			served = walkAuthority(e.t)
		}
		for index, arg := range args {
			switch arg {
			case "<path>":
				args[index] = addSecretInput(e.t, e.t.TempDir(), "part", string(walkSecretPart(e.t, args[index-1], e.secretTypes[walkFlag(args, "--name")], served, pair)))
			case "<username>":
				args[index] = "walk"
			}
		}
		contextRun(e.t, e.services, 0, append(args, "--yes")...)
		provided = true
	}
	return provided
}

// walkHostKey is an ECDSA host key, which a FIPS host also offers.
func walkHostKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
}

// walkKnownHosts reads the address and Secret of a host key a refusal names
// missing.
var walkKnownHosts = regexp.MustCompile(`at (\S+) requires a valid SSH host key in Secret/(\S+) `)

// walkControllerHost is a FIPS-mode controller, as a FIPS cluster's apply
// requires.
type walkControllerHost struct{ testLifecycleHost }

func (walkControllerHost) Platform(context.Context) (prerequisites.Platform, error) {
	return prerequisites.Platform{}, nil
}

func (walkControllerHost) FIPSMode(context.Context) (bool, error) { return true, nil }

// walkCapacity answers every capacity check with room to spare.
type walkCapacity struct{}

func (walkCapacity) Check(context.Context, []capacity.Allocation, []capacity.Write, bool) ([]capacity.Check, error) {
	return nil, nil
}

type walkEngine struct {
	t            *testing.T
	name         string
	runner       *walkRunner
	repository   *contextfs.Store
	service      lifecycle.Service
	capabilities lifecycle.CapabilityResolver
	services     cli.Services
	secretTypes  map[string]string
}

func newWalkEngine(t *testing.T, name string, sources desiredstate.Sources, roots []string) *walkEngine {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	repository := testRepository(root)
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	deps.Controller.Lock = runtimeLock(lock)
	deps.Controller.Host = walkControllerHost{}
	runner := newWalkRunner(t)
	controller := exampleControllerPorts(t)
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository, Setup: repository, Selection: deps.Selection,
		Host: testLifecycleHost{}, Guard: testLifecycleGuard{}, Presenter: testLifecyclePresenter{},
		Executable: lifecycle.Executable{Version: "walk"}, Logs: repository,
		Capabilities: buildCapabilitiesWith(systemClock{}, controller, runner, exampleMediaRecords{}),
		Capacity:     walkCapacity{},
	}
	services := assembleServices(deps)
	contextRun(t, services, 0, "context", "init", "--name", name, "--input-dir", walkInput(t, sources, roots))
	publishCompletedSetup(t, repository, name)
	contextRun(t, services, 0, "secret", "generate", "--context", name, "--yes")
	compiler := wireCompiler()
	custody := wireSecrets(deps, compiler)
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, compiler, custody.binder)
	options.DriveMachine = func(_ context.Context, _ lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		runner.mutex.Lock()
		defer runner.mutex.Unlock()
		runner.stopped[proof.Block.ID] = !on
		return nil
	}
	entropy := runner.entropy
	options.Entropy = entropy.draw
	inspect := options.PlanInspection
	options.PlanInspection = func(ctx context.Context, name string, catalog api.Catalog, plan reconciliation.Plan, blocks []reconciliation.Block) ([]lifecycle.PlanCheck, error) {
		runner.mutex.Lock()
		if plan.Verb == reconciliation.Apply {
			runner.plan = plan
		}
		runner.mutex.Unlock()
		if inspect == nil {
			return nil, nil
		}
		return inspect(ctx, name, catalog, plan, blocks)
	}
	service := lifecycle.New(repository, compiler, custody.binder, testLifecycleHost{}, automationDigest{}, testLifecycleGuard{}, capabilities, options)
	return &walkEngine{t: t, name: name, runner: runner, repository: repository, service: service, capabilities: capabilities, services: services, secretTypes: walkSecretTypes(t, sources)}
}

// walkInputRoots are the directories a corpus input is read from: its own
// state, if it is a focused input, and its base or tracked example.
func walkInputRoots(t *testing.T, name string) []string {
	t.Helper()
	var roots []string
	example := name
	if _, focused := focusedInput(t, name); focused {
		example = focusedDeclaration(t, name).Base
		state, err := filepath.Abs(filepath.Join(planningCorpus, name, "state"))
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, state)
	}
	if example != "" {
		root, err := filepath.Abs(examplePath(t, example))
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
	}
	return roots
}

// walkOf composes the walk over one corpus input, read and initialized as
// its context.
func walkOf(t *testing.T, input string) *walkEngine {
	t.Helper()
	return newWalkEngine(t, strings.ReplaceAll(input, "+", "-"), corpusSources(t, input), walkInputRoots(t, input))
}

// apply applies the whole input, storing what each Secret the apply names
// missing needs, and authorizing what its preview names.
func (e *walkEngine) applyWhole() {
	e.t.Helper()
	ctx := context.Background()
	planned, err := e.service.Plan(ctx, lifecycle.PlanRequest{ContextName: e.name, Verb: reconciliation.Apply})
	if err != nil {
		e.t.Fatalf("%s: the apply preview refuses: %+v", e.name, diagnostics.Of(err))
	}
	request := lifecycle.ApplyRequest{ContextName: e.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations}
	result, err := e.service.Apply(ctx, request)
	for attempts := 0; attempts < 4 && e.provideSecrets(err); attempts++ {
		result, err = e.service.Apply(ctx, request)
	}
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		e.t.Fatalf("%s: the apply ends %+v: %+v", e.name, result, diagnostics.Of(err))
	}
	e.runner.drained()
}

// previewDestroy is the destroy preview of the context and the removal
// RemovalPreview derives from the plan its apply froze.
func (e *walkEngine) previewDestroy() (*lifecycle.PlanResult, lifecycle.PreviewedRemoval) {
	e.t.Helper()
	planned, err := e.service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: e.name, Verb: reconciliation.Destroy})
	if err != nil {
		e.t.Fatalf("%s: the destroy preview refuses: %+v", e.name, diagnostics.Of(err))
	}
	preview, err := lifecycle.RemovalPreview(context.Background(), e.capabilities, e.runner.plan, nil)
	if err != nil {
		e.t.Fatalf("%s: RemovalPreview refuses: %+v", e.name, diagnostics.Of(err))
	}
	e.runner.drained()
	return planned, preview
}

// destroy runs one destroy with the preview's authorizations and returns
// its result and the runs it sent.
func (e *walkEngine) destroyOnce(planned *lifecycle.PlanResult) (*lifecycle.OperationResult, []lifecycle.RunRequest, error) {
	e.t.Helper()
	result, err := e.service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: e.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations})
	return result, e.runner.drained(), err
}

// stopMachines has every Machine the preview names to stop first read
// powered off, as the operator the preview tells to stop them leaves them.
func (e *walkEngine) stopMachines(names []string) {
	e.t.Helper()
	var blocks []reconciliation.Block
	for _, block := range e.runner.plan.Blocks {
		if _, powered := walkPowerOff[block.Implementation]; powered && slices.Contains(names, block.Object) {
			blocks = append(blocks, block)
		}
	}
	e.runner.stop(blocks)
}

func (r *walkRunner) drained() []lifecycle.RunRequest {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	sent := r.sent
	r.sent = nil
	return sent
}

// object is the object of the frozen block a run names.
func (r *walkRunner) object(run lifecycle.RunRequest) string {
	block, _ := r.block(run.Block)
	return block.Object
}

// walkGates holds one destroy's runs to what RemovalPreview says of the
// removal and to what the Service's own preview names: the entry proof reads
// every Machine the preview stops first before any removal runs, every online
// removal runs before the quiescence read of a Machine its phase defers, which
// runs before that Machine's removal, every pre-stop removal runs before a
// Machine it precedes, and the destroy ends done with every step of the
// removal plan done.
func walkGates(runner *walkRunner, planned *lifecycle.PlanResult, preview lifecycle.PreviewedRemoval, runs []lifecycle.RunRequest, result *lifecycle.OperationResult) []string {
	var failures []string
	if preview.SurvivorRefusal != nil {
		failures = append(failures, "RemovalPreview refuses a survivor: "+preview.SurvivorRefusal.Error())
	}
	if slices.ContainsFunc(preview.StopsFirst, func(name string) bool { return !slices.Contains(planned.Stops, name) }) {
		failures = append(failures, fmt.Sprintf("the destroy preview stops %v first, and RemovalPreview %v", planned.Stops, preview.StopsFirst))
	}
	first := slices.IndexFunc(runs, func(run lifecycle.RunRequest) bool { return run.Operation == "destroy" })
	if first < 0 && len(preview.Effects)+len(preview.Machines) != 0 {
		failures = append(failures, "the destroy ran no removal")
	}
	if first < 0 {
		first = len(runs)
	}
	for _, name := range planned.Stops {
		if !slices.ContainsFunc(runs[:first], func(run lifecycle.RunRequest) bool {
			return run.Operation == lifecycle.ObserveOperation && runner.object(run) == name
		}) {
			failures = append(failures, "the entry proof read no power of "+name+" before the first removal")
		}
	}
	last := func(ids []string) int {
		at := -1
		for index, run := range runs {
			if run.Operation == "destroy" && slices.Contains(ids, run.Block) {
				at = index
			}
		}
		return at
	}
	removal := func(id string) int {
		return slices.IndexFunc(runs, func(run lifecycle.RunRequest) bool { return run.Operation == "destroy" && run.Block == id })
	}
	online := last(preview.Effects)
	for _, id := range preview.Machines {
		at := removal(id)
		if at < 0 {
			continue
		}
		if at < online {
			failures = append(failures, id+" was removed before the last online removal")
		}
		block, _ := runner.block(id)
		if !slices.ContainsFunc(runs[max(online, 0):at], func(run lifecycle.RunRequest) bool {
			return run.Operation == lifecycle.ObserveOperation && runner.object(run) == block.Object
		}) {
			failures = append(failures, id+" was removed with no quiescence read between the online removals and its removal")
		}
	}
	preStop := last(preview.PreStop)
	for _, id := range preview.PreStopMachines {
		if at := removal(id); at >= 0 && at < preStop {
			failures = append(failures, id+" was removed before the last pre-stop removal")
		}
	}
	if result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		failures = append(failures, fmt.Sprintf("the destroy ends %+v", result))
		return failures
	}
	var want, got []string
	for _, block := range preview.Plan.Blocks {
		want = append(want, block.ID)
	}
	for _, block := range result.Blocks {
		got = append(got, block.ID)
		if block.State != string(reconciliation.BlockDone) {
			failures = append(failures, block.ID+" ends "+block.State)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		failures = append(failures, fmt.Sprintf("the destroy settles %v, and RemovalPreview plans %v", got, want))
	}
	return failures
}

// walkCorpus is every corpus input the walk applies and destroys whole: the
// physical stretch cluster with a provided tiebreaker, sign-on and consumer,
// and an installed virtual Machine with a managed firewall.
var walkCorpus = []string{"physical-tiebreaker-signon", "lab-rhel+firewall"}

// Each walked corpus input applies and then destroys whole through a Service
// composed as production composes it: the destroy refuses while the Machines
// the preview names to stop first are running, then, once they are stopped,
// passes its entry proof, phases and online boundary as RemovalPreview
// derives them, and ends done.
func TestEveryCorpusRemovalPassesItsGates(t *testing.T) {
	t.Parallel()
	for _, input := range walkCorpus {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			engine := walkOf(t, input)
			engine.applyWhole()
			planned, preview := engine.previewDestroy()
			if len(planned.Stops) != 0 {
				result, runs, err := engine.destroyOnce(planned)
				if code := refusalCodes(err); !slices.Contains(code, "lifecycle.start-power") || result != nil && result.Receipt.State == string(reconciliation.OperationDone) {
					t.Fatalf("%s: a destroy over running Machines %v ends %v", input, planned.Stops, code)
				}
				if slices.ContainsFunc(runs, func(run lifecycle.RunRequest) bool { return run.Operation == "destroy" }) {
					t.Fatalf("%s: a destroy over running Machines ran a removal", input)
				}
			}
			engine.stopMachines(planned.Stops)
			result, runs, err := engine.destroyOnce(planned)
			if err != nil {
				t.Errorf("%s: the destroy refuses: %+v", input, diagnostics.Of(err))
			}
			for _, failure := range walkGates(engine.runner, planned, preview, runs, result) {
				t.Errorf("%s: %s", input, failure)
			}
		})
	}
}

// walkUnknown answers every observation of a Machine block with no evidence,
// which no capability reads as proof.
func walkUnknown(runner *walkRunner) {
	runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		block, _ := runner.block(request.Block)
		if _, machine := walkPowerOff[block.Implementation]; !machine || request.Operation != lifecycle.ObserveOperation {
			return lifecycle.RunResult{}, nil, false
		}
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged}, nil, true
	}
}

// A destroy whose entry proof reads an unknown power answer for a Machine
// it must prove stopped refuses before it registers and before any removal
// runs, and the destroy after it, once the answer is known, takes everything
// back.
func TestRemovalRefusesBeforeAnyEffectOnAnUnknownEntryProof(t *testing.T) {
	t.Parallel()
	engine := walkOf(t, "lab-rhel+firewall")
	engine.applyWhole()
	planned, preview := engine.previewDestroy()
	if len(planned.Stops) == 0 {
		t.Fatal("the destroy preview names no Machine to stop first")
	}
	engine.stopMachines(planned.Stops)
	walkUnknown(engine.runner)
	_, runs, err := engine.destroyOnce(planned)
	if code := refusalCodes(err); !slices.Contains(code, "lifecycle.start-power") {
		t.Fatalf("a destroy over an unknown entry proof ends %v", code)
	}
	if slices.ContainsFunc(runs, func(run lifecycle.RunRequest) bool { return run.Operation != lifecycle.ObserveOperation }) {
		t.Fatalf("a destroy over an unknown entry proof ran %+v", runs)
	}
	engine.runner.fault = nil
	result, runs, err := engine.destroyOnce(planned)
	if err != nil {
		t.Fatalf("the destroy after the entry proof refused: %+v", diagnostics.Of(err))
	}
	for _, failure := range walkGates(engine.runner, planned, preview, runs, result) {
		t.Error(failure)
	}
}
