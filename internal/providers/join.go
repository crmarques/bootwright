package providers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

func (d workerJoin) TrustSource() string {
	return "independent worker console and CSR key verification"
}
func (d workerJoin) ExclusiveResource() string { return "node-image/" + d.name }
func (d workerJoin) binding(ctx context.Context, s plan.Step, r engine.Record) (cluster, joinProof, error) {
	var proof joinProof
	c, err := d.access(ctx, d.name)
	if err != nil {
		return c, proof, err
	}
	state, err := d.active.Records()
	if err != nil {
		return c, proof, err
	}
	machine := state.Records[s.Target]
	if machine.Outcome == "" && r.Creator == "" {
		return c, proof, engine.AwaitingInput
	}
	if machine.Outcome != "done" || machine.Request != d.steps[s.Target].Request || machine.Identity == "" || machine.Creator == "" {
		return c, proof, diskUnproved
	}
	live, err := d.host.Observe(ctx, d.steps[s.Target], machine)
	if err != nil || !live.Verified || live.Identity != machine.Identity || d.host.machineUUID() == "" {
		return c, proof, installUnverified
	}
	proof = joinProof{ClusterID: c.id, MachineIdentity: machine.Identity, Hostname: d.node.host}
	if r.Creator != "" {
		proof.Attempt = digest([]string{d.active.ID, s.ID, r.Creator})
	}
	return c, proof, nil
}

func (d workerJoin) nodeState(ctx context.Context, c cluster) (object, error) {
	node, err := c.get(ctx, api.ResourceCheck{APIVersion: "v1", Kind: "Node", Name: d.node.host})
	if err != nil || node == nil {
		return node, err
	}
	if !strings.EqualFold(textField(node, "status.nodeInfo.systemUUID"), d.host.machineUUID()) {
		return nil, installUnverified
	}
	addresses, _ := pathValue(node, "status.addresses").([]any)
	for _, a := range addresses {
		entry, _ := a.(object)
		if entry["type"] == "InternalIP" && entry["address"] == d.node.net.Install {
			return node, nil
		}
	}
	return nil, installUnverified
}

func (d workerJoin) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var o engine.Observation
	c, p, err := d.binding(ctx, s, r)
	if err != nil {
		return o, err
	}
	node, err := d.nodeState(ctx, c)
	if err != nil {
		return o, err
	}
	if r.Creator == "" {
		if node != nil {
			return engine.Observation{State: "foreign"}, nil
		}
		disk, err := d.host.root(d.active.ID, d.node.spec.MachineRef, p.MachineIdentity, d.node.machine.Hardware)
		if err != nil {
			return o, err
		}
		if err = d.host.agentDisks(d.node.spec.MachineRef, d.node.machine.Hardware); err != nil {
			return o, err
		}
		return engine.Observation{State: "absent", Stopped: true, Pin: digest([]any{s.Request, c.id, p.MachineIdentity, disk})}, nil
	}
	saved, err := d.active.Outputs(s.ID+"/image", p.Attempt)
	if err != nil || len(saved["sha256"]) != 64 || string(saved["pin"]) != r.ApprovedPin || string(saved["machine"]) != p.MachineIdentity || string(saved["cluster"]) != c.id {
		return o, installUnverified
	}
	final, err := d.active.Outputs(s.ID+"/joined", p.Attempt)
	if err != nil {
		return o, err
	}
	if len(final) == 0 && r.Identity == "" {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: r.ApprovedPin, Continuation: "enroll", Note: "openshift.request-not-approved"}, nil
	}
	if uid(node) == "" || uid(node) != string(final["uid"]) || !condition(node, "Ready", "True", "") {
		return o, installUnverified
	}
	return engine.Observation{State: "present", Verified: true, Identity: uid(node), Pin: r.ApprovedPin, Receipts: []engine.Receipt{{Kind: "Node", Name: p.Hostname, UID: uid(node), Basis: c.id}}}, nil
}

func (d workerJoin) image(ctx context.Context, c cluster, s plan.Step, r engine.Record, p joinProof) error {
	disk, err := d.host.root(d.active.ID, d.node.spec.MachineRef, p.MachineIdentity, d.node.machine.Hardware)
	if err != nil || digest([]any{s.Request, c.id, p.MachineIdentity, disk}) != r.ApprovedPin || disk.Serial == "" && !disk.validVolume() {
		return diskUnproved
	}
	if err = d.host.agentDisks(d.node.spec.MachineRef, d.node.machine.Hardware); err != nil {
		return err
	}
	d.config["rootDeviceHints"] = agentRootHints(disk.Serial, disk.WWN, disk.LinuxProof != "")
	config, err := yamlformat.Marshal(object{"hosts": []object{d.config}})
	if err != nil {
		return err
	}
	dir := filepath.Join("/dev/shm", "bootwright-join-"+p.Attempt)
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(dir)
		}
	}()
	if err = os.WriteFile(filepath.Join(dir, "nodes-config.yaml"), config, 0600); err != nil {
		return err
	}
	if _, err = c.Command(ctx, nil, "adm", "node-image", "create", "--dir="+dir, "--output-name=worker.iso"); err != nil {
		return err
	}
	path := filepath.Join(dir, "worker.iso")
	file, err := os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() || os.Chmod(path, 0600) != nil {
		return installUnverified
	}
	sha, err := imageDigest(path, false, nativefs.Ownership{Owners: nativefs.RootOrAccountOwner(uint32(os.Geteuid())), Sticky: nativefs.StickyRootOwned})
	if err != nil {
		return err
	}
	if err = d.active.SaveOutputs(s.ID+"/image", p.Attempt, map[string][]byte{"sha256": []byte(sha), "pin": []byte(r.ApprovedPin), "machine": []byte(p.MachineIdentity), "cluster": []byte(c.id)}); err != nil {
		return err
	}
	ready = true
	engine.ReportCheck(ctx, engine.JoinImage, true)
	return nil
}

func (d workerJoin) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	c, p, err := d.binding(ctx, s, r)
	if err != nil {
		return err
	}
	saved, err := d.active.Outputs(s.ID+"/image", p.Attempt)
	if err != nil {
		return err
	}
	if len(saved) == 0 {
		if node, err := d.nodeState(ctx, c); err != nil || node != nil || r.Attempt != 1 {
			return installUnverified
		}
		return d.image(ctx, c, s, r, p)
	}
	if string(saved["machine"]) != p.MachineIdentity || string(saved["cluster"]) != c.id || string(saved["pin"]) != r.ApprovedPin || len(saved["sha256"]) != 64 {
		return installUnverified
	}
	p.ImageSHA256 = string(saved["sha256"])
	for _, role := range []string{"client", "serving"} {
		p.Role = role
		if role == "client" {
			engine.ReportCheck(ctx, engine.ClientCSR, false)
		} else {
			engine.ReportCheck(ctx, engine.ServingCSR, false)
			if _, statErr := os.Lstat(filepath.Join("/dev/shm", "bootwright-join-"+p.Attempt)); !os.IsNotExist(statErr) {
				return installUnverified
			}
		}
		if err = d.approve(ctx, c, s.ID, p); err != nil {
			return err
		}
	}
	engine.ReportCheck(ctx, engine.WorkerPlacement, false)
	node, err := d.nodeState(ctx, c)
	if err != nil || !condition(node, "Ready", "True", "") {
		return installUnverified
	}
	if err = d.active.SaveOutputs(s.ID+"/placement", p.Attempt, map[string][]byte{"uid": []byte(uid(node))}); err != nil {
		return err
	}
	patch, err := workerPlacement(node, d.node.spec)
	if err != nil {
		return err
	}
	if len(patch) > 0 {
		body, err := json.Marshal(patch)
		if err != nil {
			return err
		}
		_, writeErr := c.Command(ctx, nil, "patch", "node", p.Hostname, "--type=json", "--patch", string(body))
		latest, err := d.nodeState(ctx, c)
		if err != nil || uid(latest) != uid(node) || !condition(latest, "Ready", "True", "") {
			return errors.Join(installUnverified, writeErr)
		}
		if pending, err := workerPlacement(latest, d.node.spec); err != nil || len(pending) > 0 {
			return errors.Join(installUnverified, writeErr)
		}
	}
	return d.active.SaveOutputs(s.ID+"/joined", p.Attempt, map[string][]byte{"uid": []byte(uid(node))})
}

func workerPlacement(node object, spec api.OpenShiftNode) ([]object, error) {
	rv := textField(node, "metadata.resourceVersion")
	if uid(node) == "" || rv == "" {
		return nil, installUnverified
	}
	patch := []object{{"op": "test", "path": "/metadata/uid", "value": uid(node)}, {"op": "test", "path": "/metadata/resourceVersion", "value": rv}}
	labels, _ := metadata(node)["labels"].(object)
	labels = maps.Clone(labels)
	if labels == nil {
		labels = object{}
	}
	desired := object{}
	for k, v := range nodeLabels(spec) {
		desired[k] = v
	}
	changed := false
	for k, v := range desired {
		if old, ok := labels[k]; ok {
			if old != v {
				return nil, membershipChanged
			}
			continue
		}
		labels[k] = v
		changed = true
	}
	if changed {
		patch = append(patch, object{"op": "add", "path": "/metadata/labels", "value": labels})
	}
	taints, _ := pathValue(node, "spec.taints").([]any)
	next := slices.Clone(taints)
	for _, t := range spec.Taints {
		value := ""
		if t.Value != nil {
			value = *t.Value
		}
		exists := false
		for _, item := range taints {
			prior, _ := item.(object)
			if prior["key"] != t.Key {
				continue
			}
			if prior["effect"] != t.Effect || textField(prior, "value") != value {
				return nil, membershipChanged
			}
			exists = true
		}
		if !exists {
			next = append(next, t)
		}
	}
	if len(next) > len(taints) {
		patch = append(patch, object{"op": "add", "path": "/spec/taints", "value": next})
	}
	if len(patch) == 2 {
		return nil, nil
	}
	return patch, nil
}
