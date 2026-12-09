//go:build linux && amd64

package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type claimWriter struct {
	example, id, family, object string
	keys                        []string
}

func claimWriters(planned []plannedExample) []claimWriter {
	var writers []claimWriter
	for _, example := range planned {
		for _, block := range example.blocks {
			frozen, found := example.plan.Plan.Block(block.definition.ID)
			if !found {
				continue
			}
			writers = append(writers, claimWriter{example: example.name, id: frozen.ID, family: block.family, object: frozen.Object,
				keys: append(slices.Clone(frozen.Exclusive), frozen.Throttle)})
		}
	}
	return writers
}

func holdsClass(keys []string, name string) bool {
	return slices.ContainsFunc(keys, func(key string) bool {
		class, ok := reconciliation.ClaimClassOf(key)
		return ok && class.Name == name
	})
}

// claimWriterFailures names each frozen block of a writer family of a
// plan-held host or Registry class that holds no key of that class while
// another block of its plan holds that class's key for the block's own object,
// a Machine or a Registry: the two write one resource, and only a shared key
// keeps them apart. A context-reservation class is held at registration.
func claimWriterFailures(writers []claimWriter) []string {
	var failures []string
	for _, writer := range writers {
		for _, class := range reconciliation.ClaimCatalog() {
			if class.Lifetime == reconciliation.LifetimeReservation || class.Scope != reconciliation.ScopeHost && class.Scope != reconciliation.ScopeRegistry ||
				!slices.Contains(class.Writers, writer.family) || holdsClass(writer.keys, class.Name) {
				continue
			}
			if !slices.ContainsFunc(writers, func(other claimWriter) bool {
				return other.example == writer.example && other.id != writer.id && slices.Contains(other.keys, class.Key(writer.object))
			}) {
				continue
			}
			failures = append(failures, fmt.Sprintf("%s: block %s of writer family %s holds no %s key", writer.example, writer.id, writer.family, class.Name))
		}
	}
	return failures
}

// Over the whole planning corpus, two writers of one Machine's host
// configuration or one Registry's content share that class's key, and a
// planted second writer of a Registry without the registry-push key fails.
func TestEveryClaimWriterHoldsItsClassKeyOverTheCorpus(t *testing.T) {
	t.Parallel()
	planned := plannedCorpus(t)
	if len(planned) == 0 {
		t.Fatal("no planning corpus input plans")
	}
	writers := claimWriters(planned)
	for _, failure := range claimWriterFailures(writers) {
		t.Error(failure)
	}
	index := slices.IndexFunc(writers, func(writer claimWriter) bool {
		return slices.Contains(writer.keys, reconciliation.RegistryPushKey(writer.object))
	})
	if index < 0 {
		t.Fatal("no corpus block holds a registry-push key to plant a second Registry writer beside")
	}
	planted := writers[index]
	planted.id += "-planted"
	planted.keys = slices.DeleteFunc(slices.Clone(planted.keys), func(key string) bool { return holdsClass([]string{key}, "registry-push") })
	found := claimWriterFailures([]claimWriter{writers[index], planted})
	if len(found) != 1 || found[0] != fmt.Sprintf("%s: block %s of writer family %s holds no registry-push key", planted.example, planted.id, planted.family) {
		t.Fatalf("a planted second Registry writer with no registry-push key reported %v", found)
	}
}
