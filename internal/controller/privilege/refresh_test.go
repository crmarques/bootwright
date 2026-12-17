package privilege

import (
	"testing"
	"time"
)

// Proves: CONTROLLER-52.
func TestSudoRefreshInterval(t *testing.T) {
	for field, want := range map[string]time.Duration{
		"env_reset":                                                  30 * time.Second,
		"timestamp_timeout=15":                                       30 * time.Second,
		"timestamp_timeout = 0.5":                                    15 * time.Second,
		"timestamp_timeout=0":                                        0,
		"timestamp_timeout=-1":                                       0,
		"!timestamp_timeout":                                         0,
		"timestamp_timeout=0.00001":                                  0,
		"timestamp_timeout=NaN":                                      30 * time.Second,
		"timestamp_timeout=invalid":                                  30 * time.Second,
		"timestamp_timeout=0, timestamp_timeout=.25":                 7500 * time.Millisecond,
		"timestamp_timeout=0\n\nLDAP Role: example":                  30 * time.Second,
		"timestamp_timeout=0\n\nRunas and Command-specific defaults": 30 * time.Second,
		`env_keep="LANG,timestamp_timeout=0,OTHER"`:                  30 * time.Second,
	} {
		if got := refreshInterval("Matching Defaults entries for user on host:\n    " + field + "\n\n"); got != want {
			t.Errorf("field %q: got %s, want %s", field, got, want)
		}
	}
}
