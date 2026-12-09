//go:build linux && amd64

package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

func claimConstructorSamples() map[string]string {
	endpoint := "https://bmc-01.example.test/redfish/v1/Systems/1"
	return map[string]string{
		"infrastructureservices.ControllerReservationKey":      infrastructureservices.ControllerReservationKey(endpoint).String(),
		"infrastructureservices.ControllerMediaReservationKey": infrastructureservices.ControllerMediaReservationKey(endpoint).String(),
		"infrastructureservices.PathReservationKey":            infrastructureservices.PathReservationKey("/srv/tree").String(),
		"infrastructureservices.BridgeUseReservationKey":       infrastructureservices.BridgeUseReservationKey("br-edge").String(),
		"infrastructureservices.SSHIngressReservationKey":      infrastructureservices.SSHIngressReservationKey().String(),
		"ceph.OrchestratorKey":                                 ceph.OrchestratorKey("example"),
		"ceph.ManagerRestartKey":                               ceph.ManagerRestartKey("example"),
		"ceph.ObjectRootKey":                                   ceph.ObjectRootKey("example"),
		"reconciliation.HostConfigKey":                         reconciliation.HostConfigKey("node-01"),
		"reconciliation.RegistryPushKey":                       reconciliation.RegistryPushKey("mirror-registry"),
	}
}

func claimRow(class reconciliation.ClaimClass) map[string]string {
	writers := make([]string, 0, len(class.Writers))
	for _, family := range class.Writers {
		writers = append(writers, "`"+family+"`")
	}
	capacity := "none"
	if class.Capacity != 0 {
		capacity = strconv.Itoa(class.Capacity)
	}
	return map[string]string{
		"Class": "`" + class.Name + "`", "Constructor": "`" + class.Constructor + "`", "Resource": class.Resource, "Scope": string(class.Scope),
		"Writers": strings.Join(writers, ", "), "Throttle capacity": capacity, "Removal": string(class.Removal), "Lifetime": string(class.Lifetime),
	}
}

func TestTheClaimCatalogTableMatchesTheCode(t *testing.T) {
	t.Parallel()
	columns := []string{"Class", "Constructor", "Resource", "Scope", "Writers", "Throttle capacity", "Removal", "Lifetime"}
	table := markdownTable(t, reconciliationSpec, "## Claim catalog", columns)
	catalog := reconciliation.ClaimCatalog()
	if len(table) != len(catalog) {
		t.Fatalf("the claim catalog table has %d rows, the code %d", len(table), len(catalog))
	}
	for index, class := range catalog {
		if want := claimRow(class); !maps.Equal(table[index], want) {
			t.Errorf("claim catalog row %d = %v, want %v", index, table[index], want)
		}
	}
	samples := claimConstructorSamples()
	for _, class := range catalog {
		key, found := samples[class.Constructor]
		if got, ok := reconciliation.ClaimClassOf(key); !found || !ok || got.Name != class.Name {
			t.Errorf("constructor %s of class %s makes %q, which reads as class %q", class.Constructor, class.Name, key, got.Name)
		}
	}
	for constructor := range samples {
		if !slices.ContainsFunc(catalog, func(class reconciliation.ClaimClass) bool { return class.Constructor == constructor }) {
			t.Errorf("constructor %s belongs to no claim catalog row", constructor)
		}
	}
}
