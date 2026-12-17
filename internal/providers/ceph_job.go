package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type cephInstall struct {
	storage
	local    runner.LocalRunner
	resource *api.Object
	prior    map[string][]byte
	retiring bool
}
type cephJob struct {
	release                 api.CephRelease
	layout                  cephLayout
	keys, packages, cluster map[string][]byte
	units                   []nativeUnit
	upgrade                 string
	pin                     string
}

func (d cephInstall) TrustSource() string {
	if d.resource != nil {
		if _, ok := d.resource.Spec.(*api.CephObjectBucketSpec); ok {
			return "Review S3 grants in the policy of " + d.resource.Identity() + " on CephCluster/" + d.cluster
		}
		return "Configure " + d.resource.Identity() + " on CephCluster/" + d.cluster
	}
	return "Install Ceph packages, initialize the selected OSD devices and enroll the declared services on CephCluster/" + d.cluster
}

// These are public verification keys only. No key is installed on any host.
func packageSigners() (object, error) {
	guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
	signers := object{}
	for _, kind := range []string{"ceph", "platform"} {
		parent := filepath.Join("/etc/bootwright/trust/rpm", kind)
		info, err := guard.Walk(parent)
		if err != nil || !info.IsDir() {
			return nil, missingSource
		}
		files, err := os.ReadDir(parent)
		if err != nil || len(files) < 1 || len(files) > 8 {
			return nil, missingSource
		}
		var keys []object
		for _, file := range files {
			path := filepath.Join(parent, file.Name())
			info, err = guard.Walk(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 || !strings.HasSuffix(file.Name(), ".asc") {
				return nil, missingSource
			}
			data, err := os.ReadFile(path)
			if err != nil || !bytes.HasPrefix(data, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) {
				return nil, missingSource
			}
			keys = append(keys, object{"name": strings.TrimSuffix(file.Name(), ".asc"), "keyData": string(data)})
		}
		signers[kind] = keys
	}
	return signers, nil
}

func cephPackages(sources []object, signers object) object {
	return object{"version": "ceph-packages-v1", "sources": sources, "signers": signers, "licenseAccepted": currentCephDistribution().LicenceRequired, "repositoryProxy": ""}
}

func (d cephInstall) prepareScope(ctx context.Context) (cephJob, error) {
	var j cephJob
	id := "CephCluster/" + d.cluster
	spec := d.index[id].Spec.(*api.CephClusterSpec)
	state, err := d.active.Records()
	if err != nil {
		return j, err
	}
	if d.resource != nil && state.Records[id].Outcome != "done" {
		return j, engine.AwaitingInput
	}
	if d.resource != nil {
		for _, key := range objectDependencies(*d.resource) {
			if state.Records[key].Outcome != "done" {
				return j, engine.AwaitingInput
			}
		}
	}
	j.release = spec.Release
	record := state.Records[id]
	if record.Outcome == "done" || record.Outcome == "retiring" {
		live := *spec
		if record.Initial != "" && record.Initial != d.steps[id].Initial {
			prior, e := d.historical(ctx, record.CreationCommit, d.op.SecretVersions)
			if e != nil {
				return j, e
			}
			baseline, ok := prior.index[id].Spec.(*api.CephClusterSpec)
			if !ok || prior.steps[id].Initial != record.Initial {
				return j, unverifiedCeph
			}
			live.Release = baseline.Release
			live.Orchestration.PreflightPackageVersion = baseline.Orchestration.PreflightPackageVersion
		}
		chain, e := d.completed(ctx, id, state)
		if e != nil {
			return j, e
		}
		j.release, j.upgrade = observedCephRelease(live.Release, record, chain)
		live.Release = j.release
		if j.upgrade != "" {
			_, hash, ok := strings.Cut(j.upgrade, "@")
			end := strings.IndexAny(live.Release.DaemonImage, ":@")
			if !ok || end <= 0 {
				return j, unverifiedCeph
			}
			live.Release.DaemonImage = live.Release.DaemonImage[:end] + "@" + hash
		}
		spec = &live
		rt := newRuntime(d.active, d.b, d.op)
		rt.store = d.store
		entry := rt.index[id]
		entry.Spec = spec
		rt.index[id] = entry
		d.runtime = rt
	}
	j.layout, err = d.layout(d.active.ID)
	if err != nil {
		return j, err
	}
	c := j.layout.core
	if d.resource != nil && state.Records[id].Identity != c["fsid"] {
		return j, unverifiedCeph
	}
	j.keys = map[string][]byte{}
	var known strings.Builder
	for i, h := range c["hosts"].([]object) {
		name := textField(h, "machine")
		record := state.Records["Machine/"+name]
		if record.Outcome != "done" {
			return j, engine.AwaitingInput
		}
		host, err := d.machine(name)
		if err != nil {
			return j, err
		}
		if host.Address != h["address"] || host.Port != h["port"] || host.User != h["user"] || host.HostKey.Validate() != nil {
			return j, unverifiedCeph
		}
		known.WriteString(host.HostKey.Line(host.Address, host.Port))
		j.keys[fmt.Sprintf("sshKey%d", i)], err = host.PrivateKey()
		if err != nil {
			return j, err
		}
		if h["provided"] == true {
			if record.Identity != host.HostKey.Fingerprint() {
				return j, unverifiedCeph
			}
			continue
		}
		if h["physical"] != true {
			alloc := d.steps["Machine/"+name+"/allocate"]
			if err = guestHost(name, record, state.Records[alloc.ID], alloc, host.HostKey.Fingerprint()); err != nil {
				return j, err
			}
			continue
		}
		nw, err := d.network(name)
		if err != nil {
			return j, err
		}
		if err = physicalHost(h, record, host.HostKey.Fingerprint(), nw); err != nil {
			return j, err
		}
	}
	j.keys["knownHosts"] = []byte(known.String())
	j.packages = map[string][]byte{}
	signers, err := packageSigners()
	if err != nil {
		return j, err
	}
	packs := cephPackages(j.layout.sources, signers)
	c["packages"] = packs
	if r := spec.Sources.PackageRepository; r != nil && r.TrustBundleRef != "" {
		ca, err := d.secret(r.TrustBundleRef)
		if err != nil {
			return j, err
		}
		packs["packageRepositoryTrustBundleRef"] = r.TrustBundleRef
		j.packages["packageRepositoryCA"] = ca["ca.crt"]
	}
	for i, source := range j.layout.sources {
		if textField(source, "certificateRef") == "" {
			continue
		}
		ca, err := d.secret(textField(source, "certificateRef"))
		if err != nil {
			return j, err
		}
		j.packages[fmt.Sprintf("packageCA%d", i)] = ca["ca.crt"]
	}
	if err = d.cephRoutes(c, packs, spec.Networking.EgressProfileRef, j.packages); err != nil {
		return j, err
	}
	if packs["repositoryProxy"] == "" && slices.ContainsFunc(j.layout.sources, platformProxied) {
		return j, missingSource
	}
	if err = d.bindImages(ctx, &j, id, spec); err == nil && j.upgrade != "" && c["image"] != j.upgrade {
		return j, unverifiedCeph
	}
	if err != nil {
		return j, err
	}
	return j, nil
}

func physicalHost(h object, record engine.Record, key string, nw nodeNetwork) error {
	var uuid, root, wwn, seen string
	for _, r := range record.Receipts {
		if r.Basis != record.Identity {
			return unverifiedCeph
		}
		switch r.Kind {
		case "RootDisk":
			root, wwn = r.Name, r.UID
		case "BareMetalHost":
			uuid = r.UID
		case "HostKey":
			seen = r.UID
		}
	}
	if uuid == "" || root == "" || wwn == "" || seen != key {
		return unverifiedCeph
	}
	var macs []string
	for _, nic := range nw.Interfaces {
		macs = append(macs, strings.ToLower(nic["macAddress"]))
	}
	slices.Sort(macs)
	h["hardware"], h["rootSerial"], h["rootWWN"] = object{"uuid": uuid, "macs": macs}, root, wwn
	return nil
}

// CEPH-107: a guest is proved by its allocation and the provider's receipt
// of the VM, never by a hardware identity (DEC-32).
func guestHost(name string, install, alloc engine.Record, step plan.Step, key string) error {
	if step.Action != "allocate" || alloc.Outcome != "done" || alloc.Creator == "" || alloc.Identity == "" || alloc.Request != step.Request || alloc.Object != step.Object {
		return unverifiedCeph
	}
	if !slices.ContainsFunc(alloc.Receipts, func(r engine.Receipt) bool {
		return r.Kind == "LibvirtDomain" && r.UID == alloc.Identity || r.Kind == "VSphereVM" && r.UID != "" && digest(alloc.Receipts) == alloc.Identity
	}) {
		return unverifiedCeph
	}
	if !slices.Contains(install.Receipts, engine.Receipt{Kind: "HostKey", Name: name, UID: key, Basis: install.Identity}) {
		return unverifiedCeph
	}
	return nil
}

// Two Secret references can contain the same key under different names.
func independentManagerKey(public []byte, keys map[string][]byte) bool {
	manager, _, _, _, err := ssh.ParseAuthorizedKey(public)
	if err != nil {
		return false
	}
	checked := false
	for name, key := range keys {
		if !strings.HasPrefix(name, "sshKey") {
			continue
		}
		lifecycle, err := ssh.ParsePrivateKey(key)
		if err != nil || bytes.Equal(lifecycle.PublicKey().Marshal(), manager.Marshal()) {
			return false
		}
		checked = true
	}
	return checked
}

func (d cephInstall) prepare(ctx context.Context, s plan.Step) (cephJob, error) {
	engine.ReportCheck(ctx, engine.Storage, false)
	j, err := d.prepareScope(ctx)
	if err != nil {
		return j, err
	}
	c := j.layout.core
	spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	if d.resource == nil {
		ssh, err := d.secret(spec.Access.SSH.KeyPairRef)
		if err != nil {
			return j, err
		}
		if !independentManagerKey(ssh["ssh-publickey"], j.keys) {
			return j, errors.New("ceph.invalid: cannot verify independent manager SSH key")
		}
		admin, err := d.secret(spec.Access.Dashboard.AdminRef)
		if err != nil {
			return j, err
		}
		if string(admin["username"]) != "admin" || len(admin["password"]) == 0 {
			return j, unverifiedCeph
		}
		j.cluster = map[string][]byte{"clusterPrivateKey": ssh["ssh-privatekey"], "clusterPublicKey": ssh["ssh-publickey"], "dashboardPassword": admin["password"]}
		var certSHA string
		for _, binding := range spec.Orchestration.ServiceSecrets {
			if binding.ServiceRef == "mgmt-gateway" && binding.Part == "tls.crt" {
				tls, err := d.secret(binding.SecretRef)
				if err != nil {
					return j, err
				}
				cert, _ := pem.Decode(tls["tls.crt"])
				if cert == nil || cert.Type != "CERTIFICATE" {
					return j, unverifiedCeph
				}
				certSHA = fmt.Sprintf("%x", sha256.Sum256(cert.Bytes))
			}
		}
		j.units, err = d.units(j.layout, certSHA)
		if err != nil {
			return j, err
		}
	} else {
		u, err := d.resourceUnit(j.layout, *d.resource)
		if err != nil {
			return j, err
		}
		if sub, ok := d.resource.Spec.(*api.CephNVMeoFSubsystemSpec); ok {
			service, err := d.nvmeService(j.layout, sub.ServiceRef)
			if err != nil {
				return j, err
			}
			j.units = append(j.units, service)
		}
		j.units = append(j.units, u)
	}
	pinned := []any{c}
	for _, unit := range j.units {
		if _, err = d.unitSecrets(unit); err != nil {
			return j, err
		}
		pinned = append(pinned, unit.request)
	}
	j.pin = digest(pinned)
	return j, nil
}

func (d cephInstall) bindImages(ctx context.Context, j *cephJob, id string, spec *api.CephClusterSpec) error {
	routes := d.b.ImageSources[id]
	if len(routes) != 1 {
		return missingSource
	}
	for _, route := range routes[0].Attempts {
		login, err := d.cephRegistry(spec, route)
		if err != nil {
			return err
		}
		pin := func(image string) (string, error) {
			ref := route.Repository + "/" + image
			hash, err := login.Digest(ctx, ref)
			if err != nil {
				return "", err
			}
			name, _, _ := strings.Cut(ref, "@")
			if tag := strings.LastIndex(name, ":"); tag > strings.LastIndex(name, "/") {
				name = name[:tag]
			}
			return name + "@" + hash, nil
		}
		primary, err := pin(spec.Release.DaemonImage)
		if err != nil {
			continue
		}
		var additional []object
		for _, name := range slices.Sorted(maps.Keys(spec.AuxiliaryImages)) {
			ref, err := pin(spec.AuxiliaryImages[name])
			if err != nil {
				return missingSource
			}
			additional = append(additional, object{"name": name, "image": ref})
		}
		c := j.layout.core
		registry, _, _ := strings.Cut(primary, "/")
		c["registry"], c["image"] = registry, primary
		if login.Proxy != "" {
			c["registryProxy"] = login.Proxy
		}
		if len(additional) > 0 {
			c["auxiliary"] = additional
		}
		if route.TrustBundleRef != "" {
			c["registryTrustBundleRef"] = route.TrustBundleRef
			j.keys["registryCA"] = login.CA
		}
		if len(login.Username) == 0 || len(login.Password) == 0 {
			return missingSource
		}
		j.keys["registryJSON"], err = json.Marshal(object{"url": registry, "username": string(login.Username), "password": string(login.Password)})
		return err
	}
	return missingSource
}

func (d cephInstall) unitSecrets(u nativeUnit) (map[string][]byte, error) {
	parts := map[string][]byte{}
	for variable, b := range u.bindings {
		values, err := d.secret(b.ref)
		if err != nil {
			return nil, err
		}
		if (variable == "objectAccessKey" || variable == "objectSecretKey") && !fitsObjectKey(values[b.part]) {
			return nil, diagnostics.ErrUnfitValue
		}
		if len(values[b.part]) == 0 {
			return nil, unverifiedCeph
		}
		parts[variable] = values[b.part]
	}
	if u.output == "monitoring" {
		spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
		values, err := d.secret(spec.Access.MonitoringRef)
		if err != nil {
			return nil, err
		}
		if string(values["username"]) != "admin" || len(values["password"]) == 0 {
			return nil, unverifiedCeph
		}
		parts["monitoringPassword"] = values["password"]
	}
	return parts, nil
}
