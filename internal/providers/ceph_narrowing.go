package providers

import (
	"context"
	"maps"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
)

var nativeDirectives = []string{"Ciphers", "MACs", "KexAlgorithms", "HostKeyAlgorithms"}

func narrowingOf(live object) (bool, object) {
	state, _ := live["sshNarrowing"].(object)
	dropped, _ := state["dropped"].(object)
	return state["pending"] == true, dropped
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

func narrowingNote(cluster string, dropped object, pending bool) string {
	names := droppedNames(dropped)
	if pending {
		note := "Narrow cephadm's SSH sessions of CephCluster/" + cluster + " to the image's crypto policy"
		if names != "" {
			note += ", leaving out what the image's AsyncSSH lacks: " + names
		}
		return note
	}
	if names == "" {
		return ""
	}
	return "cephadm's SSH sessions of CephCluster/" + cluster + " leave out what the image's AsyncSSH lacks: " + names
}

// CEPH-94: a done cluster plans an update; an interrupted update repeats,
// and every step skips what already holds.
func narrowingObservation(o engine.Observation, r engine.Record, cluster string, dropped object) engine.Observation {
	if r.Outcome != "done" {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: o.Pin, Note: narrowingNote(cluster, dropped, true)}
	}
	note := narrowingNote(cluster, dropped, true)
	if o.LiveDrift && o.Note != "" {
		note = o.Note + "; " + note
	}
	o.Verified, o.LiveDrift, o.Note = false, true, note
	return o
}

// One apply makes every pending change in Act's order: the narrowing, the
// renewals and sign-on, then the listener sources; the note names each.
func pendingChanges(o engine.Observation, r engine.Record, cluster string, live object, profiles, listeners bool) engine.Observation {
	narrowing, dropped := narrowingOf(live)
	if narrowing || profiles {
		o = narrowingObservation(o, r, cluster, dropped)
	} else if o.Note == "" {
		o.Note = narrowingNote(cluster, dropped, false)
	}
	if listeners {
		return listenerObservation(o, r, cluster)
	}
	return o
}

// Any other change of a recorded cluster keeps its own path, so a read
// that cannot answer here leaves that path to refuse.
func (d cephInstall) narrowingPending(ctx context.Context, j cephJob, r engine.Record) bool {
	live, err := d.runCore(ctx, j, "observe")
	if err != nil || !readyCeph(live) {
		return false
	}
	pending, _ := narrowingOf(live)
	listeners, _, err := d.listenerPlan(j, r, false)
	if err != nil {
		return false
	}
	_, profiles, err := d.runHosts(ctx, j, "observe", listeners)
	return err == nil && (pending || profiles)
}

func (d cephInstall) narrowSessions(ctx context.Context, j cephJob) error {
	parts := maps.Clone(j.keys)
	maps.Copy(parts, j.cluster)
	e, err := d.cephRun(ctx, j.layout.core, "update", parts, "")
	if err != nil {
		return err
	}
	if pending, _ := narrowingOf(e); !readyCeph(e) || pending || e["sshNarrowing"] == nil {
		return unverifiedCeph
	}
	return nil
}
