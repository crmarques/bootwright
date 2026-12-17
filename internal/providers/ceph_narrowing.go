package providers

import (
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
)

var nativeDirectives = []string{"Ciphers", "MACs", "KexAlgorithms", "HostKeyAlgorithms"}

func droppedOf(live object) object {
	state, _ := live["sshNarrowing"].(object)
	dropped, _ := state["dropped"].(object)
	return dropped
}

func droppedNames(dropped object) string {
	var parts []string
	for _, name := range nativeDirectives {
		values, _ := dropped[name].([]any)
		var names []string
		for _, value := range values {
			if text, ok := value.(string); ok {
				names = append(names, text)
			}
		}
		if len(names) > 0 {
			parts = append(parts, name+" "+strings.Join(names, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

func narrowingNote(cluster string, dropped object) string {
	names := droppedNames(dropped)
	if names == "" {
		return ""
	}
	return "cephadm's SSH sessions of CephCluster/" + cluster + " leave out what the image's AsyncSSH lacks: " + names
}

// CEPH-91: the narrowing holds from install, so only the left-out names
// and the listener sources remain to report.
func pendingChanges(o engine.Observation, r engine.Record, cluster string, live object, listeners bool) engine.Observation {
	if o.Note == "" {
		o.Note = narrowingNote(cluster, droppedOf(live))
	}
	if listeners {
		return listenerObservation(o, r, cluster)
	}
	return o
}
