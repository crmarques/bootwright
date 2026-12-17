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
}

func (d clusterInstall) installerBinary(docs installDocuments) (string, error) {
	if docs.fips() {
		mode, err := os.ReadFile("/proc/sys/crypto/fips_enabled")
		if err != nil || strings.TrimSpace(string(mode)) != "1" {
			return "", errors.New("controller.fips-required")
		}
	}
	return d.tool(installerName(docs.fips()), d.version())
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

	installer := installerName(docs.fips())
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
	if server, ok := in.MediaServer(); ok {
		deliveryKind = "fetch"
		base, dir, ref, err := d.mediaServer(server)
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
			hint := object{}
			if serial, ok := root["serialNumber"]; ok {
				hint["serialNumber"] = serial
			}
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
		selector := root.selector()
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
