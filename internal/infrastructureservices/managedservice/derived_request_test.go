package managedservice

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A decoded request names the content root and unit its identity derives, and
// the block it is read as, or the decode refuses it.
func TestAManagedServiceRequestThatNamesAnotherRootUnitContextOrBlockIsRefused(t *testing.T) {
	capability := NewCapability(testDefinition(), nil)
	requests, err := capability.Requests(catalogOf(controller(), service(api.Proxy, "lab-proxy")), "controller", testIdentity)
	if err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*Request){
		"a moved root":           func(r *Request) { r.ContentRoot = ContentRoot(testContext, testDefinition().Slug, "another") },
		"a root that climbs":     func(r *Request) { r.ContentRoot += "/../../other" },
		"a root of another kind": func(r *Request) { r.ContentRoot = ContentRoot(testContext, "other-kind", r.Identity.Service) },
		"a foreign unit":         func(r *Request) { r.Unit = UnitName(testContext, testDefinition().Slug, "another") },
		"another context":        func(r *Request) { r.Identity.Context = "other" },
		"an unsafe service":      func(r *Request) { r.Identity.Service = "../x" },
		"missing owner":          func(r *Request) { r.Identity.OwnershipID = "" },
		"malformed owner":        func(r *Request) { r.Identity.OwnershipID = "ctx-1" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			request := requests[0]
			change(&request)
			data, err := request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: request.Identity.Block, Request: data}}
			if _, err := capability.SecretReferences(block); err == nil {
				t.Fatal("the capability read the request")
			}
		})
	}
	data, err := requests[0].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	own := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: requests[0].Identity.Block, Request: data}}
	if _, err := capability.SecretReferences(own); err != nil {
		t.Fatalf("the request this build derives was refused: %v", err)
	}
	other := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "proxy-other", Request: data}}
	if _, err := capability.SecretReferences(other); err == nil {
		t.Fatal("a request frozen for another block was read as this one")
	}
}
