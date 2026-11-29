package cli

import (
	"context"
	"errors"
	"io"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	addoncatalog "github.com/crmarques/bootwright/internal/addons/catalog"
	containeraccess "github.com/crmarques/bootwright/internal/containercluster/access"
	"github.com/crmarques/bootwright/internal/containercluster/installation"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	environmentaccess "github.com/crmarques/bootwright/internal/environment/access"
	"github.com/crmarques/bootwright/internal/environment/inspection"
	environmentpreflight "github.com/crmarques/bootwright/internal/environment/preflight"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactcatalog"
	"github.com/crmarques/bootwright/internal/machine"
	machineaccess "github.com/crmarques/bootwright/internal/machine/access"
	"github.com/crmarques/bootwright/internal/machine/inventory"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/machine/sessionpolicy"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/media"
	artifactrendering "github.com/crmarques/bootwright/internal/nativeartifacts/rendering"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/encryption"
	storagerendering "github.com/crmarques/bootwright/internal/storage/rendering"
	"github.com/crmarques/bootwright/internal/trust/enrollment"
	"github.com/crmarques/bootwright/internal/workspace/catalogpurge"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
	"github.com/spf13/pflag"
)

type dispatchRecord struct {
	report    *compilation.Report
	result    commandResult
	calls     int
	path      string
	ctx       context.Context
	request   any
	err       error
	afterCall func()
	// mediaChange is the stored image a media spy shows on out before it
	// answers, as the service does before its confirmation.
	mediaChange *media.Change
	purgeResult catalogpurge.Result
	out         io.Writer
	// followed is what a logs spy streams into the follow's sink.
	followed []followedLine
}

type followedLine struct {
	logview.Line
	event bool
}

func (r *dispatchRecord) called(ctx context.Context, path string, request any) error {
	r.calls++
	r.ctx, r.path, r.request = ctx, path, request
	if r.afterCall != nil {
		r.afterCall()
	}
	return r.err
}

type contextsSpy struct{ record *dispatchRecord }

func (s contextsSpy) Init(ctx context.Context, request contexts.InitRequest) (*contexts.AdmissionResult, error) {
	return s.record.result.admission, s.record.called(ctx, "context init", request)
}

func (s contextsSpy) Update(ctx context.Context, request contexts.UpdateRequest) (*contexts.AdmissionResult, error) {
	return s.record.result.admission, s.record.called(ctx, "context update", request)
}

func (s contextsSpy) Use(ctx context.Context, request contexts.UseRequest) (*contexts.UseResult, error) {
	return s.record.result.use, s.record.called(ctx, "context use", request)
}

func (s contextsSpy) List(ctx context.Context, request contexts.ListRequest) (*contexts.ListResult, error) {
	return s.record.result.list, s.record.called(ctx, "context list", request)
}

func (s contextsSpy) Current(ctx context.Context, request contexts.CurrentRequest) (*contexts.CurrentResult, error) {
	return s.record.result.current, s.record.called(ctx, "context current", request)
}

func (s contextsSpy) Delete(ctx context.Context, request contexts.DeleteRequest) (*contexts.DeleteResult, error) {
	return s.record.result.deletion, s.record.called(ctx, "context delete", request)
}

type addOnCatalogSpy struct{ record *dispatchRecord }

func (s addOnCatalogSpy) List(ctx context.Context, request addoncatalog.ListRequest) (*addoncatalog.ListResult, error) {
	return s.record.result.addOns, s.record.called(ctx, "catalog add-ons list", request)
}

func (s addOnCatalogSpy) Describe(ctx context.Context, request addoncatalog.DescribeRequest) (*addoncatalog.DescribeResult, error) {
	return s.record.result.addOnInfo, s.record.called(ctx, "catalog add-ons info", request)
}

type secretsSpy struct{ record *dispatchRecord }

func (s secretsSpy) Set(ctx context.Context, request custody.SetRequest) (*custody.MutationResult, error) {
	return s.record.result.secretMutation, s.record.called(ctx, "secret set", request)
}

func (s secretsSpy) Generate(ctx context.Context, request custody.GenerateRequest) (*custody.MutationResult, error) {
	return s.record.result.secretMutation, s.record.called(ctx, "secret generate", request)
}

func (s secretsSpy) Check(ctx context.Context, request custody.CheckRequest) (*custody.CheckResult, error) {
	return s.record.result.secretCheck, s.record.called(ctx, "secret check", request)
}

func (s secretsSpy) List(ctx context.Context, request custody.ListRequest) (*custody.ListResult, error) {
	return s.record.result.secretList, s.record.called(ctx, "secret list", request)
}

func (s secretsSpy) Show(ctx context.Context, request custody.ShowRequest) (*custody.RevealResult, error) {
	return s.record.result.secretReveal, s.record.called(ctx, "secret show", request)
}

func (s secretsSpy) Delete(ctx context.Context, request custody.DeleteRequest) (*custody.MutationResult, error) {
	return s.record.result.secretMutation, s.record.called(ctx, "secret delete", request)
}

type encryptionSpy struct{ record *dispatchRecord }

func (s encryptionSpy) Init(ctx context.Context, request encryption.EncryptionInitRequest) (*encryption.MutationResult, error) {
	return s.record.result.encryptionMutation, s.record.called(ctx, "secret encryption init", request)
}

func (s encryptionSpy) Status(ctx context.Context, request encryption.EncryptionStatusRequest) (*encryption.StatusResult, error) {
	return s.record.result.encryptionStatus, s.record.called(ctx, "secret encryption status", request)
}

func (s encryptionSpy) Rotate(ctx context.Context, request encryption.EncryptionRotateRequest) (*encryption.MutationResult, error) {
	return s.record.result.encryptionMutation, s.record.called(ctx, "secret encryption rotate", request)
}

type mediaSpy struct{ record *dispatchRecord }

func (s mediaSpy) Add(ctx context.Context, request media.AddMediaRequest) (*media.MutationResult, error) {
	if err := s.present(ctx); err != nil {
		return nil, err
	}
	return s.record.result.mediaMutation, s.record.called(ctx, "catalog media add", request)
}

func (s mediaSpy) present(ctx context.Context) error {
	if s.record.mediaChange == nil {
		return nil
	}
	return NewMediaChangePresenter(s.record.out).PresentMediaChange(ctx, *s.record.mediaChange)
}

func (s mediaSpy) List(ctx context.Context, request media.ListMediaRequest) (*media.ListResult, error) {
	return s.record.result.mediaList, s.record.called(ctx, "catalog media list", request)
}

func (s mediaSpy) Delete(ctx context.Context, request media.DeleteMediaRequest) (*media.MutationResult, error) {
	if err := s.present(ctx); err != nil {
		return nil, err
	}
	return s.record.result.mediaMutation, s.record.called(ctx, "catalog media delete", request)
}

type catalogPurgeSpy struct{ record *dispatchRecord }

func (s catalogPurgeSpy) Purge(ctx context.Context, request catalogpurge.Request) (catalogpurge.Result, error) {
	return s.record.purgeResult, s.record.called(ctx, "catalog "+string(request.Kind)+" purge", request)
}

type desiredStateSpy struct{ record *dispatchRecord }

func (s desiredStateSpy) Validate(ctx context.Context, request compilation.ValidateRequest) (*compilation.Report, error) {
	return s.record.report, s.record.called(ctx, "validate", request)
}

func (s desiredStateSpy) RenderEffective(ctx context.Context, request compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	return s.record.result.effective, s.record.called(ctx, "render effective", request)
}

type controllerSpy struct{ record *dispatchRecord }

func (s controllerSpy) CheckInstallation(ctx context.Context, name string) (*prerequisites.Report, error) {
	return s.record.result.controller, s.record.called(ctx, "install --check", name)
}

func (s controllerSpy) Setup(ctx context.Context, request prerequisites.SetupRequest) (*prerequisites.Report, error) {
	return s.record.result.controller, s.record.called(ctx, "install", request)
}

func (s controllerSpy) Rebind(ctx context.Context, request prerequisites.RebindRequest) (*prerequisites.RebindResult, error) {
	return s.record.result.rebind, s.record.called(ctx, "rebind-host", request)
}

func (s controllerSpy) Uninstall(ctx context.Context, request prerequisites.UninstallRequest) (*prerequisites.UninstallResult, error) {
	return s.record.result.uninstall, s.record.called(ctx, "uninstall", request)
}

type environmentSpy struct{ record *dispatchRecord }

func (s environmentSpy) Preflight(ctx context.Context, request environmentpreflight.PreflightRequest) (*environmentpreflight.Report, error) {
	return nil, s.record.called(ctx, "apply --dry-run", request)
}

func (s environmentSpy) ListClusters(ctx context.Context, request inspection.ListClustersRequest) (*inspection.ListResult, error) {
	return s.record.result.clusterList, s.record.called(ctx, "cluster list", request)
}

func (s environmentSpy) ClusterInfo(ctx context.Context, request inspection.ClusterInfoRequest) (*inspection.InfoResult, error) {
	return s.record.result.clusterInfo, s.record.called(ctx, "cluster info", request)
}

func (s environmentSpy) ClientKeyring(ctx context.Context, request inspection.KeyringRequest) (*inspection.KeyringResult, error) {
	return s.record.result.keyring, s.record.called(ctx, "cluster keyring", request)
}

func (s environmentSpy) ClusterRsh(ctx context.Context, request environmentaccess.ClusterRshRequest) (*machine.SessionResult, error) {
	return s.record.result.session, s.record.called(ctx, "cluster rsh", request)
}

func (s environmentSpy) ClusterExec(ctx context.Context, request environmentaccess.ClusterExecRequest) (*machine.SessionResult, error) {
	return s.record.result.session, s.record.called(ctx, "cluster exec", request)
}

type lifecycleSpy struct{ record *dispatchRecord }

func (s lifecycleSpy) Plan(ctx context.Context, request lifecycle.PlanRequest) (*lifecycle.PlanResult, error) {
	return s.record.result.lifecyclePlan, s.record.called(ctx, string(request.Verb)+" --dry-run", request)
}

func (s lifecycleSpy) Status(ctx context.Context, request lifecycle.StatusRequest) (*lifecycle.StatusResult, error) {
	return s.record.result.lifecycleStatus, s.record.called(ctx, "status", request)
}

func (s lifecycleSpy) Diff(ctx context.Context, request lifecycle.DiffRequest) (*lifecycle.DiffResult, error) {
	result := s.record.result.lifecycleDiff
	if result != nil {
		lifecycle.Judge(result)
	}
	return result, s.record.called(ctx, "diff", request)
}

func (s lifecycleSpy) Apply(ctx context.Context, request lifecycle.ApplyRequest) (*lifecycle.OperationResult, error) {
	return s.record.result.lifecycleOperation, s.record.called(ctx, "apply", request)
}

func (s lifecycleSpy) Destroy(ctx context.Context, request lifecycle.DestroyRequest) (*lifecycle.OperationResult, error) {
	return s.record.result.lifecycleOperation, s.record.called(ctx, "destroy", request)
}

type artifactsSpy struct{ record *dispatchRecord }

func (s artifactsSpy) Render(ctx context.Context, request artifactrendering.RenderRequest) (*artifactrendering.Result, error) {
	return s.record.result.rendered, s.record.called(ctx, "render effective", request)
}

type installerSpy struct{ record *dispatchRecord }

func (s installerSpy) Render(ctx context.Context, request installation.RenderInstallerRequest) error {
	return s.record.called(ctx, "render installer", request)
}

type storageArtifactsSpy struct{ record *dispatchRecord }

func (s storageArtifactsSpy) Render(ctx context.Context, request storagerendering.RenderArtifactsRequest) error {
	return s.record.called(ctx, "render storage", request)
}

type machineInventorySpy struct{ record *dispatchRecord }

func (s machineInventorySpy) List(ctx context.Context, request inventory.ListRequest) (*inventory.ListResult, error) {
	return s.record.result.machines, s.record.called(ctx, "machine list", request)
}

type machineAccessSpy struct{ record *dispatchRecord }

func (s machineAccessSpy) Rsh(ctx context.Context, request machineaccess.RshRequest) (*machine.SessionResult, error) {
	return s.record.result.session, s.record.called(ctx, "machine rsh", request)
}

func (s machineAccessSpy) Exec(ctx context.Context, request machineaccess.ExecRequest) (*machine.SessionResult, error) {
	return s.record.result.session, s.record.called(ctx, "machine exec", request)
}

func (s machineAccessSpy) Copy(ctx context.Context, request machineaccess.CopyRequest) (*machineaccess.CopyResult, error) {
	return s.record.result.copy, s.record.called(ctx, "machine cp", request)
}

func (s machinePowerSpy) Check(ctx context.Context, request power.CheckRequest) (*power.CheckResult, error) {
	return s.record.result.machineCheck, s.record.called(ctx, "machine check", request)
}

func (s machinePowerSpy) MediaStatus(ctx context.Context, request power.MediaStatusRequest) (*power.MediaStatusResult, error) {
	return s.record.result.mediaStatus, s.record.called(ctx, "machine media status", request)
}

type machinePowerSpy struct{ record *dispatchRecord }

func (s machinePowerSpy) Start(ctx context.Context, request power.PowerRequest) (*power.Results, error) {
	return s.record.result.power, s.record.called(ctx, "machine start", request)
}

func (s machinePowerSpy) Stop(ctx context.Context, request power.PowerRequest) (*power.Results, error) {
	return s.record.result.power, s.record.called(ctx, "machine stop", request)
}

func (s machinePowerSpy) Restart(ctx context.Context, request power.PowerRequest) (*power.Results, error) {
	return s.record.result.power, s.record.called(ctx, "machine restart", request)
}

func (s machinePowerSpy) EjectMedia(ctx context.Context, request power.PowerRequest) (*power.Results, error) {
	return s.record.result.power, s.record.called(ctx, "machine media eject", request)
}

type machineTrustSpy struct{ record *dispatchRecord }

func (s machineTrustSpy) Enroll(ctx context.Context, request enrollment.EnrollRequest) (*enrollment.Report, error) {
	return s.record.result.trust, s.record.called(ctx, "machine trust", request)
}

type clusterAccessSpy struct{ record *dispatchRecord }

func (s clusterAccessSpy) OC(ctx context.Context, request containeraccess.OCRequest) (*containeraccess.Handoff, error) {
	return s.record.result.handoff, s.record.called(ctx, "cluster oc", request)
}

func (s clusterAccessSpy) Kubectl(ctx context.Context, request containeraccess.KubectlRequest) (*containeraccess.Handoff, error) {
	return s.record.result.handoff, s.record.called(ctx, "cluster kubectl", request)
}

func (s clusterAccessSpy) Kubeconfig(ctx context.Context, request containeraccess.KubeconfigRequest) (*containeraccess.KubeconfigResult, error) {
	return s.record.result.kubeconfig, s.record.called(ctx, "cluster kubeconfig", request)
}

type logsSpy struct{ record *dispatchRecord }

func (s logsSpy) Show(ctx context.Context, selection logview.Selection) (*logview.Result, error) {
	return s.record.result.logs, s.record.called(ctx, "logs", selection)
}

func (s logsSpy) Follow(ctx context.Context, selection logview.Selection, sink logview.Sink) (*logview.Summary, error) {
	err := s.record.called(ctx, "logs", selection)
	for _, line := range s.record.followed {
		if line.event {
			err = errors.Join(err, sink.Event(line.Line))
		} else {
			err = errors.Join(err, sink.Output(line.Line))
		}
	}
	return s.record.result.logsFollow, err
}

func dispatchSpies(record *dispatchRecord) Services {
	return Services{
		Contexts:              contextsSpy{record},
		Policy:                policySpy{record},
		AddOnCatalog:          addOnCatalogSpy{record},
		Secrets:               secretsSpy{record},
		Encryption:            encryptionSpy{record},
		Media:                 mediaSpy{record},
		ArtifactCatalog:       artifactCatalogSpy{},
		CatalogPurge:          catalogPurgeSpy{record},
		DesiredState:          desiredStateSpy{record},
		Controller:            controllerSpy{record},
		EnvironmentPreflight:  environmentSpy{record},
		EnvironmentInspection: environmentSpy{record},
		AdminCredentials:      environmentSpy{record},
		SignOn:                environmentSpy{record},
		EnvironmentAccess:     environmentSpy{record},
		Lifecycle:             lifecycleSpy{record},
		Artifacts:             artifactsSpy{record},
		Installer:             installerSpy{record},
		StorageArtifacts:      storageArtifactsSpy{record},
		MachineInventory:      machineInventorySpy{record},
		MachineAccess:         machineAccessSpy{record},
		MachineCopy:           machineAccessSpy{record},
		DiskCheck: func(ctx context.Context, request inventory.DiskCheckRequest) (*inventory.DiskCheckReport, error) {
			return record.result.diskCheck, record.called(ctx, diskCheckPath, request)
		},
		MachinePower:      machinePowerSpy{record},
		MachineDiscovery:  machineDiscoverySpy{record},
		MachineEnrollment: lifecycleSpy{record},
		MachineTrust:      machineTrustSpy{record},
		ClusterAccess:     clusterAccessSpy{record},
		Logs:              logsSpy{record},
	}
}

func dispatchFlags() *pflag.FlagSet {
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	for name, value := range map[string]string{
		"wwn": "0x5000000000000001", "size-bytes": "8192", "serial-number": "EXAMPLE-DISK",
		"context": "example", "name": "demo", "client": "vm-disks", "ssh-id-file": "key.pem",
		"ssh-user": "operator", "clusters": "first,second", "machines": "",
		"replace": "node-b", "expect": "", "host-public-key-file": "", "object-user": "", "node": "node-a", "version": "", "part": "private-key",
		"from-file": "", "from-url": "https://example.invalid/image.iso", "from-url-file": "",
		"sha256":     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"value-file": "secret.bin", "password-file": "", "certificate-file": "",
		"private-key-file": "", "public-key-file": "", "type": "local-keyring",
		"username": "", "input-dir": "inputs", "output-dir": "artifacts",
		"stage": "infrastructure-services,substrates", "until": "compact.gitops",
		"operation": "", "block": "", "attempt": "", "run": "", "install": "",
		"history-cursor": "cursor", "parallelism": "16", "login": "prometheus,grafana",
	} {
		flags.String(name, value, "")
	}
	for _, name := range []string{
		"yes", "purge", "allow-orphans", "short", "renew", "checksums", "dry-run", "check", "keep-going",
		"sensitive", "secrets", "power-status", "history", "update-policy",
		"ssh-ask-sudo-password", "ssh-user-for-provisioned", "observe", "origins", "overwrite",
	} {
		flags.Bool(name, true, "")
	}
	flags.Bool("password-stdin", false, "")
	flags.Bool("ssh-ask-password", false, "")
	flags.Bool("raw", false, "")
	flags.Bool("referenced-secret", false, "")
	flags.Bool("follow", false, "")
	flags.Bool("value-stdin", false, "")
	flags.StringArray("file", []string{"inputs"}, "")
	flags.StringArray("authorize", []string{"data-loss", "erase=srv-01:retain,erase=srv-02:metadataClear"}, "")
	flags.StringArray("unregistered", []string{"rhel-01, rhel-02", "rhel-03"}, "")
	return flags
}

type machineDiscoverySpy struct{ record *dispatchRecord }

func (s machineDiscoverySpy) Discover(ctx context.Context, r diskdiscovery.DiscoverRequest) (*diskdiscovery.DiscoverResult, error) {
	return s.record.result.machineDiscovery, s.record.called(ctx, "machine discover", r)
}
func (s machineDiscoverySpy) PlanDiscovery(ctx context.Context, r diskdiscovery.DiscoverRequest) (*lifecycle.PlanResult, error) {
	return s.record.result.lifecyclePlan, s.record.called(ctx, "machine discover", r)
}
func (s machineDiscoverySpy) Inventory(ctx context.Context, r diskdiscovery.InventoryRequest) (*diskdiscovery.InventoryResult, error) {
	return s.record.result.diskInventories, s.record.called(ctx, "machine inventory", r)
}

func (s environmentSpy) Suspend(ctx context.Context, request lifecycle.SignOnRequest) (*lifecycle.SignOnResult, error) {
	return s.record.result.signOn, s.record.called(ctx, "cluster sign-on suspend", request)
}

func (s environmentSpy) Resume(ctx context.Context, request lifecycle.SignOnRequest) (*lifecycle.SignOnResult, error) {
	return s.record.result.signOn, s.record.called(ctx, "cluster sign-on resume", request)
}

func (s environmentSpy) UpdateAdminCredentials(ctx context.Context, request lifecycle.UpdateAdminCredentialsRequest) (*lifecycle.UpdateAdminCredentialsResult, error) {
	return s.record.result.adminCredentials, s.record.called(ctx, "cluster update-admin-creds", request)
}

type policySpy struct{ record *dispatchRecord }

func policyGrants() []sessionpolicy.Grant {
	return []sessionpolicy.Grant{
		{Name: "diagnostics", Subjects: []api.PolicySubject{{Group: "PLATFORM_SUPPORT"}, {User: "analyst"}}, ClusterRefs: []string{"apps"}, MachineRefs: []string{"gateway"}, Machines: []string{"gateway", "worker"}, RemoteUser: "core", Commands: [][]string{{"/usr/bin/uptime"}}},
		{Name: "support", Subjects: []api.PolicySubject{{User: "analyst"}}, Machines: []string{"worker"}, RemoteUser: "core", Shell: true},
	}
}

const installedPolicyYAML = `apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: lab
spec:
  grants:
    - name: diagnostics
      subjects:
        - group: PLATFORM_SUPPORT
        - user: analyst
      targets:
        machineRefs:
          - gateway
        clusterRefs:
          - apps
      remoteUser: core
      exec:
        commands:
          - - /usr/bin/uptime
    - name: support
      subjects:
        - user: analyst
      targets:
        machineRefs:
          - worker
      remoteUser: core
      rsh: {}
`

type policySetRequest struct {
	file  string
	check bool
}

func (p policySpy) Set(ctx context.Context, name, file string, check bool) (string, []sessionpolicy.Grant, error) {
	return name, policyGrants(), p.record.called(ctx, "policy set", policySetRequest{file: file, check: check})
}

func (p policySpy) Show(ctx context.Context, name string) (string, *api.SessionAccessPolicy, []byte, error) {
	document := p.record.result.policyDocument
	if len(document) == 0 {
		return name, nil, nil, p.record.called(ctx, "policy show", name)
	}
	policy, err := sessionpolicy.Decode(document, name)
	if err != nil {
		return "", nil, nil, err
	}
	return name, &policy, document, p.record.called(ctx, "policy show", name)
}

func (p policySpy) Delete(ctx context.Context, name string, confirmed bool) (string, bool, error) {
	return name, p.record.result.policyDelete != nil && p.record.result.policyDelete.Deleted, p.record.called(ctx, "policy delete", confirmed)
}

func (p policySpy) Permissions(ctx context.Context, name string) (string, []sessionpolicy.Grant, error) {
	return name, policyGrants(), p.record.called(ctx, "policy permissions", name)
}

func (s lifecycleSpy) Prepare(ctx context.Context, request lifecycle.PrepareRequest) (*lifecycle.OperationResult, error) {
	return s.record.result.lifecycleOperation, s.record.called(ctx, "machine enroll", request)
}

func (s lifecycleSpy) PlanPreparation(ctx context.Context, request lifecycle.PrepareRequest) (*lifecycle.PlanResult, error) {
	return s.record.result.lifecyclePlan, s.record.called(ctx, "machine enroll", request)
}

type artifactCatalogSpy struct{}

func artifactFixture() artifactcatalog.Entry {
	return artifactcatalog.Entry{Name: "helm-archive", Size: 5, SHA256: "1111111111111111111111111111111111111111111111111111111111111111"}
}

func (artifactCatalogSpy) Add(context.Context, artifactcatalog.Entry, string) (artifactcatalog.Entry, bool, error) {
	return artifactFixture(), true, nil
}

func (artifactCatalogSpy) List(context.Context, string) ([]artifactcatalog.Row, error) {
	return []artifactcatalog.Row{{Entry: artifactFixture(), Source: "local file", Holders: []string{}}}, nil
}

func (artifactCatalogSpy) Delete(context.Context, string, bool) (artifactcatalog.Entry, error) {
	return artifactFixture(), nil
}
