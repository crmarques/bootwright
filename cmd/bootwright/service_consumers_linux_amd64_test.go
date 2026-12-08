package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// OD40 warn: the provided mirror host keeps chrony pointed at the managed
// NTPServer a destroy of its context removes, so the real plan's apply
// preview warns of it, naming the host, the step and the service.
// TestAProvidedServiceConsumerIsNamedAndTheDestroyRuns holds the destroy's
// preview and result line.
func TestAProvidedHostConsumerOfAManagedNTPServerIsWarnedAndNamed(t *testing.T) {
	t.Parallel()
	const input = "lab-rhel-mirror-host"
	walkSkip(t, input)
	engine := walkOf(t, input)
	previewed, err := engine.service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Apply})
	if err != nil || !slices.ContainsFunc(previewed.Warnings, func(warning diagnostics.Diagnostic) bool {
		return warning.Severity == "warning" && warning.Code == "plan.consumer-outlives-destroy" &&
			strings.Contains(warning.Message, "removes NTPServer/lab-ntp while Machine/mirror, which that destroy keeps, still uses it through os-provided-time") &&
			strings.Contains(warning.Remediation, "point Machine/mirror at a service that outlives this context")
	}) {
		t.Fatalf("the apply preview warns %+v (%+v)", previewed.Warnings, diagnostics.Of(err))
	}
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == input })
	if index < 0 {
		t.Fatal(input + " does not plan")
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, corpus[index].plan.Plan, nil)
	if err != nil || removal.SurvivorRefusal != nil {
		t.Fatalf("the removal preview = %v (%+v)", removal.SurvivorRefusal, diagnostics.Of(err))
	}
	consumer, _ := removal.Plan.Block("os-time-mirror")
	want := reconciliation.LocatedEffect{Class: reconciliation.EffectConfiguration, Location: "machine/mirror/root", Object: "os-provided-time-v1 on Machine/mirror keeps using NTPServer/lab-ntp",
		Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOutlivedService}}
	if consumer.Inverse == nil || !slices.ContainsFunc(consumer.Inverse.Effects, want.Equal) {
		t.Fatalf("the frozen os-time-mirror step = %+v, want the line %s", consumer.Inverse, want.Line())
	}
}

// TD-W7: every package that resolves a service endpoint at plan time binds a
// capability that declares which service kinds it keeps using, except the
// listed checks, which plan no block.
func TestEveryCapabilityDeclaringItsServiceUseResolvesAServiceEndpoint(t *testing.T) {
	t.Parallel()
	exempt := map[string]string{"internal/containercluster/preflight": "a preflight check plans no block, so no removal outlives it"}
	resolving := map[string]bool{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "infrastructureservices.ServiceEndpoint(") {
			relative, err := filepath.Rel(root, filepath.Dir(path))
			resolving[filepath.ToSlash(relative)] = true
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolving) < 4 {
		t.Fatalf("only %v resolve a service endpoint", resolving)
	}
	declaring := map[string]bool{}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		if _, declares := capability.(lifecycle.ServiceConsumer); declares {
			declaring[strings.TrimPrefix(reflect.TypeOf(capability).PkgPath(), "github.com/crmarques/bootwright/")] = true
		}
	}
	for pkg := range resolving {
		if _, exempted := exempt[pkg]; !exempted && !declaring[pkg] {
			t.Errorf("%s resolves a service endpoint, and none of its bindings declares lifecycle.ServiceConsumer", pkg)
		}
	}
}
