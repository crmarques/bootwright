package managedservice

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func encodeServiceProjection(t *testing.T, reading serviceProjectionReading) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(reading)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTheDNSProjectionComparesTheRunningForwarder(t *testing.T) {
	definition := testDefinition()
	definition.Kind, definition.Selects, definition.Implementation = api.DNSServer, "dnsmasq", "dns-server-dnsmasq-v1"
	service := service(api.DNSServer, "resolver")
	spec := service.Spec().With("implementation", api.StringValue("dnsmasq")).With("forwarders", api.ListValue(api.StringValue("192.0.2.10")))
	service = service.WithSpec(spec)
	execution, request := pinnedExecution(t, definition, service)
	execution.Operation, execution.Attempt, execution.Projecting = "", 0, true
	proof := pinnedForms(t, request, execution.Block.RequestDigest, "")["present"].evidence
	reading := encodeServiceProjection(t, serviceProjectionReading{
		Version: "1", Image: request.Image,
		Settings: json.RawMessage(`{"forwarders":["192.0.2.11"],"forwardZones":[]}`),
	})
	runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: proof, Projected: reading}}
	capability := NewCapability(definition, runner)
	observed, err := capability.Observe(context.Background(), execution)
	if err != nil || observed.Effect != reconciliation.EffectCompleted || !slices.Equal(observed.Evidence, proof) || !slices.Equal(observed.Projected, reading) {
		t.Fatalf("managed observation = %+v (%v)", observed, err)
	}
	if len(runner.requests) != 1 || !runner.requests[0].Projecting || runner.requests[0].MaterialValues["projection"] != "1" {
		t.Fatal("a diff observation did not select the read-only projection")
	}
	projections, err := capability.Project(catalogOf(service), execution.Block, observed.Evidence, observed.Projected)
	if err != nil || len(projections) != 1 || !slices.Equal(projections[0].Observed.Get("forwarders").Strings(), []string{"192.0.2.11"}) {
		t.Fatalf("the DNS projection reported %+v (%v)", projections, err)
	}
	execution.Projecting = false
	observed, err = capability.Observe(context.Background(), execution)
	if err != nil || observed.Effect != reconciliation.EffectCompleted || len(observed.Projected) != 0 || len(runner.requests) != 2 || runner.requests[1].MaterialValues["projection"] != "" {
		t.Fatal("ordinary readiness collected a comparison")
	}
}

func TestAReadingFromADifferentServiceImageCannotSupplySettings(t *testing.T) {
	definition := testDefinition()
	object := service(api.Proxy, "proxy")
	execution, request := pinnedExecution(t, definition, object)
	const different = "registry.example.test/squid:3.4"
	proof := encode(t, Evidence{Container: adapterprotocol.NewImageText(different), ContentRoot: true, StartedAfterFiles: true,
		Unit: "active", Request: adapterprotocol.Digest(execution.Block.RequestDigest)})
	if different == request.Image {
		t.Fatal("the fixture requires two images")
	}
	reading := encodeServiceProjection(t, serviceProjectionReading{Version: "1", Image: different,
		Settings: json.RawMessage(`{"allowedDestinations":["docs.example.test"]}`)})
	if _, err := NewCapability(definition, nil).Project(catalogOf(object), execution.Block, proof, reading); err == nil {
		t.Fatal("settings were credited to a different running image")
	}
}

func TestAMirrorProvesThePublicImageOnlyThroughItsFrozenMapping(t *testing.T) {
	catalog := catalogOf(mirrorEnvironment(), mirrorRegistry())
	const public = "quay.io/synthetic/dns:v1"
	object := service(api.DNSServer, "resolver", field("image", api.MapValue(text("public", public))))
	frozen, mirror := MirroredImage(catalog, public, ServiceConsumer(object))
	if mirror == nil {
		t.Fatal("the fixture requires a mirror")
	}
	frame := Frame{Image: frozen, ImageSource: mirror}
	fields, notes := projectedServiceImage(catalog, object, frame, frozen)
	if len(fields) != 1 || fields[0].Value.Get("public").Text() != public || len(notes) != 0 {
		t.Fatal("the running mirrored image did not prove its matching public reference")
	}
	different := object.WithSpec(object.Spec().WithPath(api.StringValue("quay.io/synthetic/dns:v2"), "image", "public"))
	fields, _ = projectedServiceImage(catalog, different, frame, frozen)
	if len(fields) != 0 {
		t.Fatal("a running mirror credited a different applied public reference")
	}
	both := object.WithSpec(object.Spec().WithPath(api.StringValue("registry.example.test/dns:v2"), "image", "local"))
	fields, _ = projectedServiceImage(catalog, both, frame, frozen)
	if len(fields) != 0 {
		t.Fatal("the projection credited an unused public fallback")
	}
	fields, notes = projectedServiceImage(catalog, object, frame, "registry.example.test/dns:v2")
	if len(fields) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "registry.example.test/dns:v2") {
		t.Fatal("a different running image needed a note without attributing a source")
	}
}
