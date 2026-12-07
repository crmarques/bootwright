package artifactserver

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A decoded request names the content root and unit its identity derives, and
// the block and context it runs in, or the decode refuses it.
func TestAnArtifactServerRequestThatNamesAnotherRootUnitContextOrBlockIsRefused(t *testing.T) {
	requests, err := Requests(catalogOf(controller(), artifactServer()), "controller", testIdentity)
	if err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*Request){
		"a moved root":       func(r *Request) { r.ContentRoot = ContentRoot(testContext, "another") },
		"a root that climbs": func(r *Request) { r.ContentRoot += "/../../other" },
		"a root of another kind": func(r *Request) {
			r.ContentRoot = "/var/lib/bootwright-hosted/" + testContext + "/services/proxy/" + r.Identity.Service
		},
		"a foreign unit":    func(r *Request) { r.Unit = "bootwright-" + testContext + "-artifacts-another" },
		"another context":   func(r *Request) { r.Identity.Context = "other" },
		"an unsafe service": func(r *Request) { r.Identity.Service = "../x" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			request := requests[0]
			change(&request)
			data, err := request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeRequest(data); err == nil {
				t.Fatal("the request decoded")
			}
			block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: request.Identity.Block, Request: data}}
			if _, err := New(nil, fixedClock{}).SecretReferences(block); err == nil {
				t.Fatal("the capability read the request")
			}
		})
	}
	data, err := requests[0].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRequest(data); err != nil {
		t.Fatalf("the request this build derives was refused: %v", err)
	}
	own := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: requests[0].Identity.Block, Request: data}}
	if _, err := New(nil, fixedClock{}).SecretReferences(own); err != nil {
		t.Fatalf("its own block was refused: %v", err)
	}
	other := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "artifact-server-other", Request: data}}
	if _, err := New(nil, fixedClock{}).SecretReferences(other); err == nil {
		t.Fatal("a request frozen for another block was read as this one")
	}
	_, err = New(&fakeRunner{}, fixedClock{}).Apply(context.Background(), lifecycle.Execution{ApplyOperation: testCreator, Operation: "op-1", Attempt: 1, Context: "other", Block: own})
	if err == nil {
		t.Fatal("a request frozen for another context ran in this one")
	}
}
