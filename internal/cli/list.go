package cli

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func accessFields(v any) []field {
	facts, _ := v.([]engine.Access)
	fields := make([]field, len(facts))
	for i, f := range facts {
		value := plain(f.Value)
		if f.Fingerprint != "" {
			value += " sha256:" + plain(f.Fingerprint)
		}
		if f.Detail != "" {
			value += " (" + plain(f.Detail) + ")"
		}
		if f.Secret != "" {
			value += ", Secret " + plain(f.Secret)
		}
		fields[i] = field{fieldLabel(plain(f.Name)), value}
	}
	return fields
}

func listTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// Each row starts with the table columns, followed by detail-only fields.
// Keep both views on the same ordered, explicitly selected metadata.
func (c *command) textList(b *strings.Builder, result any) {
	var rows [][]string
	show := func(columns, extra []string, empty string, states ...int) {
		if len(rows) == 0 {
			c.section(b, empty)
			return
		}
		if c.detailed {
			columns = append(columns, extra...)
		} else {
			for i := range rows {
				rows[i] = rows[i][:len(columns)]
			}
		}
		c.table(b, columns, rows, states...)
	}

	switch c.path {
	case "context list":
		for _, e := range result.([]workspace.Entry) {
			rows = append(rows, []string{e.Name, yesNo(e.Current), e.ID, yesNo(e.Keyring), yesNo(e.Head != ""), e.Head})
		}
		show([]string{"Name", "Current", "ID", "Keyring", "Blueprint"}, []string{"Head"},
			"No contexts. Run bootwright context init --help to create one.")
	case "operation list":
		for _, op := range result.([]workspace.OperationSummary) {
			status := "incomplete"
			if op.Complete {
				status = "done"
			} else if op.SupersededBy != "" {
				status = "superseded"
			}
			rows = append(rows, []string{op.ID, op.Command, status, listTime(op.Started),
				op.Account, listTime(op.Ended), op.PlanID, op.Commit})
		}
		show([]string{"Operation", "Command", "Status", "Started"}, []string{"Account", "Ended", "Original operation", "Commit"},
			"No recorded operations.", 2)
	case "catalog addon list":
		for _, p := range result.([]addons.Package) {
			rows = append(rows, []string{p.Ref.Name, p.Ref.Version, strconv.Itoa(p.Size), p.Digest})
		}
		show([]string{"Name", "Version", "Bytes"}, []string{"SHA-256"}, "No add-ons.")
	case "catalog artifact list":
		for _, a := range result.([]workspace.Artifact) {
			members := strings.Join(slices.Sorted(maps.Keys(a.Members)), ", ")
			rows = append(rows, []string{a.Name, a.Format, strconv.FormatInt(a.Size, 10), a.Digest, a.Origin, members})
		}
		show([]string{"Name", "Format", "Bytes"}, []string{"SHA-256", "Origin", "Payloads"}, "No artifacts.")
	case "git list":
		for _, r := range result.(map[string]any)["repositories"].([]map[string]string) {
			rows = append(rows, []string{r["name"], r["branch"], r["state"], r["lastSync"],
				r["server"], r["head"], r["applied"], r["compatible"], r["lastFailure"], r["description"]})
		}
		show([]string{"Name", "Branch", "State", "Last sync"},
			[]string{"Server", "Head", "Applied", "Compatible", "Last failure", "Description"}, "No repositories.", 2)
	case "secret list":
		key := "secrets"
		columns := []string{"Name", "Status", "Type", "Expiry"}
		states := []int{1, 3}
		if c.produced {
			key = "produced"
			columns = []string{"Object", "Version", "Expiry"}
			states = []int{2}
		}
		for _, r := range result.(map[string]any)[key].([]map[string]any) {
			parts, _ := r["parts"].([]string)
			expiry, _ := r["expiry"].(string)
			expires, _ := r["expires"].(time.Time)
			var row []string
			if c.produced {
				row = []string{r["object"].(string), r["version"].(string)}
			} else {
				row = []string{r["name"].(string), r["status"].(string), r["type"].(string)}
			}
			rows = append(rows, append(row, expiry, strings.Join(parts, ", "), listTime(expires)))
		}
		show(columns, []string{"Parts", "Expires"}, "No matching credentials.", states...)
	case "get":
		v := result.(map[string]any)
		objects := v["objects"].([]map[string]any)
		if c.detailed && len(objects) > 0 {
			fmt.Fprintf(b, "  %s  %s\n\n", c.title("Blueprint"), plain(v["commit"].(string)))
		}
		for _, item := range objects {
			row := []string{fmt.Sprint(item["kind"], "/", item["name"]), item["outcome"].(string)}
			if c.detailed {
				labels := item["declared"].(api.Object).Metadata.Labels
				var pairs []string
				for _, key := range slices.Sorted(maps.Keys(labels)) {
					pairs = append(pairs, key+"="+labels[key])
				}
				operations := map[string]bool{}
				for _, r := range item["records"].(map[string]engine.Record) {
					if r.Operation != "" {
						operations[r.Operation] = true
					}
				}
				row = append(row, strings.Join(pairs, ", "), strings.Join(slices.Sorted(maps.Keys(operations)), ", "))
			}
			rows = append(rows, row)
			if c.detailed {
				c.rowFields = append(c.rowFields, accessFields(item["access"]))
			}
		}
		show([]string{"Object", "Outcome"}, []string{"Labels", "Operations"}, "No matching objects.", 1)
		c.rowFields = nil
	}
}
