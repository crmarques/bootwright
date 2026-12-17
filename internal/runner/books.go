package runner

import (
	"fmt"
	"time"
)

// Inventory names how a playbook's hosts are laid out.
type Inventory uint8

const (
	// Plain holds only the one target the caller gives.
	Plain Inventory = iota
	// ClusterNodes adds one local alias per node of the cluster install
	// request. Input names and addresses never select a connection.
	ClusterNodes
)

// Book is a playbook with the run policy that belongs to it.
type Book struct {
	Path      string
	Timeout   time.Duration
	Inventory Inventory
}

const (
	short = 20 * time.Minute
	long  = 4 * time.Hour
)

// books lists every embedded playbook the lifecycle runner executes. Add-on
// plays and the Ceph retire and resource plays run through Package instead.
var books = []struct {
	path      string
	timeout   time.Duration
	inventory Inventory
}{
	{"containercluster/admin_prepare_credentials.yml", long, Plain},
	{"containercluster/admin_update_credentials.yml", long, Plain},
	{"containercluster/install_apply.yml", long, ClusterNodes},
	{"containercluster/install_destroy.yml", long, ClusterNodes},
	{"containercluster/install_observe.yml", long, ClusterNodes},
	{"containercluster/media_apply.yml", long, Plain},
	{"containercluster/media_destroy.yml", long, Plain},
	{"containercluster/media_observe.yml", long, Plain},
	{"containercluster/network_apply.yml", long, Plain},
	{"containercluster/network_destroy.yml", long, Plain},
	{"containercluster/network_observe.yml", long, Plain},
	{"controller/setup.yml", short, Plain},
	{"infrastructureservices/artifact_server_apply.yml", short, Plain},
	{"infrastructureservices/artifact_server_destroy.yml", short, Plain},
	{"infrastructureservices/artifact_server_observe.yml", short, Plain},
	{"infrastructureservices/dns_server_apply.yml", short, Plain},
	{"infrastructureservices/dns_server_destroy.yml", short, Plain},
	{"infrastructureservices/dns_server_observe.yml", short, Plain},
	{"infrastructureservices/mirror_files_apply.yml", short, Plain},
	{"infrastructureservices/mirror_files_destroy.yml", short, Plain},
	{"infrastructureservices/mirror_files_observe.yml", short, Plain},
	{"infrastructureservices/mirror_images_apply.yml", short, Plain},
	{"infrastructureservices/mirror_images_observe.yml", short, Plain},
	{"infrastructureservices/mirror_release_apply.yml", short, Plain},
	{"infrastructureservices/mirror_release_observe.yml", short, Plain},
	{"infrastructureservices/ntp_server_apply.yml", short, Plain},
	{"infrastructureservices/ntp_server_destroy.yml", short, Plain},
	{"infrastructureservices/ntp_server_observe.yml", short, Plain},
	{"infrastructureservices/proxy_apply.yml", short, Plain},
	{"infrastructureservices/proxy_destroy.yml", short, Plain},
	{"infrastructureservices/proxy_observe.yml", short, Plain},
	{"infrastructureservices/registry_apply.yml", short, Plain},
	{"infrastructureservices/registry_destroy.yml", short, Plain},
	{"infrastructureservices/registry_observe.yml", short, Plain},
	{"machine/enroll.yml", short, Plain},
	{"machine/hardware_apply.yml", short, Plain},
	{"machine/hardware_observe.yml", short, Plain},
	{"machine/bmc_info.yml", short, Plain},
	{"machine/power.yml", short, Plain},
	{"machine/power_hardware_check.yml", short, Plain},
	{"machine/power_read.yml", short, Plain},
	{"machine/privilege_observe.yml", short, Plain},
	{"managedos/discovery_apply.yml", long, Plain},
	{"managedos/discovery_destroy.yml", long, Plain},
	{"managedos/discovery_observe.yml", long, Plain},
	{"managedos/erase_destroy.yml", long, Plain},
	{"managedos/erase_observe.yml", long, Plain},
	{"managedos/firewall_apply.yml", long, Plain},
	{"managedos/firewall_destroy.yml", long, Plain},
	{"managedos/firewall_observe.yml", long, Plain},
	{"managedos/host_selinux_apply.yml", long, Plain},
	{"managedos/host_selinux_observe.yml", long, Plain},
	{"managedos/install_apply.yml", long, Plain},
	{"managedos/install_destroy.yml", long, Plain},
	{"managedos/install_observe.yml", long, Plain},
	{"managedos/provided_hostname_apply.yml", long, Plain},
	{"managedos/provided_hostname_destroy.yml", long, Plain},
	{"managedos/provided_hostname_observe.yml", long, Plain},
	{"managedos/provided_registration_apply.yml", long, Plain},
	{"managedos/provided_registration_destroy.yml", long, Plain},
	{"managedos/provided_registration_observe.yml", long, Plain},
	{"managedos/provided_time_apply.yml", long, Plain},
	{"managedos/provided_time_destroy.yml", long, Plain},
	{"managedos/provided_time_observe.yml", long, Plain},
	{"managedos/provided_update_apply.yml", long, Plain},
	{"managedos/provided_update_destroy.yml", long, Plain},
	{"managedos/provided_update_observe.yml", long, Plain},
	{"managedos/tree_apply.yml", long, Plain},
	{"managedos/tree_destroy.yml", long, Plain},
	{"managedos/tree_observe.yml", long, Plain},
	{"storage/admin_prepare_credentials.yml", long, Plain},
	{"storage/admin_update_credentials.yml", long, Plain},
	{"storage/core_apply.yml", long, Plain},
	{"storage/core_destroy.yml", long, Plain},
	{"storage/core_observe.yml", long, Plain},
	{"storage/core_observe_update.yml", long, Plain},
	{"storage/core_update.yml", long, Plain},
	{"storage/export_apply.yml", long, Plain},
	{"storage/export_observe.yml", long, Plain},
	{"storage/host_apply.yml", long, Plain},
	{"storage/host_destroy.yml", long, Plain},
	{"storage/host_observe.yml", long, Plain},
	{"storage/image_apply.yml", long, Plain},
	{"storage/image_observe.yml", long, Plain},
	{"storage/replication_apply.yml", long, Plain},
	{"storage/replication_destroy.yml", long, Plain},
	{"storage/replication_observe.yml", long, Plain},
	{"storage/signon_resume.yml", long, Plain},
	{"storage/signon_suspend.yml", long, Plain},
	{"storage/signon_suspend_prepare.yml", long, Plain},
	{"storage/smb_apply.yml", long, Plain},
	{"storage/smb_destroy.yml", long, Plain},
	{"storage/smb_observe.yml", long, Plain},
	{"substrate/baremetal_machine_apply.yml", short, Plain},
	{"substrate/baremetal_machine_observe.yml", short, Plain},
	{"substrate/kubevirt_host_apply.yml", short, Plain},
	{"substrate/kubevirt_host_destroy.yml", short, Plain},
	{"substrate/kubevirt_host_lend.yml", short, Plain},
	{"substrate/kubevirt_host_observe.yml", short, Plain},
	{"substrate/kubevirt_host_revoke.yml", short, Plain},
	{"substrate/kubevirt_machine_apply.yml", short, Plain},
	{"substrate/kubevirt_machine_destroy.yml", short, Plain},
	{"substrate/kubevirt_machine_observe.yml", short, Plain},
	{"substrate/kubevirt_machine_root_reset.yml", short, Plain},
	{"substrate/libvirt_host_apply.yml", short, Plain},
	{"substrate/libvirt_host_destroy.yml", short, Plain},
	{"substrate/libvirt_host_observe.yml", short, Plain},
	{"substrate/libvirt_machine_apply.yml", short, Plain},
	{"substrate/libvirt_machine_control.yml", short, Plain},
	{"substrate/libvirt_machine_destroy.yml", short, Plain},
	{"substrate/libvirt_machine_observe.yml", short, Plain},
	{"substrate/libvirt_machine_root_reset.yml", short, Plain},
	{"substrate/libvirt_network.yml", short, Plain},
	{"substrate/vsphere_host_observe.yml", short, Plain},
	{"substrate/vsphere_machine_apply.yml", short, Plain},
	{"substrate/vsphere_machine_destroy.yml", short, Plain},
	{"substrate/vsphere_machine_observe.yml", short, Plain},
	{"substrate/vsphere_machine_root_reset.yml", short, Plain},
}

var bookIndex = func() map[string]Book {
	index := make(map[string]Book, len(books))
	for _, b := range books {
		index[b.path] = Book{b.path, b.timeout, b.inventory}
	}
	return index
}()

// BookFor returns the compiled Book of an embedded playbook.
func BookFor(path string) (Book, error) {
	if b, ok := bookIndex[path]; ok {
		return b, nil
	}
	return Book{}, fmt.Errorf("unknown playbook %q", path)
}
