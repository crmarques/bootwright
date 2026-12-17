package workspace

import "testing"

// Proves: ARCHITECTURE-10, GIT-37
func TestPublicationReceiptName(t *testing.T) {
	for _, tc := range []struct{ url, branch, name string }{
		{"https://git.example.test/grp/proj.git", "main", "https://git.example.test/grp/proj.git#main"},
		{"https://git.example.test:8443/grp/proj.git", "release/1", "https://git.example.test:8443/grp/proj.git#release/1"},
		{"https://git.example.test/grp/proj.git", "bootwright-stage-" + "0123456789012345678901234567890123456789", "https://git.example.test/grp/proj.git#bootwright-stage-0123456789012345678901234567890123456789"},
	} {
		if got := PublicationReceiptName(tc.url, tc.branch); got != tc.name {
			t.Errorf("name %q, want %q", got, tc.name)
		}
		url, branch, ok := SplitPublicationReceiptName(tc.name)
		if !ok || url != tc.url || branch != tc.branch {
			t.Errorf("split %q: %q %q %t", tc.name, url, branch, ok)
		}
	}
	if _, _, ok := SplitPublicationReceiptName("https://git.example.test/grp/proj.git"); ok {
		t.Error("accepted a name without a branch")
	}
}
