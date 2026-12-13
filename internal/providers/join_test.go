package providers

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestWorkerProof(t *testing.T) {
	const host = "worker.example.test"
	const ip = "192.0.2.8"
	now := time.Now()
	p := joinProof{Attempt: "attempt", MachineIdentity: "machine", Hostname: host, ClusterID: "cluster", ImageSHA256: "image", Role: "client", Name: "csr-1", UID: "one", Requester: bootstrapper, Checked: now, Expires: now.Add(time.Minute)}
	if !p.current(now, p) || p.current(p.Expires, p) {
		t.Fatal("time window")
	}
	client, key, _ := workerRequest(t, host, ip, false)
	p.KeySHA256 = key
	second, _, _ := workerRequest(t, host, ip, false)
	if !p.matches(client, ip) || p.matches(second, ip) {
		t.Fatal("client key was not verified")
	}
	metadata(client)["uid"] = "replacement"
	if p.matches(client, ip) {
		t.Fatal("substituted CSR")
	}
	serving, key, _ := workerRequest(t, host, ip, true)
	p.KeySHA256, p.Requester, p.Role = key, "system:node:"+host, "serving"
	if !p.matches(serving, ip) || p.matches(serving, "192.0.2.9") || p.current(now, p) {
		t.Fatal("serving proof")
	}
	p.MediaRemoved = true
	if !p.current(now, p) {
		t.Fatal("serving evidence")
	}
	serving["spec"].(object)["usages"] = []any{"digital signature", "server auth", "client auth"}
	if p.matches(serving, ip) {
		t.Fatal("unexpected key usage")
	}
}

func TestWorkerPlacement(t *testing.T) {
	n := object{"metadata": object{"uid": "uid", "resourceVersion": "1", "labels": object{"a": "old"}}, "spec": object{"taints": []any{object{"key": "existing", "effect": "NoExecute"}}}}
	spec := api.OpenShiftNode{Role: "infra", Labels: map[string]string{"a": "other"}}
	if _, err := workerPlacement(n, spec); err == nil {
		t.Fatal("changed label")
	}
	spec.Labels["a"] = "old"
	spec.Taints = []api.NodeTaint{{Key: "existing", Effect: "NoSchedule"}}
	if _, err := workerPlacement(n, spec); err == nil {
		t.Fatal("changed taint")
	}
	spec.Taints[0].Key = "extra"
	patch, err := workerPlacement(n, spec)
	if err != nil || len(patch) != 4 || patch[0]["value"] != "uid" || patch[1]["value"] != "1" || patch[2]["value"].(object)["node-role.kubernetes.io/infra"] != "" || len(patch[3]["value"].([]any)) != 2 {
		t.Fatal(patch, err)
	}
}

func TestWorkerExpansion(t *testing.T) {
	rt := platformRuntime(t)
	for _, step := range rt.op.Plan.Steps {
		name, ok := strings.CutPrefix(step.ID, "OpenShiftCluster/")
		if !ok || step.Action != "install" {
			continue
		}
		docs, err := rt.documents(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range docs.nodes {
			if candidate.spec.Role == "controlPlane" || candidate.tpm {
				continue
			}
			var initial []api.OpenShiftNode
			rec := engine.Record{Identity: "id", Object: step.ID, Action: "install", Outcome: "done"}
			for _, n := range docs.nodes {
				if n.host == candidate.host {
					continue
				}
				initial = append(initial, n.spec)
				rec.Receipts = append(rec.Receipts, engine.Receipt{Kind: "Node", Name: n.host, UID: n.host, Basis: "id"})
			}
			first, err := plan.InstalledCluster(rt.b.Objects, step, initial)
			if err != nil {
				t.Fatal(err)
			}
			rec.Request, rec.Immutable = first.Request, first.Immutable
			state := &engine.State{Records: map[string]engine.Record{step.ID: rec}}
			op := &engine.Operation{Plan: &plan.Plan{Steps: slices.Clone(rt.op.Plan.Steps)}}
			if err = ExpandWorkers(rt.active, rt.b, op, state); err != nil {
				t.Fatal(err)
			}
			joins := 0
			for _, s := range op.Plan.Steps {
				if s.ID == step.ID && (s.Request != first.Request || s.Immutable != first.Immutable) {
					t.Fatal("redirected the install")
				}
				if s.Action == "join" {
					joins++
					if s.Target != "Machine/"+candidate.spec.MachineRef || !slices.Contains(s.Needs, step.ID) {
						t.Fatal(s.ID)
					}
					state.Records[s.ID] = engine.Record{Object: s.Object, Action: s.Action, Creator: "op"}
				}
			}
			if joins != 1 {
				t.Fatal(joins)
			}
			op.Plan.Steps = slices.Clone(rt.op.Plan.Steps)
			if err = ExpandWorkers(rt.active, rt.b, op, state); err != nil {
				t.Fatal("retry", err)
			}
			if VerifiedMembership(rt.active, rt.b, rt.op.Plan, state, step) {
				t.Fatal("unfinished join authorized a session")
			}
			for _, s := range op.Plan.Steps {
				if s.Action != "join" {
					continue
				}
				joined := engine.Record{Object: s.Object, Action: s.Action, Creator: "op", Commit: "commit", Request: s.Request, Immutable: s.Immutable, Identity: "new-node", Outcome: "done",
					Receipts: []engine.Receipt{{Kind: "Node", Name: candidate.host, UID: "new-node", Basis: rec.Identity}}}
				state.Records[s.ID] = joined
				if !VerifiedMembership(rt.active, rt.b, rt.op.Plan, state, step) {
					t.Fatal("verified join did not restore access")
				}
				joined.Receipts[0].Basis = "other-cluster"
				if VerifiedMembership(rt.active, rt.b, rt.op.Plan, state, step) {
					t.Fatal("receipt from a different cluster")
				}
			}
			rec.Receipts[0].Name = "replaced"
			state.Records[step.ID] = rec
			op.Plan.Steps = slices.Clone(rt.op.Plan.Steps)
			if ExpandWorkers(rt.active, rt.b, op, state) == nil {
				t.Fatal("unknown original member")
			}
			return
		}
	}
	t.Fatal("fixture lacks a worker")
}

func workerRequest(t *testing.T, host, ip string, serving bool) (object, string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.CertificateRequest{Subject: pkix.Name{CommonName: "system:node:" + host, Organization: []string{"system:nodes"}}}
	user, signer, use := bootstrapper, "kubernetes.io/kube-apiserver-client-kubelet", "client auth"
	if serving {
		template.IPAddresses = []net.IP{net.ParseIP(ip)}
		template.DNSNames = []string{host}
		user, signer, use = template.Subject.CommonName, "kubernetes.io/kubelet-serving", "server auth"
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		t.Fatal(err)
	}
	req := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	spki, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: template.Subject, DNSNames: template.DNSNames, IPAddresses: template.IPAddresses, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if serving {
		cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	raw, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	issued := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
	return object{"apiVersion": "certificates.k8s.io/v1", "kind": "CertificateSigningRequest", "metadata": object{"uid": "one", "name": "csr-1", "resourceVersion": "1"}, "spec": object{"request": req, "username": user, "signerName": signer, "usages": []any{"digital signature", use}}}, fmt.Sprintf("%x", sha256.Sum256(spki)), issued
}

type approvalAPI struct {
	t      *testing.T
	csr    object
	writes int
}

func (a *approvalAPI) Command(_ context.Context, body []byte, args ...string) ([]byte, error) {
	if args[0] == "get" {
		return json.Marshal(a.csr)
	}
	var request object
	if !slices.Equal(args, []string{"replace", "--raw", "/apis/certificates.k8s.io/v1/certificatesigningrequests/csr-1/approval", "-f", "-"}) ||
		json.Unmarshal(body, &request) != nil || uid(request) != uid(a.csr) || textField(request, "metadata.resourceVersion") != "1" ||
		!condition(request, "Approved", "True", "") || digest(request["spec"]) != digest(a.csr["spec"]) {
		a.t.Fatal("unbound approval")
	}
	a.writes++
	a.csr = request
	metadata(a.csr)["resourceVersion"] = "2"
	return nil, errors.New("lost approval response")
}

func TestWorkerApprovalRetry(t *testing.T) {
	ctx := t.Context()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	const host, ip = "worker.example.test", "192.0.2.8"
	d := workerJoin{runtime: &runtime{active: active}, node: installNode{host: host, net: nodeNetwork{Install: ip}}}
	for _, role := range []string{"client", "serving"} {
		serving := role == "serving"
		csr, key, issued := workerRequest(t, host, ip, serving)
		other, _, wrongCert := workerRequest(t, host, ip, serving)
		a := &approvalAPI{t: t, csr: other}
		expected := joinProof{ClusterID: "cluster", Attempt: "attempt", MachineIdentity: "machine", Hostname: host, ImageSHA256: "image", Role: role}
		p := expected
		p.Name, p.UID, p.KeySHA256 = "csr-1", "one", key
		p.Requester = textField(csr, "spec.username")
		p.Checked, p.Expires = time.Now(), time.Now().Add(time.Minute)
		p.MediaRemoved = serving
		approve := func() error { return d.approveRequest(ctx, cluster{a, "cluster"}, "join", expected, p) }
		if !errors.Is(approve(), unapproved) || a.writes != 0 {
			t.Fatal("approved a second request for the same name")
		}
		a.csr = csr
		if !errors.Is(approve(), unapproved) || a.writes != 1 {
			t.Fatal("accepted approval without issuance")
		}
		status := a.csr["status"].(object)
		for _, bad := range []string{"malformed", wrongCert} {
			status["certificate"] = bad
			if !errors.Is(approve(), unapproved) || a.writes != 1 {
				t.Fatal("accepted a different certificate", role)
			}
		}
		status["certificate"] = issued
		metadata(a.csr)["uid"] = "replacement"
		if !errors.Is(approve(), unapproved) || a.writes != 1 {
			t.Fatal("accepted replacement CSR", role)
		}
		metadata(a.csr)["uid"] = "one"
		if err := approve(); err != nil || a.writes != 1 {
			t.Fatal("failed to recover issuance", role, err)
		}
		a.csr = nil
		if err := d.approve(ctx, cluster{a, "cluster"}, "join", expected); err != nil || a.writes != 1 {
			t.Fatal("ignored receipt", err)
		}
	}
}
