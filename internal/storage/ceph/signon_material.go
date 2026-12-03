package ceph

import (
	"bytes"
	"context"
	"crypto/tls"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

const maxSignOnText = 4096

func (SignOnCapability) ProveBinding(ctx context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := DecodeSignOnRequest(block.Request)
	if err != nil {
		return err
	}
	leaves := map[string]string{}
	for _, binding := range r.Bindings {
		leaves[binding.Path] = binding.SecretRef
	}
	value := func(path string, part secrets.Part) ([]byte, error) {
		bound, found := material[leaves[path]]
		if !found {
			return nil, cephUnconfigured.Fail("the Secret "+leaves[path]+" CephSignOn "+r.Object+" binds is not bound to this apply", "")
		}
		data, _ := bound.Part(part)
		return data, nil
	}
	refuse := func(path, what, remedy string) error {
		return secrets.Refusal("part", "the Secret "+leaves[path]+" that CephSignOn "+r.Object+" binds as its "+what, contextName, leaves[path], remedy+", then apply again")
	}
	setValue := secrets.Command(contextName, "set") + " --name "
	client, err := value(cephcluster.SignOnClientSecret, secrets.ValuePart)
	if err != nil {
		return err
	}
	defer clear(client)
	if !signOnText(client) {
		return refuse(cephcluster.SignOnClientSecret, "OIDC client secret is not 1 to 4096 bytes of UTF-8 text without a NUL byte",
			"store the client secret the identity provider issued with "+setValue+leaves[cephcluster.SignOnClientSecret]+" --value-stdin")
	}
	cookie, err := value(cephcluster.SignOnCookieSecret, secrets.ValuePart)
	if err != nil {
		return err
	}
	defer clear(cookie)
	if !signOnText(cookie) || !SignOnCookieSecret(cookie) {
		return refuse(cephcluster.SignOnCookieSecret, "cookie secret is not 16, 24 or 32 bytes, counted after URL-safe base64 decoding when it decodes, which cephadm's oauth2-proxy admits",
			"store a cookie secret of 32 random letters and digits, or the URL-safe base64 of 32 random bytes, with "+setValue+leaves[cephcluster.SignOnCookieSecret]+" --value-stdin")
	}
	if ref, found := leaves[cephcluster.SignOnCertificate]; found {
		setPair := setValue + ref + " --certificate-file <path> --private-key-file <path>"
		certificate, _ := material[ref].Part(secrets.CertificatePart)
		key, _ := material[ref].Part(secrets.PrivateKeyPart)
		_, pairErr := tls.X509KeyPair(certificate, key)
		_, readable := boundLeaf(material[ref])
		clear(certificate)
		clear(key)
		if !readable || pairErr != nil {
			return refuse(cephcluster.SignOnCertificate, "serving certificate and key cannot be read, or the key does not match the certificate", "store a readable certificate and its own private key with "+setPair)
		}
	}
	if ref, found := leaves[signOnCABundle]; found {
		bundle, _ := material[ref].Part(secrets.CertificatePart)
		defer clear(bundle)
		if !parsedBundle(bundle) {
			return refuse(signOnCABundle, "identity provider trust bundle holds no PEM certificate block that parses, or a block that does not, or more than 64 KiB",
				"store the identity provider's CA certificates as PEM with "+setValue+ref)
		}
	}
	return nil
}

func signOnText(value []byte) bool {
	return len(value) > 0 && len(value) <= maxSignOnText && utf8.Valid(value) && !bytes.Contains(value, []byte{0})
}

func SignOnCookieSecret(value []byte) bool {
	length, decoded := lenientBase64Length(value)
	if !decoded {
		length = len(value)
	}
	for _, b := range value {
		if b >= 0x80 {
			return false
		}
	}
	return length == 16 || length == 24 || length == 32
}

func lenientBase64Length(value []byte) (int, bool) {
	quad, pads, length := 0, 0, 0
	padded, done := false, false
	for _, c := range value {
		if c == '=' {
			if quad >= 2 {
				padded, pads = true, pads+1
				done = done || quad+pads >= 4
			}
			continue
		}
		if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == '+' || c == '/') {
			continue
		}
		if padded {
			return 0, false
		}
		quad = (quad + 1) % 4
		if quad != 1 {
			length++
		}
	}
	return length, done || quad == 0
}
