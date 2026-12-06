package cli

import (
	"io"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/inventory"
)

type machineListPresentation struct {
	Context   string                       `json:"context"`
	Machines  []machineListRowPresentation `json:"machines"`
	PowerRead bool                         `json:"powerRead"`
}

// A row omits a scalar it does not have rather than writing it empty: no
// contact, no provider, or no power reading, which is distinct from a reading
// that came back unknown.
type machineRowPresentation struct {
	Name      string   `json:"name"`
	Contact   string   `json:"contact,omitempty"`
	Addresses []string `json:"addresses"`
	OS        string   `json:"os"`
	Provider  string   `json:"provider,omitempty"`
	Clusters  []string `json:"clusters"`
	Lifecycle string   `json:"lifecycle"`
	Power     string   `json:"power,omitempty"`
}

type machineListRowPresentation struct {
	machineRowPresentation
	Declared bool   `json:"declared"`
	Site     string `json:"site,omitempty"`
}

func (machineListPresentation) resultKind() string { return "MachineList" }

// A row is presentable when it names the Machine and where this context's own
// operations left it. A power reading is the controller's answer, so an empty
// one is a Machine no controller answered for and never a defective row.
func validMachineList(result *inventory.ListResult) bool {
	if result == nil || result.Context == "" {
		return false
	}
	return !slices.ContainsFunc(result.Machines, func(row inventory.MachineRow) bool {
		return row.Name == "" || row.Lifecycle == "" || !presentablePower(row.Power) || row.Power != "" && !result.PowerRead
	})
}

func presentablePower(reading string) bool {
	return reading == "" || slices.Contains([]string{machine.PowerOn, machine.PowerOff, machine.PowerUnknown}, reading)
}

func writeMachineList(out io.Writer, command string, result *inventory.ListResult, short, jsonMode bool) error {
	if jsonMode {
		return writeEnvelope(out, newEnvelope(command, 0, displayMachineList(result), displayDiagnostics(result.Warnings), []string{}))
	}
	if short {
		// A short invocation is read by another program, so it carries the
		// names alone: no status, no layout and no surrounding prose. An empty
		// selection writes nothing at all rather than one empty line.
		names := displayNames(inventory.Names(result.Machines))
		if len(names) == 0 {
			return nil
		}
		_, err := io.WriteString(out, strings.Join(names, "\n")+"\n")
		return err
	}
	var text display
	if len(result.Machines) == 0 {
		text.headline("OK", "No machines are selected")
		return text.writeTo(out)
	}
	// The power column appears only where a reading was taken, so the table
	// never shows a column of absences for the answer nobody asked for.
	headings := []string{"NAME", "CONTACT", "ADDRESSES", "OS", "PROVIDER", "CLUSTERS", "LIFECYCLE"}
	withSites := slices.ContainsFunc(result.Machines, func(row inventory.MachineRow) bool { return row.Site != "" })
	stateColumn := len(headings) - 1
	if withSites {
		headings = slices.Insert(headings, 1, "SITE")
		stateColumn++
	}
	if result.PowerRead {
		headings = append(headings, "POWER")
	}
	rows := make([][]string, 0, len(result.Machines))
	for _, row := range result.Machines {
		position := row.Lifecycle
		if !row.Declared {
			position += " (no longer declared)"
		}
		cells := []string{
			row.Name, displayValue(row.Address), displayValue(strings.Join(row.IPs, ",")),
			row.OS, displayValue(row.Provider),
			displayValue(strings.Join(row.Clusters, ",")), position,
		}
		if withSites {
			cells = slices.Insert(cells, 1, displayValue(row.Site))
		}
		if result.PowerRead {
			cells = append(cells, displayValue(row.Power))
		}
		rows = append(rows, cells)
	}
	states := []int{stateColumn}
	if result.PowerRead {
		states = append(states, stateColumn+1)
	}
	text.resourceTable(headings, rows, tableStyle{Kind: "machine", Identity: 0, States: states})
	return text.writeTo(out)
}

func displayMachineList(result *inventory.ListResult) machineListPresentation {
	rows := make([]machineListRowPresentation, 0, len(result.Machines))
	for _, row := range result.Machines {
		rows = append(rows, machineListRowPresentation{
			machineRowPresentation: displayMachineRow(row), Declared: row.Declared, Site: escapeDisplayLine(row.Site),
		})
	}
	return machineListPresentation{
		Context: escapeDisplayLine(result.Context), Machines: rows, PowerRead: result.PowerRead,
	}
}

func displayMachineRow(row inventory.MachineRow) machineRowPresentation {
	return machineRowPresentation{
		Name: escapeDisplayLine(row.Name), Contact: escapeDisplayLine(row.Address),
		Addresses: displayLines(row.IPs), OS: escapeDisplayLine(row.OS),
		Provider: escapeDisplayLine(row.Provider),
		Clusters: displayNames(row.Clusters), Lifecycle: escapeDisplayLine(row.Lifecycle),
		Power: escapeDisplayLine(row.Power),
	}
}

// Machine info has its own documented DTO while preserving the inventory facts
// used by the list presentation.
type machineInfoPresentation struct {
	Context   string                       `json:"context"`
	Machines  []machineInfoRowPresentation `json:"machines"`
	PowerRead bool                         `json:"powerRead"`
}

type machineInfoRowPresentation struct {
	machineRowPresentation
	Session   *machineAccessPresentation `json:"session,omitempty"`
	Placement *machineAccessPresentation `json:"lifecyclePlacement,omitempty"`
}

type machineAccessPresentation struct {
	User       string `json:"user,omitempty"`
	Credential string `json:"credential"`
	HostKey    string `json:"hostKey,omitempty"`
	Privilege  string `json:"privilege,omitempty"`
}

func displayMachineAccess(access *inventory.Access) *machineAccessPresentation {
	if access == nil {
		return nil
	}
	return &machineAccessPresentation{User: escapeDisplayLine(access.User), Credential: escapeDisplayLine(access.Credential),
		HostKey: escapeDisplayLine(access.HostKey), Privilege: escapeDisplayLine(access.Privilege)}
}

func (machineInfoPresentation) resultKind() string { return "MachineInfo" }

func writeMachineInfo(out io.Writer, command string, result *inventory.ListResult, jsonMode bool) error {
	if jsonMode {
		info := machineInfoPresentation{Context: escapeDisplayLine(result.Context), PowerRead: result.PowerRead, Machines: make([]machineInfoRowPresentation, len(result.Machines))}
		for i, row := range result.Machines {
			info.Machines[i] = machineInfoRowPresentation{machineRowPresentation: displayMachineRow(row), Session: displayMachineAccess(row.Session), Placement: displayMachineAccess(row.Placement)}
		}
		return writeEnvelope(out, newEnvelope(command, 0, info, displayDiagnostics(result.Warnings), []string{}))
	}
	var text display
	if len(result.Machines) == 0 {
		text.headline("OK", "No machines are selected")
		return text.writeTo(out)
	}
	full := presentationFor(out).Detail == "full"
	for index, row := range result.Machines {
		if index > 0 {
			text.separate()
		}
		text.resourceHeading("machine", row.Name, row.Lifecycle)
		text.subsection("Placement")
		fields := []field{{Label: "OS", Value: displayValue(row.OS)}, {Label: "Clusters", Value: displayValue(strings.Join(row.Clusters, ", "))}}
		if full {
			fields = append(fields, field{Label: "Provider", Value: displayValue(row.Provider)})
		}
		text.mutedFields(fields...)
		text.subsection("Access")
		access := []field{{Label: "Contact", Value: displayValue(row.Address)}}
		if full {
			access = append(access, field{Label: "Addresses", Value: displayValue(strings.Join(row.IPs, ", "))})
		}
		text.mutedFields(access...)
		for _, entry := range []struct {
			title string
			info  *inventory.Access
		}{{"Session", row.Session}, {"Lifecycle placement", row.Placement}} {
			if entry.info == nil {
				continue
			}
			text.subsection(entry.title)
			fields := []field{{Label: "Credential", Value: entry.info.Credential}}
			for _, value := range []field{{Label: "User", Value: entry.info.User}, {Label: "Host key", Value: entry.info.HostKey}, {Label: "Privilege", Value: entry.info.Privilege}} {
				if value.Value != "" {
					fields = append(fields, value)
				}
			}
			text.mutedFields(fields...)
		}
		text.subsection("Evidence")
		text.mutedFields(field{Label: "Lifecycle", Value: row.Lifecycle}, field{Label: "Power", Value: "not read"})
	}
	return text.writeTo(out)
}
