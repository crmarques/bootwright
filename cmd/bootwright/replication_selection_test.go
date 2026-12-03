package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// TestSelectingOneReplicationEndRefusesNamingTheReplication narrows the
// multisite example's storage list to either end of its replication and
// compiles it through production admission: the replication retains the
// other end, so the omitted root refuses on the list naming the replication;
// the example's own list, both ends, is the exit
// (specs/api/environment.md, Resource and cluster selection).
func TestSelectingOneReplicationEndRefusesNamingTheReplication(t *testing.T) {
	t.Parallel()
	const example = "libvirt-2x4-nodes-ceph-multisite"
	for end, omitted := range map[string]string{"primary": "secondary", "secondary": "primary"} {
		t.Run(end, func(t *testing.T) {
			sources := exampleDirectory(t, example)
			files := make([]desiredstate.SourceFile, 0, len(sources.Files))
			for _, file := range sources.Files {
				if filepath.Base(file.Path()) == "environment.yaml" {
					body := mustReplaceOnce(t, file.Path(), string(file.Bytes()), "  storageClusters:\n    - primary\n    - secondary\n", "  storageClusters:\n    - "+end+"\n")
					file = desiredstate.NewSourceFile(file.Path(), []byte(body))
				}
				files = append(files, file)
			}
			sources.Files = files
			_, _, err := wireCompiler().Compile(context.Background(), sources)
			refused := false
			for _, diagnostic := range diagnostics.Of(err) {
				refused = refused || diagnostic.Field == "$.spec.storageClusters" &&
					strings.Contains(diagnostic.Message, "CephCluster/"+omitted+" is reached through CephReplication/volumes-to-secondary") &&
					diagnostic.Remediation == "add "+omitted+" to spec.storageClusters, or remove CephReplication/volumes-to-secondary"
			}
			if !refused {
				t.Errorf("selecting %s alone admits or refuses otherwise: %+v", end, diagnostics.Of(err))
			}
		})
	}
	compileAcceptance(t, exampleDirectory(t, example))
}
