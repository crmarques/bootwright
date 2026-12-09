package ceph

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const pinnedBindPassword = "Earlier synthetic bind phrase 2025"

func ldapGatewayBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	return reconciliation.Block{BlockDefinition: gatewayBlock(t, ldapCatalog(ldapServer("trustBundleRef", "directory-ca")))}
}

// Gateway authentication leaves are effect material and can be updated in
// place. Ceph blocks that do not deliver authentication declare none.
func TestTheGatewayDeclaresItsManagedAuthenticationLeaves(t *testing.T) {
	var bound lifecycle.Capability = New(api.CephObjectGateway, nil)
	updater, updates := bound.(lifecycle.SecretLeafUpdater)
	if !updates || !bound.Contract().Has(capability.SecretUpdate) {
		t.Fatal("the CephObjectGateway binding does not update a leaf in place")
	}
	block := ldapGatewayBlock(t)
	if leaves, err := updater.SecretLeaves(block); err != nil || !slices.Equal(leaves, []string{"directory-bind", "directory-ca"}) {
		t.Fatalf("the LDAP gateway declares the leaves %v (%v)", leaves, err)
	}
	if removal, err := updater.RemovalLeaves(block); err != nil || len(removal) != 0 {
		t.Fatalf("the gateway's removal reads the leaves %v (%v)", removal, err)
	}
	classes, err := New(api.CephObjectGateway, nil).SecretClasses(block)
	if err != nil || classes.Of("directory-bind") != secrets.EffectMaterial {
		t.Fatalf("the bind password is classed %v (%v)", classes.Of("directory-bind"), err)
	}
	for name, other := range map[string]reconciliation.BlockDefinition{"a gateway without authentication": gatewayBlock(t, directTLSCatalog()),
		"a gateway pool": gatewayBlocks(t, ldapCatalog(ldapServer()))[0]} {
		if leaves, err := updater.SecretLeaves(reconciliation.Block{BlockDefinition: other}); err != nil || len(leaves) != 0 {
			t.Fatalf("%s declares the leaves %v (%v)", name, leaves, err)
		}
	}
	sts := reconciliation.Block{BlockDefinition: gatewayBlock(t, stsCatalog(stsGateway("sts", stsArm())))}
	if leaves, err := updater.SecretLeaves(sts); err != nil || !slices.Equal(leaves, []string{"gateway-sts-key"}) {
		t.Fatalf("the STS gateway declares the leaves %v (%v)", leaves, err)
	}
	for kind, bound := range map[api.Kind]lifecycle.Capability{api.CephObjectGateway: bound, api.CephPool: New(api.CephPool, nil), api.CephObjectUser: New(api.CephObjectUser, nil)} {
		if err := lifecycle.CheckContract(lifecycle.CapabilityBinding{Kind: string(kind), Implementation: Implementation, Family: "storage-core"}, bound); err != nil {
			t.Fatalf("the %s binding breaks its contract: %v", kind, err)
		}
	}
}

func updateMaterial(t *testing.T, r Request) lifecycle.Execution {
	t.Helper()
	e := withMaterial(executionFor(t, r), r)
	e.Material["directory-bind"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(ldapBindPassword)})
	e.Material["directory-ca"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte(gatewayCertificatePEM)})
	e.Pinned = map[string]secrets.Material{
		"directory-bind": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(pinnedBindPassword)}),
		"directory-ca":   e.Material["directory-ca"],
	}
	return e
}

func variables(files []lifecycle.MaterialFile) []string {
	names := []string{}
	for _, file := range files {
		names = append(names, file.Variable)
	}
	slices.Sort(names)
	return names
}

// The bind password reaches the update and its observation as the current
// value; the pinned version reaches them only as a keyed digest under a
// fresh per-attempt key, and neither reaches any other operation.
func TestTheGatewayLeafIsLentOnlyToItsUpdate(t *testing.T) {
	r := coreRequest()
	r.Action, r.Gateway = "gateway", gatewayOf(t, ldapGatewayBlock(t).BlockDefinition).Gateway
	e := updateMaterial(t, r)
	common := []string{"knownHosts", "sshKey"}
	want := map[string][]string{
		"apply":                {"clusterPrivateKey", "clusterPublicKey", "gatewayCertificate", "gatewayKey", "registryJSON", "rgwLDAPBindPassword", "rgwLDAPCABundle"},
		updateOperation:        {"gatewayCertificate", "gatewayKey", "registryJSON", "rgwLDAPBindPassword", "rgwLDAPBindPasswordPinned", "rgwLDAPCABundle", "rgwLDAPCABundlePinned", "rgwUpdateKey"},
		observeUpdateOperation: {"gatewayCertificate", "rgwLDAPBindPassword", "rgwLDAPBindPasswordPinned", "rgwLDAPCABundle", "rgwLDAPCABundlePinned", "rgwUpdateKey"},
		"observe":              {"gatewayCertificate"},
		"destroy":              {"gatewayCertificate"},
	}
	keys := map[string]bool{}
	for operation, names := range want {
		bound, files, cleanup, err := boundMaterialWith(e, r, operation, dependencyProofs{}, rand.Read)
		if err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		if got, wanted := variables(files), slices.Sorted(slices.Values(append(slices.Clone(common), names...))); !slices.Equal(got, wanted) {
			t.Fatalf("%s lends %v, want %v", operation, got, wanted)
		}
		for name, material := range bound.Material {
			for _, part := range material.Parts() {
				value, _ := material.Part(part)
				if bytes.Contains(value, []byte(pinnedBindPassword)) {
					t.Fatalf("%s carries the pinned bind password in %s", operation, name)
				}
			}
		}
		if updateOperationOf(operation) {
			key, _ := bound.Material[updateKeyMaterial].Part(secrets.ValuePart)
			digest, _ := bound.Material["ceph.internal/rgw-ldap-bind-password-pinned"].Part(secrets.ValuePart)
			raw, err := hex.DecodeString(string(key))
			if err != nil || len(raw) != sha256.Size || keys[string(key)] {
				t.Fatalf("%s lends the key %q, want a fresh 32-byte key", operation, key)
			}
			keys[string(key)] = true
			mac := hmac.New(sha256.New, raw)
			mac.Write([]byte(pinnedBindPassword))
			if string(digest) != hex.EncodeToString(mac.Sum(nil)) {
				t.Fatalf("%s lends a digest that is not the keyed pinned bind password", operation)
			}
			cleanup()
			if cleared, _ := bound.Material[updateKeyMaterial].Part(secrets.ValuePart); bytes.Equal(cleared, key) {
				t.Fatalf("%s keeps the key after its run", operation)
			}
			continue
		}
		cleanup()
	}
	if pinned, _ := e.Pinned["directory-bind"].Part(secrets.ValuePart); string(pinned) != pinnedBindPassword {
		t.Fatal("the lend cleared the engine's pinned material")
	}
	_, _, _, err := boundMaterial(e, r, updateOperation, dependencyProofs{})
	refusedStop(t, err, cephUnconfigured, "no key source is bound to compare the pinned gateway authentication material", "")
	e.Pinned = nil
	_, _, _, err = boundMaterialWith(e, r, updateOperation, dependencyProofs{}, rand.Read)
	refusedStop(t, err, cephUnconfigured, "a required Ceph credential component is not bound", "")
}

// The update is lent its leaf whole and only the parts its ownership re-proof
// and its re-applied document read. Only the effect reads the registry login.
func TestTheGatewayUpdateReadsOnlyWhatItsReproofReads(t *testing.T) {
	block := ldapGatewayBlock(t)
	r := gatewayOf(t, block.BlockDefinition)
	bound := map[string]secrets.Material{}
	for _, name := range r.SecretReferences() {
		bound[name] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("v"), secrets.PrivateKeyPart: []byte("k"), secrets.PublicKeyPart: []byte("p"), secrets.CertificatePart: []byte("c"), secrets.PasswordPart: []byte("s"), secrets.UsernamePart: []byte("u")})
	}
	capability := New(api.CephObjectGateway, nil)
	lent, err := lifecycle.LentMaterial(capability, block, lifecycle.ConsumeUpdate, bound)
	if err != nil {
		t.Fatal(err)
	}
	if _, lends := lent[r.ClusterKeyRef]; lends {
		t.Fatal("the update is lent the cluster key")
	}
	if parts := lent[r.RegistryRef].Parts(); !slices.Equal(parts, []secrets.Part{secrets.PasswordPart, secrets.UsernamePart}) {
		t.Fatalf("the registry login is lent the parts %v", parts)
	}
	observed, err := lifecycle.LentMaterial(capability, block, lifecycle.ConsumeUpdateObserve, bound)
	if err != nil {
		t.Fatal(err)
	}
	if _, lends := observed[r.RegistryRef]; lends {
		t.Fatal("the update observation is lent the registry login")
	}
	if parts := observed[gatewayTLSSecret(r.Gateway)].Parts(); !slices.Equal(parts, []secrets.Part{secrets.CertificatePart}) {
		t.Fatalf("update observation receives TLS parts %v, want only the certificate", parts)
	}
	if parts := lent["directory-bind"].Parts(); len(parts) != len(bound["directory-bind"].Parts()) {
		t.Fatalf("the leaf is lent the parts %v", parts)
	}
	if parts := lent[r.Hosts[0].SSHKeyRef].Parts(); !slices.Equal(parts, []secrets.Part{secrets.PrivateKeyPart}) {
		t.Fatalf("the fleet key is lent the parts %v", parts)
	}
	if parts := lent["directory-ca"].Parts(); len(parts) != len(bound["directory-ca"].Parts()) {
		t.Fatalf("the CA leaf is lent the parts %v", parts)
	}
	if !slices.Contains(slices.Collect(maps.Keys(lent)), gatewayTLSSecret(r.Gateway)) {
		t.Fatal("the update is not lent the certificate its re-applied document carries")
	}
}

func updateEvidence(t *testing.T, change func(map[string]any)) json.RawMessage {
	t.Helper()
	value := map[string]any{"daemons": 2, "fsid": FSIDFor("apply-original", "example"), "gateway": "objects", "owner": "apply-original",
		"request": strings.Repeat("b", 64), "state": updateCompleted, "version": GatewayUpdateEvidenceVersion}
	if change != nil {
		change(value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// An update record holds only completed update evidence of its own request.
func TestAnUpdateRecordHoldsOnlyCompletedEvidenceOfItsGateway(t *testing.T) {
	block := ldapGatewayBlock(t)
	block.RequestDigest = strings.Repeat("b", 64)
	capability := New(api.CephObjectGateway, nil)
	if err := capability.ValidateEvidence(block, reconciliation.Update, updateEvidence(t, nil)); err != nil {
		t.Fatalf("completed update evidence is refused: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"pinned":          func(v map[string]any) { v["state"] = updatePinned },
		"partial":         func(v map[string]any) { v["state"] = updatePartial },
		"another request": func(v map[string]any) { v["request"] = strings.Repeat("c", 64) },
		"another gateway": func(v map[string]any) { v["gateway"] = "other" },
		"another version": func(v map[string]any) { v["version"] = EvidenceVersion },
		"an extra member": func(v map[string]any) { v["leaf"] = "x" },
		"no owner":        func(v map[string]any) { v["owner"] = "" },
	} {
		if err := capability.ValidateEvidence(block, reconciliation.Update, updateEvidence(t, change)); err == nil {
			t.Fatalf("%s update evidence is accepted", name)
		}
	}
	plain := reconciliation.Block{BlockDefinition: gatewayBlock(t, directTLSCatalog()), RequestDigest: strings.Repeat("b", 64)}
	if err := capability.ValidateEvidence(plain, reconciliation.Update, updateEvidence(t, nil)); err == nil {
		t.Fatal("a gateway without a leaf accepts update evidence")
	}
	r := gatewayOf(t, block.BlockDefinition)
	r.Owner, r.FSID = "apply-original", FSIDFor("apply-original", "example")
	for state := range map[string]bool{updateCompleted: true, updatePinned: true, updatePartial: true} {
		got, err := decodeGatewayUpdate(updateEvidence(t, func(v map[string]any) { v["state"] = state }), r, block.RequestDigest)
		if err != nil || got.State != state {
			t.Fatalf("the %s observation decodes %+v (%v)", state, got, err)
		}
	}
	if _, err := decodeGatewayUpdate(updateEvidence(t, func(v map[string]any) { v["owner"] = "apply-other" }), r, block.RequestDigest); err == nil {
		t.Fatal("another owner's update evidence decodes")
	}
}

func TestGatewayUpdateDeadlineCoversItsRedeployAndReadiness(t *testing.T) {
	ldap := gatewayOf(t, ldapGatewayBlock(t).BlockDefinition)
	for operation, seconds := range map[string]int{updateOperation: (6+registryRefreshCalls)*nativeCall + readinessWait + 60, observeUpdateOperation: 3*nativeCall + 60} {
		if deadline, err := gatewayDeadline(ldap, operation); err != nil || int(deadline.Seconds()) != seconds {
			t.Fatalf("%s runs within %s (%v), want %ds", operation, deadline, err, seconds)
		}
	}
}
