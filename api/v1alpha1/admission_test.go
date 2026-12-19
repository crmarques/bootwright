package v1alpha1

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

// Proves: INPUT-26, NETWORKS-29, OPENSHIFT-69, MACHINES-25
func TestEffectiveAdmission(t *testing.T) {
	objects, packages := exampleDocuments(t)
	var c *OpenShiftClusterSpec
	var m *MachineSpec
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *OpenShiftClusterSpec:
			if len(s.Nodes) > 1 {
				c = s
			}
		case *MachineSpec:
			if s.Hardware != nil && len(s.Hardware.DataDisks) > 0 {
				m = s
			}
		}
	}
	c.Nodes[0].FQDN = "node.example.test"
	c.Nodes[1].FQDN = c.Nodes[0].FQDN
	if err := ValidateBlueprint(objects, packages); err == nil || !strings.Contains(err.Error(), "DNS") {
		t.Errorf("duplicate node: %v", err)
	}
	c.Nodes[1].FQDN = ""
	disk := m.Hardware.DataDisks[0]
	disk.SerialNumber = "EXTRA"
	disk.WWN = ""
	disk.OnInstall, disk.OnRemoval = "retain", "retain"
	m.Hardware.DataDisks = append(m.Hardware.DataDisks, disk)
	var problem *InputIssue
	if err := ValidateBlueprint(objects, packages); !errors.As(err, &problem) || problem.Code != "machines.invalid" {
		t.Errorf("unclaimed disk: %v", err)
	}
}

// Proves: NETWORKS-29, INPUT-26
func TestDefaultRanges(t *testing.T) {
	for _, tc := range []struct {
		width int
		cidr  string
	}{{32, "172.30.0.0/24"}, {32, "10.128.0.0/16"}, {128, "fd01::/64"}, {128, "fd02::/120"}} {
		g := infrastructure{networks: []deploymentNetwork{{name: "collision", prefixes: []netip.Prefix{netip.MustParsePrefix(tc.cidr)}}}}
		for _, n := range []*OpenShiftNetworking{nil, {ClusterNetwork: []ClusterNetwork{{}}}} {
			if err := g.clusterAddresses("demo", &OpenShiftClusterSpec{Networking: n}, nil, tc.width); err == nil {
				t.Errorf("accepted %s", tc.cidr)
			}
		}
	}
}
