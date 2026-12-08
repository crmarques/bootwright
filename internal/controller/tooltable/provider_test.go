package tooltable

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/controller/evidence"
)

func TestAToolOnAnUnlistedPublicHostFollowsItsMirrorRoute(t *testing.T) {
	t.Parallel()
	unlisted := Descriptor{Kind: "example", Base: "https://downloads.example.test/{v}", Filename: "example"}
	if !unlisted.PublicSource("", "1.0.0", acquisition.Declared{}) {
		t.Fatal("a tool whose publisher host no list names is not routed as public")
	}
	if unlisted.PublicSource("", "1.0.0", acquisition.NewDeclared("downloads.example.test")) {
		t.Fatal("a publisher host the desired state declares is routed as public")
	}
	vendor := Descriptor{Kind: "example", Base: "https://mirror.openshift.com/{v}", OKDBase: "https://github.com/okd/{v}"}
	if vendor.PublicSource("openshift", "1.0.0", acquisition.Declared{}) || !vendor.PublicSource("okd", "1.0.0", acquisition.Declared{}) {
		t.Fatal("a release's clients are classed by the host each compatibility downloads from")
	}
}

func TestEveryToolIsRoutedByItsPublisherHost(t *testing.T) {
	t.Parallel()
	artifacts := api.MapValue(api.FieldValue{Name: "url", Value: api.StringValue("https://mirror.example.test/tools")})
	spec := api.MapValue(api.FieldValue{Name: "mirror", Value: api.MapValue(api.FieldValue{Name: "artifacts", Value: artifacts})})
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.Environment, "lab", api.Value{}, spec)})
	for request, mirrored := range map[evidence.ToolRequest]bool{
		{Kind: "helm", Version: "v4.0.0"}: true, {Kind: "govc", Version: "v0.50.0"}: true, {Kind: "kubectl", Version: "v1.33.0"}: true,
		{Kind: "virtctl", Version: "v1.6.0", Compatibility: "kubevirt"}: true, {Kind: "openshift-clients", Version: "4.21.0", Compatibility: "okd"}: true,
		{Kind: "openshift-clients", Version: "4.21.0", Compatibility: "openshift"}: false, {Kind: "openshift-install", Version: "4.21.0", Compatibility: "openshift"}: false,
	} {
		if got := Mirrored(catalog, request).Mirror != ""; got != mirrored {
			t.Errorf("%s %s mirrored %v, want %v", request.Kind, request.Compatibility, got, mirrored)
		}
	}
}
