package workspace

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/trust"
)

func TestRecovery(t *testing.T) {
	ctx := t.Context()
	s := Store{Root: t.TempDir(), Account: "operator"}
	c, err := s.Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := trust.ParseAuthorizedKey(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(wire))))
	if err != nil {
		t.Fatal(err)
	}
	pin := trust.Record{Machine: "node", Address: "node.example.test", Port: 22, KeyType: hostKey.Type, PublicKey: hostKey.PublicKey, Fingerprint: hostKey.Fingerprint(), Source: trust.SourceEnrollment}
	if err = c.SaveHosts(trust.Store{Hosts: []trust.Record{pin}}); err != nil {
		t.Fatal(err)
	}
	other := pin
	other.Machine = "other"
	if err = c.SaveHosts(trust.Store{Hosts: []trust.Record{pin, other}}); err == nil {
		t.Fatal("reused host key")
	}
	first, _ := c.Head(ctx)
	next, err := c.Update(ctx, first, []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("draft"))}, "draft")
	if err != nil {
		t.Fatal(err)
	}
	credential := []byte("never expose this credential")
	if err = c.save(Keyring{"auth": {{ID: "version", Type: "token", Parts: map[string][]byte{"token": credential}}}}); err != nil {
		t.Fatal(err)
	}
	oldKey, oldEnvelope, err := c.sealed()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.RotateKey(); err != nil {
		t.Fatal(err)
	}
	key, envelope, err := c.sealed()
	if err != nil || bytes.Equal(oldKey, key) || bytes.Equal(envelope, oldEnvelope) {
		t.Fatal("rotation did not replace encryption")
	}
	if _, err = decryptRing(c.ID, oldKey, envelope); err == nil {
		t.Fatal("old key still usable")
	}
	layer, _, err := c.Layer(ctx, "apps", "release")
	if err != nil {
		t.Fatal(err)
	}
	tip, err := layer.InitLayer(ctx, "release", nil, "first")
	if err != nil {
		t.Fatal(err)
	}
	pass := []byte("synthetic passphrase for recovery")
	var archive []byte
	point, err := s.WriteBackup(ctx, c, pass, Evidence{}, nil, func(data []byte) error { archive = data; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(archive, credential) || bytes.Contains(archive, key) || bytes.Contains(archive, pass) {
		t.Fatal("exposed archive content")
	}
	target := Store{Root: t.TempDir(), Account: "other"}
	if _, err = target.InspectBackup(ctx, archive, []byte("wrong")); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	bad := bytes.Clone(archive)
	bad[len(bad)-1] ^= 1
	if _, err = target.InspectBackup(ctx, bad, pass); err == nil {
		t.Fatal("tamper accepted")
	}
	restore, err := target.InspectBackup(ctx, archive, pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(target.Root, "contexts")); !os.IsNotExist(err) {
		t.Fatal("preview wrote controller state")
	}
	restored, err := restore.Activate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restore.Activate(ctx); err == nil {
		t.Fatal("overwrote context")
	}
	if head, _ := restored.Head(ctx); head != next || restored.ID != c.ID {
		t.Fatal("identity or head changed")
	}
	hosts, err := restored.Hosts()
	if err != nil || len(hosts.Hosts) != 1 || hosts.Hosts[0] != pin {
		t.Fatal("lost SSH trust", err)
	}
	if _, err = restored.Files(ctx, first); err != nil {
		t.Fatal("lost history", err)
	}
	copy, ok, err := restored.Layer(ctx, "apps", "release")
	if err != nil || !ok {
		t.Fatal("lost layer", err)
	}
	if head, _ := copy.Head(ctx); head != tip {
		t.Fatal("lost layer head")
	}
	k, err := restored.Keyring()
	if err != nil || !bytes.Equal(k.Current("auth").Parts["token"], credential) {
		t.Fatal("lost credential", err)
	}
	if p, err := restored.Recovery(); err != nil || p == nil || p.ID != point.ID {
		t.Fatal("missing recovery gate", err)
	}
}

func TestRestoreMatchingContext(t *testing.T) {
	ctx := t.Context()
	store := Store{Root: t.TempDir(), Account: "tester"}
	c, err := store.Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	ring := Keyring{"auth": {{ID: "first", Type: "token", Parts: map[string][]byte{"token": []byte("fixture")}}}}
	if err = c.save(ring); err != nil {
		t.Fatal(err)
	}
	var data []byte
	pass := []byte("test archive")
	_, err = store.WriteBackup(ctx, c, pass, Evidence{}, nil, func(b []byte) error { data = b; return nil })
	if err != nil {
		t.Fatal(err)
	}
	other := Store{Root: t.TempDir(), Account: "tester"}
	if _, err = other.Init(ctx, c.Name, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = other.InspectReplacement(ctx, data, pass); err == nil {
		t.Fatal("overwrote a different context")
	}
	preview, err := store.InspectReplacement(ctx, data, pass)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.save(Keyring{"auth": {{ID: "second", Type: "token", Parts: map[string][]byte{"token": []byte("renewal")}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = preview.Activate(ctx); err != changedRecovery {
		t.Fatal("accepted obsolete review", err)
	}
	preview, err = store.InspectReplacement(ctx, data, pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = preview.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	k, err := c.Keyring()
	if err != nil || len(k["auth"]) != 2 || k.Current("auth").ID != "second" {
		t.Fatal("newer credential displaced", err)
	}
}

func TestRecoveryLayerDrafts(t *testing.T) {
	ctx := t.Context()
	store := Store{Root: t.TempDir(), Account: "tester"}
	c, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	layer, _, err := c.Layer(ctx, "overlay", "deployment")
	if err != nil {
		t.Fatal(err)
	}
	deployed, err := layer.InitLayer(ctx, "deployment", nil, "deployed")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := layer.Update(ctx, deployed, []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("draft"))}, "edit")
	if err != nil {
		t.Fatal(err)
	}
	blueprint, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := &Point{Owner: c.ID, Name: c.Name, Selected: map[string]string{"blueprint": blueprint, "overlay": deployed}}
	view, close, err := c.RecoveryView(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	archived, ok, err := view.Layer(ctx, "overlay", "deployment")
	if err != nil || !ok {
		t.Fatal(err)
	}
	if head, err := archived.Head(ctx); err != nil || head != deployed {
		t.Fatal("selected branch changed", err)
	}
	if base, err := archived.PublicationBase(ctx, deployed); err != nil || base != deployed {
		t.Fatal("incorrect publication base", err)
	}
	close()
	if head, err := layer.Head(ctx); err != nil || head != draft {
		t.Fatal("lost draft", err)
	}
	p.Selected["overlay"] = strings.Repeat("e", 40)
	if _, cleanup, err := c.RecoveryView(ctx, p); err == nil {
		cleanup()
		t.Fatal("accepted missing revision")
	}
}
