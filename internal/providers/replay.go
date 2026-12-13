package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

var (
	resumeReplay    = errors.New("observed matching replay")
	rejectedRelease = diagnostics.ErrReleaseNotAccepted
)

type replayJournal interface {
	Outputs(string, string) (map[string][]byte, error)
	SaveOutputs(string, string, map[string][]byte) error
}

type replay struct {
	journal                                replayJournal
	key, attempt, cluster, owner, ownerUID string
	client                                 cluster
	check                                  func() error
	selectClient                           func(string) (cluster, error)
	versionUID                             string
}

// Record requests separately from completions. An interrupted request
// with no corresponding native evidence is never issued a second time.
func (p replay) run(ctx context.Context, b engine.Rebuild, write bool) error {
	image := b.Image
	for _, hop := range b.Steps {
		if p.selectClient != nil {
			c, err := p.selectClient(hop.From)
			if err != nil {
				return err
			}
			p.client = c
		}
		if err := p.hop(ctx, hop, image, write); err != nil {
			return fmt.Errorf("%s to %s: %w", hop.From, hop.To, err)
		}
		image = hop.Image
	}
	return nil
}

func (p replay) hop(ctx context.Context, h engine.ReleaseHop, source string, write bool) error {
	key := p.key + "/replay/" + h.To
	proof := map[string][]byte{"cluster": []byte(p.cluster), "from": []byte(h.From), "source": []byte(source), "to": []byte(h.To), "image": []byte(h.Image), "channel": []byte(h.Channel)}
	pending, err := p.journal.Outputs(key+"/request", p.attempt)
	if err != nil {
		return err
	}
	done, err := p.journal.Outputs(key+"/completed", p.attempt)
	if err != nil {
		return err
	}
	if len(pending) > 0 && digest(pending) != digest(proof) {
		return rejectedRelease
	}
	if len(done) > 0 {
		if len(pending) == 0 || digest(done) != digest(proof) {
			return rejectedRelease
		}
		return nil
	}
	for {
		v, err := p.client.get(ctx, api.ResourceCheck{Kind: "ClusterVersion", APIVersion: "config.openshift.io/v1", Name: "version"})
		if err != nil {
			return err
		}
		if p.cluster == "" || textField(v, "spec.clusterID") != p.cluster || uid(v) == "" || uid(v) != p.versionUID || textField(v, "metadata.resourceVersion") == "" {
			return rejectedRelease
		}
		owner, err := p.client.owner(ctx, p.owner)
		if err != nil || uid(owner) != p.ownerUID || p.ownerUID == "" {
			return rejectedRelease
		}
		version := textField(v, "status.history[0].version")
		image := textField(v, "status.history[0].image")
		state := textField(v, "status.history[0].state")
		if len(pending) == 0 {
			if version != h.From || image != source || state != "Completed" || !recommended(v, h) {
				return rejectedRelease
			}
			if err = p.check(); err != nil {
				return err
			}
			if !write {
				return resumeReplay
			}
			patch, err := json.Marshal([]object{
				{"op": "test", "path": "/metadata/uid", "value": uid(v)},
				{"op": "test", "path": "/metadata/resourceVersion", "value": textField(v, "metadata.resourceVersion")},
				{"op": "test", "path": "/spec/clusterID", "value": p.cluster},
				{"op": "add", "path": "/spec/channel", "value": h.Channel},
				{"op": "add", "path": "/spec/desiredUpdate", "value": object{"version": h.To, "image": h.Image}},
			})
			if err != nil {
				return err
			}
			if err = p.journal.SaveOutputs(key+"/request", p.attempt, proof); err != nil {
				return err
			}
			pending = proof
			if _, err = p.client.Command(ctx, nil, "patch", "clusterversion.config.openshift.io", "version", "--type=json", "--patch="+string(patch)); err != nil {
				return err
			}
			continue
		}
		if textField(v, "spec.channel") != h.Channel || textField(v, "spec.desiredUpdate.version") != h.To || textField(v, "spec.desiredUpdate.image") != h.Image || pathValue(v, "spec.desiredUpdate.force") == true || condition(v, "Failing", "True", "") || condition(v, "Invalid", "True", "") {
			return rejectedRelease
		}
		if version == h.To && image == h.Image && state == "Completed" && condition(v, "Available", "True", "") && condition(v, "Progressing", "False", "") {
			if pathValue(v, "status.history[0].verified") != true {
				return rejectedRelease
			}
			if !write {
				return resumeReplay
			}
			return p.journal.SaveOutputs(key+"/completed", p.attempt, proof)
		}
		if !(version == h.From && image == source && state == "Completed" || version == h.To && image == h.Image && (state == "Partial" || state == "Completed")) {
			return rejectedRelease
		}
		if !write {
			return resumeReplay
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Second):
		}
	}
}

func recommended(v object, h engine.ReleaseHop) bool {
	for k, s := range map[string]string{"Available": "True", "Progressing": "False", "Failing": "False", "Upgradeable": "True", "RetrievedUpdates": "True"} {
		if !condition(v, k, s, "") {
			return false
		}
	}
	if condition(v, "Invalid", "True", "") || condition(v, "Degraded", "True", "") || pathValue(v, "spec.desiredUpdate.force") == true {
		return false
	}
	if requested := textField(v, "spec.desiredUpdate.version"); requested != "" && requested != h.From {
		return false
	}
	if image := textField(v, "spec.desiredUpdate.image"); image != "" && image != textField(v, "status.history[0].image") {
		return false
	}
	candidates, _ := pathValue(v, "status.availableUpdates").([]any)
	found := false
	for _, item := range candidates {
		update, _ := item.(object)
		if update["version"] == h.To {
			if found || update["image"] != h.Image {
				return false
			}
			found = true
		}
	}
	risks, _ := pathValue(v, "status.conditionalUpdates").([]any)
	for _, item := range risks {
		risk, _ := item.(object)
		if textField(risk, "release.version") == h.To && !condition(object{"status": risk}, "Recommended", "True", "") {
			return false
		}
	}
	return found
}

func installAttempt(r engine.Record) string {
	if r.Attempt > 0 {
		r.Attempt = 1
	}
	return attempt(r)
}

func (d clusterInstall) replay(ctx context.Context, c cluster, id string, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	anchor := installAttempt(r)
	clean, err := d.active.Outputs(id+"/clean", anchor)
	if err != nil || string(clean["pin"]) != r.ApprovedPin || len(clean["cluster"]) == 0 || len(clean["owner"]) == 0 {
		return none, installUnverified
	}
	p := replay{journal: d.active, key: id, attempt: anchor, cluster: string(clean["cluster"]), owner: digest([]string{d.active.ID, d.name}), ownerUID: string(clean["owner"]), client: c, check: d.checkBuild}
	p.versionUID = string(clean["versionUID"])
	p.selectClient = func(v string) (cluster, error) { return d.clientAt(ctx, d.name, v) }
	if err = p.run(ctx, d.op.Rebuilds[d.name], write); err != nil {
		if errors.Is(err, resumeReplay) {
			return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: r.ApprovedPin}, nil
		}
		return none, err
	}
	c, err = d.clientAt(ctx, d.name, d.releaseTarget(d.name).Version)
	if err != nil {
		return none, err
	}
	final, err := d.verifyInstalled(ctx, c, r, true)
	if err != nil || !final.Verified || final.Identity != p.cluster || stableIdentities(final.Receipts) != string(clean["members"]) {
		return none, installUnverified
	}
	return final, nil
}

func stableIdentities(receipts []engine.Receipt) string {
	var stable []engine.Receipt
	for _, entry := range receipts {
		if entry.Kind == "ConfigMap" || entry.Kind == "Node" || entry.Kind == "ClusterVersion" {
			stable = append(stable, entry)
		}
	}
	return digest(stable)
}
