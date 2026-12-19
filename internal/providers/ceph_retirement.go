package providers

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

// OwnedCephResources returns only inventory with native receipt evidence
// for this exact FSID. Bindings and replication retain their own lifecycle.
func OwnedCephResources(parent string, state *engine.State) ([]string, error) {
	var ids []string
	cluster := state.Records[parent]
	for id, r := range state.Records {
		if id == parent || !strings.HasPrefix(id, "Ceph") || strings.HasPrefix(id, "CephReplication/") || len(r.Receipts) == 0 {
			continue
		}
		rc := r.Receipts[0]
		if rc.Kind != "CephResource" || rc.Basis != cluster.Identity {
			continue
		}
		if cluster.Identity == "" || rc.UID == "" || rc.Name != id || r.Object != id || r.Creator == "" || r.Outcome != "done" || r.Identity == "" || r.Recipe != nil {
			return nil, retirementBlocked
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

func (d cephInstall) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if s.Action != "destroy" || r.Outcome != "retiring" {
		return retirementBlocked
	}
	_, err := d.retireCeph(ctx, s, r, true)
	return err
}

func purgeHost(host object, r engine.Record) (object, error) {
	name := textField(host, "name")
	var daemons []string
	for _, rc := range r.Receipts {
		if rc.Basis != r.Identity {
			return nil, retirementBlocked
		}
		if (rc.Kind == "CephDaemon" || rc.Kind == "CephAuxiliary") && rc.UID == name {
			daemons = append(daemons, rc.Name)
		}
	}
	disks, ok := host["devices"].([]object)
	if !ok || len(daemons) == 0 || name == "" {
		return nil, retirementBlocked
	}
	for _, disk := range disks {
		key := textField(host, "machine") + "/" + textField(disk, "serial")
		value := fmt.Sprint(disk["sizeBytes"]) + "/" + textField(disk, "wwn")
		if !slices.Contains(r.Receipts, engine.Receipt{Kind: "CephDisk", Name: key, UID: value, Basis: r.Identity}) {
			return nil, retirementBlocked
		}
	}
	return object{"fsid": r.Identity, "devices": disks, "daemons": daemons}, nil
}

func (d cephInstall) retireCeph(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	if d.resource != nil || s.ID != "CephCluster/"+d.cluster || r.Identity != cephFSID(d.active.ID, d.cluster) {
		return none, retirementBlocked
	}
	state, err := d.active.Records()
	if err != nil {
		return none, err
	}
	ids, err := OwnedCephResources(s.ID, state)
	// Add-on steps on the cluster retire with it (DESTROY-60) and own no Ceph resource.
	parts := slices.DeleteFunc(slices.Clone(s.RetireWith), func(id string) bool { return state.Records[id].Recipe != nil })
	if err != nil || !slices.Equal(ids, parts) {
		return none, retirementBlocked
	}
	approval, err := clearance(d.active.ID, s, r)
	if err != nil {
		return none, err
	}
	j, err := d.prepare(ctx, s)
	if err != nil || j.pin != r.ApprovedPin {
		return none, retirementBlocked
	}
	d.retiring = true
	listeners, _, err := d.listenerPlan(j, r, true)
	if err != nil {
		return none, retirementBlocked
	}
	c := j.layout.core
	checkpoint := s.ID + "/disabled"
	var prepared, disabled bool
	anchor := digest([]any{r.Creator, r.Identity, r.ApprovedPin, r.Receipts, s.RetireWith})
	if r.RetirementID != "" {
		prior, e := d.active.Outputs(checkpoint, r.RetirementID)
		if e != nil || len(prior) > 0 && string(prior["anchor"]) != anchor {
			return none, retirementBlocked
		}
		disabled = len(prior) > 0
		intent, e := d.active.Outputs(s.ID+"/disabling", r.RetirementID)
		if e != nil || len(intent) > 0 && string(intent["anchor"]) != anchor || disabled && len(intent) == 0 {
			return none, retirementBlocked
		}
		prepared = len(intent) > 0
	}
	invoke := func(ctx context.Context, host object, phase string) (string, error) {
		values, e := purgeHost(host, r)
		if e != nil {
			return "", e
		}
		ssh, e := d.machine(textField(host, "machine"))
		if e != nil {
			return "", e
		}
		if current, e := clearance(d.active.ID, s, r); e != nil || current != approval {
			return "", retirementBlocked
		}
		values["phase"] = phase
		return d.retire(ctx, ssh, values)
	}
	var pending []object
	var bootstrap object
	hosts := c["hosts"].([]object)
	statuses := make([]string, len(hosts))
	err = parallel.Each(ctx, len(hosts), func(ctx context.Context, i int) error {
		status, err := invoke(ctx, hosts[i], "observe")
		statuses[i] = status
		return err
	})
	if err != nil {
		return none, err
	}
	for i, host := range hosts {
		status := statuses[i]
		if status == "absent" && disabled {
			continue
		}
		if status != "present" {
			return none, retirementBlocked
		}
		if host["name"] == c["bootstrap"] {
			bootstrap = host
		} else {
			pending = append(pending, host)
		}
	}
	if bootstrap != nil {
		pending = append(pending, bootstrap)
	}
	if disabled && len(pending) == 0 && len(hosts) > 0 {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	if bootstrap == nil {
		return none, retirementBlocked
	}
	if !disabled {
		status, e := invoke(ctx, bootstrap, "module")
		if e != nil || status != "enabled" && !(prepared && status == "disabled") {
			return none, retirementBlocked
		}
		if status == "enabled" {
			live, e := d.observeCeph(ctx, s, r)
			if e != nil || !live.Verified || live.Identity != r.Identity || !slices.Equal(live.Receipts, r.Receipts) {
				return none, retirementBlocked
			}
			if write {
				if err = d.active.SaveOutputs(s.ID+"/disabling", r.RetirementID, map[string][]byte{"anchor": []byte(anchor)}); err != nil {
					return none, err
				}
				if status, e = invoke(ctx, bootstrap, "disable"); e != nil || status != "disabled" {
					return none, retirementBlocked
				}
			}
		}
	}
	if write {
		if !disabled {
			if err = d.active.SaveOutputs(checkpoint, r.RetirementID, map[string][]byte{"anchor": []byte(anchor)}); err != nil {
				return none, err
			}
		}
		tasks := make([]parallel.Task, len(pending))
		// The bootstrap host remains available until every other host is clean.
		for i := 0; i < len(tasks)-1; i++ {
			tasks[len(tasks)-1].Needs = append(tasks[len(tasks)-1].Needs, i)
		}
		err = parallel.Run(ctx, tasks, parallel.StopOnError, func(ctx context.Context, i int) error {
			if name := textField(pending[i], "name"); listeners[name] != nil {
				if e := d.runListeners(ctx, j, name, listeners, "widen"); e != nil {
					return e
				}
			}
			if status, e := invoke(ctx, pending[i], "purge"); e != nil || status != "absent" {
				return retirementBlocked
			}
			return nil
		})
		if err != nil {
			return none, err
		}
	}
	return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest([]any{approval, pending})}, nil
}
