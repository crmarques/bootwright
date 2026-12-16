package providers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

type preparingRunner interface {
	services.LocalRunner
	Prepared(context.Context, string, any, func([]byte) error) ([]byte, error)
}

type clusterInstall struct {
	*runtime
	run       preparingRunner
	drivers   map[string]engine.Driver
	name      string
	spec      *api.OpenShiftClusterSpec
	bootProof map[string][]byte
}
type installJob struct {
	roots                      map[string]inspectedDisk
	buildEgress                object
	media, install             object
	mediaValues, installValues map[string]string
	mediaParts, installParts   map[string][]byte
	identity                   string
}

func (d clusterInstall) TrustSource() string {
	var targets []string
	for _, n := range d.spec.Nodes {
		targets = append(targets, n.MachineRef)
	}
	return "Install OpenShift " + d.version() + " on the verified root disks of " + strings.Join(targets, ", ")
}

// Both media creation and token rotation operate inside the same
// reserved subtree. The work receipt binds it to the context incarnation.
func clusterPublication(dir, base, name string) object {
	suffix := "/private/clusters/" + name
	return object{"path": dir + suffix, "url": base + suffix}
}

func (d clusterInstall) installerBinary(docs installDocuments) (string, error) {
	installer := "openshift-install"
	if docs.install["fips"] == true {
		mode, err := os.ReadFile("/proc/sys/crypto/fips_enabled")
		if err != nil || strings.TrimSpace(string(mode)) != "1" {
			return "", errors.New("controller.fips-required")
		}
		installer += "-fips"
	}
	return d.tool(installer, d.version())
}

func (d clusterInstall) prepare(ctx context.Context, write bool) (installJob, error) {
	var j installJob
	j.roots = map[string]inspectedDisk{}
	docs, err := d.documents(d.name)
	if err != nil {
		return j, err
	}
	state, err := d.active.Records()
	if err != nil {
		return j, err
	}
	var machines []string
	for _, node := range docs.nodes {
		id := "Machine/" + node.spec.MachineRef
		rec := state.Records[id]
		if rec.Outcome != "done" || rec.Request != d.steps[id].Request {
			return j, engine.AwaitingInput
		}
		machines = append(machines, rec.Identity)
	}
	in := d.spec.Install

	installer := "openshift-install"
	if docs.install["fips"] == true {
		installer += "-fips"
	}
	version := d.version()
	binary, err := d.installerBinary(docs)
	if err != nil {
		return j, err
	}
	oc, err := d.oc(d.name)
	if err != nil {
		return j, err
	}
	ssh, err := d.secret(in.NodeSSH.KeyPairRef)
	if err != nil {
		return j, err
	}
	pull, err := d.secret(in.PullSecretRef)
	if err != nil {
		return j, err
	}
	j.mediaParts = map[string][]byte{"pullSecret": pull[".dockerconfigjson"]}
	j.installParts = map[string][]byte{}
	key := string(ssh["ssh-publickey"])
	if key == "" || len(j.mediaParts["pullSecret"]) == 0 {
		return j, installUnverified
	}
	sources, credentials, trust, err := installerRoutes(d.b.ImageSources["OpenShiftCluster/"+d.name], version, in.PullSecretRef, in.AdditionalTrustBundleRefs, j.mediaParts, d.secret)
	if err != nil {
		return j, err
	}
	if in.EgressProfileRef != "" {
		proxy, build, ca, err := d.proxy(in.EgressProfileRef)
		if err != nil {
			return j, err
		}
		docs.install["proxy"] = proxy
		if ca != "" && !slices.Contains(trust, ca) {
			trust = append(trust, ca)
		}
		j.buildEgress = build
	}
	if len(sources) > 0 {
		docs.install["imageDigestSources"] = sources
	}
	for i, ref := range trust {
		parts, err := d.secret(ref)
		if err != nil {
			return j, err
		}
		j.mediaParts[fmt.Sprintf("trustBundle%d", i)] = parts["ca.crt"]
	}
	work := "/var/lib/bootwright-hosted/" + d.active.Name + "/clusters/" + d.name
	deliveryKind := "push"
	image := object{"path": work + "/agent.iso", "url": ""}
	publication := object{"path": "", "url": ""}
	cert := ""
	if in.Agent != nil && in.Agent.RedfishVirtualMedia != nil {
		deliveryKind = "fetch"
		base, dir, ref, err := d.mediaServer(in.Agent.RedfishVirtualMedia.ArtifactServer)
		if err != nil {
			return j, err
		}
		image = clusterPublication(dir, base, d.name)
		publication = image
		cert = ref
		tls, err := d.secret(ref)
		if err != nil {
			return j, err
		}
		j.installParts["artifactCertificate"] = tls["tls.crt"]
		j.mediaParts["artifactCertificate"] = tls["tls.crt"]
	}
	release := object{"version": version, "distribution": "openshift"}
	tool := object{"kind": installer, "version": version, "compatibility": "openshift"}
	identity := object{"cluster": d.name, "context": d.active.Name, "block": "OpenShiftCluster/" + d.name}
	placement := object{"connection": "local"}
	mark := digest([]string{d.active.ID, d.name})
	docs.manifests = append(docs.manifests, object{"file": "bootwright-owner.yaml", "apiVersion": "v1", "kind": "ConfigMap", "name": "bootwright-owner", "content": object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "bootwright-owner", "namespace": "kube-system"}, "data": object{"owner": mark}}})
	j.media = object{"version": "cluster-media-agent-v1", "budgets": object{"buildSeconds": 3600}, "identity": identity, "workRoot": work, "deliveryKind": deliveryKind, "agentConfig": docs.agent, "installConfig": docs.install, "manifests": docs.manifests, "image": image, "tool": tool, "release": release, "placement": placement, "pullSecretRef": in.PullSecretRef, "sshKeyRef": in.NodeSSH.KeyPairRef, "trustBundleRefs": trust, "registryCredentials": credentials}
	if j.buildEgress != nil {
		j.media["buildEgress"] = j.buildEgress
	}
	if cert != "" {
		j.media["tlsCertificateRef"] = cert
	}
	if d.spec.Security != nil && d.spec.Security.DiskEncryption != nil {
		roles := d.spec.Security.DiskEncryption.Roles
		enable := "all"
		if len(roles) > 0 {
			if !slices.Contains(roles, "controlPlane") {
				enable = "workers"
			} else if !slices.Contains(roles, "worker") && !slices.Contains(roles, "infra") {
				enable = "masters"
			}
		}
		j.media["diskEncryption"] = object{"enableOn": enable, "mode": "tpmv2"}
	}
	j.mediaValues = map[string]string{"installer": binary, "oc": oc, "rootVolumesBase64": "e30=", "incarnation": d.active.ID, "sshKey": strings.TrimSpace(key)}
	j.installValues = map[string]string{"openshiftinstall": binary, "oc": oc}
	var nodes []object
	var endpoints, vips []object
	if e := in.Endpoints; e != nil && e.API != nil && e.Ingress != nil {
		apiInternal := e.API.Address
		if e.APIInternal != nil && e.APIInternal.Address != "" {
			apiInternal = e.APIInternal.Address
		}
		zone := d.name + "." + docs.install["baseDomain"].(string)
		endpoints = []object{{"name": "api." + zone, "address": e.API.Address}, {"name": "api-int." + zone, "address": apiInternal}, {"name": "console-openshift-console.apps." + zone, "address": e.Ingress.Address}}
		vips = []object{{"slot": "api", "address": e.API.Address, "bridge": ""}, {"slot": "ingress", "address": e.Ingress.Address, "bridge": ""}}
	}
	tasks := make([]parallel.Task, len(docs.nodes))
	for i, node := range docs.nodes {
		driver := d.drivers["Machine/"+node.spec.MachineRef]
		if owner, ok := driver.(interface{ ExclusiveResource() string }); ok {
			tasks[i].Exclude(owner.ExclusiveResource())
		}
	}
	err = parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		node := docs.nodes[i]
		id := "Machine/" + node.spec.MachineRef
		rec := state.Records[id]
		driver := d.drivers[id]
		if driver == nil {
			return installUnverified
		}
		live, err := driver.Observe(ctx, d.steps[id], rec)
		if err != nil || !live.Verified || live.Identity != rec.Identity {
			return installUnverified
		}
		return nil
	})
	if err != nil {
		return j, err
	}
	for i, node := range docs.nodes {
		id := "Machine/" + node.spec.MachineRef
		rec := state.Records[id]
		driver := d.drivers[id]
		target, err := d.node(ctx, &j, node, i, driver, rec, write)
		if err != nil {
			return j, err
		}
		if vm, ok := driver.(*sphereVM); ok && len(vm.disks) > 1 {
			pin, err := vm.pin(rec)
			if err != nil {
				return j, err
			}
			disks, _ := pin["disks"].([]sphereDisk)
			wwn, err := sphereRootWWN(disks)
			if err != nil {
				return j, err
			}
			docs.agent["hosts"].([]object)[i]["rootDeviceHints"] = object{"wwn": wwn}
		} else if target["physical"] == true {
			root := target["hardware"].(object)["rootDisk"].(object)
			hint := object{"serialNumber": root["serialNumber"]}
			if wwn, ok := root["wwn"].(string); ok && wwn != "" {
				hint["wwn"] = wwn
			}
			docs.agent["hosts"].([]object)[i]["rootDeviceHints"] = hint
		}
		nodes = append(nodes, target)
		endpoints = append(endpoints, object{"name": node.host, "address": node.net.Install})
	}
	agent, err := json.Marshal(docs.agent)
	if err != nil {
		return j, err
	}
	j.mediaValues["agentConfigBase64"] = base64.StdEncoding.EncodeToString(agent)
	j.install = object{"version": "cluster-install-agent-v1", "identity": identity, "workRoot": work, "budgets": object{"bootSeconds": 1800, "bootstrapSeconds": 5400, "installSeconds": 5400, "roundMarginSeconds": 90, "fanOut": 4}, "deliveryKind": deliveryKind, "image": image, "imageIdentity": digest(j.media), "publicationRoot": publication, "tool": tool, "release": release, "placement": placement, "endpoints": endpoints, "vips": vips, "nodes": nodes, "rendezvous": docs.rendezvous, "tlsCertificateRef": cert}
	j.identity = digest([]any{j.media, j.install, machines, mark, binary, oc})
	return j, nil
}

func (d clusterInstall) node(ctx context.Context, j *installJob, n installNode, i int, driver engine.Driver, r engine.Record, write bool) (object, error) {
	suffix := fmt.Sprintf("Node%d", i)
	user, password, ca := "controllerUser"+suffix, "controllerPassword"+suffix, "controllerCA"+suffix
	port := object{"userVariable": user, "verify": true, "pinnedUUIDVariable": "uuid" + suffix}
	media := object{"trust": "established", "enableVerification": false, "restoreVerification": false, "removeCertificate": false}
	controller := object{"virtualMedia": media, "tlsVerify": true}
	node := object{"machine": n.spec.MachineRef, "name": n.host, "address": n.net.Install, "controller": controller, "machinePort": port, "portPinned": true, "stateReadSeconds": 90, "requireTPM": n.tpm, "labels": n.spec.Labels, "taints": n.spec.Taints}
	var uuid string
	switch host := driver.(type) {
	case *physical:
		if j.media["deliveryKind"] != "fetch" || n.machine.Hardware.Firmware != nil {
			return nil, installUnverified
		}
		var root inspectedDisk
		id := "Machine/" + n.spec.MachineRef
		if d.bootProof != nil {
			// Reconstruct the original request for read-only observation.
			// Only a fresh root check can authorize another boot.
			if json.Unmarshal(d.bootProof["root/"+id], &root) != nil || root.Serial == "" || root.Size <= 0 {
				return nil, installUnverified
			}
		} else {
			disk, err := host.root(d.active.ID, n.spec.MachineRef, r.Identity, n.machine.Hardware)
			if err != nil {
				return nil, err
			}
			root = disk
		}
		j.roots[id] = root
		auth, caParts, err := host.credentials(host.login, host.bundle)
		if err != nil {
			return nil, err
		}
		port["passwordVariable"], port["endpoint"], port["verification"] = password, host.claim.Endpoint, host.verification()
		controller["credentialsRef"], controller["endpoint"], controller["tlsVerification"] = host.login, host.claim.Endpoint, host.verification()
		j.installParts[user], j.installParts[password] = auth["username"], auth["password"]
		if host.bundle != "" {
			port["caVariable"] = ca
			j.installParts[ca] = caParts["ca.crt"]
			controller["trustBundleRef"] = host.bundle
		}
		uuid = host.proof.UUID
		port["pinnedSerialVariable"] = "serial" + suffix
		j.installValues["serial"+suffix] = base64.StdEncoding.EncodeToString([]byte(host.proof.Serial))
		node["substrate"], node["physical"], node["controllerKind"] = "baremetal", true, "redfish"
		selector := object{"serialNumber": root.Serial, "sizeBytes": root.Size}
		if root.WWN != "" {
			selector["wwn"] = root.WWN
		}
		node["hardware"] = object{"interfaces": n.net.Interfaces, "rootDisk": selector}
	case *sphereVM:
		// The Agent must see one unambiguous root disk. Pin its vCenter,
		// VM, backing and staging datastore on every machine-port operation.
		if j.media["deliveryKind"] != "push" || host.request["name"] != n.spec.MachineRef || r.Creator == "" || r.Outcome != "done" || len(host.disks) == 0 || len(n.net.Interfaces) == 0 {
			return nil, installUnverified
		}
		pin, err := host.pin(r)
		if err != nil || textField(pin, "moRef") == "" || textField(pin, "vcenterUUID") != r.ApprovedPin {
			return nil, installUnverified
		}
		uuid = textField(pin, "vcenterUUID")
		encoded, err := json.Marshal(pin)
		if err != nil {
			return nil, err
		}
		volume, err := host.mediaVolume()
		if err != nil {
			return nil, err
		}
		endpoint := centerURL(host.center)
		node["substrate"], node["physical"], node["controllerKind"] = "vsphere", false, "vsphere"
		node["hardware"] = object{"interfaces": n.net.Interfaces}
		port["endpoint"], port["mediaVolume"], port["passwordVariable"] = endpoint, volume, password
		port["pinnedSerialVariable"] = "serial" + suffix
		j.installValues["serial"+suffix] = base64.StdEncoding.EncodeToString(encoded)
		controller["endpoint"], controller["credentialsRef"] = endpoint, host.center.CredentialsRef
		auth, bundle, err := host.read(host.center.CredentialsRef, host.center.TrustBundleRef)
		if err != nil {
			return nil, err
		}
		if len(auth["username"]) == 0 || len(auth["password"]) == 0 {
			return nil, installUnverified
		}
		j.installParts[user], j.installParts[password] = auth["username"], auth["password"]
		if host.center.TrustBundleRef != "" {
			if len(bundle["ca.crt"]) == 0 {
				return nil, installUnverified
			}
			controller["trustBundleRef"] = host.center.TrustBundleRef
			port["caVariable"] = ca
			j.installParts[ca] = bundle["ca.crt"]
		}
	case *virtMachine:
		clusterUID, allocation, err := host.portIdentities(r)
		if j.media["deliveryKind"] != "push" || err != nil {
			return nil, installUnverified
		}
		k := host.host.provider.KubeVirt
		endpoint := "kubevirt:" + k.Namespace + "/" + host.name
		uuid = clusterUID
		port["pinnedSerialVariable"] = "serial" + suffix
		j.installValues["serial"+suffix] = base64.StdEncoding.EncodeToString([]byte(allocation))
		node["substrate"], node["physical"], node["controllerKind"] = "kubevirt", false, "kubevirt"
		port["endpoint"], port["mediaVolume"], controller["endpoint"] = endpoint, host.name+"-media", endpoint

		if k.HostClusterRef != "" {
			j.installParts[user], err = host.host.issueConfig(ctx, write, "4h")
		} else {
			var parts map[string][]byte
			parts, err = d.secret(k.KubeconfigRef)
			j.installParts[user] = parts["kubeconfig"]
		}
		if err != nil {
			return nil, err
		}
		tool, err := d.virtClient(ctx, host.host.name, j.installParts[user])
		if err != nil {
			return nil, err
		}
		if selected := j.installValues["virtctl"]; selected != "" && selected != tool {
			return nil, unavailableTool
		}
		j.installValues["virtctl"] = tool
	default:
		return nil, installUnverified
	}
	if uuid == "" {
		return nil, installUnverified
	}
	j.installValues["uuid"+suffix] = base64.StdEncoding.EncodeToString([]byte(uuid))
	return node, nil
}

func (j installJob) send(ctx context.Context, local preparingRunner, phase, verb string, record func([]byte) error) (object, error) {
	request, values, parts := j.media, j.mediaValues, j.mediaParts
	if phase == "install" {
		request, values, parts = j.install, j.installValues, j.installParts
		// The scheduling limit must never change the reviewed installation pin.
		if budgets, ok := request["budgets"].(object); ok {
			nodes, _ := request["nodes"].([]object)
			width, release := parallel.Borrow(ctx, len(nodes))
			defer release()
			request = maps.Clone(request)
			request["budgets"] = maps.Clone(budgets)
			request["budgets"].(object)["fanOut"] = width
		}
	}
	parts["scratch"] = []byte("private")
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	scratch := filepath.Dir(paths["scratch"])
	delete(paths, "scratch")
	prefix := "bootwright_cluster_" + phase + "_"
	vars := object{prefix + "request": request, prefix + "digest": j.identity, prefix + "values": values, prefix + "material": paths, "bootwright_run_scratch": scratch}
	if phase == "install" {
		vars[prefix+"output"] = object{"kubeconfig": scratch + "/config", "console-password": scratch + "/password"}
	}
	book := "containercluster/" + phase + "_" + verb + ".yml"
	var raw []byte
	if record != nil {
		raw, err = local.Prepared(ctx, book, vars, record)
	} else {
		raw, err = local.Local(ctx, book, vars)
	}
	if err != nil {
		return nil, err
	}
	var answer struct{ Evidence object }
	if json.Unmarshal(raw, &answer) != nil || answer.Evidence["request"] != j.identity {
		return nil, installUnverified
	}
	return answer.Evidence, nil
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
	for _, n := range docs.nodes {
		if d.steps[joinID("OpenShiftCluster/"+d.name, n.spec)].Action == "join" {
			continue
		}
		node, err := c.get(ctx, api.ResourceCheck{Kind: "Node", APIVersion: "v1", Name: n.host})
		if err != nil || uid(node) == "" || !condition(node, "Ready", "True", "") {
			return result, installUnverified
		}
		receipts = append(receipts, engine.Receipt{Kind: "Node", Name: n.host, UID: uid(node), Basis: id})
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
	result = engine.Observation{State: "present", Verified: true, Identity: id, Receipts: receipts, Pin: r.ApprovedPin, Advanced: advanced}
	if target := d.releaseTarget(d.name); target.Version != "" && target.Version != actual {
		result.Note = fmt.Sprintf("versions.running-differs-from-git: completed %s, Git requests %s", actual, target.Version)
	}
	return result, nil
}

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
		proof, err := d.active.Outputs(s.ID+"/boot", installAttempt(r))
		if err != nil || len(proof["identity"]) != 64 {
			return none, installUnverified
		}
		checkpoint, err := d.active.Outputs(s.ID+"/clean", installAttempt(r))
		if err == nil && len(checkpoint) == 0 {
			return d.resume(ctx, s, r, false)
		}
		if err != nil || string(checkpoint["pin"]) != r.ApprovedPin {
			return none, installUnverified
		}
		if r.Identity == "" && len(d.op.Rebuilds[d.name].Steps) > 0 {
			return d.replay(ctx, c, s.ID, r, false)
		}
		return d.verify(ctx, c, r)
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

func emptyMedia(media object) bool {
	return media["work"] == false && media["image"] == false && media["inputs"] == "" && media["installer"] == ""
}

// Capture only the private files required to resume this build. Refuse
// links, special files and partial snapshots before acknowledging boot.
func installSnapshot(work string) (map[string][]byte, error) {
	root, err := os.OpenRoot(work)
	if err != nil {
		return nil, installUnverified
	}
	defer root.Close()
	for _, dir := range []string{".", "auth"} {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || dir == "." && info.Mode().Perm()&0077 != 0 {
			return nil, installUnverified
		}
	}
	files := map[string][]byte{}
	for name, limit := range map[string]int64{".openshift_install_state.json": 16 << 20, "auth/kubeconfig": 65536, "auth/kubeadmin-password": 4096} {
		fi, err := root.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > limit {
			return nil, installUnverified
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, installUnverified
		}
		info, err := f.Stat()
		if err != nil || !os.SameFile(info, fi) {
			f.Close()
			return nil, installUnverified
		}
		b, err := io.ReadAll(io.LimitReader(f, limit+1))
		f.Close()
		if err != nil || int64(len(b)) != fi.Size() {
			return nil, installUnverified
		}
		files[name] = b
	}
	state := bytes.TrimSpace(files[".openshift_install_state.json"])
	if !json.Valid(state) || state[0] != '{' || len(state) <= 2 {
		return nil, installUnverified
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if json.NewEncoder(w).Encode(files) != nil || w.Close() != nil {
		return nil, installUnverified
	}
	return map[string][]byte{"installer-state": buf.Bytes(), "kubeconfig": files["auth/kubeconfig"], "kubeadmin-password": files["auth/kubeadmin-password"]}, nil
}

func (d clusterInstall) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if attempt(r) == "" || r.Identity != "" {
		return installUnverified
	}
	build := d.op.Rebuilds[d.name]
	if r.Attempt != 1 {
		clean, err := d.active.Outputs(s.ID+"/clean", installAttempt(r))
		if err != nil {
			return err
		}
		if len(clean) == 0 {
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
	installation, err := j.send(ctx, d.run, "install", "apply", func(data []byte) error {
		var p struct{ Identity string }
		if identity != "" || json.Unmarshal(data, &p) != nil || len(p.Identity) != 64 {
			return installUnverified
		}
		if _, err := hex.DecodeString(p.Identity); err != nil {
			return installUnverified
		}
		identity = p.Identity
		proof := map[string][]byte{"identity": []byte(identity), "imageSHA256": []byte(sha), "imageIdentity": []byte(textField(j.install, "imageIdentity"))}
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
			proof[key] = []byte(record.Identity)
		}
		for id, root := range j.roots {
			data, err := json.Marshal(root)
			if err != nil {
				return err
			}
			proof["root/"+id] = data
		}
		return d.active.SaveOutputs(s.ID+"/boot", anchor, proof)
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
	clean := map[string][]byte{"pin": []byte(r.ApprovedPin), "cluster": []byte(proof.Identity), "owner": []byte(proof.Receipts[0].UID), "versionUID": []byte(proof.Receipts[1].UID), "members": []byte(stableIdentities(proof.Receipts))}
	if err = d.active.SaveOutputs(s.ID+"/verified", anchor, clean); err != nil {
		return err
	}
	return d.cleanup(ctx, j, s, r, clean)
}

func (d clusterInstall) cleanup(ctx context.Context, j installJob, s plan.Step, r engine.Record, clean map[string][]byte) error {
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

func (d clusterInstall) finishInstall(ctx context.Context, c cluster, s plan.Step, r engine.Record, clean map[string][]byte) error {
	if err := d.active.SaveOutputs(s.ID+"/clean", installAttempt(r), clean); err != nil {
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
