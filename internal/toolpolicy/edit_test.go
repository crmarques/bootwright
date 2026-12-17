package toolpolicy

import (
	"slices"
	"strings"
	"testing"
)

func TestDiffMarksChangedLines(t *testing.T) {
	old := "{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3,\n  \"d\": 4,\n  \"e\": 5,\n  \"f\": 6,\n  \"g\": 7,\n  \"h\": 8\n}\n"
	next := strings.Replace(old, "\"g\": 7", "\"g\": 9", 1)
	want := []string{"...", `    "d": 4,`, `    "e": 5,`, `    "f": 6,`, `-   "g": 7,`, `+   "g": 9,`, `    "h": 8`, "  }"}
	if got := Diff([]byte(old), []byte(next)); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if got := Diff(nil, []byte("{}\n")); !slices.Equal(got, []string{"+ {}"}) {
		t.Fatal(got)
	}
	if got := Diff([]byte(old), []byte(old)); len(got) != 0 {
		t.Fatal(got)
	}
}

// Proves: CONTROLLER-49
func TestNewApprovals(t *testing.T) {
	base := Signer{KeyFile: KeyFile("vendor"), Fingerprint: strings.Repeat("A", 40), Tools: []string{"helm", "kustomize"}, Origins: []string{"get.helm.sh"}, PerFile: &PerFile{Suffix: ".asc"}}
	old := Policy{Signers: map[string]Signer{"vendor": base}}
	fields := func(next Signer) []string {
		var out []string
		for _, a := range NewApprovals(old, Policy{Signers: map[string]Signer{"vendor": next}}) {
			out = append(out, a.Field)
		}
		return out
	}
	removed := base
	removed.Tools = []string{"helm"}
	if got := fields(removed); len(got) != 0 {
		t.Fatal("removing a family is no new approval", got)
	}
	changed := base
	changed.Fingerprint = strings.Repeat("B", 40)
	changed.PerFile, changed.ChecksumList = nil, &ChecksumList{File: "sums.txt", Signature: "sums.txt.asc"}
	changed.Tools = []string{"helm", "kustomize", "oc-mirror"}
	changed.Origins = []string{"get.helm.sh", "mirror.openshift.com"}
	if got := fields(changed); !slices.Equal(got, []string{"signers.vendor.fingerprint", "signers.vendor.layout", "signers.vendor.origins", "signers.vendor.tools"}) {
		t.Fatal(got)
	}
	if got := NewApprovals(Policy{}, old); len(got) != 1 || got[0].Field != "signers.vendor" {
		t.Fatal(got)
	}
	clone := old.Clone()
	s := clone.Signers["vendor"]
	s.Tools[0] = "changed"
	if old.Signers["vendor"].Tools[0] != "helm" {
		t.Fatal("Clone shares a slice")
	}
}
