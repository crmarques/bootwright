package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

var missingSource = errors.New("compatibility.source-unknown")

type imageSource interface {
	Files(context.Context, string, func(string) bool) (map[string][]byte, error)
}

// Follow the admitted catalog's own bundle and related image descriptors.
// A matching live ConfigMap is only a comparison, never a script source.
func exportScript(ctx context.Context, src imageSource, catalog, csv string) ([]byte, error) {
	if !strings.HasPrefix(catalog, "icr.io/cpopen/isf-data-foundation-catalog@sha256:") || !strings.HasPrefix(csv, "odf-operator.v") {
		return nil, missingSource
	}
	docs, err := src.Files(ctx, catalog, func(name string) bool {
		return strings.Contains("/"+name, "/odf-operator/") && slices.Contains([]string{".json", ".yaml", ".yml"}, path.Ext(name))
	})
	if err != nil {
		return nil, err
	}
	candidates := map[string]bool{}
	var bundle string
	for name, raw := range docs {
		yamlDocs := yaml.NewDecoder(bytes.NewReader(raw))
		jsonDocs := json.NewDecoder(bytes.NewReader(raw))
		for {
			var doc struct {
				Schema, Name, Package, Image string
				Related                      []struct{ Image string } `json:"relatedImages" yaml:"relatedImages"`
			}
			if path.Ext(name) == ".json" {
				err = jsonDocs.Decode(&doc)
			} else {
				err = yamlDocs.Decode(&doc)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, missingSource
			}
			if doc.Schema != "olm.bundle" || doc.Name != csv || doc.Package != "odf-operator" {
				continue
			}
			if bundle != "" || !strings.Contains(doc.Image, "@sha256:") {
				return nil, missingSource
			}
			bundle = doc.Image
			for _, ref := range doc.Related {
				image, _, ok := strings.Cut(ref.Image, "@sha256:")
				if ok && strings.HasPrefix(image, "icr.io/") && (strings.Contains(path.Base(image), "rook-ceph-operator") || strings.Contains(path.Base(image), "ocs-operator")) {
					candidates[ref.Image] = true
				}
			}
		}
	}
	if bundle == "" || len(candidates) == 0 || len(candidates) > 4 {
		return nil, missingSource
	}
	var result []byte
	for image := range candidates {
		files, err := src.Files(ctx, image, func(name string) bool { return path.Base(name) == "create-external-cluster-resources.py" })
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if len(file) == 0 || len(result) > 0 && !bytes.Equal(file, result) {
				return nil, missingSource
			}
			result = file
		}
	}
	if len(result) == 0 {
		return nil, missingSource
	}
	return result, nil
}

func (d *playStep) vendor(ctx context.Context, c cluster) ([]byte, error) {
	const ns = "openshift-storage"
	if d.step.Ansible.VendorScript != "rook-ceph-external-cluster-script-config" || d.run.Binding.Addon.Name != "fdf-external-ceph" {
		return nil, missingSource
	}
	id := d.binding.ID() + "/operator"
	s, ok := d.steps[id]
	if !ok {
		return nil, missingSource
	}
	prior, err := d.active.Records()
	if err != nil {
		return nil, err
	}
	if rec := prior.Records[id]; rec.Outcome != "done" || rec.Request != s.Request {
		return nil, engine.AwaitingInput
	}
	operator, err := d.runtime.packageStep(s)
	if err != nil {
		return nil, err
	}
	set, err := operator.resources(ctx, s, prior.Records[id])
	if err != nil {
		return nil, err
	}
	if len(set.approvals) != 1 || set.c.id != c.id {
		return nil, missingSource
	}
	target := set.approvals[0]
	if target.subscription.Name != "odf-operator" || target.subscription.Namespace != ns || target.image == "" {
		return nil, missingSource
	}
	if err := c.subscription(ctx, target, false); err != nil {
		return nil, err
	}
	cfg, err := c.get(ctx, api.ResourceCheck{Kind: "ConfigMap", APIVersion: "v1", Name: d.step.Ansible.VendorScript, Namespace: ns})
	if err != nil {
		return nil, err
	}
	actual, err := base64.StdEncoding.DecodeString(textField(cfg, "data.script"))
	if err != nil || len(actual) == 0 {
		return nil, missingSource
	}
	login, err := d.runtime.catalogLogin(target.image)
	if err != nil {
		return nil, err
	}
	verified, err := exportScript(ctx, login, target.image, target.csv)
	if err != nil || !bytes.Equal(verified, actual) {
		return nil, missingSource
	}
	return verified, nil
}

// The pinned catalog and accepted related images share icr.io. No
// entitlement for another registry is forwarded to this public endpoint.
func (p *runtime) catalogLogin(image string) (runner.RegistryLogin, error) {
	var login runner.RegistryLogin
	if !strings.HasPrefix(image, "icr.io/") {
		return login, missingSource
	}
	for _, obj := range p.b.Objects {
		m, ok := obj.Spec.(*api.MachineSpec)
		if !ok || m.Access == nil || m.Access.Local == nil {
			continue
		}
		proxy, err := p.imageProxy(m.EgressProfileRef, "https://"+image)
		if err != nil {
			return login, err
		}
		login.Proxy = proxy
		break
	}
	return login, nil
}

func (p *runtime) registry(route api.PullLocation) (runner.RegistryLogin, error) {
	var login runner.RegistryLogin
	if route.Verification != "verified" {
		return login, missingSource
	}
	if route.CredentialsRef != "" {
		parts, err := p.secret(route.CredentialsRef)
		if err != nil {
			return login, err
		}
		login.Username, login.Password = parts["username"], parts["password"]
		if raw := parts[".dockerconfigjson"]; len(raw) > 0 {
			// Keep the selected endpoint's entry only. The same secret may
			// contain credentials for other, unrelated registries.
			var config struct {
				Auths map[string]struct{ Auth string }
			}
			if json.Unmarshal(raw, &config) != nil {
				return login, missingSource
			}
			host, _, _ := strings.Cut(route.Repository, "/")
			data, err := base64.StdEncoding.Strict().DecodeString(config.Auths[host].Auth)
			if err != nil || bytes.ContainsAny(data, "\x00\r\n") {
				return login, missingSource
			}
			var found bool
			login.Username, login.Password, found = bytes.Cut(data, []byte(":"))
			if !found {
				return login, missingSource
			}
		}
		if len(login.Username) == 0 || len(login.Password) == 0 {
			return login, missingSource
		}
	}
	if route.TrustBundleRef != "" {
		parts, err := p.secret(route.TrustBundleRef)
		if err != nil {
			return login, err
		}
		login.CA = parts["ca.crt"]
		if len(login.CA) == 0 {
			return login, missingSource
		}
	}
	return login, nil
}

func (p *runtime) cephImage(ctx context.Context, id, fsid string, release api.CephRelease) (api.CephImageEvidence, error) {
	var proof api.CephImageEvidence
	routes := p.b.ImageSources[id]
	end := strings.IndexAny(release.DaemonImage, ":@")
	if len(routes) != 1 || end <= 0 {
		return proof, missingSource
	}
	spec, ok := p.index[id].Spec.(*api.CephClusterSpec)
	if !ok {
		return proof, missingSource
	}
	route := routes[0]
	name := release.DaemonImage[:end]
	proof = api.CephImageEvidence{Release: release, FSID: fsid, CanonicalRepository: route.Origin + "/" + name, VerifiedRepositories: map[string]string{}}
	for _, location := range route.Attempts {
		login, err := p.cephRegistry(spec, location)
		if err != nil {
			return proof, err
		}
		ref := location.Repository + "/" + release.DaemonImage
		sum, err := login.Digest(ctx, ref)
		if err != nil {
			continue
		}
		if proof.Digest != "" && proof.Digest != sum {
			return proof, missingSource
		}
		proof.Digest = sum
		proof.VerifiedRepositories[location.Repository+"/"+name] = sum
	}
	if proof.Digest == "" {
		return proof, missingSource
	}
	return proof, nil
}

func (d *playStep) hop(ctx context.Context, j *runner.PackageJob) error {
	fsid, ok := j.Target["fsid"].(string)
	if !ok || fsid == "" {
		return unverifiedCeph
	}
	var pair []api.CephImageEvidence
	for _, key := range []string{"from", "to"} {
		data, err := json.Marshal(j.Values[key])
		var release api.CephRelease
		if err != nil || json.Unmarshal(data, &release) != nil {
			return missingSource
		}
		proof, err := d.cephImage(ctx, d.run.Target.Identity(), fsid, release)
		if err != nil {
			return err
		}
		pair = append(pair, proof)
	}
	values, err := d.b.PinCephUpgrade(d.binding.ID(), fsid, pair[0], pair[1])
	if err != nil {
		return err
	}
	for k, v := range values {
		j.Values[k] = v
	}
	return nil
}

func inventory(rec engine.Record) ([]string, []string, error) {
	var all, core []string
	for _, r := range rec.Receipts {
		if r.Kind != "CephDaemon" && r.Kind != "CephAuxiliary" {
			continue
		}
		if r.Basis != rec.Identity || r.Name == "" || r.UID == "" || slices.Contains(all, r.Name) {
			return nil, nil, unverifiedCeph
		}
		all = append(all, r.Name)
		if r.Kind == "CephDaemon" {
			core = append(core, r.Name)
		}
	}
	if len(core) == 0 {
		return nil, nil, fmt.Errorf("%w: missing recorded daemon inventory", unverifiedCeph)
	}
	slices.Sort(all)
	slices.Sort(core)
	return all, core, nil
}

func playPin(j runner.PackageJob) string {
	if j.VendorScript != nil {
		return digest(j.VendorScript)
	}
	if j.Package.Ref.Name == "ceph-upgrade" {
		return digest([]any{j.Target, j.Values})
	}
	return ""
}

func verifyAttempt(r engine.Record, pin string) error {
	if pin != "" && r.ApprovedPin != "" && r.ApprovedPin != pin {
		return errors.New("apply.pending-object: pinned release changed")
	}
	return nil
}
