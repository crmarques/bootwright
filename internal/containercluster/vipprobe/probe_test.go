package vipprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/openshift"
	"github.com/crmarques/bootwright/internal/substrate"
)

type watchProbe struct {
	answer    Answer
	reachErr  error
	mac       net.HardwareAddr
	lookupErr error
	ports     []int
	lookups   int
}

func (p *watchProbe) Reach(_ context.Context, address netip.Addr, ports []int) (Answer, Flow, error) {
	p.ports = append(p.ports, ports...)
	flow := Flow{Source: netip.MustParseAddrPort("192.0.2.20:20000"), Destination: netip.AddrPortFrom(address, uint16(ports[0]))}
	return p.answer, flow, p.reachErr
}

func (p *watchProbe) Neighbour(Flow) (net.HardwareAddr, bool, error) {
	p.lookups++
	return p.mac, p.mac != nil, p.lookupErr
}

func TestVIPFreeRowsFromProbeAnswers(t *testing.T) {
	mac, err := net.ParseMAC("02:00:00:fc:02:57")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		probe    watchProbe
		declared map[string]string
		status   string
		summary  string
		lookups  int
	}{
		{"silent", watchProbe{answer: Silent}, nil, "passed", "no host answered", 0},
		{"foreign", watchProbe{answer: Answered, mac: mac}, nil, "failed", mac.String(), 1},
		{"declared", watchProbe{answer: Answered, mac: mac}, map[string]string{mac.String(): "node"}, "deferred", "Machine/node", 1},
		{"routed", watchProbe{answer: Answered}, nil, "deferred", "without a proved local neighbour", 1},
		{"lookup unavailable", watchProbe{answer: Answered, lookupErr: errors.New("private details")}, nil, "deferred", "without a proved local neighbour", 1},
		{"no route", watchProbe{answer: NoRoute}, nil, "deferred", "no route", 0},
		{"probe error", watchProbe{answer: ProbeError, reachErr: errors.New("private details")}, nil, "deferred", "could not complete", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vips := []openshift.VirtualIP{{Slot: "api", Address: "192.0.2.57"}, {Slot: "api-int", Address: "192.0.2.57"}}
			rows := Rows(t.Context(), &tc.probe, "test", vips, tc.declared)
			if len(rows) != 2 || !slices.Equal(tc.probe.ports, []int{6443}) || tc.probe.lookups != tc.lookups {
				t.Fatalf("api and api-int must share one probe, got %v, %v, %d", rows, tc.probe.ports, tc.probe.lookups)
			}
			for i, row := range rows {
				if row.Status != tc.status || !strings.Contains(row.Summary, tc.summary) || !strings.Contains(row.Summary, vips[i].Slot) ||
					strings.Contains(row.Summary, "private details") {
					t.Fatalf("unexpected %s row: %+v", vips[i].Slot, row)
				}
				if row.Status == "failed" && !strings.Contains(row.Remedy, "spec.install.endpoints."+vips[i].Slot+".address") {
					t.Fatalf("missing precise repair in row %+v", row)
				}
			}
		})
	}
	p := &watchProbe{answer: Silent}
	Rows(t.Context(), p, "test", []openshift.VirtualIP{{Slot: "ingress", Address: "2001:db8::57"}}, nil)
	if !slices.Equal(p.ports, []int{443}) {
		t.Fatalf("IPv6 ingress used ports %v", p.ports)
	}
}

func object(kind api.Kind, name string, spec api.Value) api.Object {
	return api.NewObject(kind, name, api.Value{}, spec)
}

func record(name string, value api.Value) api.Value {
	return api.MapValue(api.FieldValue{Name: name, Value: value})
}

func TestVIPFreeAttributesEveryArmsNodeMAC(t *testing.T) {
	const contextName = "vip-fixture"
	identity := substrate.LibvirtIdentity{Context: contextName, OwnershipID: "ctx-cccccccccccccccccccccccccccccccc"}
	const metalMAC = "02:00:00:00:00:45"
	const sphereMAC = "00:50:56:04:01:01"
	cases := []struct {
		arm      substrate.Arm
		name     string
		authored string
	}{
		{substrate.ArmLibvirt, "guest", ""},
		{substrate.ArmKubeVirt, "pod-guest", ""},
		{substrate.ArmVSphere, "default-nic", ""},
		{substrate.ArmVSphere, "pinned-nic", sphereMAC},
		{substrate.ArmBaremetal, "server", metalMAC},
	}
	var objects []api.Object
	var nodes []api.Value
	want := map[string]string{}
	for _, tc := range cases {
		provider := tc.name + "-provider"
		objects = append(objects, object(api.InfraProvider, provider, record(string(tc.arm), api.MapValue())))
		nic := record("name", api.StringValue("eth0"))
		if tc.authored != "" {
			nic = nic.With("macAddress", api.StringValue(strings.ToUpper(tc.authored)))
		}
		machine := object(api.Machine, tc.name, record("hardware", record("providerRef", api.StringValue(provider)).
			With("nics", api.ListValue(nic))))
		objects = append(objects, machine)
		nodes = append(nodes, record("machineRef", api.StringValue(tc.name)))
		mac := tc.authored
		if tc.arm == substrate.ArmLibvirt {
			mac = identity.InterfaceMAC(machine.Name(), "eth0")
		} else if mac == "" {
			mac = substrate.NICAddress(tc.arm, contextName, machine, "eth0")
		}
		want[mac] = tc.name
	}
	objects = append(objects, object(api.Machine, "other", record("hardware",
		record("providerRef", api.StringValue("guest-provider")).With("nics", api.ListValue(record("name", api.StringValue("eth0")))))))
	catalog := api.NewCatalog(objects)
	cluster := object(api.OpenShiftCluster, "tested", record("nodes", api.ListValue(nodes...)))
	got := DeclaredNodeMACsForContext(catalog, identity, cluster)
	if len(got) != len(want) {
		t.Fatalf("node MACs = %v, wanted %v", got, want)
	}
	for mac, name := range want {
		if got[mac] != name {
			t.Fatalf("MAC %s = %q, wanted Machine/%s", mac, got[mac], name)
		}
	}
}
