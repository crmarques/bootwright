package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

// Fetched media may have several private URLs. Every URL must resolve
// to the same regular file. No URL or token belongs in the journal.
func imageDigest(path string, fetch bool, guard nativefs.Ownership) (string, error) {
	info, err := guard.Walk(path)
	if err != nil {
		return "", installUnverified
	}
	if fetch {
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) == 0 {
			return "", installUnverified
		}
		var first os.FileInfo
		root := path
		for _, entry := range entries {
			if !entry.IsDir() {
				return "", installUnverified
			}
			candidate := filepath.Join(root, entry.Name(), "agent.iso")
			info, err = guard.Walk(candidate)
			if err != nil || first != nil && !os.SameFile(first, info) {
				return "", installUnverified
			}
			first, path = info, candidate
		}
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Mode().Perm()&0027 != 0 {
		return "", installUnverified
	}
	file, err := os.Open(path)
	if err != nil {
		return "", installUnverified
	}
	defer file.Close()
	live, err := file.Stat()
	if err != nil || !os.SameFile(info, live) {
		return "", installUnverified
	}
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(file, info.Size()+1))
	after, e := file.Stat()
	if err != nil || e != nil || n != info.Size() || after.Size() != n || !info.ModTime().Equal(after.ModTime()) {
		return "", installUnverified
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (j installJob) imageDigest() (string, error) {
	return imageDigest(textField(j.install, "image.path"), j.install["deliveryKind"] == "fetch", nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused})
}

func (j installJob) matchesMedia(m object, version string) bool {
	return m["postcondition"] == true && m["inputs"] == j.identity && m["installer"] == version && m["work"] == true && m["image"] == true
}

// A matching API permits waiting only. With no API the only permitted
// continuation is from this build's own media. Repeat these checks in the
// role immediately before the first effect, including on the initial run.
func resumeMode(obs object, identity, version string, nodes []object) (string, error) {
	if identity == "" || obs["identity"] != identity || len(nodes) == 0 {
		return "", installUnverified
	}
	known := map[string]bool{}
	for _, node := range nodes {
		name := textField(node, "machine")
		if name == "" || known[name] {
			return "", installUnverified
		}
		known[name] = true
	}
	sets := map[string]map[string]bool{}
	for _, key := range []string{"media", "ownMedia", "powered"} {
		list, ok := obs[key].([]any)
		if !ok {
			return "", installUnverified
		}
		set := map[string]bool{}
		for _, v := range list {
			name, ok := v.(string)
			if !ok || !known[name] || set[name] {
				return "", installUnverified
			}
			set[name] = true
		}
		sets[key] = set
	}
	for name := range known {
		if sets["media"][name] != sets["ownMedia"][name] {
			return "", installUnverified
		}
	}
	booted, ok := obs["booted"].(bool)
	inserted, valid := obs["inserted"].(bool)
	if !ok || !valid {
		return "", installUnverified
	}
	if !inserted {
		if obs["cluster"] != "" || obs["release"] != "" || len(sets["media"])+len(sets["powered"]) != 0 {
			return "", installUnverified
		}
		return "unstarted", nil
	}
	if !booted {
		return "", installUnverified
	}
	if obs["cluster"] == identity && (obs["release"] == version || obs["release"] == "") {
		return "wait", nil
	}
	if obs["cluster"] != "" || obs["release"] != "" || len(sets["powered"]) == 0 {
		return "", installUnverified
	}
	for name := range sets["powered"] {
		if !sets["ownMedia"][name] {
			return "", installUnverified
		}
	}
	return "continue", nil
}

func (d clusterInstall) interrupted() engine.Observation {
	var names []string
	for _, node := range d.spec.Nodes {
		names = append(names, node.MachineRef)
	}
	return engine.Observation{Note: fmt.Sprintf("Unverified installation on %s. Repair access and apply again, or review destroy --kind OpenShiftCluster --name %s before a new apply.", strings.Join(names, ", "), d.name)}
}

func (d clusterInstall) resume(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	blocked := d.interrupted()
	anchor := installAttempt(r)
	if anchor == "" || r.Outcome != "unknown" || r.Request != s.Request || r.Identity != "" || r.ApprovedPin == "" || d.checkBuild() != nil {
		return blocked, installUnverified
	}
	proof, err := readBootIntent(d.active, s.ID, anchor)
	if err != nil || !proof.recorded() || len(proof.imageSHA256) != 64 {
		return blocked, installUnverified
	}
	state, err := d.active.Records()
	if err != nil {
		return blocked, err
	}
	for _, node := range d.spec.Nodes {
		key := "Machine/" + node.MachineRef
		if proof.machines[key] == "" || state.Records[key].Identity != proof.machines[key] {
			return blocked, installUnverified
		}
	}
	d.bootProof = &proof
	j, err := d.prepare(ctx, write)
	if err != nil || j.identity != r.ApprovedPin || proof.imageIdentity != textField(j.install, "imageIdentity") {
		return blocked, installUnverified
	}
	j.installValues["mediaAttempt"] = digest([]string{d.active.ID, s.ID, anchor})
	media, err := j.send(ctx, d.run, "media", "observe", nil)
	if err != nil {
		return blocked, err
	}
	verified, err := readVerifiedProof(d.active, s.ID, anchor)
	if err != nil {
		return blocked, err
	}
	if verified.stored {
		if write && r.Continuation != "cleanup" {
			return blocked, installUnverified
		}
		c, err := d.clusterClient(ctx, d.name)
		if err != nil {
			return blocked, err
		}
		live, err := d.verify(ctx, c, r)
		if err != nil || !matchesCheckpoint(live, verified, r.ApprovedPin) {
			return blocked, installUnverified
		}
		if emptyMedia(media) {
			if write {
				err = d.finishInstall(ctx, c, s, r, verified)
			}
			return resumeObservation(r, "cleanup"), err
		}
	}
	if !j.matchesMedia(media, d.version()) {
		return blocked, installUnverified
	}
	sha, err := j.imageDigest()
	if err != nil || sha != proof.imageSHA256 {
		return blocked, installUnverified
	}
	if verified.stored {
		if write {
			err = d.cleanup(ctx, j, s, r, verified)
		}
		return resumeObservation(r, "cleanup"), err
	}
	auth, err := d.produced(s.Object, "kubeconfig")
	if err != nil {
		return blocked, err
	}
	parts, err := installSnapshot(textField(j.media, "workRoot"))
	if err != nil || !sameAccess(auth, parts["kubeconfig"]) {
		return blocked, installUnverified
	}
	obs, err := j.send(ctx, d.run, "install", "observe", nil)
	if err != nil {
		return blocked, err
	}
	identity := proof.identity
	mode, err := resumeMode(obs, identity, d.version(), j.install["nodes"].([]object))
	if err != nil {
		return blocked, err
	}
	if write {
		if mode != r.Continuation {
			return blocked, installUnverified
		}
		if mode != "wait" {
			// Recheck every disk that might receive a new handoff.
			for _, n := range d.spec.Nodes {
				key := "Machine/" + n.MachineRef
				if host, ok := d.drivers[key].(rootHost); ok {
					m := d.index[key].Spec.(*api.MachineSpec)
					disk, err := host.root(d.active.ID, n.MachineRef, state.Records[key].Identity, m.Hardware)
					if err != nil || disk != j.roots[key] {
						return blocked, diskUnproved
					}
				}
			}
		}
		j.installValues["resumeIdentity"] = identity
		j.installValues["resumeMode"] = mode
		err = d.boot(ctx, j, s, r, sha)
	}
	return resumeObservation(r, mode), err
}

// The installer's waits rewrite auth/kubeconfig and keep its client
// certificate, key and API server.
func sameAccess(stored, current []byte) bool {
	want, err := runner.AccessIdentity(stored)
	if err != nil {
		return false
	}
	got, err := runner.AccessIdentity(current)
	return err == nil && got == want
}

func resumeObservation(r engine.Record, mode string) engine.Observation {
	o := engine.Observation{Continuation: mode, State: "partial", Stopped: true, RetrySafe: true, Pin: r.ApprovedPin, Note: "Resume original installation (" + mode + ")"}
	if mode == "unstarted" {
		o.State = "absent"
	}
	return o
}
