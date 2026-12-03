package cephcluster

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func hasIssue(issues []api.Issue, want api.Issue) bool {
	for _, issue := range issues {
		if issue == want {
			return true
		}
	}
	return false
}

func TestCephConsumerManagedAdmission(t *testing.T) {
	catalog := fixtureCatalog()
	export := find(t, catalog, api.CephConsumer, "export")
	for _, issue := range Validate(export, catalog) {
		if strings.Contains(issue.Remediation, "B86") || strings.Contains(issue.Remediation, "B489") {
			t.Fatalf("stale deferral: %+v", issue)
		}
	}
	external := object(api.CephCluster, "external", m("management", "external"))
	ext := object(api.CephConsumer, "external-export", m("clusterRef", "external", "externalDetails", m("fromSecretRef", "details")))
	want := api.Issue{Code: "api.invariant", Field: "$.spec", Message: "this storage resource family requires its later qualified service slice", Remediation: "remove this CephConsumer from the input; parked item B107 delivers it"}
	if got := Validate(ext, api.NewCatalog([]api.Object{external, ext})); !hasIssue(got, want) {
		t.Fatalf("missing external refusal: %+v", got)
	}
}

func validExportCatalog(t *testing.T) api.Catalog {
	t.Helper()
	catalog := fixtureCatalog()
	cluster := find(t, catalog, api.CephCluster, "storage")
	services := append(cluster.Spec().Get("services").Items(), m("service_type", "prometheus", "placement", m("hosts", api.StringList("node-1"))))
	catalog = replace(catalog, cluster.WithSpec(cluster.Spec().WithPath(api.ListValue(services...), "services")))
	fs := find(t, catalog, api.CephFilesystem, "files")
	catalog = replace(catalog, fs.WithSpec(fs.Spec().With("subvolumeGroups", api.ListValue(m("name", "csi")))))
	gateway := find(t, catalog, api.CephObjectGateway, "objects")
	return replace(catalog, gateway.WithSpec(gateway.Spec().With("endpoint", m("fqdn", "objects.example.test"))))
}
func TestManagedExportAdmissionRulesAndPassingTwin(t *testing.T) {
	catalog := validExportCatalog(t)
	export := find(t, catalog, api.CephConsumer, "export")
	if issues := Validate(export, catalog); len(issues) != 0 {
		t.Fatalf("passing export refused: %+v", issues)
	}
	cases := []struct {
		name, field string
		change      func(api.Catalog) api.Catalog
	}{
		{"filesystem group", "$.spec.dataFoundation.filesystemRef", func(c api.Catalog) api.Catalog {
			fs := find(t, c, api.CephFilesystem, "files")
			return replace(c, fs.WithSpec(fs.Spec().With("subvolumeGroups", api.ListValue(m("name", "other")))))
		}},
		{"gateway endpoint", "$.spec.dataFoundation.objectGatewayRef", func(c api.Catalog) api.Catalog {
			g := find(t, c, api.CephObjectGateway, "objects")
			return replace(c, g.WithSpec(g.Spec().With("endpoint", m("fqdn", ""))))
		}},
		{"monitoring", "$.spec.clusterRef", func(c api.Catalog) api.Catalog {
			cl := find(t, c, api.CephCluster, "storage")
			return replace(c, cl.WithSpec(cl.Spec().WithPath(api.ListValue(), "services")))
		}},
		{"replication", "$.spec.dataFoundation.rbdPoolRef", func(c api.Catalog) api.Catalog {
			pool := find(t, c, api.CephPool, "block")
			return replace(c, pool.WithSpec(pool.Spec().Without("replicated").With("erasure", m("dataChunks", 2, "codingChunks", 1))))
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			issues := Validate(export, tt.change(catalog))
			found := false
			for _, issue := range issues {
				if issue.Field == tt.field && issue.Remediation != "" {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing refusal: %+v", issues)
			}
		})
	}
	normalized, issues := Normalize(export, catalog)
	if len(issues) != 0 || normalized.Spec().Get("dataFoundation", "cephxKeyType").Text() != "aes256k" {
		t.Fatalf("key type not normalized: %+v", issues)
	}
	facts := AddonExportFacts(catalog)
	if len(facts) != 1 || facts[0].Name != "export" || !facts[0].Gateway || facts[0].TLS {
		t.Fatalf("export facts: %+v", facts)
	}
}

// An omitted consumer key type takes the type its cluster declares, else
// aes256k; only a declared type that differs from the cluster's refuses.
func TestAConsumerKeyTypeFollowsItsClusterElseAES256K(t *testing.T) {
	cases := []struct{ cluster, consumer, want string }{
		{"", "", "aes256k"},
		{"aes", "", "aes"},
		{"aes256k", "", "aes256k"},
		{"", "aes", "aes"},
		{"aes256k", "aes", ""},
		{"aes", "aes256k", ""},
	}
	for _, tt := range cases {
		t.Run(tt.cluster+"/"+tt.consumer, func(t *testing.T) {
			catalog := validExportCatalog(t)
			if tt.cluster != "" {
				cluster := find(t, catalog, api.CephCluster, "storage")
				catalog = replace(catalog, cluster.WithSpec(cluster.Spec().WithPath(api.StringValue(tt.cluster), "security", "cephx", "keyType")))
			}
			export := find(t, catalog, api.CephConsumer, "export")
			export = export.WithSpec(export.Spec().With("dataFoundation", export.Spec().Get("dataFoundation").Without("cephxKeyType")))
			if tt.consumer != "" {
				export = export.WithSpec(export.Spec().WithPath(api.StringValue(tt.consumer), "dataFoundation", "cephxKeyType"))
			}
			catalog = replace(catalog, export)
			issues := Validate(export, catalog)
			if tt.want == "" {
				if !slices.ContainsFunc(issues, func(issue api.Issue) bool {
					return issue.Field == "$.spec.dataFoundation.cephxKeyType" && strings.Contains(issue.Message, tt.cluster) && issue.Remediation != ""
				}) {
					t.Fatalf("a %s consumer of a %s cluster was admitted: %+v", tt.consumer, tt.cluster, issues)
				}
				return
			}
			normalized, normalizing := Normalize(export, catalog)
			if len(issues) != 0 || len(normalizing) != 0 || normalized.Spec().Get("dataFoundation", "cephxKeyType").Text() != tt.want {
				t.Fatalf("key type = %q (%+v %+v), want %s", normalized.Spec().Get("dataFoundation", "cephxKeyType").Text(), issues, normalizing, tt.want)
			}
		})
	}
}

func TestAConsumerOfAnAES256KClusterDeclaresAES256K(t *testing.T) {
	catalog := validExportCatalog(t)
	cluster := find(t, catalog, api.CephCluster, "storage")
	catalog = replace(catalog, cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("aes256k"), "security", "cephx", "keyType")))
	export := find(t, catalog, api.CephConsumer, "export")
	export = export.WithSpec(export.Spec().WithPath(api.StringValue("aes256k"), "dataFoundation", "cephxKeyType"))
	if issues := Validate(export, replace(catalog, export)); len(issues) != 0 {
		t.Fatalf("matching key type refused: %+v", issues)
	}
}
