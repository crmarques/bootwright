package ceph

func cephadmBootstrapProgress(group, detail string) (string, bool) {
	if group != "cephadm" {
		return "", false
	}
	var note string
	switch detail {
	case "started":
		note = "Starting cephadm bootstrap"
	case "checking-runtime":
		note = "Checking the container runtime"
	case "creating-keys":
		note = "Creating initial Ceph keys"
	case "creating-monitor":
		note = "Creating the Ceph monitor"
	case "waiting-monitor":
		note = "Waiting for the Ceph monitor"
	case "waiting-manager":
		note = "Waiting for the Ceph manager"
	case "restarting-manager":
		note = "Waiting for the Ceph manager to restart"
	case "bootstrap-complete":
		note = "cephadm reported bootstrap complete"
	}
	return note, note != ""
}
