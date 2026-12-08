//go:build linux && amd64

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

// contractClusterProduced leaves the administrator kubeconfig an installation
// writes, naming one cluster authority and principal, beside its other outputs.
func contractClusterProduced(t *testing.T, _ lifecycle.Execution, output string) secrets.Material {
	t.Helper()
	if output != agentinstall.KubeconfigOutput {
		return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("left by " + output)})
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "system:admin"}, NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<32, 0)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	value := "apiVersion: v1\nkind: Config\nclusters:\n- name: contract\n  cluster:\n    server: https://api.contract.test:6443\n    certificate-authority-data: QUFBQQ==\n" +
		"users:\n- name: admin\n  user:\n    client-certificate-data: " + certificate + "\n    client-key-data: c2VjcmV0\n"
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(value)})
}
