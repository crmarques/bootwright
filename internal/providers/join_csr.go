package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

var unapproved = diagnostics.ErrCSRNotApproved

const bootstrapper = "system:serviceaccount:openshift-machine-config-operator:node-bootstrapper"

type joinProof struct {
	MediaRemoved                                               bool
	Attempt, ClusterID, MachineIdentity, Hostname, ImageSHA256 string
	Role, Name, UID, Requester, KeySHA256                      string
	Checked, Expires                                           time.Time
}

func (p joinProof) current(now time.Time, expected joinProof) bool {
	return p.Attempt == expected.Attempt && p.ClusterID == expected.ClusterID && p.MachineIdentity == expected.MachineIdentity &&
		p.Hostname == expected.Hostname && p.ImageSHA256 == expected.ImageSHA256 && p.Role == expected.Role && (p.Role != "serving" || p.MediaRemoved) &&
		resourceSegment.MatchString(p.Name) && p.UID != "" && !now.Before(p.Checked) && now.Before(p.Expires) && p.Expires.Sub(p.Checked) <= 15*time.Minute
}

func (p joinProof) matches(o object, address string) bool {
	subject := "system:node:" + p.Hostname
	requester, signer, usage := bootstrapper, "kubernetes.io/kube-apiserver-client-kubelet", "client auth"
	serving := p.Role == "serving"
	if serving {
		requester, signer, usage = subject, "kubernetes.io/kubelet-serving", "server auth"
	} else if p.Role != "client" {
		return false
	}
	if uid(o) != p.UID || textField(o, "metadata.name") != p.Name || textField(o, "metadata.resourceVersion") == "" || p.Requester != requester ||
		textField(o, "spec.username") != requester || textField(o, "spec.signerName") != signer || metadata(o)["deletionTimestamp"] != nil ||
		condition(o, "Denied", "True", "") || condition(o, "Failed", "True", "") {
		return false
	}
	data, err := base64.StdEncoding.DecodeString(textField(o, "spec.request"))
	block, rest := pem.Decode(data)
	if err != nil || block == nil || block.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) != 0 {
		return false
	}
	req, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || req.CheckSignature() != nil || fmt.Sprintf("%x", sha256.Sum256(req.RawSubjectPublicKeyInfo)) != p.KeySHA256 ||
		req.Subject.CommonName != subject || !slices.Equal(req.Subject.Organization, []string{"system:nodes"}) || len(req.Subject.Names) != 2 ||
		len(req.EmailAddresses)+len(req.URIs) != 0 {
		return false
	}
	for _, ext := range req.Extensions {
		if !serving || ext.Id.String() != "2.5.29.17" || !expectedSANs(ext.Value, len(req.DNSNames)+len(req.IPAddresses)) {
			return false
		}
	}
	uses, _ := pathValue(o, "spec.usages").([]any)
	var names []string
	for _, u := range uses {
		v, _ := u.(string)
		names = append(names, v)
	}
	slices.Sort(names)
	expected := []string{"digital signature", usage}
	if req.PublicKeyAlgorithm == x509.RSA {
		expected = append(expected, "key encipherment")
	}
	slices.Sort(expected)
	if !slices.Equal(names, expected) {
		return false
	}
	if !serving {
		return len(req.DNSNames)+len(req.IPAddresses) == 0
	}
	return len(req.IPAddresses) == 1 && req.IPAddresses[0].Equal(net.ParseIP(address)) &&
		(len(req.DNSNames) == 0 || slices.Equal(req.DNSNames, []string{p.Hostname}))
}

// crypto/x509 ignores unrecognized GeneralName alternatives. Require the
// complete signed extension to consist of only the checked DNS and IP SANs.
func expectedSANs(data []byte, count int) bool {
	var names []asn1.RawValue
	rest, err := asn1.Unmarshal(data, &names)
	if err != nil || len(rest) != 0 || len(names) != count {
		return false
	}
	for _, name := range names {
		if name.Class != asn1.ClassContextSpecific || name.IsCompound || name.Tag != 2 && name.Tag != 7 {
			return false
		}
	}
	return true
}

// The authenticated API supplies the signer's result. Check the leaf
// belongs to this node and role before persisting the issuance receipt.
func (p joinProof) issued(csr object, address string, now time.Time) bool {
	data, err := base64.StdEncoding.DecodeString(textField(csr, "status.certificate"))
	data = bytes.TrimSpace(data)
	if err != nil || !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) {
		return false
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || cert.IsCA || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) ||
		fmt.Sprintf("%x", sha256.Sum256(cert.RawSubjectPublicKeyInfo)) != p.KeySHA256 ||
		cert.Subject.CommonName != "system:node:"+p.Hostname || !slices.Equal(cert.Subject.Organization, []string{"system:nodes"}) ||
		len(cert.Subject.Names) != 2 || len(cert.EmailAddresses)+len(cert.URIs)+len(cert.UnknownExtKeyUsage)+len(cert.UnhandledCriticalExtensions) != 0 {
		return false
	}
	for _, ext := range cert.Extensions {
		if ext.Id.String() == "2.5.29.17" && !expectedSANs(ext.Value, len(cert.DNSNames)+len(cert.IPAddresses)) {
			return false
		}
	}
	if p.Role == "client" {
		return len(cert.DNSNames)+len(cert.IPAddresses) == 0 && slices.Equal(cert.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	}
	return p.Role == "serving" && slices.Equal(cert.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) &&
		len(cert.IPAddresses) == 1 && cert.IPAddresses[0].Equal(net.ParseIP(address)) &&
		(len(cert.DNSNames) == 0 || slices.Equal(cert.DNSNames, []string{p.Hostname}))
}

// Never approve a list or select by subject. The API's approval subresource
// applies this exact UID and resourceVersion, even across a lost response.
func (d workerJoin) approve(ctx context.Context, c cluster, step string, expected joinProof) error {
	key := step + "/" + expected.Role
	saved, err := d.active.Outputs(key, expected.Attempt)
	if err != nil {
		return err
	}
	if len(saved) > 0 {
		if string(saved["binding"]) != digest(expected) || len(saved["uid"]) == 0 || len(saved["key"]) != 64 {
			return unapproved
		}
		return nil
	}
	var p joinProof
	file := filepath.Join("/etc/bootwright/joins", d.active.ID, expected.Attempt+"-"+expected.Role+".json")
	if protectedDocument(file, &p) != nil {
		return unapproved
	}
	return d.approveRequest(ctx, c, step, expected, p)
}

func (d workerJoin) approveRequest(ctx context.Context, c cluster, step string, expected, p joinProof) error {
	key := step + "/" + expected.Role
	if !p.current(time.Now(), expected) {
		return unapproved
	}
	ref := api.ResourceCheck{Kind: "CertificateSigningRequest", APIVersion: "certificates.k8s.io/v1", Name: p.Name}
	read := func() (object, error) {
		csr, err := c.get(ctx, ref)
		if err != nil || !p.matches(csr, d.node.net.Install) {
			return nil, unapproved
		}
		return csr, nil
	}
	csr, err := read()
	if err != nil {
		return err
	}
	id := map[string][]byte{"uid": []byte(p.UID), "key": []byte(p.KeySHA256), "binding": []byte(digest(expected))}
	if !condition(csr, "Approved", "True", "") {
		if pathValue(csr, "status.conditions") != nil || textField(csr, "status.certificate") != "" || !p.current(time.Now(), expected) {
			return unapproved
		}
		if err = d.active.SaveOutputs(key+"/intent", expected.Attempt, id); err != nil {
			return err
		}
		csr["status"] = object{"conditions": []object{{"type": "Approved", "status": "True", "reason": "VerifiedMachine", "message": "Verified worker enrollment", "lastUpdateTime": time.Now().UTC()}}}
		body, err := json.Marshal(csr)
		if err != nil {
			return unapproved
		}
		_, writeErr := c.Command(ctx, body, "replace", "--raw", "/apis/certificates.k8s.io/v1/certificatesigningrequests/"+p.Name+"/approval", "-f", "-")
		csr, err = read()
		if err != nil || !condition(csr, "Approved", "True", "") {
			return errors.Join(unapproved, writeErr)
		}
	}
	intent, err := d.active.Outputs(key+"/intent", expected.Attempt)
	if err != nil || digest(intent) != digest(id) || !p.issued(csr, d.node.net.Install, time.Now()) {
		return unapproved
	}
	return d.active.SaveOutputs(key, expected.Attempt, id)
}
