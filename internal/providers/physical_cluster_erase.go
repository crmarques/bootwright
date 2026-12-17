package providers

import (
	"context"
	"encoding/base64"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

// MACHINES-46, MACHINES-48: the installed-system erase worker, booted from maintenanceImageRef.
type clusterErase struct {
	rt   *runtime
	name string
	m    *api.MachineSpec
}

type clusterEraseJob struct {
	request, values object
	hash            string
	targets         []object
	parts           map[string][]byte
}

// A retired cluster's boot intent still names the root it installed to.
func (e clusterErase) installedRoot(r engine.Record) (inspectedDisk, string, error) {
	state, err := e.rt.active.Records()
	if err != nil {
		return inspectedDisk{}, "", err
	}
	id := "Machine/" + e.name
	for _, o := range e.rt.b.Objects {
		c, ok := o.Spec.(*api.OpenShiftClusterSpec)
		if !ok {
			continue
		}
		member := false
		for _, n := range c.Nodes {
			member = member || n.MachineRef == e.name
		}
		if !member {
			continue
		}
		step := "OpenShiftCluster/" + o.Metadata.Name
		recs := append(append([]engine.Record{}, state.Retired[step]...), state.Records[step])
		for i := len(recs) - 1; i >= 0; i-- {
			if recs[i].Creator == "" {
				continue
			}
			proof, err := readBootIntent(e.rt.active, step, installAttempt(recs[i]))
			if err != nil || proof.machines[id] != r.Identity {
				continue
			}
			if root, ok := proof.root(id); ok {
				return root, step, nil
			}
		}
	}
	return inspectedDisk{}, "", diskUnproved
}

func (e clusterErase) prepare(ctx context.Context, d *physical, r engine.Record) (clusterEraseJob, error) {
	var j clusterEraseJob
	env := e.rt.environment()
	if e.m.Hardware == nil || e.m.Network == nil || env == nil || env.RemoteMachinesAccessKey == nil || r.Identity == "" || r.Creator == "" || d.proof.Identity() != r.Identity {
		return j, diskUnproved
	}
	root, cluster, err := e.installedRoot(r)
	if err != nil {
		return j, err
	}
	targets, err := eraseTargets(e.m.Hardware, root)
	if err != nil {
		return j, err
	}
	imageRef, server, err := e.rt.discoveryMedia(e.name, e.m)
	if err != nil {
		return j, err
	}
	image, ok := e.rt.index["MachineImage/"+imageRef].Spec.(*api.MachineImageSpec)
	if !ok {
		return j, layoutError
	}
	artifact := image.Artifact
	if artifact == "" {
		artifact = workspace.ImageArtifact(image.SHA256)
	}
	media, path, err := e.rt.store.InstallMedia(artifact, image.SHA256)
	if err != nil {
		return j, err
	}
	base, dir, cert, err := e.rt.mediaServer(server)
	if err != nil {
		return j, err
	}
	n, err := e.rt.network(e.name)
	if err != nil {
		return j, err
	}
	boot := anaconda.Installation{Address: n.Install}
	for _, a := range e.m.Network.Addresses {
		if a.Address == n.Install {
			boot.Interface = a.Interface
		}
	}
	if boot.Prefix, err = e.rt.prefix(e.m.SiteRef, n.Install); err != nil {
		return j, err
	}
	if err = n.boot(&boot); err != nil {
		return j, err
	}
	var args []string
	for _, nic := range n.Interfaces {
		args = append(args, "ifname="+nic["name"]+":"+nic["macAddress"])
	}
	pin, err := d.pin(r)
	if err != nil {
		return j, err
	}
	port := object{"endpoint": pin.Endpoint, "userVariable": "controllerUser", "passwordVariable": "controllerPassword", "verify": true, "verification": pin.Verification, "pinnedUUIDVariable": "uuid", "pinnedSerialVariable": "serial"}
	if pin.Bundle != "" {
		port["caVariable"] = "controllerCA"
	}
	controller := object{"endpoint": pin.Endpoint, "credentialsRef": pin.Login, "tlsVerification": pin.Verification, "tlsVerify": true, "trustBundleRef": pin.Bundle, "virtualMedia": d.mediaTrust()}
	target := object{"physical": true, "substrate": "baremetal", "hardware": object{"interfaces": n.Interfaces, "serialNumber": root.Serial, "sizeBytes": root.Size, "wwn": root.WWN}, "controller": controller, "machinePort": port}
	keyRef := env.RemoteMachinesAccessKey.KeyPairRef
	identity := object{"context": e.rt.active.Name, "object": e.name, "ownershipId": e.rt.active.ID, "block": "Machine/" + e.name, "image": imageRef}
	source := object{"identity": identity, "address": n.Install, "bootMedia": object{"name": media.Name, "sha256": media.Digest, "size": media.Size}, "installerArguments": args, "target": target, "placement": object{"connection": "local"}, "fleetKeyRef": keyRef, "servedRoot": dir}
	sub := "/private/os/machines/" + e.name + "/" + e.rt.active.ID
	j.request = object{"version": "physical-erase-v1", "network": anaconda.BootNetworkOf(boot), "deadlineSeconds": 14400, "source": source, "publication": object{"url": base + sub, "path": dir + sub, "certificateRef": cert}, "original": object{"block": cluster, "digest": r.Identity, "installer": "agent"}, "root": object{"serialNumber": root.Serial, "wwn": root.WWN}, "targets": targets}
	j.hash, j.targets = digest(j.request), targets

	fleet, err := e.rt.secret(keyRef)
	if err != nil {
		return j, err
	}
	pub, err := trust.ParseAuthorizedKey(string(fleet["ssh-publickey"]))
	if err != nil {
		return j, diskUnproved
	}
	tls, err := e.rt.secret(cert)
	if err != nil {
		return j, err
	}
	secret, err := d.credentials(ctx, installPurpose, false)
	if err != nil {
		return j, err
	}
	j.parts = map[string][]byte{"controllerUser": secret.User, "controllerPassword": secret.Password, "fleetIdentity": fleet["ssh-privatekey"], "artifactCertificate": servingChain(tls)}
	if d.bundle != "" {
		j.parts["controllerCA"] = secret.CA
	}
	encode := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	j.values = object{"originalAttempt": r.RetirementID + "/" + e.name + "/1", "applyOperation": r.Creator, "rootWWNBase64": encode(root.WWN), "pinnedUUIDBase64": encode(d.proof.UUID), "uuid": encode(d.proof.UUID), "serial": encode(d.proof.Serial), "authorizedKey": pub.Type + " " + pub.PublicKey, "bootMediaPath": path}
	return j, nil
}

// A released claim is absent only beside this record's verified receipt.
func (e clusterErase) observe(ctx context.Context, d *physical, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	c, err := d.inspect(ctx, s)
	if err != nil || r.Identity == "" || c.Identity() != r.Identity {
		return none, diskUnproved
	}
	held, err := d.store.CheckClaim(c)
	if err != nil {
		return none, err
	}
	d.proof = c
	if !held {
		saved, err := d.active.Outputs(s.ID+"/erase", r.RetirementID)
		if r.RetirementID != "" && err == nil && string(saved["owner"]) == eraseOwner(r) && len(saved["receipt"]) > 0 && d.power == "Off" {
			return engine.Observation{State: "absent", Stopped: true}, nil
		}
		return none, diskUnproved
	}
	j, err := e.prepare(ctx, d, r)
	if err != nil {
		return none, err
	}
	return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: j.hash}, nil
}

func (e clusterErase) remove(ctx context.Context, d *physical, s plan.Step, r engine.Record) error {
	if s.Action != "destroy" || r.Outcome != "retiring" || r.RetirementID == "" {
		return retirementBlocked
	}
	if _, err := e.observe(ctx, d, s, r); err != nil {
		return err
	}
	if d.power != "Off" {
		return retirementBlocked
	}
	j, err := e.prepare(ctx, d, r)
	if err != nil {
		return err
	}
	paths, cleanup, err := runner.Lend(j.parts)
	if err != nil {
		return err
	}
	defer cleanup()
	const p = "bootwright_physical_erase_"
	play, err := runner.BookFor("managedos/erase_destroy.yml")
	if err != nil {
		return err
	}
	raw, err := d.local.Local(ctx, play, object{p + "request": j.request, p + "digest": j.hash, p + "material": paths, p + "values": j.values})
	if err != nil {
		return err
	}
	lineage := textField(j.values, "originalAttempt")
	complete, err := verifyErasure(raw, j.hash, lineage, d.proof.UUID, d.proof.Addresses, j.targets)
	if err != nil {
		return err
	}
	if !complete {
		return incompleteErase
	}
	after, err := d.inspect(ctx, s)
	if err != nil || after.Identity() != r.Identity || d.power != "Off" {
		return incompleteErase
	}
	if err = d.active.SaveOutputs(s.ID+"/erase", r.RetirementID, map[string][]byte{"owner": []byte(eraseOwner(r)), "receipt": raw}); err != nil {
		return err
	}
	return d.store.ReleaseClaim(after)
}
