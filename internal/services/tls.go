package services

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Credentials provides a single consistent keyring read per native call.
type Credentials func(certificate, login string) (map[string][]byte, map[string][]byte, error)

var PendingCredential = errors.New("secrets.missing")
var unfit = diagnostics.ErrUnfitValue

func labelLevel(unit string) string {
	digest := sha256.Sum256([]byte(unit))
	first := int(binary.BigEndian.Uint16(digest[:2])) % 1024
	second := int(binary.BigEndian.Uint16(digest[2:4])) % 1023
	if second >= first {
		second++
	}
	return fmt.Sprintf("s0:c%d,c%d", min(first, second), max(first, second))
}

func (d *Managed) servingMaterial(apply bool) (map[string][]byte, string, error) {
	if d.credentials == nil {
		return nil, "", unfit
	}
	ref := d.login
	if d.filling {
		ref = d.writer
	}
	cert, login, err := d.credentials(d.tls.SecretRef, ref)
	if err != nil {
		return nil, "", err
	}
	pair, err := tls.X509KeyPair(cert["tls.crt"], cert["tls.key"])
	if err != nil {
		return nil, "", unfit
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	now := time.Now()
	if err != nil || leaf.IsCA || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, "", unfit
	}
	for _, e := range d.endpoints {
		if leaf.VerifyHostname(e.Address) != nil {
			return nil, "", unfit
		}
	}
	if len(leaf.ExtKeyUsage) > 0 {
		allowed := false
		for _, usage := range leaf.ExtKeyUsage {
			if usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny {
				allowed = true
			}
		}
		if !allowed {
			return nil, "", unfit
		}
	}
	values := map[string][]byte{}
	if apply {
		values["certificate"] = cert["tls.crt"]
		values["privateKey"] = cert["tls.key"]
	}
	if ref != "" {
		user, password := login["username"], login["password"]
		if len(user) == 0 || len(password) == 0 || len(password) > 72 || !utf8.Valid(user) || !utf8.Valid(password) || bytes.ContainsAny(user, ":\r\n\x00") || bytes.ContainsAny(password, "\r\n\x00") {
			return nil, "", unfit
		}
		values["clientUsername"] = user
		values["clientPassword"] = password
		if apply {
			hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
			if err != nil {
				return nil, "", unfit
			}
			values["passwordFile"] = fmt.Appendf(nil, "%s:%s\n", user, hash)
		}
	}
	return values, fmt.Sprintf("%x", sha256.Sum256(leaf.Raw)), nil
}
