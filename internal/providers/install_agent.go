package providers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type installJob struct {
	roots                      map[string]inspectedDisk
	buildEgress                object
	media, install             object
	mediaValues, installValues map[string]string
	mediaParts, installParts   map[string][]byte
	identity                   string
	releases                   *[]func()
}

// The lent tokens end when the job's play returns, or when its preparation fails.
func (j installJob) release() {
	if j.releases == nil {
		return
	}
	for _, f := range *j.releases {
		f()
	}
	*j.releases = nil
}

func (d clusterInstall) installerBinary(docs installDocuments) (string, engine.ToolPin, error) {
	if docs.fips() {
		mode, err := os.ReadFile("/proc/sys/crypto/fips_enabled")
		if err != nil || strings.TrimSpace(string(mode)) != "1" {
			return "", engine.ToolPin{}, errors.New("controller.fips-required")
		}
	}
	return d.pinnedTool(installerName(docs.fips()), d.version())
}

// Only a route that excludes its origin needs the installer's answer.
func (d clusterInstall) sourcePolicySupport(ctx context.Context, routes []api.ImageRoute, binary string, pin engine.ToolPin) (bool, error) {
	if !slices.ContainsFunc(routes, func(route api.ImageRoute) bool { return !originAllowed(route) }) {
		return false, nil
	}
	return d.listsSourcePolicy(ctx, binary, pin)
}

func (d clusterInstall) prepare(ctx context.Context, write bool) (installJob, error) {
	j, err := d.prepareJob(ctx, write)
	if err != nil {
		j.release()
	}
	return j, err
}

type mediaPlace struct {
	work, delivery, cert string
	image, publication   object
}

// The context and the recorded commit fix where the work folder and the
// image live; no member's evidence does.
func (d clusterInstall) mediaPlace() (mediaPlace, error) {
	work := "/var/lib/bootwright-hosted/" + d.active.Name + "/clusters/" + d.name
	place := mediaPlace{work: work, delivery: "push", image: object{"path": work + "/agent.iso", "url": ""}, publication: object{"path": "", "url": ""}}
	if server, ok := d.spec.Install.MediaServer(); ok {
		base, dir, ref, err := d.mediaServer(server)
		if err != nil {
			return place, err
		}
		place.delivery, place.cert = "fetch", ref
		place.image = clusterPublication(dir, base, d.name)
		place.publication = place.image
	}
	return place, nil
}

func (d clusterInstall) frozenMedia(docs installDocuments, place mediaPlace) object {
	in, version := d.spec.Install, d.version()
	identity := object{"cluster": d.name, "context": d.active.Name, "block": "OpenShiftCluster/" + d.name}
	tool := object{"kind": installerName(docs.fips()), "version": version, "compatibility": "openshift"}
	return object{"version": "cluster-media-agent-v1", "budgets": object{"buildSeconds": 3600}, "identity": identity, "workRoot": place.work, "deliveryKind": place.delivery, "agentConfig": docs.agent, "installConfig": docs.install, "manifests": docs.manifests, "image": place.image, "tool": tool, "release": object{"version": version, "distribution": "openshift"}, "placement": object{"connection": "local"}, "pullSecretRef": in.PullSecretRef, "sshKeyRef": in.NodeSSH.KeyPairRef}
}

// OPENSHIFT-68: an attempt that saved no boot intent handed no node the
// image, so its withdrawal reads no member, no secret and no tool. The
// approved pin is the digest, and the work folder's receipt must name it.
func (d clusterInstall) unbootedJob(r engine.Record) (installJob, error) {
	j := installJob{identity: r.ApprovedPin, releases: new([]func()), roots: map[string]inspectedDisk{}, install: object{"nodes": []object{}}, mediaValues: map[string]string{"incarnation": d.active.ID}, installValues: map[string]string{}, mediaParts: map[string][]byte{}, installParts: map[string][]byte{}}
	if r.ApprovedPin == "" {
		return j, installUnverified
	}
	docs, err := d.documents(d.name)
	if err != nil {
		return j, err
	}
	place, err := d.mediaPlace()
	if err != nil {
		return j, err
	}
	j.media = d.frozenMedia(docs, place)
	return j, nil
}

func (d clusterInstall) prepareJob(ctx context.Context, write bool) (installJob, error) {
	var j installJob
	j.releases = new([]func())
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

	binary, pin, err := d.installerBinary(docs)
	if err != nil {
		return j, err
	}
	routes := d.b.ImageSources["OpenShiftCluster/"+d.name]
	sourcePolicy, err := d.sourcePolicySupport(ctx, routes, binary, pin)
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
	sources, credentials, trust, err := installerRoutes(routes, sourcePolicy, in.PullSecretRef, in.AdditionalTrustBundleRefs, j.mediaParts, d.secret)
	if err != nil {
		return j, err
	}
	var installProxy object
	if in.EgressProfileRef != "" {
		proxy, build, ca, credential, err := d.installProxy(in.EgressProfileRef, docs.install, j.mediaParts)
		if err != nil {
			return j, err
		}
		installProxy = credential
		docs.install["proxy"] = proxy
		if ca != "" && !slices.Contains(trust, ca) {
			trust = append(trust, ca)
		}
		j.buildEgress = build
	}
	var vsphereLogin object
	if docs.vsphere != nil {
		login, ca, err := d.vsphereLogin(*docs.vsphere, j.mediaParts)
		if err != nil {
			return j, err
		}
		vsphereLogin = login
		if ca != "" && !slices.Contains(trust, ca) {
			trust = append(trust, ca)
		}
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
	place, err := d.mediaPlace()
	if err != nil {
		return j, err
	}
	work, deliveryKind, image, publication, cert := place.work, place.delivery, place.image, place.publication, place.cert
	if deliveryKind == "fetch" {
		tls, err := d.secret(cert)
		if err != nil {
			return j, err
		}
		j.installParts["artifactCertificate"] = servingChain(tls)
		j.mediaParts["artifactCertificate"] = servingChain(tls)
	}
	mark := digest([]string{d.active.ID, d.name})
	docs.manifests = append(docs.manifests, object{"file": "bootwright-owner.yaml", "apiVersion": "v1", "kind": "ConfigMap", "name": "bootwright-owner", "content": object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "bootwright-owner", "namespace": "kube-system"}, "data": object{"owner": mark}}})
	j.media = d.frozenMedia(docs, place)
	j.media["trustBundleRefs"], j.media["registryCredentials"] = trust, credentials
	identity, tool, release, placement := j.media["identity"], j.media["tool"], j.media["release"], j.media["placement"]
	if j.buildEgress != nil {
		j.media["buildEgress"] = j.buildEgress
	}
	if installProxy != nil {
		j.media["installProxy"] = installProxy
	}
	if vsphereLogin != nil {
		j.media["vsphereLogin"] = vsphereLogin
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
	nodeAddress := ""
	if len(docs.nodes) == 1 {
		nodeAddress = docs.nodes[0].net.Install
	}
	endpoints, vips := installEndpoints(d.spec.ResolveEndpoints(d.index, nodeAddress), d.name+"."+docs.install["baseDomain"].(string))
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
			pin, err := vm.vmPin(rec)
			if err != nil {
				return j, err
			}
			disks, _ := pin["disks"].([]sphereDisk)
			wwn, err := sphereRootWWN(disks)
			if err != nil {
				return j, err
			}
			docs.agent["hosts"].([]object)[i]["rootDeviceHints"] = object{"wwn": wwn}
		} else if target["substrate"] == "libvirt" {
			docs.agent["hosts"].([]object)[i]["rootDeviceHints"] = object{"deviceName": "/dev/vda"}
		} else if target["physical"] == true {
			root := target["hardware"].(object)["rootDisk"].(object)
			serial, _ := root["serialNumber"].(string)
			wwn, _ := root["wwn"].(string)
			_, linux := root["linuxProof"]
			docs.agent["hosts"].([]object)[i]["rootDeviceHints"] = agentRootHints(serial, wwn, linux)
		}
		nodes = append(nodes, target)
		endpoints = append(endpoints, object{"name": node.host, "address": node.net.Install})
	}
	budgets, err := installBudgets(nodes, api.InstallBootWidth)
	if err != nil {
		return j, err
	}
	agent, err := json.Marshal(docs.agent)
	if err != nil {
		return j, err
	}
	j.mediaValues["agentConfigBase64"] = base64.StdEncoding.EncodeToString(agent)
	j.install = object{"version": "cluster-install-agent-v1", "identity": identity, "workRoot": work, "budgets": budgetObject(budgets), "deliveryKind": deliveryKind, "image": image, "imageIdentity": digest(j.media), "publicationRoot": publication, "tool": tool, "release": release, "placement": placement, "endpoints": endpoints, "vips": vips, "nodes": nodes, "rendezvous": docs.rendezvous, "tlsCertificateRef": cert}
	j.identity = digest([]any{j.media, j.install, machines, mark, binary, oc})
	return j, nil
}

func (d clusterInstall) node(ctx context.Context, j *installJob, n installNode, i int, driver engine.Driver, r engine.Record, write bool) (object, error) {
	suffix := fmt.Sprintf("Node%d", i)
	user, password, ca := "controllerUser"+suffix, "controllerPassword"+suffix, "controllerCA"+suffix
	port := object{"userVariable": user, "verify": true, "pinnedUUIDVariable": "uuid" + suffix}
	media := object{"trust": "established", "enableVerification": false, "restoreVerification": false, "removeCertificate": false}
	controller := object{"virtualMedia": media, "tlsVerify": true}
	node := object{"machine": n.spec.MachineRef, "name": n.host, "address": n.net.Install, "controller": controller, "machinePort": port, "portPinned": true, "stateReadSeconds": 90, "requireTPM": n.tpm, "labels": nodeLabels(n.spec), "taints": n.spec.Taints}
	machine, ok := driver.(machinePort)
	if !ok {
		return nil, installUnverified
	}
	pin, err := machine.pin(r)
	if err != nil {
		return nil, installUnverified
	}
	strict := false
	var after func([]byte) error
	switch host := driver.(type) {
	case *physical:
		if j.media["deliveryKind"] != "fetch" {
			return nil, installUnverified
		}
		controller["virtualMedia"] = host.mediaTrust()
		firmware, err := firmwareRequest(n.machine.Hardware.Firmware)
		if err != nil {
			return nil, err
		}
		if firmware != nil {
			node["firmware"] = firmware
		}
		var root inspectedDisk
		id := "Machine/" + n.spec.MachineRef
		if d.bootProof != nil {
			disk, ok := d.bootProof.root(id)
			if !ok {
				return nil, installUnverified
			}
			root = disk
		} else {
			disk, err := host.root(d.active.ID, n.spec.MachineRef, r.Identity, n.machine.Hardware)
			if err != nil {
				return nil, err
			}
			if err = host.agentDisks(n.spec.MachineRef, n.machine.Hardware); err != nil {
				return nil, err
			}
			root = disk
		}
		j.roots[id] = root
		node["hardware"] = object{"interfaces": n.net.Interfaces, "rootDisk": root.selector()}
	case *sphereVM:
		// The Agent must see one unambiguous root disk. Pin its vCenter,
		// VM, backing and staging datastore on every machine-port operation.
		if j.media["deliveryKind"] != "push" || host.request["name"] != n.spec.MachineRef || r.Creator == "" || r.Outcome != "done" || len(host.disks) == 0 || len(n.net.Interfaces) == 0 {
			return nil, installUnverified
		}
		native, err := host.vmPin(r)
		if err != nil || textField(native, "moRef") == "" || pin.UUID != r.ApprovedPin {
			return nil, installUnverified
		}
		node["hardware"] = object{"interfaces": n.net.Interfaces}
		strict = true
	case *domain:
		// OPENSHIFT-66: the image is pushed into the controller's media pool.
		if j.media["deliveryKind"] != "push" || r.Creator == "" || r.Outcome != "done" || len(n.net.Interfaces) == 0 || host.guest == nil {
			return nil, installUnverified
		}
		node["hardware"] = object{"interfaces": n.net.Interfaces}
	case *virtMachine:
		if j.media["deliveryKind"] != "push" {
			return nil, installUnverified
		}
		after = func(config []byte) error {
			tool, err := d.virtClient(ctx, host.host.name, config)
			if err != nil {
				return err
			}
			if selected := j.installValues["virtctl"]; selected != "" && selected != tool {
				return unavailableTool
			}
			j.installValues["virtctl"] = tool
			return nil
		}
	default:
		return nil, installUnverified
	}
	node["substrate"], node["physical"], node["controllerKind"] = pin.Arm, pin.Arm == "baremetal", pin.ControllerKind
	port["endpoint"], controller["endpoint"] = pin.Endpoint, pin.Endpoint
	if pin.Verification != "" {
		port["verification"], controller["tlsVerification"] = pin.Verification, pin.Verification
	}
	if pin.MediaVolume != "" {
		port["mediaVolume"] = pin.MediaVolume
	}
	port["pinnedSerialVariable"] = "serial" + suffix
	j.installValues["serial"+suffix] = base64.StdEncoding.EncodeToString([]byte(pin.Serial))
	secret, err := machine.credentials(ctx, installPurpose, write)
	if secret.Close != nil {
		*j.releases = append(*j.releases, secret.Close)
	}
	if err != nil {
		return nil, err
	}
	if strict && (len(secret.User) == 0 || len(secret.Password) == 0 || pin.Bundle != "" && len(secret.CA) == 0) {
		return nil, installUnverified
	}
	j.installParts[user] = secret.User
	if !pin.LoginOnly {
		port["passwordVariable"], controller["credentialsRef"] = password, pin.Login
		j.installParts[password] = secret.Password
		if pin.Bundle != "" {
			port["caVariable"], controller["trustBundleRef"] = ca, pin.Bundle
			j.installParts[ca] = secret.CA
		}
	}
	if after != nil {
		if err := after(secret.User); err != nil {
			return nil, err
		}
	}
	if pin.UUID == "" {
		return nil, installUnverified
	}
	j.installValues["uuid"+suffix] = base64.StdEncoding.EncodeToString([]byte(pin.UUID))
	return node, nil
}

func (j installJob) send(ctx context.Context, local preparingRunner, phase, verb string, record func([]byte) error) (object, error) {
	request, values, parts := j.media, j.mediaValues, j.mediaParts
	var limit time.Duration
	if phase == "install" {
		request, values, parts = j.install, j.installValues, j.installParts
		defer j.release()
		// The scheduling limit must never change the reviewed installation pin.
		if _, ok := request["budgets"].(object); ok {
			nodes, _ := request["nodes"].([]object)
			width, release := parallel.Borrow(ctx, len(nodes))
			defer release()
			budgets, err := installBudgets(nodes, width)
			if err != nil {
				return nil, err
			}
			request = maps.Clone(request)
			request["budgets"] = budgetObject(budgets)
			limit = budgets.Limit(len(nodes))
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
	book, err := runner.BookFor("containercluster/" + phase + "_" + verb + ".yml")
	if err != nil {
		return nil, err
	}
	book.Timeout = max(book.Timeout, limit)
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
	values := map[string][]byte{"installer-state": buf.Bytes(), "kubeconfig": files["auth/kubeconfig"], "kubeadmin-password": files["auth/kubeadmin-password"]}
	contract, _ := plan.Contract(api.OpenShiftCluster)
	parts := map[string][]byte{}
	for _, part := range contract.PinnedParts() {
		if values[part] == nil {
			return nil, installUnverified
		}
		parts[part] = values[part]
	}
	return parts, nil
}

// Linux bound a logical volume's serial to its NAA-6 WWN; the Agent may read that serial differently.
func agentRootHints(serial, wwn string, linux bool) object {
	hints := object{}
	if serial != "" && (!linux || !strings.HasPrefix(wwn, "0x6")) {
		hints["serialNumber"] = serial
	}
	if wwn != "" {
		hints["wwn"] = wwn
	}
	return hints
}
