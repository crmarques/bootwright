package providers

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: OPENSHIFT-57
func TestChronyManifests(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes int
		want  []string
	}{
		{"all roles", 0, []string{"99-master-bootwright-chrony", "99-worker-bootwright-chrony"}},
		{"compact", 3, []string{"99-master-bootwright-chrony"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := platformRuntime(t)
			rt.index["NTPServer/time"] = api.Object{Kind: api.NTPServer, Metadata: api.Metadata{Name: "time"}, Spec: &api.NTPServerSpec{External: &api.ExternalServer{Address: "192.0.2.123"}}}
			spec := rt.index["OpenShiftCluster/hub-east"].Spec.(*api.OpenShiftClusterSpec)
			spec.Install.NTP = []api.ServerReference{{ServerRef: "time"}}
			if tc.nodes > 0 {
				spec.Nodes = spec.Nodes[:tc.nodes]
			}
			docs, err := rt.documents("hub-east")
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, m := range docs.manifests {
				if m["kind"] != "MachineConfig" {
					continue
				}
				names = append(names, m["name"].(string))
				content := m["content"].(object)
				files := content["spec"].(object)["config"].(object)["storage"].(object)["files"].([]object)
				source := files[0]["contents"].(object)["source"].(string)
				raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(source, "data:text/plain;charset=utf-8;base64,"))
				if err != nil || !strings.HasPrefix(string(raw), "server 192.0.2.123 iburst\n") || strings.Contains(string(raw), "pool ") || files[0]["path"] != "/etc/chrony.conf" {
					t.Fatal("chrony file", string(raw), err)
				}
			}
			if !slices.Equal(names, tc.want) || docs.agent["additionalNTPSources"] == nil {
				t.Fatalf("manifests %v", names)
			}
		})
	}
}
