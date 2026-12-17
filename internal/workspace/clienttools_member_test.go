package workspace

import (
	"os"
	"regexp"
	"runtime"
	"slices"
	"testing"
)

// Proves: CONTROLLER-19
func TestHelmMemberMatchesTheAnsibleProjection(t *testing.T) {
	raw, err := os.ReadFile("../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_files.py")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)members = \{(.*?)\}\.get\(kind\)`).FindSubmatch(raw)
	if block == nil {
		t.Fatal("members table not found")
	}
	entries := regexp.MustCompile(`"([a-z-]+)": \[([^\]]*)\]`).FindAllSubmatch(block[1], -1)
	python := map[string][]string{}
	for _, e := range entries {
		var members []string
		for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(e[2], -1) {
			members = append(members, string(m[1]))
		}
		python[string(e[1])] = members
	}
	archive := regexp.MustCompile(`archive = "binary" if kind in \(([^)]*)\) else "tar.gz"`).FindSubmatch(raw)
	if archive == nil {
		t.Fatal("archive rule not found")
	}
	if want := "linux-" + "amd64" + "/helm"; runtime.GOOS+"-"+runtime.GOARCH+"/helm" != want {
		t.Skip("the controller runs linux amd64 only")
	}
	for artifact, tool := range clientTools {
		want, ok := python[artifact]
		if !ok {
			if artifact != "kustomize" {
				t.Fatalf("controller_files.py does not know %s", artifact)
			}
			continue
		}
		if got := tool.archiveMembers(); !slices.Equal(got, want) {
			t.Fatalf("%s: %v != %v", artifact, got, want)
		}
		binary := regexp.MustCompile(`"` + artifact + `"`).Match(archive[1])
		if binary != (tool.format == "binary") {
			t.Fatalf("%s archive format %q", artifact, tool.format)
		}
	}
}
