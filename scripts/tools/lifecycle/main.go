// Command lifecycle renders the planner's capability registry.
package main

import (
	"fmt"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/plan"
	"strings"
)

func matrix() string {
	var b strings.Builder
	b.WriteString("# Lifecycle support\n\nGenerated from [planner contracts](internal/plan/lifecycle.go) with `make lifecycle`.\n" +
		"Entries describe conditional implementation paths. See [qualification](QUALIFICATION.md) for evidence.\n" +
		"A consumer entry means the document is evaluated through its owner. External resources stay externally managed.\n" +
		"Removal requires a separate review. Cluster shutdown preserves disks.\n\n" +
		"| Kind | Create | Observe | Update | Replace | Recover | Remove |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, k := range api.Kinds() {
		c, ok := plan.Contract(k)
		if !ok {
			panic("missing lifecycle contract for " + string(k))
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", k, c.Create, c.Observe, c.Update, c.Replace, c.Recover, c.Remove)
	}
	return b.String()
}
func main() { fmt.Print(matrix()) }
