package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/capture"
)

// Proves: COPIES-7
func TestTheReportSaysHowOldACopyIs(t *testing.T) {
	var out strings.Builder
	then := time.Now().Add(-26 * time.Hour)
	writeFound(&out, &capture.Found{Copies: []capture.Copy{{Repository: "GitRepository/shared", Commit: strings.Repeat("ab", 20), Fetched: then}}})
	for _, want := range []string{"the copy on the controller", "GitRepository/shared", "abababababab ", then.Format("2006-01-02 15:04"), "26h0m", "as the input files say"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is not in:%s", want, out.String())
		}
	}
}
