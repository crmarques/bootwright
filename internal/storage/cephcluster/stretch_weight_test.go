package cephcluster

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func sizedStretchCatalog(t *testing.T, sizes map[string]any, db bool) (api.Object, api.Catalog) {
	t.Helper()
	_, catalog := stretchCatalog(t, func(spec api.Value) api.Value {
		devices := m("data_devices", m("paths", api.StringList("/dev/disk/by-serial/DATA")))
		if db {
			devices = devices.With("db_devices", m("paths", api.StringList("/dev/disk/by-serial/DB"))).With("wal_devices", m("paths", api.StringList("/dev/disk/by-serial/WAL")))
		}
		services := spec.Get("services").Items()
		services[2] = services[2].With("spec", devices)
		return spec.With("services", api.ListValue(services...))
	})
	catalog = replace(catalog, object(api.InfraProvider, "rack", m("baremetal", m())))
	for _, name := range []string{"a1", "a2", "a3", "b1", "b2", "b3"} {
		machine := find(t, catalog, api.Machine, "machine-"+name)
		data := m("serialNumber", "DATA", "onRemoval", "logicalOverwrite")
		if size, declared := sizes[name]; declared {
			data = data.With("sizeBytes", v(size))
		}
		disks := []api.Value{data, m("serialNumber", "DB", "sizeBytes", 1<<30, "onRemoval", "logicalOverwrite"), m("serialNumber", "WAL", "sizeBytes", 1<<30, "onRemoval", "logicalOverwrite")}
		if name == "b3" && db {
			disks[1] = disks[1].With("sizeBytes", v(1<<40))
			disks[2] = disks[2].With("sizeBytes", v(1<<40))
		}
		spec := machine.Spec().WithPath(m("install", m("profileRef", "rhel")), "os").WithPath(api.StringValue("rack"), "hardware", "providerRef").
			WithPath(api.ListValue(disks...), "hardware", "dataDisks")
		catalog = replace(catalog, machine.WithSpec(spec))
	}
	return find(t, catalog, api.CephCluster, "storage"), catalog
}

func splitDataSites(t *testing.T, catalog api.Catalog, siteB api.Value) (api.Object, api.Catalog) {
	t.Helper()
	cluster := find(t, catalog, api.CephCluster, "storage")
	spec := cluster.Spec()
	services := spec.Get("services").Items()
	a := m("service_type", "osd", "service_id", "data-a", "placement", m("hosts", fqdns("a1", "a2", "a3")), "spec", m("data_devices", m("paths", api.StringList("/dev/disk/by-serial/DATA"))))
	b := m("service_type", "osd", "service_id", "data-b", "placement", m("hosts", fqdns("b1", "b2", "b3")), "spec", m("data_devices", siteB))
	services = append(services[:2], a, b)
	catalog = normalizeCatalog(replace(catalog, cluster.WithSpec(spec.With("services", api.ListValue(services...)))))
	return find(t, catalog, api.CephCluster, "storage"), catalog
}

func TestStretchDataSitesDeclareEqualOSDCapacityAtAdmission(t *testing.T) {
	equal := map[string]any{"a1": 1 << 40, "a2": 1 << 40, "a3": 2 << 40, "b1": 2 << 40, "b2": 1 << 40, "b3": 1 << 40}
	unequal := map[string]any{"a1": 1 << 40, "a2": 1 << 40, "a3": 1 << 40, "b1": 1 << 40, "b2": 1 << 40, "b3": 2 << 40}
	unsized := map[string]any{"a1": 1 << 40, "a2": 1 << 40, "a3": 1 << 40, "b1": 1 << 40, "b2": 1 << 40}
	for _, test := range []struct {
		name   string
		sizes  map[string]any
		db     bool
		siteB  api.Value
		field  string
		reason []string
	}{
		{"equal sums", equal, false, api.Value{}, "", nil},
		{"db and wal are not counted", equal, true, api.Value{}, "", nil},
		{"unequal sums", unequal, false, api.Value{}, "$.spec.topology.stretch.dataSites", []string{"site-a declares 3298534883328 bytes", "site-b declares 4398046511104"}},
		{"an unsized data device", unsized, false, api.Value{}, "$.spec.services[2].spec.data_devices", []string{"/dev/disk/by-serial/DATA of Machine machine-b3 declares no size"}},
		{"per-site services by path", unequal, false, m("paths", api.StringList("/dev/disk/by-serial/DATA")), "$.spec.topology.stretch.dataSites", []string{"site-b declares 4398046511104"}},
		{"a site selecting all devices", unequal, false, m("all", true), "", nil},
		{"a site selecting by filter", unequal, false, m("rotational", false), "", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			cluster, catalog := sizedStretchCatalog(t, test.sizes, test.db)
			if test.siteB.Present() {
				cluster, catalog = splitDataSites(t, catalog, test.siteB)
			}
			issues := Validate(cluster, catalog)
			weight := []api.Issue{}
			for _, issue := range issues {
				if strings.Contains(issue.Message, "equal OSD capacity") || strings.Contains(issue.Message, "bytes of OSD data devices") {
					weight = append(weight, issue)
				}
			}
			if test.field == "" {
				if len(weight) != 0 {
					t.Fatalf("equal capacity refused: %+v", weight)
				}
				return
			}
			if len(weight) != 1 || weight[0].Field != test.field || weight[0].Code != "api.invariant" || weight[0].Remediation == "" {
				t.Fatalf("want one capacity refusal at %s, got %+v (all %+v)", test.field, weight, issues)
			}
			for _, part := range test.reason {
				if !strings.Contains(weight[0].Message, part) {
					t.Fatalf("refusal %q does not name %q", weight[0].Message, part)
				}
			}
		})
	}
}

func TestStretchCapacityIsLeftToTheClusterStepOnProvidedHosts(t *testing.T) {
	cluster, catalog := stretchCatalog(t, nil)
	for _, issue := range Validate(cluster, catalog) {
		if strings.Contains(issue.Message, "equal OSD capacity") || strings.Contains(issue.Message, "bytes of OSD data devices") {
			t.Fatalf("provided hosts refused on capacity: %+v", issue)
		}
	}
}
