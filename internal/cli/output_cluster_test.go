package cli

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/environment/inspection"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const clusterDashboardPassword = "Xq7-Lm2_Rv9.Tk4-Wz8_Hn3.Pb6-Jd5_"

const (
	clusterContainerOnly   = "applies to OpenShiftClusters only"
	clusterManagedCephOnly = "applies to managed CephClusters only"
)

func containerAccess(kubeconfig inspection.AccessCommand) []inspection.AccessCommand {
	kubeconfig.Command = inspection.CommandKubeconfig
	oc, kubectl := kubeconfig, kubeconfig
	oc.Command, kubectl.Command = inspection.CommandOC, inspection.CommandKubectl
	return []inspection.AccessCommand{
		{Command: inspection.CommandExec, Status: inspection.StatusReady, Node: "node-01"},
		{Command: inspection.CommandKeyring, Status: inspection.StatusNotApplicable, Reason: clusterManagedCephOnly},
		kubeconfig,
		kubectl,
		oc,
		{Command: inspection.CommandRsh, Status: inspection.StatusReady, Node: "node-01"},
	}
}

func cephAccess(session inspection.AccessCommand, ceph *inspection.ManagedCeph) []inspection.AccessCommand {
	exec, rsh := session, session
	exec.Command, rsh.Command = inspection.CommandExec, inspection.CommandRsh
	keyring := inspection.AccessCommand{Command: inspection.CommandKeyring, Status: inspection.StatusUnavailable, Reason: "the CephCluster storage declares no CephClient"}
	for _, resource := range ceph.Resources {
		if resource.Kind == "CephClient" && resource.Status == inspection.ResourceDone {
			keyring = inspection.AccessCommand{Command: inspection.CommandKeyring, Status: inspection.StatusReady}
		}
	}
	return []inspection.AccessCommand{
		exec,
		keyring,
		{Command: inspection.CommandKubeconfig, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		{Command: inspection.CommandKubectl, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		{Command: inspection.CommandOC, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		rsh,
	}
}

func externalAccess() []inspection.AccessCommand {
	roster := "the external CephCluster archive declares no node roster; sessions apply to managed CephClusters"
	return []inspection.AccessCommand{
		{Command: inspection.CommandExec, Status: inspection.StatusNotApplicable, Reason: roster},
		{Command: inspection.CommandKeyring, Status: inspection.StatusNotApplicable, Reason: clusterManagedCephOnly},
		{Command: inspection.CommandKubeconfig, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		{Command: inspection.CommandKubectl, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		{Command: inspection.CommandOC, Status: inspection.StatusNotApplicable, Reason: clusterContainerOnly},
		{Command: inspection.CommandRsh, Status: inspection.StatusNotApplicable, Reason: roster},
	}
}

func clusterListResult() *inspection.ListResult {
	return &inspection.ListResult{Context: "lab", Clusters: []inspection.ClusterRef{
		{Name: "archive", Kind: string(api.CephCluster)},
		{Name: "edge", Kind: string(api.OpenShiftCluster)},
		{Name: "okd-lab", Kind: string(api.OpenShiftCluster)},
		{Name: "storage", Kind: string(api.CephCluster)},
	}}
}

func readyKubeconfig() inspection.AccessCommand {
	return inspection.AccessCommand{Status: inspection.StatusReady}
}

func missingKubeconfig() inspection.AccessCommand {
	return inspection.AccessCommand{Status: inspection.StatusUnavailable, Reason: "this context holds no administrator kubeconfig for okd-lab until an apply proves its installation complete; run bootwright apply --context lab"}
}

func readyCeph() *inspection.ManagedCeph {
	const fsid = "6b8f1c2e-4d7a-5e3f-9a1b-0c2d4e6f8a1b"
	return &inspection.ManagedCeph{
		Management: inspection.ManagementManaged, Release: "9.9.1.2", FSID: fsid, Status: inspection.StatusReady,
		Image: &inspection.Image{
			Reference: "cp.icr.io/cp/ibm-ceph/ceph-9-rhel9:v9.9.1-25074",
			Digest:    "sha256:4c1f8e2b9d7a6c5e3f0b1a2d4e6f8a0c2b4d6e8f0a1c3e5b7d9f1a3c5e7b9d0f", Platform: "linux/amd64",
		},
		Specializations: []string{"ceph-bootstrap-license-call-continues"},
		Monitors: []inspection.Monitor{
			{Host: "rhel-01", FQDN: "rhel-01.lab.test", Address: "192.0.2.11"},
			{Host: "rhel-02", FQDN: "rhel-02.lab.test", Address: "192.0.2.12"},
			{Host: "rhel-03", FQDN: "rhel-03.lab.test", Address: "192.0.2.13"},
		},
		AdminNode: "rhel-01",
		CephCommand: "bootwright cluster exec --context lab --name storage --node rhel-01 -- sudo -n ceph --conf /var/lib/bootwright/ceph/" + fsid +
			"/ceph.conf --keyring /var/lib/bootwright/ceph/" + fsid + "/ceph.client.admin.keyring",
		Dashboard: &inspection.Dashboard{
			Status: inspection.DashboardReady, User: "admin", CertificateSHA256: "ab" + strings.Repeat("0c", 31),
			URLs: []inspection.DashboardURL{
				{Host: "rhel-01", URL: "https://rhel-01.lab.test:8443/", Role: inspection.DashboardActive},
				{Host: "rhel-02", URL: "https://rhel-02.lab.test:8443/", Role: inspection.DashboardStandby},
			},
		},
		Resources: []inspection.Resource{
			{Kind: "CephPool", Name: "rbd-data", Status: inspection.ResourceDone, Scope: "replicated size 2/min 2, application rbd"},
			{Kind: "CephClient", Name: "rbd-canary", Status: inspection.ResourceDone, Scope: "client.rbd-canary read-write on pool rbd-data"},
			{Kind: "CephObjectGateway", Name: "objects", Status: inspection.ResourceUnsupported, Scope: "zone lab/lab/lab-a"},
		},
		Endpoints: []inspection.Endpoint{
			{Service: "mgmt-gateway", URLs: []string{"https://192.0.2.50:9443/"}, CertificateSHA256: "cd" + strings.Repeat("0e", 31), Issuer: inspection.IssuerCephadm, Status: inspection.EndpointReady},
			{Service: "nfs.files", URLs: []string{"nfs://192.0.2.60:2049/"}, Status: inspection.EndpointReady},
			{Service: "rgw.objects", URLs: []string{"https://objects.lab.test:8443/"}, Issuer: inspection.IssuerBound, Status: inspection.EndpointUnproved,
				Reason: "the apply did not prove this endpoint reachable"},
		},
	}
}

func revealedCeph(unproved bool) *inspection.ManagedCeph {
	ceph := readyCeph()
	ceph.Dashboard.Password = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(clusterDashboardPassword)})
	ceph.Dashboard.Revealed = true
	if unproved {
		ceph.Dashboard.Status, ceph.Dashboard.Warn = inspection.DashboardUnproved, true
		ceph.Specializations = nil
		ceph.Dashboard.Reason = "the apply's controller-side TLS connect to the active manager's dashboard port did not present the stored certificate"
	}
	return ceph
}

func storageOnly(ceph *inspection.ManagedCeph) *inspection.InfoResult {
	return &inspection.InfoResult{Context: "lab", Clusters: []inspection.ContainerEntry{}, Storage: []inspection.StorageEntry{
		{Name: "storage", Kind: string(api.CephCluster), AccessCommands: cephAccess(inspection.AccessCommand{Status: inspection.StatusReady, Node: "rhel-01"}, ceph), Ceph: ceph},
	}}
}

func unavailableCeph() *inspection.ManagedCeph {
	return &inspection.ManagedCeph{
		Management: inspection.ManagementManaged, Release: "9.9.1.2", AdminNode: "rhel-01", Status: inspection.StatusUnavailable,
		Reason:    "no apply of this context's current operation has completed the cluster's bootstrap",
		Remedy:    "bootwright apply --context lab --stage clusters",
		Resources: []inspection.Resource{{Kind: "CephPool", Name: "rbd-data", Status: inspection.ResourcePending}},
	}
}

func clusterInfoResult(ceph *inspection.ManagedCeph, session inspection.AccessCommand, kubeconfig inspection.AccessCommand) *inspection.InfoResult {
	return &inspection.InfoResult{
		Context: "lab",
		Clusters: []inspection.ContainerEntry{
			{Name: "edge", Kind: string(api.OpenShiftCluster), AccessCommands: containerAccess(readyKubeconfig()), Details: containerDetailsFixture("edge", "openshift", inspection.StatusReady)},
			{Name: "okd-lab", Kind: string(api.OpenShiftCluster), AccessCommands: containerAccess(kubeconfig), Details: containerDetailsFixture("okd-lab", "okd", kubeconfig.Status)},
		},
		Storage: []inspection.StorageEntry{
			{Name: "archive", Kind: string(api.CephCluster), AccessCommands: externalAccess()},
			{Name: "storage", Kind: string(api.CephCluster), AccessCommands: cephAccess(session, ceph), Ceph: ceph},
		},
	}
}

func clusterGoldens() []cliGolden {
	console := func(r *dispatchRecord) {
		result := clusterInfoResult(readyCeph(), inspection.AccessCommand{Status: inspection.StatusReady}, readyKubeconfig())
		result.Clusters = result.Clusters[:1]
		result.Storage = nil
		result.Clusters[0].Details.Console = &inspection.ConsoleAccess{User: "kubeadmin", Revealed: true, Password: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("synthetic-console-password-12345")})}
		r.result.clusterInfo = result
	}

	ready := func(r *dispatchRecord) {
		r.result.clusterInfo = clusterInfoResult(readyCeph(), inspection.AccessCommand{Status: inspection.StatusReady, Node: "rhel-01"}, readyKubeconfig())
	}
	missing := func(r *dispatchRecord) {
		r.result.clusterInfo = clusterInfoResult(unavailableCeph(),
			inspection.AccessCommand{Status: inspection.StatusUnavailable, Node: "rhel-01", Reason: "the Machine rhel-01, which runs node rhel-01, has no proved host key; bootwright apply --context lab --stage machines records it"},
			missingKubeconfig())
	}
	list := func(r *dispatchRecord) { r.result.clusterList = clusterListResult() }
	gateway := func(r *dispatchRecord) { r.result.clusterInfo = storageOnly(gatewayCeph()) }
	gatewaySecrets := func(r *dispatchRecord) { r.result.clusterInfo = storageOnly(revealedGatewayCeph(false, false)) }
	revealed := func(r *dispatchRecord) { r.result.clusterInfo = storageOnly(revealedCeph(false)) }
	unproved := func(r *dispatchRecord) { r.result.clusterInfo = storageOnly(revealedCeph(true)) }
	cephAdminUpdate := func(r *dispatchRecord) {
		r.result.adminCredentials = &lifecycle.UpdateAdminCredentialsResult{Context: "lab", Cluster: "storage", Logins: []lifecycle.AdminLoginResult{
			{Login: "dashboard", User: "admin"}, {Login: "prometheus", User: "prometheus-secret-user"}, {Login: "alertmanager", User: "alertmanager-secret-user"}, {Login: "grafana", User: "admin"}}}
	}
	suspended := func(r *dispatchRecord) {
		r.result.signOn = &lifecycle.SignOnResult{Context: "lab", Cluster: "storage", State: lifecycle.SignOnSuspended, Provider: "corp-sso", Changed: true,
			LocalLogins: []string{"dashboard", "prometheus", "alertmanager", "grafana"}}
	}
	resumed := func(r *dispatchRecord) {
		r.result.signOn = &lifecycle.SignOnResult{Context: "lab", Cluster: "storage", State: lifecycle.SignOnActive, Provider: "corp-sso", LocalLogins: []string{}}
	}
	warning := "  warning  access.unproved\n" +
		"    the dashboard administrator password of CephCluster storage was kept from an apply that\n" +
		"    never proved the dashboard reachable, so the access it grants was not proved\n"
	return []cliGolden{
		{golden: "cli-cluster-admin-update", args: "cluster update-admin-creds --name edge --yes", record: func(r *dispatchRecord) {
			r.result.adminCredentials = &lifecycle.UpdateAdminCredentialsResult{Context: "lab", Cluster: "edge", Logins: []lifecycle.AdminLoginResult{{Login: "console", User: "kubeadmin"}}}
		}},
		{golden: "cli-cluster-admin-update-json", args: "cluster update-admin-creds --name storage --yes --output json", record: cephAdminUpdate},
		{golden: "cli-cluster-sign-on-suspend", args: "cluster sign-on suspend --name storage --yes", record: suspended},
		{golden: "cli-cluster-sign-on-suspend-json", args: "cluster sign-on suspend --name storage --yes --output json", record: suspended},
		{golden: "cli-cluster-sign-on-resume", args: "cluster sign-on resume --name storage --yes", record: resumed},
		{golden: "cli-cluster-admin-update-ceph", args: "cluster update-admin-creds --name storage --yes", record: cephAdminUpdate},
		{golden: "cli-cluster-info-console-secrets", args: "cluster info --name edge --secrets", record: console},
		{golden: "cli-cluster-info-console-secrets-json", args: "cluster info --name edge --secrets --output json", record: console},

		{golden: "cli-cluster-list", args: "cluster list", record: list},
		{golden: "cli-cluster-list-json", args: "cluster list --output json", record: list},
		{golden: "cli-cluster-info", args: "cluster info", record: ready},
		{golden: "cli-cluster-info-json", args: "cluster info --output json", record: ready},
		{golden: "cli-cluster-info-full", args: "cluster info --detail full", record: ready},
		{golden: "cli-cluster-info-gateway", args: "cluster info --name storage", record: gateway},
		{golden: "cli-cluster-info-gateway-json", args: "cluster info --name storage --output json", record: gateway},
		{golden: "cli-cluster-info-sign-on-suspended", args: "cluster info --name storage", record: func(r *dispatchRecord) {
			ceph := gatewayCeph()
			ceph.SignOn = lifecycle.SignOnSuspended
			r.result.clusterInfo = storageOnly(ceph)
		}},
		{golden: "cli-cluster-info-sign-on-active", args: "cluster info --name storage", record: func(r *dispatchRecord) {
			ceph := gatewayCeph()
			ceph.SignOn = lifecycle.SignOnActive
			r.result.clusterInfo = storageOnly(ceph)
		}},
		{golden: "cli-cluster-info-sign-on-active-json", args: "cluster info --name storage --output json", record: func(r *dispatchRecord) {
			ceph := gatewayCeph()
			ceph.SignOn = lifecycle.SignOnActive
			r.result.clusterInfo = storageOnly(ceph)
		}},
		{golden: "cli-cluster-info-gateway-secrets", args: "cluster info --name storage --secrets", record: gatewaySecrets},
		{golden: "cli-cluster-info-gateway-secrets-json", args: "cluster info --name storage --secrets --output json", record: gatewaySecrets},
		{golden: "cli-cluster-info-unavailable", args: "cluster info", record: missing},
		{golden: "cli-cluster-info-unavailable-json", args: "cluster info --output json", record: missing},
		{golden: "cli-cluster-info-secrets", args: "cluster info --name storage --secrets", record: revealed},
		{golden: "cli-cluster-info-secrets-json", args: "cluster info --name storage --secrets --output json", record: revealed},
		{golden: "cli-cluster-info-unproved", args: "cluster info --name storage --secrets", record: unproved, stderr: warning},
		{golden: "cli-cluster-info-unproved-json", args: "cluster info --name storage --secrets --output json", record: unproved},
		{golden: "cli-cluster-keyring", args: "cluster keyring --name storage --client vm-disks", quoted: true, record: func(r *dispatchRecord) { r.result.keyring = keyringResult(false) }},
		{golden: "cli-cluster-keyring-json", args: "cluster keyring --name storage --client vm-disks --output json", record: func(r *dispatchRecord) { r.result.keyring = keyringResult(false) }},
		{
			args: "cluster keyring --name storage --client missing", code: 1, record: func(r *dispatchRecord) { r.err = keyringTargetRefusal },
			stderr: "  error  access.target\n" +
				"    the context lab selects no CephClient named missing\n" +
				"    Next: bootwright cluster info --context lab --name storage lists the CephClients of storage\n",
		},
	}
}

func TestClusterInfoShowsNoneWithoutSpecializations(t *testing.T) {
	ceph := readyCeph()
	ceph.Specializations = nil
	render := func(options PresentationOptions) string {
		var out bytes.Buffer
		if err := writeClusterInfo(WithPresentation(&out, options), io.Discard, "cluster info", storageOnly(ceph), options.Format == "json"); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	full := render(PresentationOptions{Format: "text", Width: 220, Detail: "full"})
	if !strings.Contains(full, "\n      Specializations  none\n") {
		t.Fatalf("full detail without specializations:\n%s", full)
	}
	if compact := render(PresentationOptions{Format: "text", Width: 220, Detail: "compact"}); strings.Contains(compact, "Specializations") {
		t.Fatalf("compact detail shows specializations:\n%s", compact)
	}
	if structured := render(PresentationOptions{Format: "json"}); strings.Contains(structured, "specializations") {
		t.Fatalf("json names absent specializations:\n%s", structured)
	}
}

func TestExplicitObjectUserOutputIsStructuredAndClearsCustody(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		ceph := revealedCeph(false)
		material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("ACCESS"), secrets.PasswordPart: []byte("PRIVATE")})
		ceph.ObjectUsers = []inspection.ObjectUserAccess{{Name: "documents", Gateway: "objects", Credentials: material}}
		var out bytes.Buffer
		options := PresentationOptions{Format: format, Width: 220, Detail: "full"}
		if handled, err := writeClusterInfoResult(WithPresentation(&out, options), io.Discard, "cluster info", commandResult{clusterInfo: storageOnly(ceph)}, format == "json"); err != nil || !handled {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "ACCESS") || !strings.Contains(out.String(), "PRIVATE") {
			t.Fatal("explicit S3 output missing")
		}
		if format == "json" && (!strings.Contains(out.String(), `"objectUsers"`) || !strings.Contains(out.String(), `"secretKey"`)) {
			t.Fatal("S3 JSON shape missing")
		}
		value, _ := material.Part(secrets.PasswordPart)
		for _, b := range value {
			if b != 0 {
				t.Fatal("renderer retained secret")
			}
		}
	}
}

func TestObjectUserOutputFailureClearsAllBorrowedMaterial(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		for _, invalid := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/invalid=%t", format, invalid), func(t *testing.T) {
				ceph := revealedCeph(false)
				material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("ACCESS"), secrets.PasswordPart: []byte("PRIVATE")})
				ceph.ObjectUsers = []inspection.ObjectUserAccess{{Name: "documents", Gateway: "objects", Credentials: material}}
				if invalid {
					ceph.ObjectUsers[0].Gateway = ""
				}
				var stderr bytes.Buffer
				handled, err := writeClusterInfoResult(failingWriter{}, &stderr, "cluster info", commandResult{clusterInfo: storageOnly(ceph)}, format == "json")
				if invalid {
					if handled || err != nil {
						t.Fatal("invalid result was rendered", handled, err)
					}
				} else if !handled || err == nil {
					t.Fatal("writer failure was lost", handled, err)
				}
				if strings.Contains(stderr.String(), "PRIVATE") || strings.Contains(stderr.String(), "ACCESS") {
					t.Fatal("private material reached standard error")
				}
				for _, borrowed := range []secrets.Material{material, ceph.Dashboard.Password} {
					for _, part := range borrowed.Parts() {
						value, _ := borrowed.Part(part)
						for _, b := range value {
							if b != 0 {
								t.Fatal("failed renderer retained borrowed material")
							}
						}
					}
				}
			})
		}
	}
}

func TestManagedCephAccessFieldsAlignAndKeepTheFingerprintWhole(t *testing.T) {
	var text string
	for _, fixture := range clusterGoldens() {
		if fixture.golden == "cli-cluster-info-gateway" {
			text = renderTextFixture(t, fixture)
			break
		}
	}
	_, access, found := strings.Cut(text, "\n    Access\n")
	if !found {
		t.Fatal("missing Ceph Access section")
	}
	access, _, found = strings.Cut(access, "\n    Evidence\n")
	if !found {
		t.Fatal("missing end of Ceph Access section")
	}
	fingerprint := "CD" + strings.Repeat(":0E", 31)
	values := map[string]string{
		"cluster exec":          "ready",
		"Monitors":              "rhel-01",
		"Ceph command":          "bootwright cluster exec",
		"Dashboard":             "https://mgr.storage.lab.test:9443/",
		"Certificate SHA-256":   fingerprint,
		"Alertmanager":          "https://mgr.storage.lab.test:9443/alertmanager/",
		"Endpoint mgmt-gateway": "ready",
	}
	column := -1
	for _, line := range strings.Split(access, "\n") {
		for label, value := range values {
			if !strings.HasPrefix(line, "      "+label+" ") {
				continue
			}
			index := strings.Index(line, value)
			if index < 0 || column >= 0 && column != index {
				t.Errorf("Access field %s puts %q at %d, want column %d: %s", label, value, index, column, line)
			}
			column = index
			delete(values, label)
		}
	}
	if len(values) != 0 {
		t.Fatalf("missing Access values: %v", values)
	}
}
