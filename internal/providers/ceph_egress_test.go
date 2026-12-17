package providers

import "testing"

func TestDirectDestinationReadsWildcardEntries(t *testing.T) {
	// Proves: SERVICES-60
	for _, tc := range []struct {
		host    string
		entries []string
		want    bool
	}{
		{"mirror.example.test", []string{"*.example.test"}, true},
		{"example.test", []string{"*.example.test"}, false},
		{"mirror.example.test", []string{"*"}, true},
		{"mirror.example.test", []string{".example.test"}, true},
		{"203.0.113.7", []string{"203.0.113.0/24"}, true},
		{"other.test", []string{"*.example.test"}, false},
	} {
		if got := directDestination(tc.host, tc.entries); got != tc.want {
			t.Errorf("%s in %v: %v", tc.host, tc.entries, got)
		}
	}
}
