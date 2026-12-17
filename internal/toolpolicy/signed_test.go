package toolpolicy

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/toolpolicy/signertest"
)

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func code(err error) string {
	for ; err != nil; err = errors.Unwrap(err) {
		if c, ok := diagnostics.Carried(err); ok {
			return c
		}
	}
	return ""
}

func spaced(fpr string) string {
	var parts []string
	for i := 0; i < len(fpr); i += 4 {
		parts = append(parts, strings.ToLower(fpr[i:i+4]))
	}
	return strings.Join(parts, " ")
}

// Proves: CONTROLLER-47, CONTROLLER-49, TRUST-47, TRUST-48, TRUST-49, CONTROLLER-S21, TRUST-S18, TRUST-S19
func TestSignedDownloads(t *testing.T) {
	signertest.Require(t)
	ctx := t.Context()
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	other := signertest.New(t, "Other <other@example.com>", signertest.Options{})

	t.Run("inspect", func(t *testing.T) {
		k, err := Inspect(ctx, vendor.Armored)
		if err != nil || k.Fingerprint != vendor.Fingerprint || k.Algorithm != "EDDSA" || len(k.UserIDs) != 1 || k.Created.IsZero() {
			t.Fatalf("Inspect = %+v, %v", k, err)
		}
		if fpr, err := MatchFingerprint(spaced(vendor.Fingerprint), k); err != nil || fpr != vendor.Fingerprint {
			t.Fatalf("the spaced lower-case fingerprint was refused: %v", err)
		}
		for _, typed := range []string{vendor.Fingerprint[32:], vendor.Fingerprint[24:], vendor.Fingerprint[:39] + "0", vendor.Fingerprint[:39] + "1"} {
			if typed == vendor.Fingerprint {
				continue
			}
			_, err := MatchFingerprint(typed, k)
			if code(err) != "trust.signer-fingerprint-mismatch" || strings.Contains(err.Error(), vendor.Fingerprint) {
				t.Fatalf("MatchFingerprint(%s) = %v", typed, err)
			}
		}
	})

	t.Run("refused keys", func(t *testing.T) {
		expired := signertest.New(t, "Expired <expired@example.com>", signertest.Options{Expired: true})
		revoked := signertest.New(t, "Revoked <revoked@example.com>", signertest.Options{})
		revoked.Revoke()
		certOnly := signertest.New(t, "Certify <cert@example.com>", signertest.Options{CannotSign: true})
		for name, c := range map[string]struct {
			key    []byte
			reason string
		}{
			"no key":        {[]byte("hello"), "not one ASCII-armored"},
			"secret key":    {vendor.Secret(), "secret key material"},
			"two keys":      {vendor.Both(other), "more than one primary key"},
			"expired key":   {expired.Armored, "expired on 2020-01-02"},
			"revoked key":   {revoked.Armored, "revoked"},
			"cannot sign":   {certOnly.Armored, "can sign"},
			"empty packets": {signertest.Armor([]byte{0xb4, 0x00}), "no public key"},
		} {
			_, err := Inspect(ctx, c.key)
			if code(err) != "trust.signer-key-refused" || !strings.Contains(err.Error(), c.reason) {
				t.Errorf("%s: Inspect = %v", name, err)
			}
		}
	})

	t.Run("unsupported algorithm", func(t *testing.T) {
		v4 := append([]byte{0xc6, 0x0a, 0x04, 0x65, 0x00, 0x00, 0x00, 30}, bytes.Repeat([]byte{0x01}, 4)...)
		v6 := append([]byte{0xc6, 0x0e, 0x06, 0x65, 0x00, 0x00, 0x00, 27, 0x00, 0x00, 0x00, 0x04}, bytes.Repeat([]byte{0x01}, 4)...)
		for name, packet := range map[string][]byte{"post-quantum": v4, "v6 Ed25519": v6} {
			if _, err := Inspect(ctx, signertest.Armor(packet)); code(err) != "trust.signer-key-unsupported" {
				t.Errorf("%s: Inspect = %v", name, err)
			}
		}
	})

	list := []byte(strings.Repeat("a", 64) + "  openshift-client-linux-4.22.23.tar.gz\n" + strings.Repeat("b", 64) + " *openshift-install-linux-4.22.23.tar.gz\n")
	signature := vendor.Sign(list)

	t.Run("verify", func(t *testing.T) {
		if err := VerifyBytes(ctx, vendor.Armored, vendor.Fingerprint, signature, list); err != nil {
			t.Fatal(err)
		}
		subkey := signertest.New(t, "Subkey <subkey@example.com>", signertest.Options{SigningSubkey: true})
		if err := VerifyBytes(ctx, subkey.Armored, subkey.Fingerprint, subkey.Sign(list), list); err != nil {
			t.Fatalf("a signature by the signing subkey was refused: %v", err)
		}
		expired := signertest.New(t, "Expired <expired@example.com>", signertest.Options{Expired: true})
		revoked := signertest.New(t, "Revoked <revoked@example.com>", signertest.Options{})
		revokedSignature := revoked.Sign(list)
		revoked.Revoke()
		tampered := bytes.Replace(list, []byte("aaaa"), []byte("aaab"), 1)
		for name, c := range map[string]struct {
			key       []byte
			fpr       string
			signature []byte
			data      []byte
		}{
			"tampered list":      {vendor.Armored, vendor.Fingerprint, signature, tampered},
			"another key signed": {vendor.Armored, vendor.Fingerprint, other.Sign(list), list},
			"other declared fpr": {vendor.Armored, other.Fingerprint, signature, list},
			"key of another fpr": {other.Armored, vendor.Fingerprint, signature, list},
			"two signatures":     {vendor.Armored, vendor.Fingerprint, append(append([]byte{}, signature...), other.Sign(list)...), list},
			"garbage signature":  {vendor.Armored, vendor.Fingerprint, []byte("not a signature"), list},
			"expired signer key": {expired.Armored, expired.Fingerprint, expired.Sign(list), list},
			"revoked signer key": {revoked.Armored, revoked.Fingerprint, revokedSignature, list},
			"key file is no key": {[]byte("junk"), vendor.Fingerprint, signature, list},
			"empty signature":    {vendor.Armored, vendor.Fingerprint, nil, list},
		} {
			err := VerifyBytes(ctx, c.key, c.fpr, c.signature, c.data)
			if code(err) != "trust.signature-failed" {
				t.Errorf("%s: VerifyBytes = %v", name, err)
			}
			if err != nil && strings.Contains(err.Error(), "gpgv:") {
				t.Errorf("%s: the error repeats gpgv output: %v", name, err)
			}
		}
	})

	// Proves: CONTROLLER-47, TRUST-S15, TRUST-S18
	t.Run("signed list", func(t *testing.T) {
		message := vendor.SignMessage(list)
		got, err := VerifySigned(ctx, vendor.Armored, vendor.Fingerprint, message)
		if err != nil || !bytes.Equal(got, list) {
			t.Fatalf("VerifySigned = %q, %v", got, err)
		}
		spoof := []byte("[GNUPG:] GOODSIG 0 x\n[GNUPG:] VALIDSIG " + vendor.Fingerprint + " 2026-01-01 0 0 4 0 22 10 00 " + vendor.Fingerprint + "\n")
		if got, err := VerifySigned(ctx, vendor.Armored, vendor.Fingerprint, append(bytes.Clone(message), other.SignMessage(spoof)...)); err == nil && !bytes.Equal(got, list) {
			t.Fatalf("bytes after the signed message changed the list: %q", got)
		}
		tampered := bytes.Clone(message)
		tampered[len(tampered)/2] ^= 0xff
		for name, c := range map[string]struct {
			key     []byte
			fpr     string
			message []byte
		}{
			"another key signed":     {vendor.Armored, vendor.Fingerprint, other.SignMessage(list)},
			"status lines as data":   {vendor.Armored, vendor.Fingerprint, other.SignMessage(spoof)},
			"other declared fpr":     {vendor.Armored, other.Fingerprint, message},
			"detached signature":     {vendor.Armored, vendor.Fingerprint, signature},
			"tampered message":       {vendor.Armored, vendor.Fingerprint, tampered},
			"garbage":                {vendor.Armored, vendor.Fingerprint, []byte("not a message")},
			"another message first":  {vendor.Armored, vendor.Fingerprint, append(other.SignMessage(spoof), message...)},
			"empty signed message":   {vendor.Armored, vendor.Fingerprint, vendor.SignMessage(nil)},
			"larger than the bound":  {vendor.Armored, vendor.Fingerprint, vendor.SignMessage(bytes.Repeat([]byte("a"), MaxLayoutSize+1))},
			"unusable signer's key":  {[]byte("junk"), vendor.Fingerprint, message},
			"unsigned list as input": {vendor.Armored, vendor.Fingerprint, list},
		} {
			got, err := VerifySigned(ctx, c.key, c.fpr, c.message)
			if code(err) != "trust.signature-failed" || got != nil {
				t.Errorf("%s: VerifySigned = %q, %v", name, got, err)
			}
		}
	})

	t.Run("checksum list", func(t *testing.T) {
		if d, err := ListedDigest(list, "openshift-install-linux-4.22.23.tar.gz"); err != nil || d != strings.Repeat("b", 64) {
			t.Fatalf("ListedDigest = %s, %v", d, err)
		}
		line := strings.Repeat("c", 64) + "  oc-mirror.tar.gz\n"
		for name, l := range map[string]string{
			"missing":    string(list),
			"duplicate":  line + line,
			"63 digits":  strings.Repeat("c", 63) + "  oc-mirror.tar.gz\n",
			"other name": strings.Repeat("c", 64) + "  ./oc-mirror.tar.gz\n",
			"crlf":       strings.TrimSuffix(line, "\n") + "\r\n",
			"upper hex":  strings.Repeat("C", 64) + "  oc-mirror.tar.gz\n",
			"bsd format": "SHA256 (oc-mirror.tar.gz) = " + strings.Repeat("c", 64) + "\n",
			"one space":  strings.Repeat("c", 64) + " oc-mirror.tar.gz\n",
			"junk line":  line + "junk\n",
		} {
			if _, err := ListedDigest([]byte(l), "oc-mirror.tar.gz"); code(err) != "trust.signature-failed" {
				t.Errorf("%s: ListedDigest = %v", name, err)
			}
		}
	})

	t.Run("recheck", func(t *testing.T) {
		policy := Policy{
			Signers: map[string]Signer{"redhat": {KeyFile: KeyFile("redhat"), Fingerprint: vendor.Fingerprint, Tools: []string{"openshift-clients"}, Origins: []string{"mirror.openshift.com"}, ChecksumList: &ChecksumList{File: "sha256sum.txt", Signature: "sha256sum.txt.gpg"}}},
			keys:    map[string][]byte{"redhat": vendor.Armored},
		}
		p := SignedProvenance("redhat", policy.Signers["redhat"], "openshift-client-linux-4.22.23.tar.gz", []Fetched{{Origin: "mirror.openshift.com", Path: "/pub/openshift-v4/x86_64/clients/ocp/4.22.23/sha256sum.txt"}}, list, signature)
		digest := strings.Repeat("a", 64)
		if note, err := p.Recheck(ctx, policy, "", "", digest, ""); note != "" || err != nil {
			t.Fatalf("Recheck = %q, %v", note, err)
		}
		changedSig := p
		changedSig.Signature = bytes.Replace(signature, []byte("A"), []byte("B"), 1)
		if _, err := changedSig.Recheck(ctx, policy, "", "", digest, ""); code(err) != "trust.provenance-changed" {
			t.Fatalf("a changed signature: %v", err)
		}
		resigned := changedSig
		resigned.Signature = other.Sign(list)
		resigned.SignatureSHA256 = digestOf(resigned.Signature)
		if _, err := resigned.Recheck(ctx, policy, "", "", digest, ""); code(err) != "trust.provenance-changed" {
			t.Fatalf("a signature by another key: %v", err)
		}
		if _, err := p.Recheck(ctx, policy, "", "", strings.Repeat("d", 64), ""); code(err) != "trust.provenance-changed" {
			t.Fatalf("a list that no longer names the entry's digest: %v", err)
		}
		if note, err := p.Recheck(ctx, Policy{}, "", "", digest, ""); err != nil || !strings.Contains(note, "can no longer be checked") {
			t.Fatalf("a removed signer: %q, %v", note, err)
		}
		missing := Policy{Signers: policy.Signers, broken: map[string]string{"redhat": "its key file is missing"}}
		if note, err := p.Recheck(ctx, missing, "", "", digest, ""); err != nil || !strings.Contains(note, "is missing") {
			t.Fatalf("an unusable key file: %q, %v", note, err)
		}

		expired := signertest.New(t, "Expired <expired@example.com>", signertest.Options{Expired: true})
		old := SignedProvenance("old", Signer{Fingerprint: expired.Fingerprint, ChecksumList: &ChecksumList{}}, p.File, nil, list, expired.Sign(list))
		withExpired := Policy{Signers: map[string]Signer{"old": {Fingerprint: expired.Fingerprint}}, keys: map[string][]byte{"old": expired.Armored}}
		if note, err := old.Recheck(ctx, withExpired, "", "", digest, ""); err != nil || !strings.Contains(note, "expired") {
			t.Fatalf("an expired signer: %q, %v", note, err)
		}

		redhat := Signer{Fingerprint: vendor.Fingerprint, SignedList: &SignedList{File: "sha256sum.txt.gpg"}}
		message := vendor.SignMessage(list)
		signed := SignedProvenance("redhat", redhat, p.File, nil, list, message)
		signedPolicy := Policy{Signers: map[string]Signer{"redhat": redhat}, keys: map[string][]byte{"redhat": vendor.Armored}}
		if signed.Layout != LayoutSignedList || !signed.Valid() {
			t.Fatalf("signed-list provenance = %+v", signed.Summary())
		}
		if note, err := signed.Recheck(ctx, signedPolicy, "", "", digest, ""); note != "" || err != nil {
			t.Fatalf("signed-list Recheck = %q, %v", note, err)
		}
		swapped := signed
		swapped.ChecksumList = bytes.Replace(list, []byte("aaaa"), []byte("aaab"), 1)
		swapped.ChecksumListSHA256 = digestOf(swapped.ChecksumList)
		if _, err := swapped.Recheck(ctx, signedPolicy, "", "", strings.Replace(digest, "aaaa", "aaab", 1), ""); code(err) != "trust.provenance-changed" {
			t.Fatalf("a recorded list the message does not hold: %v", err)
		}

		content := filepath.Join(t.TempDir(), "helm.tar.gz")
		if err := os.WriteFile(content, []byte("helm archive"), 0600); err != nil {
			t.Fatal(err)
		}
		helm := Signer{Fingerprint: vendor.Fingerprint, PerFile: &PerFile{Suffix: ".asc"}}
		perFile := SignedProvenance("helm", helm, "helm-v4.3.3-linux-amd64.tar.gz", nil, nil, vendor.Sign([]byte("helm archive")))
		helmPolicy := Policy{Signers: map[string]Signer{"helm": helm}, keys: map[string][]byte{"helm": vendor.Armored}}
		if note, err := perFile.Recheck(ctx, helmPolicy, "", "", "", content); note != "" || err != nil {
			t.Fatalf("per-file Recheck = %q, %v", note, err)
		}
		if err := os.WriteFile(content, []byte("other archive"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := perFile.Recheck(ctx, helmPolicy, "", "", "", content); code(err) != "trust.provenance-changed" {
			t.Fatalf("changed content: %v", err)
		}
	})
}

// Proves: CONTROLLER-47
func TestValidSignatureStatus(t *testing.T) {
	const fpr = "A1B2C3D4E5F60718293A4B5C6D7E8F9001122334"
	line := func(hash string) string {
		return "[GNUPG:] VALIDSIG " + fpr + " 2026-12-17 1797465600 0 4 0 22 " + hash + " 00 " + fpr + "\n"
	}
	if !validSignature("[GNUPG:] GOODSIG 0 x\n"+line("8"), fpr) || !validSignature(line("10"), fpr) {
		t.Fatal("a SHA-256 or SHA-512 signature was refused")
	}
	for name, hash := range map[string]string{"MD5": "1", "SHA-1": "2", "RIPEMD-160": "3"} {
		if validSignature(line(hash), fpr) {
			t.Errorf("a %s signature was accepted", name)
		}
	}
	if validSignature(line("8")+line("8"), fpr) || validSignature(line("8")+"[GNUPG:] EXPKEYSIG 0 x\n", fpr) {
		t.Fatal("two signatures or an expired key were accepted")
	}
}

// splitPackets cuts an OpenPGP packet sequence into whole packets.
func splitPackets(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) > 0 {
		_, body := firstPacket(data)
		if body == nil {
			t.Fatalf("cannot split packets at %x", data[:min(8, len(data))])
		}
		end := len(data) - len(data[bytes.Index(data, body)+len(body):])
		out = append(out, data[:end])
		data = data[end:]
	}
	return out
}

func packetTag(p []byte) int {
	tag, _ := firstPacket(p)
	return tag
}

// Proves: CONTROLLER-47, TRUST-47
func TestSignatureShapesAndSubkeys(t *testing.T) {
	signertest.Require(t)
	ctx := t.Context()
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	list := []byte(strings.Repeat("a", 64) + "  openshift-client-linux-4.22.23.tar.gz\n")

	t.Run("an inline or cleartext message is no detached signature", func(t *testing.T) {
		for name, message := range map[string][]byte{"inline": vendor.SignMessage(list), "cleartext": vendor.ClearSign(list)} {
			if err := VerifyBytes(ctx, vendor.Armored, vendor.Fingerprint, message, list); code(err) != "trust.signature-failed" || !strings.Contains(err.Error(), "gpgv reports") {
				t.Errorf("%s message as a detached signature over the list: %v", name, err)
			}
			if err := VerifyBytes(ctx, vendor.Armored, vendor.Fingerprint, message, []byte("other bytes")); code(err) != "trust.signature-failed" {
				t.Errorf("%s message approved bytes it does not hold: %v", name, err)
			}
		}
	})

	t.Run("an expired or revoked signing subkey", func(t *testing.T) {
		// A second, valid signing subkey keeps the key usable, so gpgv, not
		// the key inspection, must refuse the old subkey's signature.
		byGpgv := func(name string, err error) {
			t.Helper()
			if code(err) != "trust.signature-failed" || !strings.Contains(err.Error(), "gpgv reports no good signature") {
				t.Errorf("a signature by %s subkey: %v", name, err)
			}
		}
		expired := signertest.New(t, "Expired Subkey <expired@example.com>", signertest.Options{ExpiredSubkey: true})
		signature := expired.Sign(list)
		if err := VerifyBytes(ctx, expired.Armored, expired.Fingerprint, signature, list); code(err) != "trust.signature-failed" || !strings.Contains(err.Error(), "no longer one usable signing key") {
			t.Errorf("a key whose only signing subkey expired: %v", err)
		}
		expired.AddSigningSubkey()
		byGpgv("an expired", VerifyBytes(ctx, expired.Armored, expired.Fingerprint, signature, list))
		revoked := signertest.New(t, "Revoked Subkey <revoked@example.com>", signertest.Options{SigningSubkey: true})
		signature = revoked.Sign(list)
		if err := VerifyBytes(ctx, revoked.Armored, revoked.Fingerprint, signature, list); err != nil {
			t.Fatalf("the subkey signature before revocation: %v", err)
		}
		revoked.RevokeSubkey()
		revoked.AddSigningSubkey()
		byGpgv("a revoked", VerifyBytes(ctx, revoked.Armored, revoked.Fingerprint, signature, list))
	})

	t.Run("a subkey appended without a binding by the declared key", func(t *testing.T) {
		attacker := signertest.New(t, "Attacker <attacker@example.com>", signertest.Options{SigningSubkey: true})
		var subkey, binding []byte
		for i, p := range splitPackets(t, attacker.Binary()) {
			if packetTag(p) == 14 {
				subkey = p
				if rest := splitPackets(t, attacker.Binary())[i+1:]; len(rest) > 0 && packetTag(rest[0]) == 2 {
					binding = rest[0]
				}
			}
		}
		if subkey == nil || binding == nil {
			t.Fatal("the attacker key has no bound subkey")
		}
		signature := attacker.Sign(list)
		for name, extra := range map[string][]byte{"unbound": subkey, "bound to another primary": append(bytes.Clone(subkey), binding...)} {
			key := signertest.Armor(append(vendor.Binary(), extra...))
			if err := VerifyBytes(ctx, key, vendor.Fingerprint, signature, list); code(err) != "trust.signature-failed" || !strings.Contains(err.Error(), "gpgv reports") {
				t.Errorf("%s subkey signed for the declared key: %v", name, err)
			}
		}
	})

	t.Run("unsigned literal data after a signed list", func(t *testing.T) {
		extra := []byte(strings.Repeat("b", 64) + "  oc-mirror.tar.gz\n")
		literal := append([]byte{0xcb, byte(6 + len(extra)), byte(98), 0, 0, 0, 0, 0}, extra...)
		got, err := VerifySigned(ctx, vendor.Armored, vendor.Fingerprint, append(vendor.SignMessage(list), literal...))
		if err == nil && !bytes.Equal(got, list) {
			t.Fatalf("trailing unsigned data joined the signed list: %q", got)
		}
		if err != nil && code(err) != "trust.signature-failed" {
			t.Fatalf("%v", err)
		}
	})
}
