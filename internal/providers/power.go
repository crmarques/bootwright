package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

var powerRefused = errors.New("machines.power-refused")
var unknownPower = errors.New("safety.unknown-state")

type MachineState struct {
	Name     string `json:"machine"`
	Identity string `json:"identity"`
	Power    string `json:"power"`
	Media    string `json:"media"`
}

type Control struct {
	local            services.LocalRunner
	driver           engine.Driver
	host             engine.Driver
	step, parent     plan.Step
	record, provider engine.Record
	owner, name      string
	media            func() (string, error)
	mediaID          string
}

func MachineControl(owner, name string, spec *api.MachineSpec, local services.LocalRunner, run engine.Execution) (*Control, error) {
	if spec.Access != nil && spec.Access.Local != nil {
		return nil, controllerTarget
	}
	if spec.OS.Provided != nil || spec.Hardware == nil || local == nil {
		return nil, powerRefused
	}
	id := "Machine/" + name
	provider := "MachineProvider/" + spec.Hardware.ProviderRef
	m := &Control{owner: owner, name: name, local: local, driver: run.Drivers[id], record: run.State.Records[id], host: run.Drivers[provider], provider: run.State.Records[provider]}
	for _, s := range run.Operation.Plan.Steps {
		switch s.ID {
		case id:
			m.step = s
		case provider:
			m.parent = s
		}
	}
	ready := func(s plan.Step, r engine.Record) bool {
		return s.ID != "" && r.Outcome == "done" && r.Identity != "" && s.Request == r.Request && r.Immutable == s.Immutable && r.Object == s.Object
	}
	if !ready(m.step, m.record) || m.driver == nil {
		return nil, powerRefused
	}
	if spec.Hardware.ProviderRef != "" && (m.host == nil || !ready(m.parent, m.provider)) {
		return nil, powerRefused
	}
	if d, ok := m.driver.(osInstall); ok {
		if d.guest == nil {
			m.driver = d.hardware
		} else {
			m.driver = d.guest
			m.step = d.steps[id+"/allocate"]
			m.record = run.State.Records[m.step.ID]
			if !ready(m.step, m.record) {
				return nil, powerRefused
			}
		}
	}
	m.step.Action = "check"
	return m, nil
}

func (m *Control) verify(ctx context.Context) error {
	if m.host != nil {
		seen, err := m.host.Observe(ctx, m.parent, m.provider)
		if err != nil {
			return err
		}
		if !seen.Verified || seen.Identity != m.provider.Identity || !slices.Equal(seen.Receipts, m.provider.Receipts) {
			return hostNotReady
		}
	}
	seen, err := m.driver.Observe(ctx, m.step, m.record)
	if err != nil {
		return err
	}
	if !seen.Verified || seen.Identity != m.record.Identity {
		return diagnostics.ErrIdentityMismatch
	}
	return nil
}

type powerPort struct {
	arm                      string
	controller, port, values object
	parts                    map[string][]byte
}

func (m *Control) access(ctx context.Context, write bool) (powerPort, error) {
	p := powerPort{controller: object{"tlsVerify": true}, port: object{"verify": true, "userVariable": "user", "pinnedUUIDVariable": "pinnedUUIDBase64", "pinnedSerialVariable": "pinnedSerialBase64"}, values: object{}, parts: map[string][]byte{}}
	var endpoint, login, bundle, uuid, serial string
	var read services.Credentials
	var err error
	encode := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	switch d := m.driver.(type) {
	case *physical:
		p.arm = "baremetal"
		self, e := d.identity()
		if e != nil {
			return p, e
		}
		if err = self.exclude(d.proof.UUID, d.proof.Addresses); err != nil {
			return p, err
		}
		endpoint, login, bundle, read = d.claim.Endpoint, d.login, d.bundle, d.read
		uuid, serial = d.proof.UUID, d.proof.Serial
		p.port["verification"] = "full"
		p.controller["tlsVerification"] = "full"
		p.values["controllerHostUUIDBase64"] = encode(self.uuid)
		p.values["controllerHostMACsBase64"] = encode(strings.Join(self.addresses, ","))
		p.values["expectedMACsBase64"] = encode(strings.Join(d.proof.Addresses, ","))
	case *virtMachine:
		p.arm = "kubevirt"
		k := d.host.provider.KubeVirt
		endpoint, login = "kubevirt:"+k.Namespace+"/"+d.name, k.KubeconfigRef
		uuid, serial, err = d.portIdentities(m.record)
		if err != nil {
			return p, err
		}
		p.port["mediaVolume"] = d.name + "-media"
		if k.HostClusterRef != "" {
			login = k.HostClusterRef
			p.controller["hostCluster"] = login
			p.parts["user"], err = d.host.managedConfig(ctx, write)
		} else {
			var parts map[string][]byte
			parts, _, err = d.host.read(login, "")
			p.parts["user"] = parts["kubeconfig"]
		}
		if err != nil {
			return p, err
		}
	case *sphereVM:
		p.arm = "vsphere"
		pin, e := d.pin(m.record)
		if e != nil {
			return p, e
		}
		raw, e := json.Marshal(pin)
		if e != nil {
			return p, e
		}
		uuid, serial = textField(pin, "vcenterUUID"), string(raw)
		volume, e := d.mediaVolume()
		if e != nil {
			return p, e
		}
		p.port["mediaVolume"] = volume
		endpoint, login, bundle, read = centerURL(d.center), d.center.CredentialsRef, d.center.TrustBundleRef, d.read
	default:
		return p, powerRefused
	}
	if read != nil {
		auth, ca, e := read(login, bundle)
		if e != nil {
			return p, e
		}
		p.port["passwordVariable"] = "password"
		p.parts["user"], p.parts["password"] = auth["username"], auth["password"]
		if bundle != "" {
			p.controller["trustBundleRef"] = bundle
			p.port["caVariable"] = "ca"
			p.parts["ca"] = ca["ca.crt"]
		}
	}
	for _, part := range p.parts {
		if len(part) == 0 {
			return p, diagnostics.ErrUnfitValue
		}
	}
	if uuid == "" || serial == "" {
		return p, powerRefused
	}
	p.controller["endpoint"], p.port["endpoint"], p.controller["credentialsRef"] = endpoint, endpoint, login
	p.values["pinnedUUIDBase64"], p.values["pinnedSerialBase64"] = encode(uuid), encode(serial)
	return p, nil
}

func (d *sphereVM) mediaVolume() (string, error) {
	raw, err := json.Marshal(object{"name": d.request["name"], "owner": d.request["owner"], "datacenter": d.request["datacenter"], "datastore": d.request["stagingDatastore"], "folder": d.request["stagingFolder"]})
	return string(raw), err
}

func (m *Control) invoke(ctx context.Context, verb string, hard bool) (MachineState, error) {
	out := MachineState{Name: m.name, Identity: m.record.Identity, Power: "unknown", Media: "unknown"}
	if d, ok := m.driver.(*domain); ok {
		return d.power(ctx, m.record, verb, hard, out)
	}
	read := verb == "check"
	p, err := m.access(ctx, !read)
	if err != nil {
		return out, err
	}
	paths, close, err := runner.Lend(p.parts)
	if err != nil {
		return out, err
	}
	defer close()
	book := "power"
	target := object{"arm": p.arm, "controller": p.controller, "machinePort": p.port}
	req := object{"placement": object{"connection": "local"}}
	if read {
		book = "power_read"
		target["object"] = m.name
		req["version"], req["targets"], req["context"], req["media"] = "machine-power-read-v1", []object{target}, m.owner, true
	} else {
		for k, v := range target {
			req[k] = v
		}
		req["version"], req["verb"], req["force"] = "machine-power-v1", verb, hard
		if verb == "eject-media" {
			if m.mediaID == "" {
				return out, powerRefused
			}
			req["mediaIdentity"] = m.mediaID
		}
		req["identity"] = object{"ownershipId": m.owner, "object": m.name, "block": m.step.ID}
	}
	hash := digest([]any{req, m.record.Identity, m.record.Request})
	prefix := "bootwright_machine_" + book + "_"
	vars := object{"bootwright_run_scratch": filepath.Dir(paths["user"]), prefix + "request": req, prefix + "digest": hash, prefix + "material": paths, prefix + "values": p.values}
	raw, err := m.local.Local(ctx, "machine/"+book+".yml", vars)
	if err != nil {
		return out, unknownPower
	}
	var result struct {
		Evidence struct {
			Request, Machine, Power, Previous, Media string
			Postcondition                            bool
			Machines                                 []MachineState
		}
	}
	if len(raw) > 65536 || json.Unmarshal(raw, &result) != nil || result.Evidence.Request != hash {
		return out, unknownPower
	}
	e := result.Evidence
	if read {
		if len(e.Machines) != 1 || e.Machines[0].Name != m.name {
			return out, unknownPower
		}
		seen := e.Machines[0]
		if !slices.Contains([]string{"none", "present", "unknown"}, seen.Media) {
			return out, unknownPower
		}
		out.Media = seen.Media
		e.Power = seen.Power
	} else if e.Machine != m.name || !e.Postcondition || verb == "stop" && e.Power != "off" || (verb == "start" || verb == "restart") && e.Power != "on" || verb == "restart-bmc" && e.Power != e.Previous {
		return out, unknownPower
	}
	if e.Power != "on" && e.Power != "off" {
		return out, unknownPower
	}
	if verb == "eject-media" {
		if e.Media != "none" || e.Power != e.Previous {
			return out, unknownPower
		}
		out.Media = e.Media
	}
	out.Power = e.Power
	return out, nil
}

func (m *Control) Check(ctx context.Context, verb string) (MachineState, error) {
	if err := m.verify(ctx); err != nil {
		return MachineState{Name: m.name, Power: "unknown", Media: "unknown"}, err
	}
	out, err := m.invoke(ctx, "check", false)
	if err != nil {
		return out, err
	}
	switch verb {
	case "check", "stop":
	case "eject-media":
		if out.Media == "none" {
			return out, nil
		}
		if out.Media != "present" || m.media == nil {
			return out, powerRefused
		}
		media, err := m.media()
		if err != nil || media == "" || m.mediaID != "" && m.mediaID != media {
			return out, powerRefused
		}
		m.mediaID = media
	case "start", "restart":
		if out.Media != "none" || verb == "restart" && out.Power != "on" {
			return out, powerRefused
		}
	case "restart-bmc":
		if _, physical := m.driver.(*physical); !physical || out.Media != "none" {
			return out, powerRefused
		}
	default:
		return out, powerRefused
	}
	return out, nil
}

func (m *Control) Change(ctx context.Context, verb string, hard bool, approved MachineState) (MachineState, error) {
	current, err := m.Check(ctx, verb)
	if err != nil {
		return current, err
	}
	if current != approved || verb == "check" || hard && verb != "stop" && verb != "restart" {
		return current, powerRefused
	}
	if verb == "eject-media" && current.Media == "none" || verb == "start" && current.Power == "on" || verb == "stop" && current.Power == "off" {
		return current, nil
	}
	return m.invoke(ctx, verb, hard)
}
