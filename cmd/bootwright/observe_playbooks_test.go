package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/ansible"
	"go.yaml.in/yaml/v3"
)

const (
	observeRoleRoot   = "collections/ansible_collections/bootwright/core/roles/"
	observeCollection = "bootwright.core."
	observePluginRoot = "collections/ansible_collections/bootwright/core/plugins/"
)

type observeTaskKey struct {
	role, file, module string
}

type observeAllowance struct {
	reason       string
	holds        func(params, task map[string]any) bool
	needsRealRun bool
}

var (
	observeModuleRuntime = regexp.MustCompile(`\bAnsibleModule\b`)
	observeModuleCheck   = regexp.MustCompile(`\bsupports_check_mode\s*=\s*True\b`)
	observeActionSkip    = regexp.MustCompile(`\b_supports_check_mode\s*=\s*False\b`)
	observePlayKeys      = []string{"any_errors_fatal", "gather_facts", "hosts", "name", "serial", "strategy", "tasks"}
	// A later play reads every node at once within the frozen fan-out.
	observeLaterPlayKeys = []string{"throttle", "vars"}
	observeTaskKeys      = []string{
		"always", "any_errors_fatal", "args", "become", "become_user", "block", "changed_when", "check_mode",
		"delay", "delegate_to", "diff", "environment", "failed_when", "ignore_errors", "loop", "loop_control",
		"name", "no_log", "notify", "register", "rescue", "retries", "run_once", "tags", "throttle", "timeout",
		"until", "vars", "when",
	}
	observeImports = []string{"ansible.builtin.import_tasks", "ansible.builtin.include_tasks"}
	observeRoles   = []string{"ansible.builtin.import_role", "ansible.builtin.include_role"}
)

// The read-only allowlist: every module an observe entrypoint may reach, keyed
// by where it runs, with why that use changes nothing the observation reads.
func observeAllowlist() map[observeTaskKey]observeAllowance {
	read := func(map[string]any, map[string]any) bool { return true }
	allow := map[observeTaskKey]observeAllowance{}
	add := func(role, file, module, reason string, holds func(map[string]any, map[string]any) bool) {
		allow[observeTaskKey{role, file, module}] = observeAllowance{reason: reason, holds: holds}
	}
	addRealRun := func(role, file, module, reason string, holds func(map[string]any, map[string]any) bool) {
		allow[observeTaskKey{role, file, module}] = observeAllowance{reason: reason, holds: holds, needsRealRun: true}
	}
	for role, protocol := range map[string]string{
		"cluster_objects":                       "cluster_objects_protocol",
		"containercluster_install_agent":        "containercluster_install_protocol",
		"containercluster_media_agent":          "containercluster_media_protocol",
		"infra_managed_service":                 "infra_service_protocol",
		"infrastructureservices_mirror_fill":    "infrastructureservices_mirror_files_protocol",
		"infrastructureservices_mirror_images":  "infrastructureservices_mirror_images_protocol",
		"infrastructureservices_mirror_release": "infrastructureservices_mirror_release_protocol",
		"managedos_install_anaconda":            "managedos_install_protocol",
		"managedos_package_tree":                "managedos_tree_protocol",
		"managedos_host_firewall":               "managedos_firewall_protocol",
		"storage_ceph_core":                     "ceph_cluster_protocol",
		"storage_ceph_host":                     "ceph_cluster_protocol",
		"storage_ceph_image":                    "ceph_image_protocol",
		"storage_ceph_smb":                      "ceph_smb_protocol",
		"storage_ceph_replication":              "ceph_replication_protocol",
		"storage_ceph_consumer":                 "ceph_export_protocol",
		"substrate_baremetal_machine":           "substrate_physical_protocol",
		"substrate_libvirt_host":                "substrate_host_protocol",
		"substrate_libvirt_machine":             "substrate_libvirt_machine_protocol",
		"substrate_kubevirt_host":               "substrate_kubevirt_protocol",
		"substrate_kubevirt_machine":            "substrate_kubevirt_protocol",
		"substrate_vsphere_machine":             "substrate_vsphere_protocol",
		"machine_hardware":                      "machine_hardware_protocol",
	} {
		add(role, "observe.yml", observeCollection+protocol, "publishes the handoff and evidence on the runner's own channel", read)
	}
	for _, role := range []string{
		"addons_instance", "containercluster_network", "containercluster_install_agent", "containercluster_media_agent", "managedos_install_anaconda", "managedos_host_firewall",
		"managedos_package_tree", "infrastructureservices_mirror_fill", "infrastructureservices_mirror_images",
		"infrastructureservices_mirror_release", "storage_ceph_core", "storage_ceph_host", "storage_ceph_image",
		"storage_ceph_smb", "storage_ceph_replication", "storage_ceph_consumer", "substrate_baremetal_machine", "substrate_libvirt_host", "substrate_libvirt_machine",
		"substrate_kubevirt_host", "substrate_kubevirt_machine", "substrate_vsphere_machine", "machine_hardware", "managedos_disk_discovery",
	} {
		add(role, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	}
	const hostname = "managedos_provided_hostname"
	const hostnameProtocol = observeCollection + "managedos_provided_hostname_protocol"
	add(hostname, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	add(hostname, "observe.yml", hostnameProtocol, "hands the runner its loaded record before either read", observeIs("phase", "loaded"))
	add(hostname, "observe_host.yml", observeCollection+hostname, "reads the static and kernel hostname without writing it", observeIs("operation", "observe"))
	add(hostname, "observe_host.yml", hostnameProtocol, "publishes read-only hostname evidence", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["observed"] == true
	})
	add(hostname, "observe_record.yml", observeCollection+hostname, "reads the block's provided-host record without its lock or any write", observeIs("operation", "inspect"))
	add(hostname, "observe_record.yml", hostnameProtocol, "publishes the read provided-host record", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["released"] == true
	})
	add(hostname, "refused.yml", hostnameProtocol, "publishes a bounded read-only refusal", observeIs("phase", "refused"))
	add(hostname, "refused.yml", "ansible.builtin.fail", "reports a failed read without touching the host", read)
	const update = "managedos_provided_update"
	const updateProtocol = observeCollection + "managedos_provided_update_protocol"
	add(update, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	add(update, "observe.yml", updateProtocol, "hands the runner its loaded record before either read", observeIs("phase", "loaded"))
	add(update, "observe_host.yml", observeCollection+update, "reads the provided update receipt and OS state", observeIs("operation", "observe"))
	add(update, "observe_host.yml", updateProtocol, "publishes read-only update evidence", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["observed"] == true
	})
	add(update, "observe_record.yml", observeCollection+update, "reads the block's provided-host record without its lock or any write", observeIs("operation", "inspect"))
	add(update, "observe_record.yml", updateProtocol, "publishes the read provided-host record", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["released"] == true
	})
	add(update, "refused.yml", updateProtocol, "publishes a bounded read-only refusal", observeIs("phase", "refused"))
	add(update, "refused.yml", "ansible.builtin.fail", "reports a failed read without touching the host", read)
	const registration = "managedos_provided_registration"
	const registrationProtocol = observeCollection + "managedos_provided_registration_protocol"
	add(registration, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	add(registration, "observe.yml", registrationProtocol, "hands the runner its loaded record before either read", observeIs("phase", "loaded"))
	add(registration, "observe_host.yml", observeCollection+registration, "reads the consumer certificate, rhsm.conf, the Satellite CA and redhat.repo", observeIs("operation", "observe"))
	add(registration, "observe_host.yml", registrationProtocol, "publishes read-only registration evidence", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["observed"] == true
	})
	add(registration, "observe_record.yml", observeCollection+registration, "reads the block's provided-host record without its lock or any write", observeIs("operation", "inspect"))
	add(registration, "observe_record.yml", registrationProtocol, "publishes the read provided-host record", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["released"] == true
	})
	add(registration, "refused.yml", registrationProtocol, "publishes a bounded read-only refusal", observeIs("phase", "refused"))
	add(registration, "refused.yml", "ansible.builtin.fail", "reports a failed read without touching the host", read)
	const timeSync = "managedos_provided_time"
	const timeProtocol = observeCollection + "managedos_provided_time_protocol"
	add(timeSync, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	add(timeSync, "observe.yml", timeProtocol, "hands the runner its loaded record before either read", observeIs("phase", "loaded"))
	add(timeSync, "observe_host.yml", observeCollection+timeSync, "reads the rollback record, chrony.conf, chronyd's state and NTPSynchronized without writing them", observeIs("operation", "observe"))
	add(timeSync, "observe_host.yml", timeProtocol, "publishes read-only time synchronization evidence", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["observed"] == true
	})
	add(timeSync, "observe_record.yml", observeCollection+timeSync, "reads the block's provided-host record without its lock or any write", observeIs("operation", "inspect"))
	add(timeSync, "observe_record.yml", timeProtocol, "publishes the read provided-host record", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["released"] == true
	})
	add(timeSync, "refused.yml", timeProtocol, "publishes a bounded read-only refusal", observeIs("phase", "refused"))
	add(timeSync, "refused.yml", "ansible.builtin.fail", "reports a failed read without touching the host", read)
	const selinux = "managedos_host_selinux"
	const selinuxProtocol = observeCollection + "managedos_host_selinux_protocol"
	add(selinux, "observe.yml", observeCollection+selinux, "reads the SELinux record, configuration, runtime mode, policy store and kernel arguments without writing them", observeIs("operation", "observe"))
	add(selinux, "observe.yml", selinuxProtocol, "publishes read-only SELinux evidence", func(params, _ map[string]any) bool {
		return params["phase"] == "loaded" || params["phase"] == "completed" && params["observed"] == true
	})
	add(selinux, "observe.yml", "ansible.builtin.assert", "validates the frozen request in memory", read)
	add(selinux, "refused.yml", selinuxProtocol, "publishes a bounded read-only refusal", observeIs("phase", "refused"))
	add(selinux, "refused.yml", "ansible.builtin.fail", "reports a failed read without touching the host", read)
	add("managedos_disk_discovery", "result.yml", "ansible.builtin.assert", "reports only static bounded failure classifications in memory", read)
	add("managedos_disk_discovery", "observe.yml", observeCollection+"managedos_disk_discovery", "reads custody and BMC identity/state without boot, acknowledgement or cleanup", func(params, _ map[string]any) bool {
		return params["operation"] == "observe"
	})
	add("managedos_disk_discovery", "observe.yml", observeCollection+"managedos_disk_discovery_protocol", "publishes loaded or read-only completion on the runner channel", func(params, _ map[string]any) bool {
		return params["phase"] == "loaded" || params["phase"] == "completed" && params["observed"] == true
	})
	for _, role := range []string{"storage_ceph_core", "storage_ceph_host", "storage_ceph_image", "storage_ceph_smb", "storage_ceph_replication", "storage_ceph_consumer"} {
		add(role, "observe.yml", "ansible.builtin.fail", "refuses an unproved observation without touching the host", read)
	}
	add("cluster_objects", "observe.yml", "ansible.builtin.assert", "validates the frozen shared program version", read)
	add("cluster_objects", "observe.yml", "ansible.builtin.fail", "reports the bounded read-only adapter refusal", read)
	add("cluster_objects", "observe.yml", observeCollection+"cluster_objects_read", "reads the frozen object program through projected oc get operations", read)
	add("physical_erase", "observe.yml", observeCollection+"physical_erase", "reads durable receipt/custody without boot, overwrite, acknowledgement, shutdown or deletion", func(params, _ map[string]any) bool {
		return params["phase"] == "observe"
	})
	add("physical_erase", "observe.yml", observeCollection+"physical_erase_protocol", "publishes loaded or read-only completion, never a durable effect preparation", func(params, _ map[string]any) bool {
		return params["phase"] == "loaded" || params["phase"] == "completed" && params["observed"] == true
	})
	add("physical_erase", "refused.yml", observeCollection+"physical_erase_protocol", "names a refused read-only observation on the runner channel", func(params, _ map[string]any) bool {
		return params["phase"] == "refused"
	})
	add("physical_erase", "refused.yml", "ansible.builtin.fail", "stops at a refused observation without touching the host", read)
	for _, role := range []string{"substrate_libvirt_machine", "substrate_baremetal_machine"} {
		add(role, "state_read.yml", "ansible.builtin.set_fact", "retains the shared controller read in memory", read)
	}
	for _, module := range []string{"ansible.builtin.set_fact", observeCollection + "redfish_system_read", observeCollection + "redfish_system_inspect"} {
		add("substrate_machine", "redfish_state_read.yml", module, "reads controller state and retains answers in memory", read)
	}
	readsOperation := func(operation string) func(map[string]any, map[string]any) bool {
		return func(params, _ map[string]any) bool { return params["operation"] == operation }
	}
	add("substrate_vsphere_machine", "observe.yml", observeCollection+"substrate_vsphere_api", "reads vCenter inventory, disk ownership and power", readsOperation("observe"))
	for _, operation := range []string{"state_read", "seed_read"} {
		add("substrate_vsphere_machine", operation+".yml", observeCollection+"substrate_vsphere_api", "reads VM power or the ownership of attached media and seed", readsOperation(operation))
		add("substrate_vsphere_machine", operation+".yml", "ansible.builtin.set_fact", "retains the VM port response in memory", read)
	}
	add("substrate_vsphere_machine", "seed_read.yml", "ansible.builtin.assert", "refuses an unanswered VM seed read", read)
	add("substrate_vsphere_machine", "identity_read.yml", "ansible.builtin.set_fact", "leaves guest identity to its pinned SSH connection", read)
	add("substrate_kubevirt_host", "observe.yml", observeCollection+"substrate_kubevirt_api", "repeats the provider proof, which only reads the host's API", readsOperation("proof"))
	add("substrate_kubevirt_machine", "observe.yml", observeCollection+"substrate_kubevirt_api", "reads the VirtualMachine and what it owns, or a root disk's reset mark, creating, deleting and patching nothing",
		func(params, _ map[string]any) bool {
			return params["operation"] == "observe" || params["operation"] == "root_read"
		})
	add("substrate_kubevirt_machine", "observe.yml", "ansible.builtin.meta", "ends a root disk's reading after its publication", read)
	add("substrate_kubevirt_machine", "state_read.yml", observeCollection+"substrate_kubevirt_api", "reads the instance's power and the presented volume", readsOperation("state_read"))
	for _, module := range []string{"ansible.builtin.set_fact", "ansible.builtin.assert"} {
		add("substrate_kubevirt_machine", "state_read.yml", module, "validates the port input and retains answers in memory", read)
	}
	add("substrate_kubevirt_machine", "identity_read.yml", "ansible.builtin.set_fact", "answers that the arm has no identity channel", read)
	add("containercluster_install_agent", "node_state.yml", "ansible.builtin.set_fact", "retains a node read in memory", read)
	add("containercluster_install_agent", "node_state.yml", "ansible.builtin.assert", "names a controller that did not answer", read)
	add("containercluster_install_agent", "port.yml", "ansible.builtin.assert", "validates the fixed substrate binding", read)
	add("containercluster_install_agent", "port.yml", "ansible.builtin.set_fact", "retains the port answer in memory", read)
	addObserveReads(add, addRealRun, read)
	addObserveScratch(addRealRun)
	for role, refusal := range map[string]string{
		"containercluster_media_agent": "refuse.yml",
		"substrate_kubevirt_machine":   "drift_refusal.yml",
	} {
		module := "containercluster_media_protocol"
		if role == "substrate_kubevirt_machine" {
			module = "substrate_kubevirt_protocol"
		}
		add(role, refusal, "ansible.builtin.fail", "stops the observation after publishing its typed refusal", read)
		add(role, refusal, observeCollection+module, "publishes the typed refusal", observeIs("phase", "refused"))
	}
	for key, allowance := range maps.Clone(allow) {
		if key.role == "managedos_host_firewall" && key.file == "observe.yml" && key.module != "ansible.builtin.assert" && key.module != observeCollection+"managedos_firewall_protocol" {
			delete(allow, key)
			key.file = "installed_observe.yml"
			allow[key] = allowance
		}
	}
	for _, module := range []string{"ansible.builtin.fail", observeCollection + "managedos_firewall_protocol"} {
		add("managedos_host_firewall", "provided_observe.yml", module, "validates or publishes a read-only host observation", read)
	}
	add("managedos_host_firewall", "installed_observe.yml", observeCollection+"managedos_firewall_protocol", "publishes bounded read-only service evidence", read)
	add("managedos_host_firewall", "provided_observe.yml", observeCollection+"managedos_host_firewall", "runs only the read-only shared host firewall inspection", observeRegistrationInspect)
	add("managedos_host_firewall", "provided_record.yml", "ansible.builtin.fail", "reports a failed record read without touching the host", read)
	add("managedos_host_firewall", "provided_record.yml", observeCollection+"managedos_firewall_protocol", "publishes a bounded refusal or the read provided-host record", func(params, _ map[string]any) bool {
		return params["phase"] == "refused" || params["phase"] == "completed" && params["observed"] == true
	})
	add("managedos_host_firewall", "provided_record.yml", observeCollection+"managedos_host_firewall", "reads the daemon preparation's provided-host record without its lock or any write", observeIs("operation", "read"))
	return allow
}

func addObserveReads(add, addRealRun func(string, string, string, string, func(map[string]any, map[string]any) bool), read func(map[string]any, map[string]any) bool) {
	add("containercluster_install_agent", "observe.yml", observeCollection+"containercluster_install_inspect", "reads what the installation recorded", read)
	addRealRun("containercluster_install_agent", "observed.yml", "ansible.builtin.copy", "hands kept administrator access to declared custody",
		observeCustodyCopy("bootwright_cluster_install_output", map[string]string{
			"{{ bootwright_cluster_install_output.kubeconfig }}":          "{{ containercluster_install_agent_kubeconfig }}",
			"{{ bootwright_cluster_install_output['console-password'] }}": "{{ containercluster_install_agent_work }}/auth/kubeadmin-password",
		}))
	add("containercluster_install_agent", "observed.yml", observeCollection+"containercluster_install_protocol", "publishes the read-only evidence on the runner's own channel", func(params, _ map[string]any) bool {
		return params["phase"] == "completed" && params["observed"] == true
	})
	add("containercluster_install_agent", "observed.yml", observeCollection+"containercluster_install_placement", "reads the declared node labels and taints without patching a node", func(params, _ map[string]any) bool {
		return params["operation"] == "observe"
	})
	add("containercluster_install_agent", "cluster_state.yml", observeCollection+"containercluster_install_inspect", "reads the cluster's version and nodes through oc with a request timeout", func(params, _ map[string]any) bool {
		return params["cluster"] == true && params["keep"] == nil && params["restore"] == nil
	})
	add("containercluster_install_agent", "cluster_state.yml", "ansible.builtin.set_fact", "resolves the cluster answers in memory", read)
	add("containercluster_install_agent", "node_state.yml", observeCollection+"containercluster_media_token", "compares image device and inode without changing publication", observeRegistrationInspect)
	add("containercluster_install_agent", "state.yml", "ansible.builtin.fail", "names a controller that did not answer", read)
	add("containercluster_install_agent", "collect_nodes.yml", "ansible.builtin.set_fact", "gathers the node answers in memory", read)
	add("containercluster_install_agent", "resolve_state.yml", "ansible.builtin.set_fact", "resolves the answers in memory", read)
	add("containercluster_media_agent", "observe.yml", observeCollection+"containercluster_media_inspect", "reads what the media block published", read)
	add("containercluster_media_agent", "observe.yml", "ansible.builtin.stat", "reads the kept kubeconfig's metadata without following links", read)
	add("containercluster_media_agent", "observe.yml", "ansible.builtin.slurp", "reads which context incarnation the build receipt records", read)
	addRealRun("containercluster_media_agent", "observe.yml", "ansible.builtin.copy", "hands the kept kubeconfig to declared custody",
		observeCustodyCopy("bootwright_cluster_media_output", map[string]string{
			"{{ bootwright_cluster_media_output.kubeconfig }}": "{{ containercluster_media_agent_kubeconfig }}",
		}))
	add("infra_managed_service", "observe.yml", observeCollection+"infra_service_inspect", "reads the managed service's unit, container and answers", read)
	add("infra_managed_service", "observe.yml", observeCollection+"infra_service_ownership", "reads the original service claim and native marks", func(params, _ map[string]any) bool {
		return params["state"] == "proved"
	})
	add("machine_hardware", "observe.yml", observeCollection+"machine_hardware_read", "reads each network interface's permanent hardware address", read)
	add("machine_hardware", "observe.yml", "ansible.builtin.fail", "refuses a host whose interfaces it could not read without touching it", read)
	add("infrastructureservices_mirror_images", "observe.yml", observeCollection+"infrastructureservices_mirror_image", "asks the image mirror for each manifest by digest and copies nothing", func(params, _ map[string]any) bool {
		return params["observe"] == true
	})
	add("infrastructureservices_mirror_images", "observe.yml", "ansible.builtin.fail", "refuses an observation that could not read the mirror without touching it", read)
	add("infrastructureservices_mirror_release", "observe.yml", observeCollection+"infrastructureservices_mirror_release",
		"asks the image mirror for the release, its layers and each component by digest and copies nothing", func(params, _ map[string]any) bool {
			return params["mode"] == "read"
		})
	add("infrastructureservices_mirror_release", "observe.yml", "ansible.builtin.fail", "refuses an observation that could not read the mirror without touching it", read)
	add("managedos_install_anaconda", "observe.yml", "ansible.builtin.stat", "reads the guarded handoff file metadata", func(params, _ map[string]any) bool {
		return params["path"] == "{{ managedos_install_anaconda_boot_handoff }}" && params["follow"] == false
	})
	add("managedos_install_anaconda", "observe.yml", observeCollection+"managedos_install_inspect", "reads the published installation content", read)
	add("managedos_install_anaconda", "observe.yml", "ansible.builtin.set_fact", "names, in memory, a removal's read of a machine holding nothing of this installation", read)
	add("managedos_install_anaconda", "observe.yml", observeCollection+"hosted_area", "proves the work area's hosted ancestors without creating one", func(params, _ map[string]any) bool {
		return params["state"] == "proved"
	})
	add("substrate_machine", "dispatch.yml", "ansible.builtin.fail", "refuses an arm with no machine port before any lookup", read)
	add("substrate_machine", "dispatch.yml", "ansible.builtin.set_fact", "republishes the arm's answer in memory", read)
	add("managedos_install_anaconda", "identity.yml", "ansible.builtin.set_fact", "takes the channel's answer in memory", read)
	add("managedos_install_anaconda", "network_observe.yml", "ansible.builtin.set_fact", "names the network answers in memory", read)
	addRealRun("managedos_install_anaconda", "reachable.yml", observeCollection+"managedos_guest_command", "runs /usr/bin/true over the pinned guest session", observeGuestRead("/usr/bin/true"))
	addRealRun("managedos_install_anaconda", "guest.yml", observeCollection+"managedos_guest_command", "runs over the pinned guest session the fixed read guest_read.yml admits from network, release, clone, TPM, FIPS, and root observations; test_observe_reads_network_read_only, test_the_fips_read_only_reads, test_the_root_encryption_read_only_reads, test_the_record_is_read_through_the_pinned_connection_and_writes_nothing and test_the_release_read_only_reads hold it to those reads", read)
	addRealRun("machine_ssh_identity", "main.yml", observeCollection+"managedos_guest_command", "runs /usr/bin/cat of the marker over the pinned guest session",
		observeGuestRead("/usr/bin/cat", "{{ bootwright_machine_identity.marker_path }}"))
	add("managedos_install_anaconda", "network_observe.yml", observeCollection+"managedos_network_compare", "compares the declared network with the running one in memory", read)
	add("managedos_install_anaconda", "host_security.yml", "ansible.builtin.set_fact", "names the FIPS answers in memory", read)
	add("managedos_install_anaconda", "selinux_read.yml", "ansible.builtin.set_fact", "names the managed SELinux answers in memory", read)
	for _, file := range []string{"clone_proof.yml", "clone_root.yml", "clone_read.yml", "tpm.yml"} {
		add("managedos_install_anaconda", file, "ansible.builtin.set_fact", "retains a read-only guest or seed inspection in memory", read)
	}
	add("managedos_install_anaconda", "clone_read.yml", "ansible.builtin.assert", "rejects unreadable or foreign seed state", read)
	add("substrate_machine", "seed_dispatch.yml", "ansible.builtin.assert", "requires a seed port before inspection", read)
	add("substrate_machine", "seed_dispatch.yml", "ansible.builtin.set_fact", "returns the seed port reading in memory", read)
	add("managedos_install_anaconda", "root_encryption.yml", "ansible.builtin.set_fact", "names the root-encryption answers in memory", read)
	add("managedos_install_anaconda", "root_wwn.yml", "ansible.builtin.set_fact", "names the root disk WWN record in memory", read)
	add("managedos_install_anaconda", "os_release.yml", "ansible.builtin.set_fact", "names the release answers in memory", read)
	add("managedos_install_anaconda", "registration_observe.yml", "ansible.builtin.set_fact", "names the registration answers in memory", read)
	add("managedos_install_anaconda", "registration_observe.yml", observeCollection+"managedos_registration", "runs the registration worker's read-only inspect operation over ssh pinned to the reported key", observeRegistrationInspect)
	add("managedos_install_anaconda", "update_observe.yml", "ansible.builtin.set_fact", "names the update answers in memory", read)
	add("managedos_install_anaconda", "update_observe.yml", observeCollection+"managedos_update", "runs the update worker's read-only inspect operation over ssh pinned to the reported key", observeRegistrationInspect)
	add("managedos_package_tree", "observe.yml", observeCollection+"managedos_tree_inspect", "reads the shared tree and its staging area", read)
	add("managedos_package_tree", "observe.yml", observeCollection+"hosted_area", "proves the artifact server's hosted directories without creating one", func(params, _ map[string]any) bool {
		return params["state"] == "proved"
	})
	add("infrastructureservices_mirror_fill", "observe.yml", "ansible.builtin.stat", "reads the mirror root and each file's type, size and SHA-256 without following links", read)
	for _, role := range []string{"infrastructureservices_mirror_fill", "infrastructureservices_mirror_images", "infrastructureservices_mirror_release", "managedos_package_tree"} {
		add(role, "observe.yml", observeCollection+"hosted_publication_owner", "reads the exact publication proof without changing it", observeIs("state", "proved"))
	}
	add("managedos_install_anaconda", "publication_proofs.yml", "ansible.builtin.assert", "validates the frozen publication scope in memory", read)
	add("managedos_install_anaconda", "publication_proofs.yml", observeCollection+"hosted_publication_owner",
		"reads the exact publication proof without changing it", observeIs("state", "proved"))
	add("infrastructureservices_mirror_fill", "prove_server.yml", "ansible.builtin.assert", "refuses an unsafe server directory without changing it", read)
	add("infrastructureservices_mirror_fill", "prove_server.yml", "ansible.builtin.stat", "reads only server directory metadata and does not follow links", func(params, _ map[string]any) bool {
		return params["follow"] == false && params["get_checksum"] == false
	})
	add("infrastructureservices_mirror_fill", "prove_server.yml", observeCollection+"hosted_area", "proves the artifact server's hosted directories without creating one", func(params, _ map[string]any) bool {
		return params["state"] == "proved"
	})
	add("managedos_host_firewall", "observe.yml", "ansible.builtin.fail", "refuses an unproved observation without touching the guest", read)
	add("managedos_host_firewall", "observe.yml", observeCollection+"managedos_firewall", "runs the firewall worker's read-only inspect operation over ssh pinned to the proved key", observeRegistrationInspect)
	add("storage_ceph_core", "observe.yml", observeCollection+"ceph_cluster", "runs the adapter's read-only observe operation", observeOperation)
	add("storage_ceph_host", "observe.yml", observeCollection+"ceph_host", "runs the adapter's read-only observe operation", observeOperation)
	add("storage_ceph_image", "observe.yml", observeCollection+"ceph_image_resolve", "re-validates the frozen resolution offline", observeOperation)
	add("storage_ceph_smb", "observe.yml", observeCollection+"ceph_smb", "runs the adapter's read-only observe operation", observeOperation)
	add("storage_ceph_replication", "observe.yml", observeCollection+"ceph_replication", "reads both endpoints without native effects or marker writes", observeOperation)
	add("storage_ceph_consumer", "observe.yml", observeCollection+"ceph_export", "reads original export custody and native identities without credential generation or writes", observeOperation)
	add("substrate_baremetal_machine", "observe.yml", observeCollection+"redfish_system_inspect", "reads the machine from its controller", read)
	add("substrate_baremetal_machine", "identity_read.yml", "ansible.builtin.set_fact", "names the answers in memory", read)
	add("substrate_libvirt_host", "observe.yml", observeCollection+"libvirt_host_inspect", "reads the provider host", read)
	add("substrate_libvirt_host", "observe.yml", observeCollection+"libvirt_disk_ownership", "proves the native pool directory without changing it", func(params, _ map[string]any) bool {
		return params["state"] == "proved"
	})
	for _, module := range []string{"libvirt_disk_ownership", "infra_service_ownership"} {
		add("substrate_libvirt_machine", "observe.yml", observeCollection+module, "proves the native footprint without changing it", func(params, _ map[string]any) bool {
			return params["state"] == "proved"
		})
	}
	add("substrate_libvirt_machine", "observe.yml", observeCollection+"libvirt_domain_inspect", "reads the domain", read)
	add("substrate_libvirt_machine", "observe.yml", observeCollection+"libvirt_root_reset", "reads the root disk and its reset mark without writing either", func(params, _ map[string]any) bool {
		return params["reset"] == false
	})
	add("substrate_libvirt_machine", "observe.yml", "ansible.builtin.meta", "ends a root disk's reading after its publication", read)
	add("substrate_libvirt_machine", "observe.yml", observeCollection+"redfish_system_read", "reads the machine's power from its controller", read)
	add("substrate_libvirt_machine", "identity_agent.yml", observeCollection+"guest_agent_read", "reads a guest file through the guest agent", read)
	add("substrate_libvirt_machine", "identity_read.yml", "ansible.builtin.set_fact", "publishes the answers in memory", read)
	add("substrate_libvirt_machine", "identity_agent.yml", "ansible.builtin.set_fact", "publishes the guest-agent answers in memory", read)
	add("machine_ssh_identity", "main.yml", "ansible.builtin.set_fact", "names the pinned connection answers in memory", read)
}

func addObserveScratch(add func(string, string, string, string, func(map[string]any, map[string]any) bool)) {
	add("managedos_install_anaconda", "observe.yml", observeCollection+"lifecycle_scratch", "creates and removes this invocation's private bootwright_run_scratch", observeScratchRoot)
	add("managedos_host_firewall", "observe.yml", observeCollection+"lifecycle_scratch", "creates and removes this invocation's private bootwright_run_scratch", observeScratchRoot)
	add("managedos_host_firewall", "observe.yml", observeCollection+"managedos_guest_session", "writes and removes one connection's files in bootwright_run_scratch", observeIs("directory", "{{ managedos_host_firewall_scratch }}"))
	for _, file := range []string{"reachable.yml", "guest.yml", "registration_observe.yml", "update_observe.yml"} {
		add("managedos_install_anaconda", file, observeCollection+"managedos_guest_session", "writes and removes one connection's files in bootwright_run_scratch", observeIs("directory", "{{ managedos_install_anaconda_scratch }}"))
	}
	add("machine_ssh_identity", "main.yml", observeCollection+"managedos_guest_session", "writes and removes one connection's files in the work directory the caller passes, bootwright_run_scratch on observe", observeIs("directory", "{{ bootwright_machine_identity.work }}"))
}

func observeParams(task map[string]any, module string) map[string]any {
	params, _ := task[module].(map[string]any)
	return params
}

func observeGuestRead(arguments ...any) func(map[string]any, map[string]any) bool {
	return func(params, _ map[string]any) bool {
		argv, _ := params["argv"].([]any)
		return slices.Equal(argv, arguments) && params["stdin"] == nil
	}
}

func observeOperation(params, _ map[string]any) bool {
	return params["operation"] == "observe"
}

func observeRegistrationInspect(params, _ map[string]any) bool {
	return params["operation"] == "inspect"
}

func observeScratchRoot(params, _ map[string]any) bool {
	return params["root"] == "{{ bootwright_run_scratch }}"
}

func observeWhens(task map[string]any) []string {
	switch when := task["when"].(type) {
	case string:
		return []string{when}
	case []any:
		var conditions []string
		for _, condition := range when {
			conditions = append(conditions, fmt.Sprint(condition))
		}
		return conditions
	}
	return nil
}

func observeCustodyCopy(output string, sources map[string]string) func(map[string]any, map[string]any) bool {
	return func(params, task map[string]any) bool {
		dest, _ := params["dest"].(string)
		source, allowed := sources[dest]
		return allowed && params["src"] == source && len(params) == 6 && params["remote_src"] == true &&
			params["owner"] == "root" && params["group"] == "root" && params["mode"] == "0600" && task["no_log"] == true &&
			slices.Contains(observeWhens(task), output+" is defined")
	}
}

func observeIs(field, want string) func(map[string]any, map[string]any) bool {
	return func(params, _ map[string]any) bool {
		return params[field] == want
	}
}

type observeWalk struct {
	assets        map[string][]byte
	allow         map[observeTaskKey]observeAllowance
	used          map[observeTaskKey]bool
	portOperation string
	portEntry     string
	realRun       bool
	visited       map[string]bool
	errs          []string
}

func (w *observeWalk) reportf(format string, args ...any) {
	w.errs = append(w.errs, fmt.Sprintf(format, args...))
}

func observeEntry(entry string) bool {
	return entry == "observe" || strings.HasSuffix(entry, "_observe")
}

func (w *observeWalk) playbook(key, playbook string) {
	var plays []map[string]any
	if err := yaml.Unmarshal(w.assets[playbookRoot+playbook], &plays); err != nil || len(plays) == 0 {
		w.reportf("%s: %s holds no play (%v)", key, playbook, err)
		return
	}
	first := ""
	for index, play := range plays {
		allowed := observePlayKeys
		if index > 0 {
			allowed = append(slices.Clone(observePlayKeys), observeLaterPlayKeys...)
		}
		for field := range play {
			if !slices.Contains(allowed, field) {
				w.reportf("%s: %s carries play keyword %q", key, playbook, field)
			}
		}
		tasks, _ := play["tasks"].([]any)
		if len(tasks) != 1 {
			w.reportf("%s: %s runs %d tasks, not one import_role", key, playbook, len(tasks))
			return
		}
		task, _ := tasks[0].(map[string]any)
		if _, found := task["check_mode"]; found {
			w.reportf("%s: %s sets check_mode on its entrypoint import", key, playbook)
		}
		params := observeParams(task, "ansible.builtin.import_role")
		role, ok := params["name"].(string)
		entry, literal := params["tasks_from"].(string)
		if !ok || !literal || strings.Contains(entry, "{{") || len(params) != 2 || index == 0 && !observeEntry(entry) || index > 0 && role != first {
			w.reportf("%s: %s play %d is not a single import_role of its role's observe phases", key, playbook, index+1)
			return
		}
		first = role
		w.role(key, role, entry)
	}
}

func (w *observeWalk) role(key, role, entry string) {
	name, ok := strings.CutPrefix(role, observeCollection)
	if !ok || strings.Contains(name, ".") {
		w.reportf("%s: includes role %q outside the collection", key, role)
		return
	}
	w.file(key, name, entry+".yml")
}

func (w *observeWalk) file(key, role, file string) {
	path := observeRoleRoot + role + "/tasks/" + file
	visit := fmt.Sprintf("%s/%s/%s/%t", path, w.portOperation, w.portEntry, w.realRun)
	if w.visited[visit] {
		return
	}
	w.visited[visit] = true
	data, ok := w.assets[path]
	if !ok {
		w.reportf("%s: %s/tasks/%s is not in the embedded collection", key, role, file)
		return
	}
	var tasks []any
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		w.reportf("%s: %s/tasks/%s does not parse: %v", key, role, file, err)
		return
	}
	w.tasks(key, role, file, tasks)
}

func (w *observeWalk) tasks(key, role, file string, tasks []any) {
	for _, item := range tasks {
		task, ok := item.(map[string]any)
		if !ok {
			w.reportf("%s: %s/tasks/%s holds a task that is not a mapping", key, role, file)
			continue
		}
		w.task(key, role, file, task)
	}
}

func (w *observeWalk) task(key, role, file string, task map[string]any) {
	if _, ok := task["block"]; ok {
		w.noCheckOverride(key, role, file, task)
		for _, section := range []string{"block", "rescue", "always"} {
			nested, _ := task[section].([]any)
			w.tasks(key, role, file, nested)
		}
		return
	}
	var modules []string
	for field := range task {
		if !slices.Contains(observeTaskKeys, field) {
			modules = append(modules, field)
		}
	}
	if len(modules) != 1 {
		w.reportf("%s: %s/tasks/%s task %q names modules %v", key, role, file, task["name"], modules)
		return
	}
	module := modules[0]
	switch {
	case slices.Contains(observeImports, module):
		w.noCheckOverride(key, role, file, task)
		previousRealRun := w.realRun
		params := observeParams(task, module)
		if applied, found := params["apply"]; found {
			settings, _ := applied.(map[string]any)
			if role == "managedos_install_anaconda" && file == "guest_read.yml" && module == "ansible.builtin.include_tasks" &&
				params["file"] == "guest.yml" && len(settings) == 1 && settings["check_mode"] == false {
				w.realRun = true
			} else {
				w.reportf("%s: %s/tasks/%s carries an unapproved include apply setting", key, role, file)
			}
		}
		previous, previousEntry := w.portOperation, w.portEntry
		if vars, ok := task["vars"].(map[string]any); ok {
			if operation, ok := vars["containercluster_install_agent_port_operation"].(string); ok {
				w.portOperation = operation
			}
			if entry, ok := vars["substrate_machine_entry"].(string); ok {
				w.portEntry = entry
			}
		}
		w.include(key, role, file, task[module])
		w.portOperation, w.portEntry, w.realRun = previous, previousEntry, previousRealRun
	case slices.Contains(observeRoles, module):
		w.noCheckOverride(key, role, file, task)
		params := observeParams(task, module)
		if _, found := params["apply"]; found {
			w.reportf("%s: %s/tasks/%s carries an unapproved role apply setting", key, role, file)
		}
		name, _ := params["name"].(string)
		entry, _ := params["tasks_from"].(string)
		if entry == "{{ containercluster_install_agent_port_operation }}" && w.portOperation != "" && !strings.Contains(name, "{{") {
			entry = w.portOperation
		}
		if strings.Contains(name, "{{") {
			w.fixedReadRoles(key, role, name, entry)
		} else {
			w.role(key, name, entry)
		}
	default:
		w.module(key, observeTaskKey{role, file, module}, task)
	}
}

func (w *observeWalk) noCheckOverride(key, role, file string, task map[string]any) {
	if _, found := task["check_mode"]; found {
		w.reportf("%s: %s/tasks/%s sets check_mode outside a named reader or writer", key, role, file)
	}
}

func (w *observeWalk) include(key, role, file string, target any) {
	if params, ok := target.(map[string]any); ok {
		target = params["file"]
	}
	name, ok := target.(string)
	if !ok || strings.Contains(name, "{{") || strings.Contains(name, "/") {
		w.reportf("%s: %s/tasks/%s includes %v, not a literal sibling task file", key, role, file, target)
		return
	}
	w.file(key, role, name)
}

func (w *observeWalk) module(key string, at observeTaskKey, task map[string]any) {
	allowance, ok := w.allow[at]
	if !ok {
		w.reportf("%s: %s/tasks/%s runs %s, which the read-only allowlist does not name", key, at.role, at.file, at.module)
		return
	}
	w.used[at] = true
	setting, explicit := task["check_mode"]
	if allowance.needsRealRun {
		if !(setting == false || !explicit && w.realRun) {
			w.reportf("%s: %s/tasks/%s runs %s without its required check_mode: false", key, at.role, at.file, at.module)
		}
	} else if explicit || w.realRun {
		w.reportf("%s: %s/tasks/%s runs %s with an unapproved check_mode override", key, at.role, at.file, at.module)
	}
	if name, collection := strings.CutPrefix(at.module, observeCollection); collection && !w.supportsCheckMode(name) {
		w.reportf("%s: %s/tasks/%s runs %s, which does not support check mode", key, at.role, at.file, at.module)
	}
	if !allowance.holds(observeParams(task, at.module), task) {
		w.reportf("%s: %s/tasks/%s runs %s (%q) outside its constraint: %s", key, at.role, at.file, at.module, task["name"], allowance.reason)
	}
}

func (w *observeWalk) supportsCheckMode(name string) bool {
	module, hasModule := w.assets[observePluginRoot+"modules/"+name+".py"]
	action, hasAction := w.assets[observePluginRoot+"action/"+name+".py"]
	if hasAction && observeActionSkip.Match(action) {
		return false
	}
	// An action can have a documentation-only counterpart. A real module
	// must declare check-mode support even when an action dispatches to it.
	if hasModule && (!hasAction || observeModuleRuntime.Match(module)) {
		return observeModuleCheck.Match(module)
	}
	return hasAction
}

func walkObservePlaybooks(assets map[string][]byte) []string {
	walk := &observeWalk{assets: assets, allow: observeAllowlist(), used: map[observeTaskKey]bool{}}
	bindings := operationPlaybook()
	for _, key := range slices.Sorted(maps.Keys(bindings)) {
		if strings.HasSuffix(key, "/observe") {
			walk.visited = map[string]bool{}
			walk.playbook(key, bindings[key])
		}
	}
	for at := range walk.allow {
		if !walk.used[at] {
			walk.reportf("allowlist names %s/tasks/%s %s, which no observe entrypoint reaches", at.role, at.file, at.module)
		}
	}
	slices.Sort(walk.errs)
	return walk.errs
}

func observeAssetsWith(path, appended string) map[string][]byte {
	assets := maps.Clone(ansible.Assets())
	assets[path] = append(slices.Clone(assets[path]), appended...)
	return assets
}

func TestEveryObservePlaybookRunsOnlyAllowedTasks(t *testing.T) {
	t.Parallel()
	for _, problem := range walkObservePlaybooks(ansible.Assets()) {
		t.Error(problem)
	}

	t.Run("a planted package task is reported", func(t *testing.T) {
		planted := "\n- name: Install a package\n  ansible.builtin.dnf:\n    name: podman\n    state: present\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"storage_ceph_image/tasks/observe.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, "storage_ceph_image/tasks/observe.yml runs ansible.builtin.dnf")
		}) {
			t.Fatalf("the planted dnf task was not reported: %v", problems)
		}
	})

	t.Run("an adapter call naming another operation is reported", func(t *testing.T) {
		planted := "\n- name: Apply instead\n  bootwright.core.ceph_cluster:\n    operation: apply\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"storage_ceph_core/tasks/observe.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, `ceph_cluster ("Apply instead") outside its constraint`)
		}) {
			t.Fatalf("the apply operation was not reported: %v", problems)
		}
	})

	t.Run("a token mutation is reported", func(t *testing.T) {
		planted := "\n- name: Publish a token\n  bootwright.core.containercluster_media_token:\n    operation: publish\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"containercluster_install_agent/tasks/node_state.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, `containercluster_media_token ("Publish a token") outside its constraint`)
		}) {
			t.Fatalf("the token publication was not reported: %v", problems)
		}
	})

	t.Run("a token sweep is reported", func(t *testing.T) {
		planted := "\n- name: Sweep the tokens\n  bootwright.core.containercluster_media_token:\n    presented: []\n    operation: sweep\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"containercluster_install_agent/tasks/node_state.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, `containercluster_media_token ("Sweep the tokens") outside its constraint`)
		}) {
			t.Fatalf("the token sweep was not reported: %v", problems)
		}
	})

	t.Run("a custody copy no output gates is reported", func(t *testing.T) {
		planted := "\n- name: Copy anyway\n  ansible.builtin.copy:\n    src: /etc/passwd\n    dest: /root/passwd\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"containercluster_media_agent/tasks/observe.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, `copy ("Copy anyway") outside its constraint`)
		}) {
			t.Fatalf("the ungated copy was not reported: %v", problems)
		}
	})
}

func TestObserveCheckModeExceptionsAreClosed(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, asset, original, planted, want string }{
		{"module can skip", observePluginRoot + "modules/hosted_area.py", "supports_check_mode=True", "supports_check_mode=False",
			"bootwright.core.hosted_area, which does not support check mode"},
		{"action can skip", observePluginRoot + "action/substrate_kubevirt_protocol.py", "class ActionModule(ActionBase):",
			"class ActionModule(ActionBase):\n    _supports_check_mode = False", "bootwright.core.substrate_kubevirt_protocol, which does not support check mode"},
		{"custody copy can skip", observeRoleRoot + "containercluster_media_agent/tasks/observe.yml", "  check_mode: false\n", "",
			"ansible.builtin.copy without its required check_mode: false"},
		{"custody writes outside its output", observeRoleRoot + "containercluster_media_agent/tasks/observe.yml",
			"{{ bootwright_cluster_media_output.kubeconfig }}", "/fixture/not-custody",
			"ansible.builtin.copy (\"Offer the kept administrator access for custody, unproved\") outside its constraint"},
		{"assert bypasses check mode", observeRoleRoot + "containercluster_media_agent/tasks/observe.yml", "  ansible.builtin.assert:",
			"  check_mode: false\n  ansible.builtin.assert:", "ansible.builtin.assert with an unapproved check_mode override"},
		{"ownership proof cannot retire the publication", observeRoleRoot + "managedos_install_anaconda/tasks/publication_proofs.yml",
			"    state: proved", "    state: absent", "outside its constraint: reads the exact publication proof without changing it"},
		{"shared guest call loses its read wrapper", observeRoleRoot + "managedos_install_anaconda/tasks/network_observe.yml", "guest_read.yml", "guest.yml",
			"bootwright.core.managedos_guest_command without its required check_mode: false"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assets := ansible.Assets()
			text := string(assets[test.asset])
			if !strings.Contains(text, test.original) {
				t.Fatalf("the plant no longer changes %s", test.asset)
			}
			assets[test.asset] = []byte(strings.Replace(text, test.original, test.planted, 1))
			problems := walkObservePlaybooks(assets)
			if !slices.ContainsFunc(problems, func(problem string) bool { return strings.Contains(problem, test.want) }) {
				t.Fatalf("did not find %q in %v", test.want, problems)
			}
		})
	}
}

func TestPhysicalEraseObservationRefusesEffectPhases(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"prepare", "build", "start", "await", "ack", "stop-proof", "finish"} {
		planted := "\n- name: Mutate erase custody\n  bootwright.core.physical_erase:\n    phase: " + phase + "\n"
		problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"physical_erase/tasks/observe.yml", planted))
		if !slices.ContainsFunc(problems, func(problem string) bool {
			return strings.Contains(problem, `physical_erase ("Mutate erase custody") outside its constraint`)
		}) {
			t.Fatalf("effect phase %s was admitted: %v", phase, problems)
		}
	}
	planted := "\n- name: Prepare a receipt\n  bootwright.core.physical_erase_protocol:\n    phase: prepared\n"
	problems := walkObservePlaybooks(observeAssetsWith(observeRoleRoot+"physical_erase/tasks/observe.yml", planted))
	if !slices.ContainsFunc(problems, func(problem string) bool {
		return strings.Contains(problem, `physical_erase_protocol ("Prepare a receipt") outside its constraint`)
	}) {
		t.Fatalf("write handshake was admitted: %v", problems)
	}
}

func (w *observeWalk) fixedReadRoles(key, role, name, entry string) {
	mapping := ""
	nested := false
	switch {
	case role == "substrate_machine" && name == "{{ substrate_machine_arms[bootwright_machine_arm] }}" && entry == "{{ substrate_machine_entry }}" && w.portEntry != "":
		mapping, entry = "substrate_machine_arms", w.portEntry
	case role == "substrate_machine" && name == "{{ substrate_machine_seed_arms[bootwright_machine_arm] }}" && entry == "{{ substrate_machine_entry }}" && w.portEntry == "seed_read":
		mapping, entry = "substrate_machine_seed_arms", w.portEntry
	default:
		w.reportf("%s: unresolved dynamic role %q entry %q", key, name, entry)
		return
	}
	var defaults map[string]any
	if err := yaml.Unmarshal(w.assets[observeRoleRoot+role+"/defaults/main.yml"], &defaults); err != nil {
		w.reportf("%s: invalid dispatch defaults: %v", key, err)
		return
	}
	bindings, ok := defaults[mapping].(map[string]any)
	if !ok || len(bindings) == 0 {
		w.reportf("%s: no fixed dispatch map %s", key, mapping)
		return
	}
	for arm, value := range bindings {
		if nested {
			fields, ok := value.(map[string]any)
			if !ok {
				w.reportf("%s: invalid binding %s", key, arm)
				continue
			}
			value = fields["role"]
		}
		qualified, ok := value.(string)
		if !ok || strings.Contains(qualified, "{{") {
			w.reportf("%s: nonliteral binding %s", key, arm)
			continue
		}
		w.role(key, qualified, entry)
	}
}

func TestObserveDispatchRefusesMutationAndUnresolvedBindings(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ path, before, after string }{
		{"containercluster_install_agent/tasks/node_state.yml", "containercluster_install_agent_port_operation: state_read", "containercluster_install_agent_port_operation: media_insert"},
		{"substrate_machine/defaults/main.yml", "bootwright.core.substrate_libvirt_machine", "{{ untrusted_role }}"},
		{"substrate_machine/tasks/redfish_state_read.yml", "bootwright.core.redfish_system_read:", "bootwright.core.redfish_power:"},
	} {
		assets := maps.Clone(ansible.Assets())
		path := observeRoleRoot + test.path
		original := string(assets[path])
		changed := strings.ReplaceAll(original, test.before, test.after)
		if changed == original {
			t.Fatalf("mutation did not alter %s", path)
		}
		assets[path] = []byte(changed)
		if problems := walkObservePlaybooks(assets); len(problems) == 0 {
			t.Fatalf("unsafe dispatch admitted: %s", test.path)
		}
	}
}
