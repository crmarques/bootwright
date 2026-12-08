package bundlelocal

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/tooltable"
)

var updateDerivations = flag.Bool("update", false, "rewrite testdata/tool_derivations.golden")

// Every value the tool vocabulary derives, over each kind, compatibility,
// mirror and release, equals the table the per-kind switches produced before
// the descriptor table owned them, so the descriptors move no source URL,
// source id, archive, member, origin, checksum location, contact or tool area.
func TestEveryDescriptorDerivesTheDefinitionsTheSwitchesBuilt(t *testing.T) {
	var out bytes.Buffer
	kinds := []string{"helm", "govc", "kubectl", "virtctl", "openshift-clients", "openshift-install", "openshift-install-fips", "oc"}
	for _, kind := range kinds {
		for _, compatibility := range []string{"", "openshift", "okd", "kubevirt"} {
			for _, mirror := range []string{"", "https://mirror.example.com/tools/" + kind} {
				for _, version := range []string{"4.18.3", "v1.2.3"} {
					request := evidence.ToolRequest{Kind: kind, Version: version, Compatibility: compatibility, Mirror: mirror}
					fmt.Fprintf(&out, "%s|%s|%s|%s\n", kind, compatibility, mirror, version)
					_, admitted := toolRequests([]evidence.ToolRequest{request})
					fmt.Fprintf(&out, "  admitted: %v\n", admitted)
					source, filename, err := sourceURL(request, version)
					fmt.Fprintf(&out, "  source: %s %s %v\n", source, filename, err)
					checksum, err := publisherChecksumURL(kind, version, source)
					fmt.Fprintf(&out, "  checksum: %s %v\n", checksum, err)
					contacts, err := Contacts(request)
					fmt.Fprintf(&out, "  contacts: %v %v\n", contacts, err)
					fmt.Fprintf(&out, "  prefix: %s public: %v mirrored: %q\n", toolSourcePrefix(request), tooltable.PublicSource(request, acquisition.Declared{}), mirroredFor(request))
					definition, err := toolDefinition(request, version, prerequisites.DependencySource{ID: toolSourcePrefix(request) + version, URL: source, SHA256: strings.Repeat("a", 64), Bytes: 10})
					fmt.Fprintf(&out, "  definition: %+v %v\n", definition, err)
					fmt.Fprintf(&out, "  digest: %s\n", prerequisites.ToolsDigest([]prerequisites.ToolDefinition{definition}))
				}
			}
		}
	}
	for _, pin := range []tooltable.Pin{{Kind: "helm", Default: tooltable.Release{Version: "3.17.0"}}, {Kind: "govc", Default: tooltable.Release{Version: "0.47.0"}},
		{Kind: "kubectl", Default: tooltable.Release{Version: "1.32.0"}}, {Kind: "virtctl", Default: tooltable.Release{Version: "1.5.0"}}} {
		url, err := PublisherURL(pin)
		pinned, _ := tooltable.Pinned(evidence.ToolRequest{Kind: pin.Kind, Version: "v" + pin.Default.Version, Compatibility: map[bool]string{true: "kubevirt"}[pin.Kind == "virtctl"]})
		fmt.Fprintf(&out, "publisher %s: %s %v pinned-compatibility %q\n", pin.Kind, url, err, pinned.Compatibility)
	}
	path := filepath.Join("testdata", "tool_derivations.golden")
	if *updateDerivations {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, out.Bytes()) {
		t.Fatalf("the descriptors derive other values than the switches did; diff %s against the output", path)
	}
}

func mirroredFor(request evidence.ToolRequest) string {
	request.Mirror = ""
	if !tooltable.PublicSource(request, acquisition.Declared{}) {
		return ""
	}
	mirror := "https://mirror.example.com/" + request.Kind
	if request.Kind == "helm" {
		mirror += "/" + request.Version
	}
	return mirror
}
