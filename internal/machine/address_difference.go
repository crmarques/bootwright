package machine

import (
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// DescribeMACDifference names the changes between two ordered MAC sets.
// The report is bounded and never prints a value that is not a MAC address.
func DescribeMACDifference(wanted, reported []string) string {
	var details []string
	for _, comparison := range []struct {
		label      string
		from, into []string
	}{
		{"missing", wanted, reported},
		{"extra", reported, wanted},
	} {
		var shown []string
		count := 0
		for _, address := range comparison.from {
			if _, present := slices.BinarySearch(comparison.into, address); present {
				continue
			}
			if !api.ValidLexical(api.LexicalMAC, address) {
				return ""
			}
			count++
			if len(shown) < 4 {
				shown = append(shown, address)
			}
		}
		if count > len(shown) {
			shown = append(shown, "and "+strconv.Itoa(count-len(shown))+" more")
		}
		if count != 0 {
			details = append(details, comparison.label+" "+strings.Join(shown, ", "))
		}
	}
	return strings.Join(details, ", ")
}
