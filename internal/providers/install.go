package providers

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type preparingRunner interface {
	runner.LocalRunner
	Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error)
}

type clusterInstall struct {
	*runtime
	run        preparingRunner
	drivers    map[string]engine.Driver
	name       string
	spec       *api.OpenShiftClusterSpec
	bootProof  *bootIntent
	explain    func(context.Context, string, ...string) ([]byte, error)
	mirror     mirrorHooks
	unfinished func(context.Context, plan.Step, engine.Record, bool) (installWithdrawal, error)
}

func (d clusterInstall) TrustSource() string {
	var targets, exempt []string
	for _, n := range d.spec.Nodes {
		targets = append(targets, n.MachineRef)
		if host, ok := d.drivers["Machine/"+n.MachineRef].(mediaExempt); ok && host.mediaException() {
			exempt = append(exempt, n.MachineRef)
		}
	}
	source := "Install OpenShift " + d.version() + " on the verified root disks of " + strings.Join(targets, ", ")
	if len(exempt) > 0 {
		source += ". Media exception on " + strings.Join(exempt, ", ") + ": " + mediaExceptionWarning
	}
	return source
}

// Both media creation and token rotation operate inside the same
// reserved subtree. The work receipt binds it to the context incarnation.
func clusterPublication(dir, base, name string) object {
	suffix := "/private/clusters/" + name
	return object{"path": dir + suffix, "url": base + suffix}
}

func (c cluster) owner(ctx context.Context, mark string) (object, error) {
	owner, err := c.get(ctx, api.ResourceCheck{Kind: "ConfigMap", APIVersion: "v1", Namespace: "kube-system", Name: "bootwright-owner"})
	if err != nil {
		return nil, err
	}
	if textField(owner, "data.owner") != mark {
		return nil, diagnostics.ErrForeign
	}
	return owner, nil
}

func (d clusterInstall) verify(ctx context.Context, c cluster, r engine.Record) (engine.Observation, error) {
	return d.verifyInstalled(ctx, c, r, false)
}

func (d clusterInstall) verifyInstalled(ctx context.Context, c cluster, r engine.Record, replayed bool) (engine.Observation, error) {
	return d.verifyRoster(ctx, c, r, replayed, false)
}

func (d clusterInstall) verifyRoster(ctx context.Context, c cluster, r engine.Record, replayed, replacing bool) (engine.Observation, error) {
	var result engine.Observation
	version, err := c.get(ctx, api.ResourceCheck{Kind: "ClusterVersion", APIVersion: "config.openshift.io/v1", Name: "version"})
	if err != nil {
		return result, err
	}
	id := textField(version, "spec.clusterID")
	if id == "" {
		return result, installUnverified
	}
	if r.Identity != "" && r.Identity != id {
		return engine.Observation{State: "foreign"}, nil
	}
	mark := digest([]string{d.active.ID, d.name})
	owner, err := c.owner(ctx, mark)
	if err != nil {
		return result, err
	}
	if !condition(version, "Available", "True", "") || textField(version, "status.history[0].state") != "Completed" {
		return result, installUnverified
	}
	docs, err := d.documents(d.name)
	if err != nil {
		return result, err
	}
	actual, advanced, err := d.releaseObservation(version, r, replayed)
	if err != nil {
		return result, err
	}
	image := textField(version, "status.history[0].image")
	repository, hash, ok := strings.Cut(image, "@sha256:")
	if !ok || repository == "" || len(hash) != 64 || uid(owner) == "" {
		return result, installUnverified
	}
	if _, err = hex.DecodeString(hash); err != nil {
		return result, installUnverified
	}
	receipts := []engine.Receipt{{Kind: "ConfigMap", Name: "kube-system/bootwright-owner", UID: uid(owner), Basis: id}, {Kind: "ClusterVersion", Name: "version", UID: uid(version), Basis: id}, {Kind: "OpenShiftRelease", Name: actual, UID: image, Basis: id}}
	var members []installNode
	for _, n := range docs.nodes {
		if d.steps[joinID("OpenShiftCluster/"+d.name, n.spec)].Action == "join" {
			continue
		}
		node, err := c.get(ctx, api.ResourceCheck{Kind: "Node", APIVersion: "v1", Name: n.host})
		if err != nil || uid(node) == "" || !condition(node, "Ready", "True", "") {
			return result, installUnverified
		}
		receipts = append(receipts, engine.Receipt{Kind: "Node", Name: n.host, UID: uid(node), Basis: id})
		members = append(members, n)
	}
	if replacing || len(r.Receipts) == 0 || advanced {
		v, apis, err := liveCapabilities(ctx, c)
		if err != nil {
			return result, err
		}
		for _, apiVersion := range apis {
			receipts = append(receipts, engine.Receipt{Kind: "KubernetesAPI", Name: apiVersion, UID: v, Basis: id})
		}
	} else {
		for _, prior := range r.Receipts {
			if prior.Kind == "KubernetesAPI" && prior.Basis == id {
				receipts = append(receipts, prior)
			}
		}
	}
	stable := func(list []engine.Receipt) []engine.Receipt {
		if !advanced {
			return list
		}
		return slices.DeleteFunc(slices.Clone(list), func(entry engine.Receipt) bool {
			return entry.Kind == "OpenShiftRelease" || entry.Kind == "KubernetesAPI"
		})
	}
	if !replacing && len(r.Receipts) > 0 && !slices.Equal(stable(receipts), stable(r.Receipts)) {
		return engine.Observation{State: "foreign"}, nil
	}
	result = engine.Observation{State: "present", Verified: true, Identity: id, Receipts: receipts, Access: d.openshiftAccess(members), Pin: r.ApprovedPin, Advanced: advanced}
	if target := d.releaseTarget(d.name); target.Version != "" && target.Version != actual {
		result.Note = fmt.Sprintf("versions.running-differs-from-git: completed %s, Git requests %s", actual, target.Version)
	}
	return result, nil
}

// ObservesRemoteWork: the agent installer runs on the nodes and its progress
// is what Observe reads, and the controller's own calls are synchronous.
func (clusterInstall) ObservesRemoteWork() {}

func (d clusterInstall) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if s.Action == "destroy" {
		return d.stopCluster(ctx, s, r, false)
	}
	var none engine.Observation
	c, err := d.clusterClient(ctx, d.name)
	if err == nil {
		if r.Creator == "" || r.ApprovedPin == "" {
			return engine.Observation{State: "foreign"}, nil
		}
		proof, err := readBootIntent(d.active, s.ID, installAttempt(r))
		if err != nil || !proof.recorded() {
			return none, installUnverified
		}
		checkpoint, err := readCleanProof(d.active, s.ID, installAttempt(r))
		if err == nil && !checkpoint.stored {
			return d.resume(ctx, s, r, false)
		}
		if err != nil || checkpoint.pin != r.ApprovedPin {
			return none, installUnverified
		}
		if r.Identity == "" && len(d.op.Rebuilds[d.name].Steps) > 0 {
			return d.replay(ctx, c, s.ID, r, false)
		}
		return d.verify(ctx, c, r)
	}
	if errors.Is(err, engine.AwaitingInput) && r.Outcome == "unknown" && r.Creator != "" && r.Identity == "" {
		return d.unbooted(ctx, s, r)
	}
	if !errors.Is(err, engine.AwaitingInput) || r.Outcome != "" {
		return none, err
	}
	j, err := d.prepare(ctx, false)
	if err != nil {
		none.Note = inspectionNote(err)
		return none, err
	}
	media, err := j.send(ctx, d.run, "media", "observe", nil)
	if err != nil {
		return none, err
	}
	if !emptyMedia(media) {
		return none, installUnverified
	}
	return engine.Observation{State: "absent", Stopped: true, Pin: j.identity}, nil
}

// OPENSHIFT-67: an attempt cut before it saved the cluster access booted no
// node, because the boot intent follows that access. With nothing published
// it starts again; with media published it names the removal. The pin is the
// recorded approval: Act computes the inputs again and compares.
func (d clusterInstall) unbooted(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	proof, err := readBootIntent(d.active, s.ID, installAttempt(r))
	if err != nil {
		return none, err
	}
	if proof.recorded() || r.Request != s.Request {
		return none, installUnverified
	}
	build := d.withdrawal
	if d.unfinished != nil {
		build = d.unfinished
	}
	w, err := build(ctx, s, r, false)
	if err != nil {
		none.Note = inspectionNote(err)
		return none, err
	}
	media, err := w.job.send(ctx, w.run, "media", "observe", nil)
	if err != nil {
		return none, err
	}
	err = builtFrom(media, r.ApprovedPin, s.Object)
	if err == nil {
		err = handedNoNode(media, s.Object)
	}
	if err != nil {
		none.Note = err.Error()
		return none, err
	}
	if emptyMedia(media) {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: r.ApprovedPin, Continuation: "restart", Note: "Start the interrupted installation again under its recorded approval: no node received its image"}, nil
	}
	note := fmt.Sprintf("the installation of attempt %d by operation %s published part of its media and saved no cluster access, so no node was booted. Remove what it published, then apply again", r.Attempt, r.Operation)
	return engine.Observation{Note: note}, engine.Remedy{Err: diagnostics.Unknown(errors.New(note)), Next: "bootwright destroy --context <context> --kind OpenShiftCluster --name " + d.name}
}

func emptyMedia(media object) bool {
	return media["work"] == false && media["image"] == false && media["inputs"] == "" && media["installer"] == ""
}

func (d clusterInstall) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if attempt(r) == "" || r.Identity != "" {
		return installUnverified
	}
	if err := d.copyReleases(ctx); err != nil {
		return err
	}
	build := d.op.Rebuilds[d.name]
	if r.Attempt != 1 && r.Continuation == "restart" {
		proof, err := readBootIntent(d.active, s.ID, installAttempt(r))
		if err != nil || proof.recorded() {
			return installUnverified
		}
		if _, err := d.clusterClient(ctx, d.name); !errors.Is(err, engine.AwaitingInput) {
			return installUnverified
		}
	} else if r.Attempt != 1 {
		clean, err := readCleanProof(d.active, s.ID, installAttempt(r))
		if err != nil {
			return err
		}
		if !clean.stored {
			_, err = d.resume(ctx, s, r, true)
			return err
		}
		if len(build.Steps) == 0 {
			return installUnverified
		}
		c, err := d.clusterClient(ctx, d.name)
		if err != nil {
			return err
		}
		_, err = d.replay(ctx, c, s.ID, r, true)
		return err
	}
	if err := d.checkBuild(); err != nil {
		return err
	}
	j, err := d.prepare(ctx, true)
	if err != nil {
		return err
	}
	if j.identity != r.ApprovedPin {
		return installUnverified
	}
	before, err := j.send(ctx, d.run, "media", "observe", nil)
	if err != nil || !emptyMedia(before) {
		return installUnverified
	}
	media, err := j.send(ctx, d.run, "media", "apply", nil)
	if err != nil {
		return err
	}
	if !j.matchesMedia(media, d.version()) {
		return installUnverified
	}
	work := textField(j.media, "workRoot")
	parts, err := installSnapshot(work)
	if err != nil {
		return err
	}
	endpoint, ok := delivery.TargetFact(d.b, d.index[s.Object], "apiUrl")
	if !ok || runner.ValidateAccess(parts["kubeconfig"], endpoint) != nil {
		return runner.InvalidAccess
	}
	if err = d.active.SaveProduced(s.Object, d.op.SecretVersions, parts); err != nil {
		return err
	}
	sha, err := j.imageDigest()
	if err != nil {
		return err
	}
	return d.boot(ctx, j, s, r, sha)
}

func (d clusterInstall) boot(ctx context.Context, j installJob, s plan.Step, r engine.Record, sha string) error {
	anchor := installAttempt(r)
	work := textField(j.media, "workRoot")
	j.installValues["mediaAttempt"] = digest([]string{d.active.ID, s.ID, anchor})
	var identity string
	installation, err := d.installNodes(ctx, j, func(data []byte) error {
		var p struct{ Identity string }
		if identity != "" || json.Unmarshal(data, &p) != nil || len(p.Identity) != 64 {
			return installUnverified
		}
		if _, err := hex.DecodeString(p.Identity); err != nil {
			return installUnverified
		}
		identity = p.Identity
		proof := bootIntent{identity: identity, imageSHA256: sha, imageIdentity: textField(j.install, "imageIdentity"), machines: map[string]string{}, roots: map[string][]byte{}}
		state, err := d.active.Records()
		if err != nil {
			return err
		}
		for _, node := range d.spec.Nodes {
			key := "Machine/" + node.MachineRef
			record := state.Records[key]
			if record.Outcome != "done" || record.Identity == "" {
				return installUnverified
			}
			proof.machines[key] = record.Identity
		}
		for id, root := range j.roots {
			data, err := json.Marshal(root)
			if err != nil {
				return err
			}
			proof.roots[id] = data
		}
		return saveBootIntent(d.active, s.ID, anchor, proof)
	})
	if err != nil {
		return err
	}
	if identity == "" || installation["identity"] != identity || installation["cluster"] != identity || installation["release"] != d.version() || installation["postcondition"] != true || installation["completed"] != true {
		return installUnverified
	}
	final, err := installSnapshot(work)
	if err != nil {
		return err
	}
	if err = d.active.SaveOutputs(s.ID+"/completed", anchor, final); err != nil {
		return err
	}
	c, err := d.clusterClient(ctx, d.name)
	if err != nil {
		return err
	}
	proof, err := d.verify(ctx, c, r)
	if err != nil || !proof.Verified {
		return installUnverified
	}
	clean := installProof{pin: r.ApprovedPin, cluster: proof.Identity, owner: proof.Receipts[0].UID, versionUID: proof.Receipts[1].UID, members: stableIdentities(proof.Receipts)}
	if err = saveVerifiedProof(d.active, s.ID, anchor, clean); err != nil {
		return err
	}
	return d.cleanup(ctx, j, s, r, clean)
}

// A failed install keeps no use for its image, which holds the pull secret.
func (d clusterInstall) installNodes(ctx context.Context, j installJob, record func([]byte) error) (object, error) {
	installation, err := j.send(ctx, d.run, "install", "apply", record)
	if err != nil && installerFailed(err) {
		j.installValues["observes"] = "removal"
		w := installWithdrawal{job: j, run: d.run}
		if e := w.eject(ctx); e != nil {
			return nil, errors.Join(err, e)
		}
		return nil, errors.Join(err, w.deleteImage(ctx))
	}
	return installation, err
}

func (d clusterInstall) cleanup(ctx context.Context, j installJob, s plan.Step, r engine.Record, clean installProof) error {
	c, err := d.clusterClient(ctx, d.name)
	if err != nil {
		return err
	}
	live, err := d.verify(ctx, c, r)
	if err != nil || !matchesCheckpoint(live, clean, r.ApprovedPin) {
		return installUnverified
	}
	gone, err := j.send(ctx, d.run, "media", "destroy", nil)
	if err != nil || gone["absent"] != true || gone["postcondition"] != true {
		return installUnverified
	}
	return d.finishInstall(ctx, c, s, r, clean)
}

func (d clusterInstall) finishInstall(ctx context.Context, c cluster, s plan.Step, r engine.Record, clean installProof) error {
	if err := saveCleanProof(d.active, s.ID, installAttempt(r), clean); err != nil {
		return err
	}
	if len(d.op.Rebuilds[d.name].Steps) > 0 {
		_, err := d.replay(ctx, c, s.ID, r, true)
		return err
	}
	return nil
}

// vSphere exposes the full NAA identifier through the SCSI device when
// disk.EnableUUID is set. Never guess a Linux device name from disk order.
func sphereRootWWN(disks []sphereDisk) (string, error) {
	if len(disks) == 0 || disks[0].Name != "root" {
		return "", installUnverified
	}
	seen := map[string]bool{}
	var root string
	for i, disk := range disks {
		id := strings.ToLower(strings.ReplaceAll(disk.UUID, "-", ""))
		if _, err := hex.DecodeString(id); err != nil || len(id) != 32 || id[0] != '6' || seen[id] || i != 0 && disk.Name == "root" {
			return "", installUnverified
		}
		seen[id] = true
		if i == 0 {
			root = "0x" + id
		}
	}
	return root, nil
}
