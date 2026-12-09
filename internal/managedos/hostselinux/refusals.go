package hostselinux

import "github.com/crmarques/bootwright/internal/reconciliation/lifecycle"

var unprovedDetails = []string{"runtime", "policy", "config", "kernel", "reboot", "relabel"}

func refusals(request Request) map[string]error {
	name := "Machine/" + request.Identity.Object
	return map[string]error{
		"selinux-policy": selinuxRefused.Fail(name+" has no installed targeted SELinux policy, so Bootwright cannot make it enforce one",
			"install the selinux-policy-targeted package on "+name+", or set spec.selinux.management to external, and repeat apply"),
		"selinux-config": selinuxRefused.Fail("/etc/selinux/config on "+name+" is a link, is not a regular file or is larger than 64 KiB",
			"replace /etc/selinux/config on "+name+" with a regular file of at most 64 KiB, and repeat apply"),
		"selinux-unproved": lifecycle.DetailRefusal{Render: func(detail string) error {
			known := "unknown"
			for _, candidate := range unprovedDetails {
				if detail == candidate {
					known = detail
				}
			}
			return selinuxRefused.Fail(name+" does not report SELinux enforcing the targeted policy after Bootwright changed it; the first unproved part is "+known,
				"check the boot and SELinux denials of "+name+", such as with journalctl -b and ausearch -m AVC, make it boot enforcing the targeted policy, and repeat apply; "+RecordPath+" keeps the state it had before")
		}},
		"selinux-unavailable": selinuxRefused.Fail(name+" could not run its SELinux tools or read, write or remove "+RecordPath+" or /etc/selinux/config",
			"restore the SELinux tools and the root file system of "+name+", or, when "+RecordPath+" is unreadable, set SELinux by hand to the state it names and remove it, and repeat apply"),
	}
}
