package libvirt

import (
	"regexp"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func libvirtRetry(execution lifecycle.Execution, operation string) string {
	if execution.Continuation != "" {
		return "run " + execution.Continuation
	}
	if operation == "apply" {
		return "run " + execution.ContextCommand("apply")
	}
	return "run " + execution.ContextCommand("status") + " and follow its command to repeat the removal"
}

func machineRefusals(execution lifecycle.Execution, request MachineRequest, operation string) map[string]error {
	machine := "Machine/" + request.Identity.Object
	repeat := libvirtRetry(execution, operation)
	switch operation {
	case "apply":
		return map[string]error{"content-unpublished": libvirtContentUnpublished.Fail(machine+": "+libvirtContentUnpublished.Meaning,
			"restore its controller's managed content files on the provider host, then "+repeat)}
	case "destroy":
		return map[string]error{
			"machine-not-shut-off": libvirtMachineNotShutOff.Fail(machine+": "+libvirtMachineNotShutOff.Meaning,
				"run "+execution.ContextCommand("machine stop", "--name", request.Identity.Object)+", then "+repeat),
			"machine-shutdown-unproved": libvirtMachineShutdownUnproved.Fail(machine+": "+libvirtMachineShutdownUnproved.Meaning,
				"restore the hypervisor connection or verify the domain's ownership and shutdown, then "+repeat),
		}
	}
	return nil
}

var guestName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$`)

func hostRefusals(execution lifecycle.Execution, request HostRequest, operation string) map[string]error {
	if operation != "apply" && operation != "destroy" {
		return nil
	}
	refusals := map[string]error{
		"network-guests-running": libvirtGuestRefusal(execution, request, operation, libvirtGuestsRunning),
		"trunk-guests-running":   libvirtGuestRefusal(execution, request, operation, libvirtGuestsRunning),
		"trunk-plugged":          libvirtGuestRefusal(execution, request, operation, libvirtGuestsRunning),
		"guests-unanswered":      libvirtGuestRefusal(execution, request, operation, libvirtGuestsUnanswered),
	}
	if operation == "apply" {
		refusals["host-packages-busy"] = libvirtPackagesBusy(execution, request, operation)
		refusals["tooling-not-installed"] = libvirtToolingMissing.Fail("InfraProvider/"+request.Identity.Object+": "+libvirtToolingMissing.Meaning,
			"run "+execution.ContextCommand("apply", "--stage", "controller")+", then "+libvirtRetry(execution, operation))
	}
	return refusals
}

var packagesHolder = regexp.MustCompile(`^holder\.([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)\.ctx-[0-9a-f]{32}$`)

func libvirtPackagesBusy(execution lifecycle.Execution, request HostRequest, operation string) lifecycle.DetailRefusal {
	return lifecycle.DetailRefusal{Render: func(detail string) error {
		message := "InfraProvider/" + request.Identity.Object + ": " + libvirtHostPackagesBusy.Meaning
		if match := packagesHolder.FindStringSubmatch(detail); match != nil {
			message += " (held by context " + match[1] + ")"
		}
		return libvirtHostPackagesBusy.Fail(message, "let the other package transaction on "+request.Placement.Machine+" finish, then "+libvirtRetry(execution, operation))
	}}
}

func libvirtGuestRefusal(execution lifecycle.Execution, request HostRequest, operation string, stop diagnostics.Stop) lifecycle.DetailRefusal {
	return lifecycle.DetailRefusal{Render: func(detail string) error {
		scope := "InfraProvider/" + request.Identity.Object
		var guests, repairs []string
		for _, item := range strings.Split(detail, ":") {
			prefix, name, _ := strings.Cut(item, ".")
			if item == "more" {
				guests = append(guests, "additional domains")
			}
			if !guestName.MatchString(name) {
				continue
			}
			if prefix == "network" || prefix == "trunk" {
				scope += " " + prefix + " " + name
				continue
			}
			if stop.Code == libvirtGuestsUnanswered.Code {
				continue
			}
			machine, owned := strings.CutPrefix(name, substrate.DomainName(execution.Context, ""))
			if prefix == "m" && owned && api.ValidLexical(api.LexicalName, machine) && name == substrate.DomainName(execution.Context, machine) {
				guests = append(guests, "Machine/"+machine)
				repairs = append(repairs, "run "+execution.ContextCommand("machine stop", "--name", machine))
			} else if prefix == "m" || prefix == "d" {
				guests = append(guests, "foreign domain "+name)
				repairs = append(repairs, "stop or detach foreign domain "+name+" on the provider host")
			}
		}
		message := scope + ": " + stop.Meaning
		if stop.Code == libvirtGuestsUnanswered.Code {
			return stop.Fail(message, "restore the hypervisor connection, then "+libvirtRetry(execution, operation))
		}
		if len(guests) != 0 {
			message += " (" + strings.Join(guests, ", ") + ")"
		}
		if len(repairs) == 0 || strings.HasSuffix(detail, "more") {
			repairs = append(repairs, "verify the remaining domains are stopped or detached on the provider host")
		}
		return stop.Fail(message, strings.Join(repairs, ". ")+", then "+libvirtRetry(execution, operation))
	}}
}
