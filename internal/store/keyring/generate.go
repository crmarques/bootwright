package keyring

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/fail"
)

// Generate makes the missing values of the named Secrets, an authority before what needs it. Specs holds every declared
// Secret by its name. It gives the names of what it made. A value that exists stays.
func (r Ring) Generate(specs map[string]Spec, secrets ...string) ([]string, error) {
	var made []string
	var visit func(string, int) error
	visit = func(secret string, depth int) error {
		name, spec := Name(secret), specs[secret]
		if len(spec.parts()) > 0 && len(r.Missing(name, spec)) == 0 {
			return nil
		}
		if _, exists := r[name]; exists {
			return invalid(name, "", "it has a value that does not fit its declaration, and that is never replaced")
		}
		if spec.Generate == nil || depth > 1 {
			return invalid(name, "", "its declaration does not say how to generate it")
		}
		refs := spec.Generate.AuthorityRefs
		if spec.Generate.IssuerRef != "" {
			refs = []string{spec.Generate.IssuerRef}
		}
		for _, ref := range refs {
			if err := visit(ref, depth+1); err != nil {
				return err
			}
		}
		parts, err := r.generate(spec)
		var known *fail.Error
		if err != nil && !errors.As(err, &known) {
			err = invalid(name, "", "it cannot be generated: %v", err)
		}
		if err != nil {
			return err
		}
		v, err := spec.check(name, parts)
		if err != nil {
			return err
		}
		v.From = Generated
		r[name] = v
		made = append(made, secret)
		return nil
	}
	for _, secret := range secrets {
		if err := visit(secret, 0); err != nil {
			return made, err
		}
	}
	return made, nil
}

func (r Ring) generate(spec Spec) (map[string][]byte, error) {
	g := spec.Generate
	switch spec.Type {
	case "token", "usernamePassword":
		if g.Bytes < 16 {
			return nil, errors.New("`bytes` is below 16")
		}
		random := make([]byte, g.Bytes)
		rand.Read(random)
		text := []byte(base64.RawURLEncoding.EncodeToString(random))
		if spec.Type == "token" {
			return map[string][]byte{"token": text}, nil
		}
		return map[string][]byte{"username": []byte(g.Username), "password": text}, nil
	case "caBundle":
		var bundle bytes.Buffer
		for _, ref := range g.AuthorityRefs {
			bundle.Write(r[Name(ref)].Parts["tls.crt"])
		}
		return map[string][]byte{"ca.crt": bundle.Bytes()}, nil
	case "tlsCertificate":
		return r.certificate(g)
	case "sshKeyPair":
		return sshKeyPair(g)
	}
	return nil, errors.New("no value of this type can be generated")
}

func (r Ring) certificate(g *Generate) (map[string][]byte, error) {
	if g.ValidityDays < 1 || g.CommonName == "" {
		return nil, errors.New("`validityDays` or `commonName` is missing")
	}
	// Real hardware controllers fetched media only from a server with a certificate of this type.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	cert := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: g.CommonName}, DNSNames: g.DNSNames,
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(0, 0, g.ValidityDays),
		BasicConstraintsValid: true, IsCA: g.Authority, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	for _, text := range g.IPAddresses {
		ip := net.ParseIP(text)
		if ip == nil {
			return nil, errors.New("an entry of `ipAddresses` is no address")
		}
		cert.IPAddresses = append(cert.IPAddresses, ip)
	}
	parts := map[string][]byte{}
	parent, signer := cert, crypto.PrivateKey(key)
	if g.Authority {
		cert.KeyUsage |= x509.KeyUsageCertSign | x509.KeyUsageCRLSign
		cert.MaxPathLenZero = g.IssuerRef != ""
	} else {
		cert.KeyUsage |= x509.KeyUsageKeyEncipherment // TLS 1.2 without a Diffie-Hellman exchange needs it
		cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	}
	if !g.Authority || g.IssuerRef != "" {
		authority := r[Name(g.IssuerRef)].Parts
		pair, err := tls.X509KeyPair(authority["tls.crt"], authority["tls.key"])
		if err != nil || !pair.Leaf.IsCA {
			return nil, errors.New("the Secret of `issuerRef` is no authority")
		}
		if pair.Leaf.Subject.String() == cert.Subject.String() {
			return nil, errors.New("`commonName` is the name of its authority, so the certificate looks as if it signed itself")
		}
		if g.Authority && pair.Leaf.MaxPathLenZero {
			return nil, errors.New("the authority of `issuerRef` cannot sign another authority: its certificate has the path length 0")
		}
		if !now.Before(pair.Leaf.NotAfter) {
			e := fail.New("secrets.expired", "the authority ended on %s", pair.Leaf.NotAfter.UTC().Format(time.DateOnly))
			e.Object = Name(g.IssuerRef)
			return nil, e
		}
		if cert.NotAfter.After(pair.Leaf.NotAfter) {
			cert.NotAfter = pair.Leaf.NotAfter
		}
		parent, signer = pair.Leaf, pair.PrivateKey
		parts["ca.crt"] = authority["tls.crt"]
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, key.Public(), signer)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	parts["tls.crt"] = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	parts["tls.key"] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	return parts, nil
}

func sshKeyPair(g *Generate) (map[string][]byte, error) {
	var key crypto.Signer
	var err error
	switch g.KeyType {
	case "ed25519":
		_, key, err = ed25519.GenerateKey(rand.Reader)
	case "rsa":
		key, err = rsa.GenerateKey(rand.Reader, 4096)
	case "ecdsaP256":
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		err = errors.New("`keyType` is unknown")
	}
	if err != nil {
		return nil, err
	}
	private, err := ssh.MarshalPrivateKey(key, g.Comment)
	if err != nil {
		return nil, err
	}
	public, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	line := bytes.TrimSuffix(ssh.MarshalAuthorizedKey(public), []byte("\n"))
	if g.Comment != "" {
		line = append(line, " "+g.Comment...)
	}
	return map[string][]byte{"ssh-privatekey": pem.EncodeToMemory(private), "ssh-publickey": append(line, '\n')}, nil
}
