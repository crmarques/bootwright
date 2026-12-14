package workspace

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
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func value[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

func (k Keyring) Current(name string) Version {
	versions := k[name]
	if len(versions) == 0 {
		return Version{}
	}
	return versions[len(versions)-1]
}

func (k Keyring) generate(spec *api.SecretSpec) (map[string][]byte, error) {
	g := spec.Generate
	if g == nil {
		return nil, errors.New("secrets.missing")
	}
	switch spec.Type {
	case "token", "usernamePassword":
		random := make([]byte, value(g.Bytes, 32))
		rand.Read(random)
		token := []byte(base64.RawURLEncoding.EncodeToString(random))
		if spec.Type == "token" {
			return map[string][]byte{"token": token}, nil
		}
		return map[string][]byte{"username": []byte(value(g.Username, "admin")), "password": token}, nil
	case "tlsCertificate":
		return k.issue(g)
	case "caBundle":
		var bundle bytes.Buffer
		for _, name := range g.AuthorityRefs {
			cert := k.Current(name).Parts["tls.crt"]
			if len(cert) == 0 {
				return nil, errors.New("authority unavailable")
			}
			bundle.Write(cert)
		}
		return map[string][]byte{"ca.crt": bundle.Bytes()}, nil
	case "sshKeyPair":
		return sshPair(g)
	}
	return nil, errors.New("Secret type does not support generation")
}

func sshPair(g *api.SecretGeneration) (map[string][]byte, error) {
	var key crypto.Signer
	var err error
	switch value(g.KeyType, "ed25519") {
	case "ed25519":
		_, key, err = ed25519.GenerateKey(rand.Reader)
	case "rsa":
		key, err = rsa.GenerateKey(rand.Reader, 4096)
	case "ecdsaP256":
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "ecdsaP384":
		key, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	case "ecdsaP521":
		key, err = ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	default:
		return nil, errors.New("unsupported key type")
	}
	if err != nil {
		return nil, err
	}
	public, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	comment := value(g.Comment, "")
	private, err := ssh.MarshalPrivateKey(key, comment)
	if err != nil {
		return nil, err
	}
	line := ssh.MarshalAuthorizedKey(public)
	if comment != "" {
		line = append(bytes.TrimSuffix(line, []byte("\n")), []byte(" "+comment+"\n")...)
	}
	return map[string][]byte{"ssh-privatekey": pem.EncodeToMemory(private), "ssh-publickey": line}, nil
}

func (k Keyring) issue(g *api.SecretGeneration) (map[string][]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	cert := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: *g.CommonName}, DNSNames: g.DNSNames,
		NotBefore: now, NotAfter: now.AddDate(0, 0, value(g.ValidityDays, 3650)),
		IsCA: value(g.Authority, false), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	for _, v := range g.IPAddresses {
		ip := net.ParseIP(v)
		if ip == nil {
			return nil, errors.New("invalid certificate IP")
		}
		cert.IPAddresses = append(cert.IPAddresses, ip)
	}
	parent := cert
	var signer crypto.PrivateKey = key
	parts := map[string][]byte{}
	if cert.IsCA {
		cert.KeyUsage |= x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	} else {
		ca := k.Current(*g.IssuerRef).Parts
		pair, err := tls.X509KeyPair(ca["tls.crt"], ca["tls.key"])
		if err != nil {
			return nil, errors.New("issuer unavailable")
		}
		parent, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil || !parent.IsCA || now.Before(parent.NotBefore) || !now.Before(parent.NotAfter) {
			return nil, errors.New("issuer invalid")
		}
		signer = pair.PrivateKey
		parts["ca.crt"] = ca["tls.crt"]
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

func randomID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// Generate holds the keyring lock through verification and publication.
// A CA renewal and all affected consumers are published atomically.
func (c Context) Generate(objects []api.Object, names []string, renew, dry bool) ([]string, error) {
	unlock, err := c.lock("keyring", dry)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err = c.CheckReplacement(); err != nil {
		return nil, err
	}
	k, err := c.Keyring()
	if err != nil {
		return nil, err
	}
	state, err := c.Records()
	if err != nil {
		return nil, err
	}
	specs := map[string]*api.SecretSpec{}
	var order []string
	for _, o := range objects {
		if spec, ok := o.Spec.(*api.SecretSpec); ok && spec.Generate != nil {
			specs[o.Metadata.Name] = spec
			order = append(order, o.Metadata.Name)
		}
	}
	if len(names) == 0 {
		names = order
	}
	requested := map[string]bool{}
	for _, n := range names {
		if specs[n] == nil {
			return nil, fmt.Errorf("Secret/%s cannot be generated", n)
		}
		if !renew && k.Current(n).ID == "" && state.Records["Secret/"+n].Identity != "" {
			return nil, errors.New("recorded credential missing from keyring")
		}
		requested[n] = renew || k.Current(n).ID == ""
	}
	refs := func(g *api.SecretGeneration) []string {
		if g.IssuerRef != nil {
			return []string{*g.IssuerRef}
		}
		return g.AuthorityRefs
	}
	for _, n := range names {
		for _, ca := range refs(specs[n].Generate) {
			if k.Current(ca).ID == "" {
				requested[ca] = true
			}
		}
	}
	var changes []string
	for _, authority := range []bool{true, false} {
		for _, n := range order {
			spec := specs[n]
			if authority != value(spec.Generate.Authority, false) {
				continue
			}
			for _, ca := range refs(spec.Generate) {
				if requested[ca] {
					requested[n] = true
				}
			}
			if !requested[n] {
				continue
			}
			if k.Current(n).ID != "" && pinnedChange(state, n) {
				return nil, inUse
			}
			changes = append(changes, n)
			if dry {
				continue
			}
			parts, err := k.generate(spec)
			if err != nil {
				return nil, err
			}
			v, err := validatedVersion(spec, parts, "")
			if err != nil {
				return nil, err
			}
			k[n] = append(k[n], v)
		}
	}
	if len(changes) > 0 && !dry {
		err = c.save(k)
	}
	return changes, err
}
