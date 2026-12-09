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
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/hostselinux"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/providedhostname"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/managedos/providedupdate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/ansiblerunner"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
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
	log      []walkEntry
}

// walkEntry is one thing a destroy did, in the order it did it: an adapter
// run or a progress event the Service reported.
type walkEntry struct {
	sent     *lifecycle.RunRequest
	progress *lifecycle.ProgressEvent
}

func (r *walkRunner) ReportProgress(_ context.Context, event lifecycle.ProgressEvent) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.log = append(r.log, walkEntry{progress: &event})
}

func (r *walkRunner) ReportLogLocation(context.Context, lifecycle.LogLocation) {}

func (r *walkRunner) Admit(_ context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if request.Plan.Verb == reconciliation.Apply {
		r.plan = request.Plan
	}
	return nil, nil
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
	hostselinux.Implementation:      walkRequestFields(),
	ceph.HostImplementation: func(t *testing.T, execution lifecycle.Execution, fields map[string]any) {
		request, err := ceph.DecodeHostRequest(execution.Block.Request)
		if err != nil {
			t.Error(err)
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
			t.Error(err)
		}
		if request.Private != nil || request.CloudInit != nil {
			fields["image"] = false
		}
		fields["os"] = map[string]any{"id": "rhel", "versionId": request.ExpectedRelease}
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
		t.Error(err)
	}
	return request
}

// walkAbsenceOf builds a removal's absence where a contract row's absence
// fixture names its own example's objects.
var walkAbsenceOf = map[string]func(*testing.T, lifecycle.Execution) map[string]any{
	providedtime.Implementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		fields := map[string]any{"postcondition": true, "changed": false, "state": "released", "version": providedtime.EvidenceVersion}
		walkRequestFields("servers")(t, execution, fields)
		return fields
	},
	providedhostname.Implementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		fields := map[string]any{"postcondition": true, "changed": false, "state": "released", "version": providedhostname.EvidenceVersion}
		walkRequestFields("hostname")(t, execution, fields)
		return fields
	},
	providedupdate.Implementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		fields := map[string]any{"postcondition": true, "packages": 0, "rebooted": false, "state": "released", "version": providedupdate.EvidenceVersion}
		walkRequestFields("release")(t, execution, fields)
		return fields
	},
	ceph.HostImplementation: func(t *testing.T, execution lifecycle.Execution) map[string]any {
		fields := contractCephHostAbsence(t, execution)
		request, err := ceph.DecodeHostRequest(execution.Block.Request)
		if err != nil {
			t.Error(err)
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
		r.t.Error(err)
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
			t.Error(err)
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
		r.t.Error(err)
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
	r.log = append(r.log, walkEntry{sent: &request})
	if r.fault != nil {
		if result, err, faulted := r.fault(request); faulted {
			return result, err
		}
	}
	var result lifecycle.RunResult
	var err error
	// The walk's own code reports a failure and answers; a contract fixture
	// that calls FailNow ends only this goroutine, so the engine still gets an
	// answer instead of waiting on a run that never returns.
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
	if result, probed := hostGuests(request); probed {
		return result, nil
	}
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
	case lifecycle.LendOperation, lifecycle.RevokeOperation:
		return walkLend(request)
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

// walkLend proves a host cluster's access lent for one run, or that lend
// revoked, as specs/substrates.md has the KubeVirt host access report it.
func walkLend(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	var lend kubevirt.LendRequest
	if err := json.Unmarshal(request.Canonical, &lend); err != nil {
		return lifecycle.RunResult{}, diagnostics.NewFailure("test.walk", "the lend request does not decode", "")
	}
	evidence, err := json.Marshal(kubevirt.LendEvidence{ExpirationSeconds: lend.ExpirationSeconds, Postcondition: true, Request: request.Digest, Secret: lend.Secret,
		Server: "https://api.host.walk.example.test:6443", Version: kubevirt.LendEvidenceVersion})
	result := lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}
	for _, output := range request.Outputs {
		result.Produced = append(result.Produced, lifecycle.Produced{Name: output.Name, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("lent by the walk")})})
	}
	return result, err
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

// walkEntropy counts its draws; last is the latest operation-sized draw, so
// a journal admission nonce drawn after the operation leaves it.
type walkEntropy struct {
	mutex sync.Mutex
	last  []byte
	reads int
}

const journalNonceBytes = 32

func (e *walkEntropy) draw(buffer []byte) (int, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for index := range buffer {
		buffer[index] = byte(e.reads*len(buffer) + index)
	}
	if len(buffer) != journalNonceBytes {
		e.last = slices.Clone(buffer)
	}
	e.reads++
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
		args := []string{"secret", "set"}
		optional := false
		for _, field := range strings.Fields(remedy) {
			optional = optional || strings.HasPrefix(field, "[")
			if !optional {
				args = append(args, field)
			}
			optional = optional && !strings.HasSuffix(field, "]")
		}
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

// walkControllerPorts are the controller stage's ports a walk composes:
// every host package present, each requested tool at a synthetic source, and
// an installer that reports its publication without running, so no walk reads
// the host's package database, stages automation under the host's staging
// parent or resolves a publisher catalog.
func walkControllerPorts() controllerDependencies {
	return controllerDependencies{
		Tools:           walkTools{},
		StagePackages:   func(prerequisites.SetupEgress) (prerequisites.HostPackages, error) { return walkPackages{}, nil },
		ClientInstaller: walkInstaller{},
	}
}

type walkTools struct{}

// walkToolsOf is the release a publisher would resolve for each requested
// tool, at a synthetic source.
func walkToolsOf(requests []evidence.ToolRequest) []prerequisites.ToolDefinition {
	tools := []prerequisites.ToolDefinition{}
	for _, request := range requests {
		tools = append(tools, prerequisites.ToolDefinition{Kind: request.Kind, Version: request.Version, Compatibility: request.Compatibility, Archive: "tar.gz",
			Source: prerequisites.DependencySource{ID: "walk-" + request.Kind + "-" + request.Version, URL: "https://walk.example.test/" + request.Kind + "-" + request.Version + ".tar.gz", SHA256: strings.Repeat("d", 64), Bytes: 1},
			Files:  prerequisites.ToolFiles(request)})
	}
	return tools
}

func (walkTools) Select(requests []evidence.ToolRequest, _ []prerequisites.DependencySource) ([]prerequisites.ToolDefinition, bool, error) {
	return walkToolsOf(requests), true, nil
}

func (walkTools) Resolve(_ context.Context, requests []evidence.ToolRequest, _ prerequisites.SetupEgress) ([]prerequisites.ToolDefinition, error) {
	return walkToolsOf(requests), nil
}

func (walkTools) Present(context.Context, prerequisites.BundleArea, []prerequisites.ToolDefinition) (bool, error) {
	return true, nil
}

// walkPackages is a host on which every package the stage asks for is
// installed.
type walkPackages struct{}

func (walkPackages) Qualify(context.Context) error { return nil }

func (walkPackages) Missing(context.Context, []string) ([]string, error) { return []string{}, nil }

func (p walkPackages) Installed(_ context.Context, requirements []string) ([]prerequisites.HostPackageEvidence, error) {
	found := []prerequisites.HostPackageEvidence{}
	for _, requirement := range requirements {
		found = append(found, prerequisites.HostPackageEvidence{Requirement: requirement, Package: requirement + "-1.0-1.el9.x86_64"})
	}
	return found, nil
}

func (p walkPackages) Present(ctx context.Context, requirements []string) ([]prerequisites.HostPackageEvidence, error) {
	return p.Installed(ctx, requirements)
}

func (walkPackages) Preview(context.Context, []string) (prerequisites.HostPackagePreview, error) {
	return prerequisites.HostPackagePreview{}, diagnostics.NewFailure("test.walk", "the walk installs no host package", "")
}

func (walkPackages) Install(context.Context, []string, prerequisites.RunOutput) ([]prerequisites.HostPackageEvidence, error) {
	return nil, diagnostics.NewFailure("test.walk", "the walk installs no host package", "")
}

func (walkPackages) Snapshot(context.Context) ([]prerequisites.InstalledPackage, error) {
	return []prerequisites.InstalledPackage{}, nil
}

type walkInstaller struct{}

// Clients publishes each requested executable into the stage's own area, a
// directory of the walk's state, as the controller automation would.
func (walkInstaller) Clients(ctx context.Context, installation prerequisites.ClientInstallation) (prerequisites.ActionResult, error) {
	for _, tool := range installation.Tools {
		for _, file := range tool.Files {
			if err := installation.Target.EnsureDirectory(ctx, filepath.Dir(file.Path)); err != nil {
				return prerequisites.ActionResult{Outcome: "failed"}, err
			}
			if err := installation.Target.Write(ctx, file.Path, []byte("#!/bin/sh\n"), true); err != nil {
				return prerequisites.ActionResult{Outcome: "failed"}, err
			}
		}
	}
	return prerequisites.ActionResult{Outcome: "changed"}, nil
}

// walkLocalPorts are the packages and functions whose values reach the
// controller host itself: its package database, staging parent, retained
// bundle areas, firewall, runtimes, owned objects and the adapter runner's
// processes.
var walkLocalPorts = []string{
	"/internal/reconciliation/ansiblerunner",
	"/internal/controller/hostdnf", "/internal/controller/stagelocal", "/internal/controller/ansiblelocal",
	"/internal/controller/bundlelocal", "/internal/controller/hostlinux", "/internal/controller/firewalllocal",
	"/internal/controller/venvlocal", "/internal/controller/hostowned", "main.stagePackages", "main.hostPackages",
}

// walkHostPorts names every value reachable from value, through fields,
// elements, interfaces and pointers, whose type or function belongs to a
// real local port. What a closure captured is out of reach of reflection:
// an option such as firewallApplyAdmission(controller.Firewall) shows only
// as its main.…func literal, so the walk also holds the controller
// dependencies those closures are built over.
func walkHostPorts(value reflect.Value, path string, seen map[uintptr]bool) []string {
	local := func(name string) bool {
		return slices.ContainsFunc(walkLocalPorts, func(port string) bool { return strings.Contains(name, port) })
	}
	if !value.IsValid() || value.Type().PkgPath() == "testing" {
		return nil
	}
	if local(value.Type().PkgPath()) {
		return []string{path + " (" + value.Type().String() + ")"}
	}
	var found []string
	switch value.Kind() {
	case reflect.Func:
		if !value.IsNil() {
			if function := runtime.FuncForPC(value.Pointer()); function != nil && local(function.Name()) {
				found = append(found, path+" ("+function.Name()+")")
			}
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if value.IsNil() {
			return nil
		}
		if seen[value.Pointer()] && value.Kind() != reflect.Slice {
			return nil
		}
		seen[value.Pointer()] = true
		switch value.Kind() {
		case reflect.Pointer:
			found = walkHostPorts(value.Elem(), path, seen)
		case reflect.Map:
			for iterator := value.MapRange(); iterator.Next(); {
				found = append(found, walkHostPorts(iterator.Value(), path+"[]", seen)...)
			}
		default:
			for index := range value.Len() {
				found = append(found, walkHostPorts(value.Index(index), fmt.Sprintf("%s[%d]", path, index), seen)...)
			}
		}
	case reflect.Interface:
		found = walkHostPorts(value.Elem(), path, seen)
	case reflect.Struct:
		for index := range value.NumField() {
			found = append(found, walkHostPorts(value.Field(index), path+"."+value.Type().Field(index).Name, seen)...)
		}
	}
	return found
}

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
	root         string
	service      lifecycle.Service
	capabilities lifecycle.CapabilityResolver
	services     cli.Services
	secretTypes  map[string]string
	attended     func(confirm.Confirmer) lifecycle.Service
	serve        func(lifecycle.Workspace) lifecycle.Service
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
	controller := walkControllerPorts()
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository, Setup: repository, Selection: deps.Selection,
		Host: testLifecycleHost{}, Guard: testLifecycleGuard{}, Presenter: testLifecyclePresenter{},
		Executable: lifecycle.Executable{Version: "walk", SHA256: strings.Repeat("c", 64)}, Logs: repository,
		JournalActor: func(context.Context) (operationstore.JournalActor, error) {
			return operationstore.JournalActor{UID: 1000, Login: "walk"}, nil
		},
		Capabilities: buildCapabilitiesWith(systemClock{}, controller, runner, exampleMediaRecords{}),
		Capacity:     walkCapacity{},
	}
	services := assembleServices(deps)
	contextRun(t, services, 0, "context", "init", "--name", name, "--input-dir", walkInput(t, sources, roots))
	publishCompletedSetup(t, repository, name)
	contextRun(t, services, 0, "secret", "generate", "--context", name, "--yes")
	compiler := wireCompiler()
	custody := wireSecrets(deps, compiler)
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, custody.binder)
	options.DriveMachine = func(_ context.Context, _ lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		runner.mutex.Lock()
		defer runner.mutex.Unlock()
		runner.stopped[proof.Block.ID] = !on
		return nil
	}
	options.Progress = runner
	entropy := runner.entropy
	options.Entropy = entropy.draw
	options.Admissions = append([]lifecycle.Admission{{ID: "walk-plan-capture", Point: lifecycle.AdmitInvocation, Check: runner}}, options.Admissions...)
	options.AdapterStopped = func(string, string) (bool, string) { return true, "" }
	if found := walkHostPorts(reflect.ValueOf(deps.Lifecycle.Capabilities), "capabilities", map[uintptr]bool{}); len(found) != 0 {
		t.Fatalf("the walk composes a real host port: %v", found)
	}
	if found := walkHostPorts(reflect.ValueOf(deps.Controller), "controller", map[uintptr]bool{}); len(found) != 0 {
		t.Fatalf("the walk composes a real host port: %v", found)
	}
	if found := walkHostPorts(reflect.ValueOf(options), "options", map[uintptr]bool{}); len(found) != 0 {
		t.Fatalf("the walk composes a real host port: %v", found)
	}
	service := lifecycle.New(repository, compiler, custody.binder, testLifecycleHost{}, automationDigest{}, testLifecycleGuard{}, capabilities, options)
	attended := func(confirmer confirm.Confirmer) lifecycle.Service {
		operator := options
		operator.Confirmer = confirmer
		return lifecycle.New(repository, compiler, custody.binder, testLifecycleHost{}, automationDigest{}, testLifecycleGuard{}, capabilities, operator)
	}
	serve := func(workspace lifecycle.Workspace) lifecycle.Service {
		return lifecycle.New(workspace, compiler, custody.binder, testLifecycleHost{}, automationDigest{}, testLifecycleGuard{}, capabilities, options)
	}
	return &walkEngine{t: t, name: name, runner: runner, repository: repository, root: root, service: service, capabilities: capabilities, services: services, secretTypes: walkSecretTypes(t, sources), attended: attended, serve: serve}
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
// its result and what it did.
func (e *walkEngine) destroyOnce(planned *lifecycle.PlanResult) (*lifecycle.OperationResult, []walkEntry, error) {
	e.t.Helper()
	result, err := e.service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: e.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations})
	return result, e.runner.drained(), err
}

// stopMachines has every Machine the preview names to stop first read
// powered off, as the operator the preview tells to stop them leaves them.
func (e *walkEngine) stopMachines(names []string) {
	e.t.Helper()
	e.runner.stop(e.runner.machineBlocks(names))
}

func (r *walkRunner) drained() []walkEntry {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	log := r.log
	r.log = nil
	return log
}

// walkRan reports whether an entry is a run of the operation, on one of ids
// when any are named.
func walkRan(entry walkEntry, operation string, ids ...string) bool {
	return entry.sent != nil && entry.sent.Operation == operation && (len(ids) == 0 || slices.Contains(ids, entry.sent.Block))
}

// walkChecked reports whether an entry is a check row settled ok.
func walkChecked(entry walkEntry, block, group string) bool {
	return entry.progress != nil && entry.progress.Phase == lifecycle.CheckPhase && entry.progress.Block == block && entry.progress.Group == group && entry.progress.Status == "ok"
}

// machineBlocks are the Machine blocks of the walk's plan named by object.
func (r *walkRunner) machineBlocks(names []string) []reconciliation.Block {
	var blocks []reconciliation.Block
	for _, block := range r.plan.Blocks {
		if _, powered := walkPowerOff[block.Implementation]; powered && slices.Contains(names, block.Object) {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// walkGates holds one destroy to what RemovalPreview says of the removal and
// to what the Service's own preview names: the preview stops exactly the
// Machines the input pins first, the entry proof settles each of them ok
// before any removal runs, the quiescence gate settles ok, the online stop step is done and the Machine's
// own power is read after every online removal and before the removal of a
// Machine its phases defer, every pre-stop removal runs before a Machine it
// precedes, and the destroy ends done with every step of the removal plan
// done.
func walkGates(runner *walkRunner, input string, planned *lifecycle.PlanResult, preview lifecycle.PreviewedRemoval, log []walkEntry, result *lifecycle.OperationResult) []string {
	var failures []string
	if preview.SurvivorRefusal != nil {
		failures = append(failures, "RemovalPreview refuses a survivor: "+preview.SurvivorRefusal.Error())
	}
	stops, first := slices.Sorted(slices.Values(planned.PowerOff)), slices.Sorted(slices.Values(preview.StopsFirst))
	if !slices.Equal(stops, walkStops[input]) || !slices.Equal(first, walkStopsFirst[input]) {
		failures = append(failures, fmt.Sprintf("the destroy preview stops %v, and RemovalPreview %v first, where the walk pins %v and %v", stops, first, walkStops[input], walkStopsFirst[input]))
	}
	removalAt := slices.IndexFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy") })
	if removalAt < 0 && len(preview.Effects)+len(preview.Machines) != 0 {
		failures = append(failures, "the destroy ran no removal")
	}
	if removalAt < 0 {
		removalAt = len(log)
	}
	for _, block := range runner.machineBlocks(planned.PowerOff) {
		if !slices.ContainsFunc(log[:removalAt], func(entry walkEntry) bool { return walkChecked(entry, "start-power-"+block.ID, "") }) {
			failures = append(failures, "the entry proof did not settle "+block.ID+" ok before the first removal")
		}
	}
	last := func(ids []string) int {
		at := -1
		for index, entry := range log {
			if len(ids) != 0 && walkRan(entry, "destroy", ids...) {
				at = index
			}
		}
		return at
	}
	removal := func(id string) int {
		return slices.IndexFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy", id) })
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
		between := log[max(online, 0):at]
		if !slices.ContainsFunc(between, func(entry walkEntry) bool {
			return entry.progress != nil && entry.progress.Block == "gate-online" && entry.progress.Status == string(reconciliation.BlockDone)
		}) {
			failures = append(failures, id+" was removed with no online stop step done between the online removals and its removal")
		}
		if !slices.ContainsFunc(between, func(entry walkEntry) bool { return walkRan(entry, lifecycle.ObserveOperation, id) }) {
			failures = append(failures, id+" was removed with no power read of its own between the online removals and its removal")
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
// an installed virtual Machine with a managed firewall, and a nested cluster
// whose child Machines its phases defer behind an online removal.
var walkCorpus = []string{"physical-tiebreaker-signon", "lab-rhel+firewall", "lab-kubevirt-nested"}

// walkHeavy are the walked inputs whose walk takes minutes on a loaded host,
// its cost the engine's plan and record JSON coding: they walk only when
// BOOTWRIGHT_REMOVAL_WALK=all, as make walk sets it.
var walkHeavy = map[string]bool{"physical-tiebreaker-signon": true, "lab-kubevirt-nested": true}

// walkAll is the environment setting that walks the heavy inputs too.
const walkAll = "BOOTWRIGHT_REMOVAL_WALK"

// walkSkip skips a walk under the race detector, whose engine concurrency the
// composed real-runner test holds, and a heavy input unless walkAll asks for
// every input.
func walkSkip(t *testing.T, input string) {
	t.Helper()
	if raceEnabled {
		t.Skip("the removal walk is too slow under the race detector; the composed real-runner test holds the engine's concurrency")
	}
	if walkHeavy[input] && os.Getenv(walkAll) != "all" {
		t.Skipf("the walk of %s runs only with %s=all; run make walk", input, walkAll)
	}
}

// walkStops is, by walked input, every Machine its destroy preview names to
// stop, and walkStopsFirst those RemovalPreview stops before any removal: a
// physical host retired with its cluster is stopped by its own release, and
// a nested cluster's host Machines wait behind the online removal of its
// child Machines.
var (
	walkStops = map[string][]string{
		"physical-tiebreaker-signon": {"ceph-dc1-01", "ceph-dc1-02", "ceph-dc2-01", "ceph-dc2-02"},
		"lab-rhel+firewall":          {"rhel-01", "rhel-fw"},
		"lab-kubevirt-nested":        {"child-01", "child-02", "child-03", "host-01", "host-02", "host-03"},
	}
	walkStopsFirst = map[string][]string{
		"physical-tiebreaker-signon": nil,
		"lab-rhel+firewall":          {"rhel-01", "rhel-fw"},
		"lab-kubevirt-nested":        {"child-01", "child-02", "child-03"},
	}
)

// Each walked corpus input applies and then destroys whole through a Service
// composed as production composes it: the destroy refuses while the Machines
// the preview names to stop first are running, then, once they are stopped,
// passes its entry proof, phases and online boundary as RemovalPreview
// derives them, and ends done. At least one input defers a Machine behind an
// online removal, so the boundary gate holds something, when every input
// walks.
func TestEveryCorpusRemovalPassesItsGates(t *testing.T) {
	t.Parallel()
	var mutex sync.Mutex
	deferred, walked := 0, 0
	t.Cleanup(func() {
		if walked == len(walkCorpus) && deferred == 0 {
			t.Error("no walked input defers a Machine behind an online removal, so the walk holds no online boundary")
		}
	})
	for _, input := range walkCorpus {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			walkSkip(t, input)
			engine := walkOf(t, input)
			engine.applyWhole()
			planned, preview := engine.previewDestroy()
			mutex.Lock()
			walked++
			if len(preview.Machines) != 0 && len(preview.Effects) != 0 {
				deferred++
			}
			mutex.Unlock()
			if len(planned.PowerOff) != 0 {
				result, log, err := engine.destroyOnce(planned)
				if code := refusalCodes(err); !slices.Contains(code, "lifecycle.start-power") || result != nil && result.Receipt.State == string(reconciliation.OperationDone) {
					t.Fatalf("%s: a destroy over running Machines %v ends %v", input, planned.PowerOff, code)
				}
				if slices.ContainsFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy") }) {
					t.Fatalf("%s: a destroy over running Machines ran a removal", input)
				}
			}
			engine.stopMachines(planned.PowerOff)
			result, log, err := engine.destroyOnce(planned)
			if err != nil {
				t.Errorf("%s: the destroy refuses: %+v", input, diagnostics.Of(err))
			}
			for _, failure := range walkGates(engine.runner, input, planned, preview, log, result) {
				t.Errorf("%s: %s", input, failure)
			}
		})
	}
}

// walkUnknown answers every observation of the named blocks with no
// evidence, which no capability reads as proof, once every block of after
// has run its removal.
func walkUnknown(runner *walkRunner, after []string, ids ...string) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		if request.Operation != lifecycle.ObserveOperation || !slices.Contains(ids, request.Block) {
			return lifecycle.RunResult{}, nil, false
		}
		for _, id := range after {
			if !slices.ContainsFunc(runner.log, func(entry walkEntry) bool { return walkRan(entry, "destroy", id) }) {
				return lifecycle.RunResult{}, nil, false
			}
		}
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged}, nil, true
	}
}

func (r *walkRunner) known() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.fault = nil
}

// A destroy whose entry proof reads an unknown power answer for exactly one
// Machine it must prove stopped refuses before it registers and before any
// removal runs, and the destroy after it, once the answer is known, takes
// everything back.
func TestRemovalRefusesBeforeAnyEffectOnAnUnknownEntryProof(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"physical-tiebreaker-signon", "lab-rhel+firewall"} {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			walkSkip(t, input)
			engine := walkOf(t, input)
			engine.applyWhole()
			planned, preview := engine.previewDestroy()
			stopped := engine.runner.machineBlocks(planned.PowerOff)
			if len(stopped) == 0 {
				t.Fatal("the destroy preview names no Machine to stop first")
			}
			engine.stopMachines(planned.PowerOff)
			walkUnknown(engine.runner, nil, stopped[0].ID)
			_, log, err := engine.destroyOnce(planned)
			if code := refusalCodes(err); !slices.Contains(code, "lifecycle.start-power") {
				t.Fatalf("a destroy over an unknown entry proof of %s ends %v", stopped[0].ID, code)
			}
			if slices.ContainsFunc(log, func(entry walkEntry) bool {
				return entry.sent != nil && entry.sent.Operation != lifecycle.ObserveOperation
			}) {
				t.Fatalf("a destroy over an unknown entry proof of %s ran more than observations", stopped[0].ID)
			}
			engine.runner.known()
			result, log, err := engine.destroyOnce(planned)
			if err != nil {
				t.Fatalf("the destroy after the entry proof refused: %+v", diagnostics.Of(err))
			}
			for _, failure := range walkGates(engine.runner, input, planned, preview, log, result) {
				t.Error(failure)
			}
		})
	}
}

func TestARegistryDestroyNamesItsMissingDataLossAuthorization(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const registryInput = `apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: lab-registry
spec:
  management: managed
  machineRef: controller
  implementation: distribution
  port: 5000
  credentialsRef: lab-registry-credentials
  tls:
    secretRef: artifact-server-tls
  endpoints:
    - name: ip
      addressRef: ip
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: lab-registry-credentials
spec:
  type: usernamePassword
  source:
    generated:
      username: mirror
`
	roots := walkInputRoots(t, "lab-services")
	sources := corpusSources(t, "lab-services")
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(roots[0], "registry.yaml"), []byte(registryInput)))
	engine := newWalkEngine(t, "lab-services-registry", sources, roots)
	engine.applyWhole()

	plan, err := engine.service.Plan(ctx, lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	index := slices.IndexFunc(plan.Steps, func(step lifecycle.PlanStep) bool { return step.Kind == "Registry" })
	if index < 0 || !slices.Equal(plan.Steps[index].Consumes, []string{reconciliation.AuthorizationDataLoss}) {
		t.Fatalf("the preview names no data-loss authorization for the Registry: %+v", plan.Steps)
	}
	_, err = engine.service.Destroy(ctx, lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "authorize.missing" || !strings.Contains(reported[0].Message, plan.Steps[index].Description) {
		t.Fatalf("unauthorized Registry removal = %+v", reported)
	}
	if slices.ContainsFunc(engine.runner.drained(), func(entry walkEntry) bool {
		return entry.sent != nil && entry.sent.Operation != lifecycle.ObserveOperation
	}) {
		t.Fatal("the unauthorized removal ran an effect")
	}
}

// A destroy whose deferred Machine reads an unknown power answer at the
// online boundary takes the online removals back, then stops there: the
// online stop step starts and reads the deferred Machines' power, and that
// proof refuses, so it removes no deferred Machine. The destroy after it, once the answer is known, resumes the
// finished online removals as done, running none of them again, and takes
// the Machines back.
//
// It runs in make check although lab-kubevirt-nested is a heavy input: it is
// the walk's one gate on the online boundary.
func TestRemovalStopsAtTheBoundaryOnAnUnknownHost(t *testing.T) {
	t.Parallel()
	walkSkip(t, "")
	engine := walkOf(t, "lab-kubevirt-nested")
	engine.applyWhole()
	planned, preview := engine.previewDestroy()
	if len(preview.Machines) == 0 || len(preview.Effects) == 0 {
		t.Fatalf("lab-kubevirt-nested defers no Machine behind an online removal: %+v", preview)
	}
	engine.stopMachines(planned.PowerOff)
	walkUnknown(engine.runner, preview.Effects, preview.Machines...)
	_, log, err := engine.destroyOnce(planned)
	if code := refusalCodes(err); !slices.Contains(code, "destroy.in-use") {
		t.Fatalf("a destroy over an unknown quiescence answer ends %v", code)
	}
	if removed := slices.IndexFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy", preview.Machines...) }); removed >= 0 {
		t.Fatalf("a destroy over an unknown quiescence answer removed %s (%v)", log[removed].sent.Block, refusalCodes(err))
	}
	for _, id := range preview.Effects {
		if !slices.ContainsFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy", id) }) {
			t.Errorf("the destroy stopped at the boundary before the online removal %s ran", id)
		}
	}
	online := 0
	for index, entry := range log {
		if walkRan(entry, "destroy", preview.Effects...) {
			online = index
		}
	}
	gate := slices.IndexFunc(log[online:], func(entry walkEntry) bool {
		return entry.progress != nil && entry.progress.Block == "gate-online" && entry.progress.Status == "running"
	})
	if gate < 0 || !slices.ContainsFunc(log[online+gate:], func(entry walkEntry) bool { return walkRan(entry, lifecycle.ObserveOperation, preview.Machines...) }) {
		t.Error("the boundary did not start its online stop step and then read a deferred Machine's power")
	}
	if found := diagnostics.Of(err); !slices.ContainsFunc(found, func(reported diagnostics.Diagnostic) bool {
		return strings.HasPrefix(reported.Message, "cannot prove a safe stop for Machine/host-")
	}) {
		t.Errorf("the boundary's refusal is not the deferred Machines' stop proof: %+v", found)
	}
	engine.runner.known()
	continued, _ := engine.previewDestroy()
	result, log, err := engine.destroyOnce(continued)
	if err != nil {
		t.Fatalf("the destroy after the boundary refused: %+v", diagnostics.Of(err))
	}
	if again := slices.IndexFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy", preview.Effects...) }); again >= 0 {
		t.Errorf("the destroy after the boundary ran the finished online removal %s again", log[again].sent.Block)
	}
	if result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the destroy after the boundary ends %+v", result)
	}
	for _, block := range result.Blocks {
		if block.State != string(reconciliation.BlockDone) {
			t.Errorf("%s ends %s", block.ID, block.State)
		}
	}
	for _, id := range preview.Machines {
		if !slices.ContainsFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy", id) }) {
			t.Errorf("the destroy after the boundary did not remove %s", id)
		}
	}
}

// walkUnknownAfterEntry answers every observation of the named blocks with
// no evidence once the entry proof has settled each of them ok, so only the
// reads after it, the quiescence gate's, answer unknown.
func walkUnknownAfterEntry(runner *walkRunner, ids ...string) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		if request.Operation != lifecycle.ObserveOperation || !slices.Contains(ids, request.Block) {
			return lifecycle.RunResult{}, nil, false
		}
		for _, id := range ids {
			if !slices.ContainsFunc(runner.log, func(entry walkEntry) bool { return walkChecked(entry, "start-power-"+id, "") }) {
				return lifecycle.RunResult{}, nil, false
			}
		}
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged}, nil, true
	}
}

// A destroy whose quiescence gate reads an unknown answer for a Machine it
// takes back refuses at that gate, which reports its check failed, before
// any removal runs: the gate, not a later layer, holds the unknown answer.
func TestRemovalRefusesAtTheQuiescenceGateOnAnUnknownAnswer(t *testing.T) {
	t.Parallel()
	walkSkip(t, "lab-rhel+firewall")
	engine := walkOf(t, "lab-rhel+firewall")
	engine.applyWhole()
	planned, _ := engine.previewDestroy()
	engine.stopMachines(planned.PowerOff)
	var machines []string
	for _, block := range engine.runner.machineBlocks(planned.PowerOff) {
		machines = append(machines, block.ID)
	}
	walkUnknownAfterEntry(engine.runner, machines...)
	_, log, err := engine.destroyOnce(planned)
	if code := refusalCodes(err); !slices.Contains(code, "destroy.in-use") {
		t.Fatalf("a destroy over an unknown quiescence answer ends %v", code)
	}
	if !slices.ContainsFunc(log, func(entry walkEntry) bool {
		return entry.progress != nil && entry.progress.Phase == lifecycle.CheckPhase && entry.progress.Block == "quiescence" && entry.progress.Group == "" && entry.progress.Status == "failed"
	}) {
		t.Error("the quiescence gate reported no failed check before the refusal")
	}
	if removed := slices.IndexFunc(log, func(entry walkEntry) bool { return walkRan(entry, "destroy") }); removed >= 0 {
		t.Errorf("a destroy over an unknown quiescence answer removed %s", log[removed].sent.Block)
	}
}

// The walk's guard finds the local controller ports production composes, so a
// walk that bound them would refuse to start.
func TestTheWalkGuardFindsTheLocalControllerPorts(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), newWalkRunner(t), exampleMediaRecords{})
	found := walkHostPorts(reflect.ValueOf(resolver), "capabilities", map[uintptr]bool{})
	if len(found) == 0 {
		t.Fatal("the guard found no local port in the production controller stage")
	}
	if clean := walkHostPorts(reflect.ValueOf(buildCapabilitiesWith(systemClock{}, walkControllerPorts(), newWalkRunner(t), exampleMediaRecords{})), "capabilities", map[uintptr]bool{}); len(clean) != 0 {
		t.Fatalf("the walk's own controller ports reach the host: %v", clean)
	}
	if found := walkHostPorts(reflect.ValueOf(exampleControllerPorts(t)), "controller", map[uintptr]bool{}); len(found) == 0 {
		t.Fatal("the guard found no local port in the production controller dependencies")
	}
	if found := walkHostPorts(reflect.ValueOf(ansiblerunner.New(operationPlaybook(), nil)), "runner", map[uintptr]bool{}); len(found) == 0 {
		t.Fatal("the guard found no local port in the real adapter runner")
	}
}
