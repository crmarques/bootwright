package providers

import (
	"encoding/base64"
	"strings"
)

// The installer's own chrony file keeps the public pool beside additional
// sources. A 99- MachineConfig sorts after it and replaces the file whole.
const chronyDefaults = "driftfile /var/lib/chrony/drift\nmakestep 1.0 3\nrtcsync\nlogdir /var/log/chrony\n"

var chronyFiles = map[string]string{"master": "bootwright-10-master-chrony.yaml", "worker": "bootwright-11-worker-chrony.yaml"}

func chronyManifest(role string, servers []string) object {
	var config strings.Builder
	for _, server := range servers {
		config.WriteString("server " + server + " iburst\n")
	}
	config.WriteString(chronyDefaults)
	file := object{"path": "/etc/chrony.conf", "mode": 420, "overwrite": true, "contents": object{"source": "data:text/plain;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte(config.String()))}}
	name := "99-" + role + "-bootwright-chrony"
	content := object{
		"apiVersion": "machineconfiguration.openshift.io/v1", "kind": "MachineConfig",
		"metadata": object{"name": name, "labels": object{"machineconfiguration.openshift.io/role": role}},
		"spec":     object{"config": object{"ignition": object{"version": "3.2.0"}, "storage": object{"files": []object{file}}}},
	}
	return object{"apiVersion": "machineconfiguration.openshift.io/v1", "kind": "MachineConfig", "file": chronyFiles[role], "name": name, "content": content}
}
