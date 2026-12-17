package providers

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: SERVICES-S1, MACHINES-S19, MACHINES-22, MACHINES-44, MACHINES-63
// Run the Go requests through the real argument specs, tasks and result
// channel. Replace only the native probes in this test's private collection.
func TestInitialObservationRoles(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	ctx := t.Context()
	root := t.TempDir()
	if err := runner.Prepare(ctx, root, "/usr/bin/python3"); err != nil {
		t.Fatal(err)
	}
	local := &runner.Ansible{}
	local.Installed(root)
	stub := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, "collections/ansible_collections/bootwright/core/plugins/modules", name+".py")
		if err := os.WriteFile(path, []byte("#!/usr/bin/python\nfrom ansible.module_utils.basic import AnsibleModule\n"+body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	owner := "ctx-" + strings.Repeat("c", 32)
	t.Run("artifact", func(t *testing.T) {
		stub("infra_service_ownership", `
from ansible_collections.bootwright.core.plugins.module_utils import service_claims
m=AnsibleModule(argument_spec=dict(request=dict(type="dict"),creator=dict(type="str"),state=dict(type="str",choices=["proved"])))
service_claims.for_request(m.params["request"],m.params["creator"])
m.exit_json(changed=False,held=False,owned=False)
`)
		host := api.Object{Kind: api.Machine, Metadata: api.Metadata{Name: "controller"}, Spec: &api.MachineSpec{
			OS: api.MachineOS{Provided: &struct{}{}}, Access: &api.MachineAccess{Local: &struct{}{}},
			Network: &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.10"}}},
		}}
		obj := api.Object{Kind: api.ArtifactServer, Metadata: api.Metadata{Name: "media"}, Spec: &api.ArtifactServerSpec{
			MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "https", AddressRef: "ip"}}, TLS: api.ServiceTLS{SecretRef: "serving"},
		}}
		pending := func(string, string) (map[string][]byte, map[string][]byte, error) {
			return nil, nil, services.PendingCredential
		}
		d, err := services.NewManaged(local, pending, "lab", owner, "op-"+strings.Repeat("a", 32), obj, []api.Object{host, obj})
		if err != nil {
			t.Fatal(err)
		}
		digest, err := d.Digest()
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Observe(ctx, plan.Step{ID: obj.Identity(), Request: digest}, engine.Record{})
		if err != nil || got.State != "absent" || !got.Stopped {
			t.Fatal(got, err)
		}
	})
	t.Run("BMC info", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if u, p, ok := r.BasicAuth(); !ok || u != "test" || p != "fake" || r.Method != "GET" {
				t.Error("expected authenticated GET")
			}
			switch r.URL.Path {
			case "/redfish/v1/Systems/1":
				w.Write([]byte(`{"PowerState":"Off","Links":{"ManagedBy":[{"@odata.id":"/redfish/v1/Managers/1"}]},"Storage":{"@odata.id":"/storage"}}`))
			case "/redfish/v1/Managers/1":
				w.Write([]byte(`{"FirmwareVersion":"1.0"}`))
			case "/storage":
				w.Write([]byte(`{"Members":[{"@odata.id":"/storage/a"}]}`))
			case "/storage/a":
				w.Write([]byte(`{"Drives":[{"@odata.id":"/disk"}]}`))
			case "/redfish/v1/Systems/1/VirtualMedia":
				// A monitoring account can read the controller but lack media access.
				w.WriteHeader(http.StatusForbidden)
			case "/disk":
				w.Write([]byte(`{"Status":{"State":"Disabled","Health":"Warning"}}`))
			default:
				t.Error("unexpected Redfish request")
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		d := physical{local: local, read: func(string, string) (map[string][]byte, map[string][]byte, error) {
			return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})}, nil
		}}
		d.configureBMC(api.MachineBMC{Address: srv.URL + "/redfish/v1/Systems/1", CredentialsRef: "login", TLS: &api.BMCTLS{TrustBundleRef: "ca"}})
		got, err := d.endpointInfo(t.Context(), "node")
		if err != nil || got.Identity != "unchecked" || got.Media != "unknown" || got.Power != "off" || len(got.Managers) != 1 || got.Managers[0].Firmware != "1.0" || len(got.Drives) != 1 || got.Drives[0].State != "Disabled" {
			t.Fatal(got, err)
		}
	})
	t.Run("BMC TLS", func(t *testing.T) {
		testBMCTransport(t, local)
	})
	t.Run("hardware", func(t *testing.T) {
		const inspect = `
m=AnsibleModule(argument_spec={key:dict(type="raw") for key in ("endpoint","user","password","verify","verification","ca_data","read_disks","volume_ref")})
`
		stub("redfish_system_inspect", inspect+`m.exit_json(changed=False,observation=dict(uuid="11111111-1111-1111-1111-111111111111",serial="synthetic",failures=[],addresses=["00:00:5e:00:53:01"],power="Off"))
`)
		stub("redfish_system_read", `
m=AnsibleModule(argument_spec={key:dict(type="raw") for key in ("endpoint","user","password","verify","verification","ca_data","expected_macs","pinned_uuid_base64","pinned_serial_base64","media")})
m.exit_json(changed=False,power="Off",media="",media_present=False)
`)
		h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", CredentialsRef: "login", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: "00:00:5e:00:53:01"}}}
		read := func(string, string) (map[string][]byte, map[string][]byte, error) {
			return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("fixture")}, nil
		}
		s := plan.Step{ID: "Machine/node", Object: "Machine/node", Request: strings.Repeat("a", 64)}
		d := newPhysical(workspace.Store{Root: t.TempDir()}, owner, s.ID, &api.MachineHardware{}, h, local, read)
		d.identity = func() (controllerIdentity, error) {
			return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
		}
		target := Control{owner: owner, name: "node", step: s, driver: d, local: local, bare: d}
		seen, err := target.Check(ctx, "check")
		if err != nil || seen.Power != "off" || seen.Media != "none" {
			t.Fatal(seen, err)
		}
		stub("redfish_system_inspect", inspect+`m.exit_json(changed=False,observation=dict(uuid="11111111-1111-1111-1111-111111111111",serial="synthetic",failures=[],addresses=["00:00:5e:00:53:03"],power="Off"))
`)
		if _, err := target.Check(ctx, "check"); err != diagnostics.ErrIdentityMismatch {
			t.Fatalf("wrong NIC inventory: %v", err)
		}
		stub("redfish_system_inspect", inspect+`m.fail_json(msg="sensitive response", transport_fault="certificate", unanswered=False)
`)
		if _, err := target.Check(ctx, "check"); err == nil || !strings.Contains(err.Error(), "TLS") || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("expected only the bounded TLS diagnosis, got %v", err)
		}
		run := engine.Execution{State: &engine.State{}, Operation: &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{s}}}, Drivers: map[string]engine.Driver{s.ID: d}}
		if result := run.Preview(ctx, true)[0]; result.Decision != "blocked" || result.Reason != "safety.unknown-state" || !strings.Contains(result.Note, "TLS") {
			t.Fatal(result)
		}
	})
}

// Proves: MACHINES-16, MACHINES-17, MACHINES-S13
// Exercise the shipped module and HTTPS transport before stubbing hardware.
// A 401 proves that TLS completed and the synthetic login reached the server.
func testBMCTransport(t *testing.T, local *runner.Ansible) {
	makeCert := func(ca bool, expiry time.Time) (tls.Certificate, []byte) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"unmatched.example.test"},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: expiry, BasicConstraintsValid: true, IsCA: ca,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	expiry := time.Now().Add(time.Hour)
	leaf, pin := makeCert(false, expiry)
	_, wrong := makeCert(false, expiry)
	_, ca := makeCert(true, expiry)
	_, expired := makeCert(false, time.Now().Add(-time.Minute))
	var calls atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if _, _, ok := r.BasicAuth(); !ok {
			t.Error("expected synthetic login")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}}
	srv.StartTLS()
	defer srv.Close()
	h := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: srv.URL + "/redfish/v1/Systems/1", CredentialsRef: "login", TLS: &api.BMCTLS{TrustBundleRef: "pin"}}, NICs: []api.PhysicalNIC{{Name: "en0", MACAddress: "00:00:5e:00:53:01"}}}
	step := plan.Step{ID: "Machine/node", Request: strings.Repeat("a", 64)}
	for _, tc := range []struct {
		name, mode string
		bundle     []byte
		want       error
	}{
		{"default checks hostname", "", pin, diagnostics.ErrCertificate},
		{"wrong leaf", "certificate", wrong, diagnostics.ErrCertificate},
		{"missing", "certificate", nil, diagnostics.ErrUnfitValue},
		{"CA", "certificate", ca, diagnostics.ErrUnfitValue},
		{"multiple", "certificate", append(append([]byte{}, pin...), wrong...), diagnostics.ErrUnfitValue},
		{"expired", "certificate", expired, diagnostics.ErrUnfitValue},
		{"exact pin", "certificate", pin, diagnostics.ErrCredential},
	} {
		h.BMC.TLS.Verification = tc.mode
		read := func(string, string) (map[string][]byte, map[string][]byte, error) {
			return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": tc.bundle}, nil
		}
		d := newPhysical(workspace.Store{Root: t.TempDir()}, "test", step.ID, &api.MachineHardware{}, h, local, read)
		if tc.name == "exact pin" {
			if _, err := d.endpointInfo(t.Context(), "node"); err != diagnostics.ErrCredential {
				t.Fatal(err)
			}
		}
		_, err := d.inspect(t.Context(), step)
		if err != tc.want || (calls.Load() != 0) != (tc.want == diagnostics.ErrCredential) {
			t.Fatalf("%s: got %v and %d requests, wanted %v", tc.name, err, calls.Load(), tc.want)
		}
	}
}
