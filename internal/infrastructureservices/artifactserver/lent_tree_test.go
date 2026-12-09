package artifactserver

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestLentTreeNeedsStoreMediaAndOneVerifiedEndpoint(t *testing.T) {
	server := artifactServer()
	withoutTLS := artifactServer(field("tls", api.MapValue()))
	onlyHTTP := artifactServer(field("endpoints", api.ListValue(
		api.MapValue(text("name", "ip-http"), text("listenerRef", "http"), text("addressRef", "ip")),
	)))
	id := "ctx-" + strings.Repeat("a", 32)
	for _, tc := range []struct {
		name, media, endpoint, ownership string
		server                           api.Object
		gap                              TreeGap
		refused                          bool
	}{
		{"validated lend", "local-media:dvd.iso", "ip-http", id, server, TreeLendable, false},
		{"unknown incarnation", "local-media:dvd.iso", "ip-http", "..", server, TreeLendable, true},
		{"missing endpoint", "local-media:dvd.iso", "missing", id, server, TreeLendable, true},
		{"public media", "https://files.example.test/dvd.iso", "ip-https", id, server, TreeNotStoreMedia, false},
		{"certificate absent", "local-media:dvd.iso", "ip-http", id, withoutTLS, TreeNoCertificate, false},
		{"HTTPS absent", "local-media:dvd.iso", "ip-http", id, onlyHTTP, TreeNoHTTPSEndpoint, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := api.MapValue(text("fromMedia", tc.media), field("artifactServerEndpoint", api.MapValue(
				text("serverRef", server.Name()), text("endpointRef", tc.endpoint),
			)))
			spec := api.MapValue(field("installer", api.MapValue(field("anaconda", api.MapValue(
				field("packageSource", api.MapValue(field("hostedTree", tree))),
			)))))
			profile := api.NewObject(api.MachineInstallProfile, "profile", api.Value{}, spec)
			got, gap, err := LendTree(catalogOf(controller(), tc.server), profile, "example", tc.ownership)
			if gap != tc.gap || (err != nil) != tc.refused {
				t.Fatalf("lend = %+v, gap = %v, err = %v", got, gap, err)
			}
			if gap != TreeLendable || tc.refused {
				if got != (LentTree{}) {
					t.Fatalf("unproved lend returned %+v", got)
				}
				return
			}
			want := "/os/trees/profile/" + id + "/tree"
			if got.URL != "https://192.0.2.1:8443"+want || !strings.HasSuffix(got.PublicationPath, want) ||
				got.CertificateRef != "artifact-server-tls" || got.Media != "dvd.iso" {
				t.Fatalf("lend = %+v, want its verified URL and incarnation path", got)
			}
		})
	}
}
