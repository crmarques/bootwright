package ceph

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/trust"
)

func hostPublicKey() []byte {
	blob := binary.BigEndian.AppendUint32(nil, uint32(len("ssh-ed25519")))
	blob = append(blob, []byte("ssh-ed25519")...)
	blob = binary.BigEndian.AppendUint32(blob, 32)
	blob = append(blob, bytes.Repeat([]byte{7}, 32)...)
	return []byte("ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob))
}
func withMaterial(e lifecycle.Execution, r Request) lifecycle.Execution {
	e.Material = map[string]secrets.Material{r.Hosts[0].SSHKeyRef: secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("fleet-private")}), r.ClusterKeyRef: secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("cluster-private"), secrets.PublicKeyPart: hostPublicKey()}), r.RegistryRef: secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("registry-user"), secrets.PasswordPart: []byte("registry-password")})}
	for _, h := range r.Hosts {
		e.Material[h.HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey(), secrets.PrivateKeyPart: []byte("host-private-never-lent")})
	}
	if secret := gatewayTLSSecret(r.Gateway); secret != "" {
		e.Material[secret] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte(gatewayCertificatePEM), secrets.PrivateKeyPart: []byte(gatewayKeyPEM)})
	}
	return e
}

const gatewayCertificatePEM = "-----BEGIN CERTIFICATE-----\nZ2F0ZXdheS1sZWFm\n-----END CERTIFICATE-----\n"
const gatewayKeyPEM = "-----BEGIN PRIVATE KEY-----\nZ2F0ZXdheS1rZXk=\n-----END PRIVATE KEY-----\n"

func TestGatewayMaterialFilesNeverInRequest(t *testing.T) {
	r := coreRequest()
	r.Action, r.Gateway = "gateway", gatewayRuntimeRequest().Gateway
	r.Gateway.Bindings = []GatewayBinding{{Path: "/spec/ssl_cert", SecretRef: "gateway-tls", ServiceRef: "rgw.objects"}, {Path: "/spec/ssl_key", SecretRef: "gateway-tls", ServiceRef: "rgw.objects"}}
	e := withMaterial(executionFor(t, r), r)
	certificate := lifecycle.MaterialFile{Name: "gateway-certificate", Secret: "gateway-tls", Part: secrets.CertificatePart, Variable: "gatewayCertificate"}
	key := lifecycle.MaterialFile{Name: "gateway-key", Secret: "gateway-tls", Part: secrets.PrivateKeyPart, Variable: "gatewayKey"}
	for operation, want := range map[string][]lifecycle.MaterialFile{"apply": {certificate, key}, "observe": {certificate}, "destroy": {certificate}} {
		_, files, cleanup, err := boundMaterial(e, r, operation, dependencyProofs{})
		if err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		cleanup()
		gateway := []lifecycle.MaterialFile{}
		for _, file := range files {
			if file.Secret == "gateway-tls" {
				gateway = append(gateway, file)
			}
		}
		if !reflect.DeepEqual(gateway, want) {
			t.Fatalf("%s binds %+v, want %+v", operation, gateway, want)
		}
	}
	for _, leaked := range []string{"BEGIN", "Z2F0ZXdheS1sZWFm", "Z2F0ZXdheS1rZXk"} {
		if strings.Contains(string(e.Block.Request), leaked) {
			t.Fatalf("the gateway request holds %q", leaked)
		}
	}
	e.Material["gateway-tls"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte(gatewayCertificatePEM)})
	if _, _, _, err := boundMaterial(e, r, "observe", dependencyProofs{}); err != nil {
		t.Fatalf("observation needs the key: %v", err)
	}
	_, _, _, err := boundMaterial(e, r, "apply", dependencyProofs{})
	refusedStop(t, err, cephUnconfigured, "a required Ceph credential component is not bound", "")
}

func TestMaterialProjectionUsesProvedPublicKeysAndPrivateFiles(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	bound, files, cleanup, err := boundMaterial(e, r, "apply", dependencyProofs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 5 {
		t.Fatalf("unexpected material files %+v", files)
	}
	registry, ok := bound.Material[registryMaterial].Part(secrets.ValuePart)
	if !ok || !bytes.Contains(registry, []byte("registry-password")) {
		t.Fatal("private registry JSON missing")
	}
	clear(registry)
	known, _ := bound.Material[knownHostsMaterial].Part(secrets.ValuePart)
	if bytes.Contains(known, []byte("host-private")) || !bytes.Contains(known, []byte("192.0.2.1 ssh-ed25519")) {
		t.Fatal("wrong host trust projection")
	}
	clear(known)
	cleanup()
	value, _ := bound.Material[registryMaterial].Part(secrets.ValuePart)
	if bytes.Contains(value, []byte("registry-password")) {
		t.Fatal("temporary registry material retained")
	}
	clear(value)
	original, _ := e.Material[r.RegistryRef].Part(secrets.PasswordPart)
	if string(original) != "registry-password" {
		t.Fatal("caller material was cleared")
	}
	clear(original)
}

func TestObservationUsesOnlyFleetIdentityAndKnownHostsAndFrozenDigest(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	e.Attempt, e.Resolution = 1, 1
	runtime := r
	runtime.Owner = e.ApplyOperation
	runtime.FSID = FSIDFor(e.ApplyOperation, r.Cluster)
	evidence := readyEvidence(runtime)
	evidence.Request = e.Block.RequestDigest
	runner := &recordingRunner{result: lifecycle.RunResult{Evidence: evidenceBytes(t, evidence), Produced: dashboardProduced(dashboardPassword)}}
	observation, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	if err != nil || observation.Effect != reconciliation.EffectCompleted || len(observation.Produced) != 1 || observation.Produced[0].Name != DashboardOutput {
		t.Fatalf("observation failed: %+v %v", observation, err)
	}
	lifecycle.ClearProduced(observation.Produced)
	call := runner.request
	if !call.NativeErrors {
		t.Fatal("Ceph invocation did not opt in to typed native errors")
	}
	if !reflect.DeepEqual(call.Outputs, []lifecycle.OutputFile{{Name: "dashboard", Variable: "dashboard"}}) {
		t.Fatalf("the cluster observation does not recapture its dashboard password: %+v", call.Outputs)
	}
	if call.Operation != "observe" || !call.Placement.Local() || call.Digest != e.Block.RequestDigest || len(call.Materials) != 2 {
		t.Fatalf("observation escaped read boundary: %+v", call)
	}
	if bytes.Contains(call.Canonical, []byte("private")) || bytes.Contains(call.Canonical, []byte("password")) {
		t.Fatal("secret in canonical request")
	}
	if _, ok := call.Material[r.RegistryRef]; ok {
		t.Fatal("observation received registry credential")
	}
	if _, ok := call.Material[r.ClusterKeyRef]; ok {
		t.Fatal("observation received native cluster private key")
	}
}

const dashboardPassword = "Xq7-Lm2_Rv9.Tk4-Wz8_Hn3.Pb6-Jd5_"

func dashboardProduced(values ...string) []lifecycle.Produced {
	produced := []lifecycle.Produced{}
	for _, value := range values {
		produced = append(produced, lifecycle.Produced{Name: DashboardOutput, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})})
	}
	return produced
}

func TestProducedDashboardPasswordIsBoundedToTheGeneratorsShape(t *testing.T) {
	r := coreRequest()
	good := dashboardProduced(dashboardPassword)
	defer lifecycle.ClearProduced(good)
	if err := validateProduced(good, r, true); err != nil {
		t.Fatal(err)
	}
	renamed := dashboardProduced(dashboardPassword)
	renamed[0].Name = "client"
	extraPart := []lifecycle.Produced{{Name: DashboardOutput, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(dashboardPassword), secrets.PasswordPart: []byte(dashboardPassword)})}}
	for name, bad := range map[string][]lifecycle.Produced{
		"missing": nil, "short": dashboardProduced(dashboardPassword[:31]), "long": dashboardProduced(dashboardPassword + "x"),
		"outside the alphabet": dashboardProduced("Xq7-Lm2_Rv9.Tk4-Wz8_Hn3.Pb6-Jd5!"), "two outputs": dashboardProduced(dashboardPassword, dashboardPassword),
		"another name": renamed, "another part": extraPart,
	} {
		err := validateProduced(bad, r, true)
		lifecycle.ClearProduced(bad)
		if err == nil {
			t.Fatalf("%s dashboard output accepted", name)
		}
		if strings.Contains(err.Error(), dashboardPassword[:8]) {
			t.Fatal("password in error")
		}
	}
	unoffered := dashboardProduced(dashboardPassword)
	defer lifecycle.ClearProduced(unoffered)
	if validateProduced(unoffered, r, false) == nil {
		t.Fatal("a dashboard password accepted from an unproved run")
	}
	pool := coreRequest()
	pool.Action = "pool"
	if validateProduced(unoffered, pool, true) == nil {
		t.Fatal("a pool block offered a dashboard password")
	}
}

func TestProducedClientMaterialRejectsAdminOrForeignCaps(t *testing.T) {
	r := coreRequest()
	r.Action = "client"
	r.Client = frozenClient(Client{Name: "consumer", Pool: "volumes", Access: "readOnly"})
	caps := map[string]string{"mon": "profile rbd", "mgr": "profile rbd-read-only pool=volumes", "osd": "profile rbd-read-only pool=volumes"}
	entries := []clientCredential{{Entity: "client.consumer", Key: base64.StdEncoding.EncodeToString([]byte("private-key")), Caps: caps}}
	encode := func() []lifecycle.Produced {
		data, _ := json.Marshal(entries)
		defer clear(data)
		return []lifecycle.Produced{{Name: "client", Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: data})}}
	}
	good := encode()
	defer lifecycle.ClearProduced(good)
	if err := validateProduced(good, r, true); err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []func(){func() { entries[0].Entity = "client.admin" }, func() { entries[0].Entity = "client.consumer"; caps["osd"] = "allow *" }, func() { caps["osd"] = "profile rbd-read-only pool=volumes"; entries[0].Key = "not-base64" }} {
		mutation()
		bad := encode()
		err := validateProduced(bad, r, true)
		lifecycle.ClearProduced(bad)
		if err == nil {
			t.Fatal("foreign or excessive credential accepted")
		}
		if strings.Contains(err.Error(), "private-key") {
			t.Fatal("credential in error")
		}
	}
}

func TestHostTrustComesFromOriginalCompletedInstallation(t *testing.T) {
	r := coreRequest()
	h := r.Hosts[0]
	h.HostKeyRef = ""
	frozen := installation.Request{Version: "os-install-anaconda-v1", Address: h.Address, SELinux: "managed", Requires: installation.Requires{SELinux: true}, ExpectedRelease: "9.8", Identity: installation.Identity{Context: "original", Object: h.Machine, Profile: "profile"}}
	request, err := frozen.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	marker, err := installation.MarkerFor(frozen, installFixtureDigest)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(installation.Evidence{Address: installation.NewAddressText(h.Address), HostKey: installation.NewGuestText(string(hostPublicKey())), Image: true, Marker: installation.NewGuestText(string(marker)), Network: true, NetworkReading: installation.NetworkCompared, NetworkReboot: true, SELinux: true, OS: installation.OSEvidence{ID: "rhel", VersionID: "9.8"}, Postcondition: true, Power: "On", Reachable: true, Request: installation.Digest(installFixtureDigest), Update: installation.UpdateEvidence{State: "none"}})
	proof := lifecycle.BlockEvidence{Kind: "Machine", Object: h.Machine, Implementation: installation.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: raw, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: "Machine", Object: h.Machine, Implementation: installation.Implementation, Request: request}, RequestDigest: installFixtureDigest}}
	e := lifecycle.Execution{ApplyOperation: "original", Operation: "destroy", Context: "renamed", ApplyProved: []lifecycle.BlockEvidence{proof}}
	if _, err := provedHostKey(h, e, dependencyProofs{}); err != nil {
		t.Fatal(err)
	}
	e.ApplyProved[0].Verb = reconciliation.Destroy
	if _, err := provedHostKey(h, e, dependencyProofs{}); err == nil {
		t.Fatal("destroy observation replaced installation identity")
	}
	e.ApplyProved = []lifecycle.BlockEvidence{proof}
	other := h
	other.Address = "192.0.2.200"
	if _, err := provedHostKey(other, e, dependencyProofs{}); err == nil {
		t.Fatal("host key reused at unproved address")
	}
	e.ApplyProved = nil
	if _, err := provedHostKey(h, e, dependencyProofs{}); err == nil {
		t.Fatal("missing original evidence replaced by live trust")
	}
}

func TestProvedHostKeyRequiresConvergedNetwork(t *testing.T) {
	h := coreRequest().Hosts[0]
	h.HostKeyRef = ""
	frozen := installation.Request{Version: "os-install-anaconda-v1", Address: h.Address, SELinux: "managed", Requires: installation.Requires{SELinux: true}, ExpectedRelease: "9.8", Identity: installation.Identity{Context: "original", Object: h.Machine, Profile: "profile"}}
	request, err := frozen.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	marker, err := installation.MarkerFor(frozen, installFixtureDigest)
	if err != nil {
		t.Fatal(err)
	}
	execution := func(network, reboot bool) lifecycle.Execution {
		raw, _ := json.Marshal(installation.Evidence{Address: installation.NewAddressText(h.Address), HostKey: installation.NewGuestText(string(hostPublicKey())), Image: true, Marker: installation.NewGuestText(string(marker)), Network: network, NetworkReading: installation.NetworkCompared, NetworkReboot: reboot, SELinux: true, OS: installation.OSEvidence{ID: "rhel", VersionID: "9.8"}, Postcondition: true, Power: "On", Reachable: true, Request: installation.Digest(installFixtureDigest), Update: installation.UpdateEvidence{State: "none"}})
		proof := lifecycle.BlockEvidence{Kind: "Machine", Object: h.Machine, Implementation: installation.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: raw, Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: "Machine", Object: h.Machine, Implementation: installation.Implementation, Request: request}, RequestDigest: installFixtureDigest}}
		return lifecycle.Execution{ApplyOperation: "original", Operation: "destroy", Context: "renamed", ApplyProved: []lifecycle.BlockEvidence{proof}}
	}
	if _, err := provedHostKey(h, execution(true, true), dependencyProofs{}); err != nil {
		t.Fatal(err)
	}
	if _, err := provedHostKey(h, execution(false, true), dependencyProofs{}); err == nil {
		t.Fatal("a host key was trusted before its network converged")
	}
	if _, err := provedHostKey(h, execution(true, false), dependencyProofs{}); err == nil {
		t.Fatal("a host key was trusted before its network was proved after a restart")
	}
}

type dependencyProofs struct{}

func (dependencyProofs) DataDisk(block reconciliation.Block, evidence []byte, path, serial string, size int64, rotational bool) bool {
	return libvirt.ProvedDataDisk(block, evidence, path, serial, size, rotational)
}
func (dependencyProofs) HostKey(proofs []lifecycle.BlockEvidence, machine, address string) (trust.HostKey, error) {
	return installation.ProvedHostKey(proofs, machine, address)
}

func (dependencyProofs) PackageTree(proofs []lifecycle.BlockEvidence, profile string) (PackageTree, error) {
	request, err := installation.ProvedPackageTree(proofs, profile)
	if err != nil {
		return PackageTree{}, err
	}
	return PackageTree{Context: request.Identity.Context, Media: request.Media.Name, MediaSHA256: request.Media.SHA256, MediaSize: request.Media.Size, Path: request.Publication.Path}, nil
}

func (dependencyProofs) FIPS([]lifecycle.BlockEvidence, string, string) error { return nil }

func (dependencyProofs) PhysicalMachine(reconciliation.Block, []byte) (PhysicalIdentity, bool, error) {
	return PhysicalIdentity{}, false, failure("lifecycle.state", "physical proof unavailable", "")
}

func TestAnObservationNoOperationRecordsDeclaresAndTakesOverNoOutput(t *testing.T) {
	cluster := coreRequest()
	client := coreRequest()
	client.Action, client.Client = "client", frozenClient(Client{Name: "consumer", Pool: "volumes", Access: "readOnly"})
	user := coreRequest()
	user.Action, user.ObjectUser = "object-user", &ObjectUser{DisplayName: "app-writer", Gateway: "objects", Name: "app-writer", Realm: "objects", Zone: "objects", ZoneGroup: "objects"}
	caps := map[string]string{"mon": "profile rbd", "mgr": "profile rbd-read-only pool=volumes", "osd": "profile rbd-read-only pool=volumes"}
	for _, tt := range []struct {
		name     string
		kind     api.Kind
		request  Request
		output   string
		block    func(*lifecycle.Execution)
		evidence func(*Evidence)
		produced func() []lifecycle.Produced
	}{
		{"cluster", api.CephCluster, cluster, DashboardOutput, func(*lifecycle.Execution) {}, func(*Evidence) {}, func() []lifecycle.Produced { return dashboardProduced(dashboardPassword) }},
		{"client", api.CephClient, client, ClientOutput, func(e *lifecycle.Execution) {
			e.Block.ID, e.Block.Kind, e.Block.Object = ClientBlockID("consumer"), string(api.CephClient), "consumer"
		}, func(e *Evidence) { e.Client = "client.consumer" }, func() []lifecycle.Produced { return clientProduced(t, "client.consumer", caps) }},
		{"object-user", api.CephObjectUser, user, ObjectUserOutput, func(e *lifecycle.Execution) {
			e.Block.ID, e.Block.Kind, e.Block.Object = ObjectUserBlockID("app-writer"), string(api.CephObjectUser), "app-writer"
		}, func(e *Evidence) { e.Resource = ResourceEvidence{ID: "app-writer"} }, func() []lifecycle.Produced { return userProduced(userMaterial) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := executionFor(t, tt.request)
			tt.block(&e)
			e = withMaterial(e, tt.request)
			runtime := tt.request
			runtime.Owner, runtime.FSID = e.ApplyOperation, FSIDFor(e.ApplyOperation, tt.request.Cluster)
			evidence := readyEvidence(runtime)
			evidence.Request = e.Block.RequestDigest
			tt.evidence(&evidence)
			runner := &recordingRunner{result: lifecycle.RunResult{Evidence: evidenceBytes(t, evidence)}}
			observation, err := New(tt.kind, runner).Observe(context.Background(), e)
			if err != nil || observation.Effect != reconciliation.EffectCompleted || len(observation.Produced) != 0 {
				t.Fatalf("an unrecorded observation returned %+v (%v)", observation, diagnostics.Of(err))
			}
			if !runner.request.Unrecorded || len(runner.request.Outputs) != 0 {
				t.Fatalf("an unrecorded observation ran unrecorded %t with outputs %+v", runner.request.Unrecorded, runner.request.Outputs)
			}
			runner.result.Produced = tt.produced()
			if observation, err := New(tt.kind, runner).Observe(context.Background(), e); err == nil || observation.Effect != reconciliation.EffectUnknown || len(observation.Produced) != 0 {
				t.Fatalf("an unrecorded observation took over undeclared material: %+v (%v)", observation, err)
			}
			e.Attempt, e.Resolution = 1, 1
			runner.result.Produced = tt.produced()
			observation, err = New(tt.kind, runner).Observe(context.Background(), e)
			if err != nil || observation.Effect != reconciliation.EffectCompleted || len(observation.Produced) != 1 || observation.Produced[0].Name != tt.output {
				t.Fatalf("a resolution's observation returned %+v (%v)", observation, diagnostics.Of(err))
			}
			lifecycle.ClearProduced(observation.Produced)
			if want := []lifecycle.OutputFile{{Name: tt.output, Variable: tt.output}}; runner.request.Unrecorded || !reflect.DeepEqual(runner.request.Outputs, want) {
				t.Fatalf("a resolution's observation ran unrecorded %t with outputs %+v", runner.request.Unrecorded, runner.request.Outputs)
			}
			runner.result.Produced = nil
			if observation, err := New(tt.kind, runner).Observe(context.Background(), e); err == nil || observation.Effect != reconciliation.EffectUnknown {
				t.Fatalf("a resolution's observation proved completion without its recapture: %+v (%v)", observation, err)
			}
		})
	}
}

func TestAPartialCephProjectionCannotCarryReturnedMaterial(t *testing.T) {
	request := coreRequest()
	execution := withMaterial(executionFor(t, request), request)
	execution.Projecting = true
	runtime := coreRuntime(request)
	runtime.Owner, runtime.FSID = execution.ApplyOperation, FSIDFor(execution.ApplyOperation, request.Cluster)
	proof := readyEvidence(runtime)
	proof.Request, proof.Ready, proof.Partial = execution.Block.RequestDigest, false, true
	const canary = "synthetic-projected-output"
	runner := &recordingRunner{result: lifecycle.RunResult{
		Outcome: "unchanged", Evidence: evidenceBytes(t, proof), Produced: dashboardProduced(canary),
		Projected: json.RawMessage(`{"hosts":[{"name":"node-1","labels":["` + canary + `"]}],"image":"","version":"1"}`),
	}}
	observation, err := New(api.CephCluster, runner).Observe(context.Background(), execution)
	if len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != cephResultInvalid.Code ||
		observation.Effect != reconciliation.EffectUnknown || len(observation.Projected) != 0 || len(observation.Produced) != 0 {
		t.Fatal("the unrecorded observation exposed a projection accompanying undeclared material")
	}
}

func TestThePoolIdentityRemedyNamesTheCreationWitness(t *testing.T) {
	d := diagnostics.Of(adapterRefusals()["pool-identity"])
	if len(d) != 1 {
		t.Fatalf("pool-identity is %+v", d)
	}
	for _, step := range []string{"recorded OSD map bound", "ceph osd pool ls detail", "creation parameters", "do not remove a pool whose owner is unproved"} {
		if !strings.Contains(d[0].Message+" "+d[0].Remediation, step) {
			t.Errorf("the pool-identity refusal omits %q: %+v", step, d[0])
		}
	}
}

const installFixtureDigest = "1111111111111111111111111111111111111111111111111111111111111111"
