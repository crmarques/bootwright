package architecture_test

import (
	"go/ast"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type valueReview struct {
	keys, reason string
	helper       bool
}

// Each producer declares the public values it supplies to the adapter, and
// helpers account for the values they add before the invocation is built.
var reviewedInvocationValues = map[string]valueReview{
	"internal/addons/clusterobjects/driver/run.go:Run":                                {keys: "block evidence oc operation registered removal secretSources", reason: "the controller tool, operation lineage, the removal read selector and Secret placement file names"},
	"internal/containercluster/agentinstall/admin_credentials.go:bindAdminCredential": {keys: "client", reason: "the installed client executable path"},
	"internal/containercluster/agentinstall/capability.go:runWithOutputs":             {keys: "incarnation installer oc sshKey", reason: "the context incarnation, installed tools and SSH public key"},
	"internal/containercluster/agentinstall/install.go:pinValues":                     {keys: "linuxPreflightUntil", reason: "the deadline and proved identities for each frozen node", helper: true},
	"internal/containercluster/agentinstall/install.go:runWithOutputs":                {keys: "keeps observes toolValue()", reason: "the installed tools and observation or retained-host selectors"},
	"internal/containercluster/agentinstall/volume.go:volumeValues":                   {keys: "agentConfigBase64 rootVolumesBase64", reason: "the typed agent configuration and resolved root-volume proofs", helper: true},
	"internal/infrastructureservices/mirrorfill/fill.go:run":                          {keys: "creator", reason: "the original apply owner of the mirrored content"},
	"internal/infrastructureservices/managedservice/service.go:run":                   {keys: "creator fingerprint projection", reason: "the original apply ID, listener certificate fingerprint and projection selection"},
	"internal/machine/identity.go:PinValues":                                          {keys: "pinnedRootVolumeBase64 pinnedSerialBase64 pinnedUUIDBase64", reason: "the encoded hardware identity proved by the Machine block", helper: true},
	"internal/machine/power/read.go:readValues":                                       {keys: "", reason: "the frozen survey indexes already-reviewed Machine pins", helper: true},
	"internal/machine/power/registered.go:DriveRegistered":                            {keys: "lifecyclePower proveControllerSystem", reason: "the registered power and system-proof selectors with reviewed Machine pins"},
	"internal/machine/power/service.go:invocation":                                    {keys: "", reason: "passes only the already-reviewed Machine pins"},
	"internal/machine/power/service.go:physicalProofs":                                {keys: "controllerHostMACsBase64 controllerHostUUIDBase64 expectedMACsBase64", reason: "the controller and Machine hardware identities used to compare the target", helper: true},
	"internal/machine/power/service.go:readInvocation":                                {keys: "", reason: "passes the already-reviewed pins by survey index"},
	"internal/managedos/diskdiscovery/capability.go:invoke":                           {keys: "bindingBase64", reason: "the frozen discovery binding"},
	"internal/managedos/hostfirewall/capability.go:run":                               {keys: "hostKey mark restrictions services", reason: "the host public key, ownership mark, rendered listener restrictions and service grants"},
	"internal/managedos/installation/capability.go:applyRefusals":                     {keys: "authorizedKey fleetKeyType generatedHostKeyType installationProved", reason: "the public fleet key, algorithms and installation proof", helper: true},
	"internal/managedos/installation/capability.go:boundHostKey":                      {keys: "hostKey hostKeyType", reason: "the host public key and algorithm", helper: true},
	"internal/managedos/installation/capability.go:pinValues":                         {keys: "installerUUID rootVolumeSize rootVolumeWWN", reason: "the proved installer identity and logical root volume", helper: true},
	"internal/managedos/installation/capability.go:run":                               {keys: "creator marker observes probeSeconds settleInstallerMedia unregister", reason: "the original apply owner, the installation marker, the interrupted-media settlement selector and registration or observation selection"},
	"internal/managedos/installation/tree.go:run":                                     {keys: "creator", reason: "the original apply owner of the published tree"},
	"internal/managedos/installation/discovered_kickstart.go:guardedRootValues":       {keys: "guardedRoot installationProved", reason: "the guarded-root and installation proof selectors", helper: true},
	"internal/managedos/physicalerase/capability.go:invoke":                           {keys: "applyOperation authorizedKey originalAttempt relaxationBase64 rootWWNBase64", reason: "the erase lineage, authorized public key and proved device identity"},
	"internal/managedos/physicalerase/relaxation.go:withdraw":                         {keys: "applyOperation originalAttempt relaxationBase64", reason: "the erase lineage, authorized public key and proved device identity"},
	"internal/managedos/providedledger/ledger.go:Values":                              {keys: "ledgerContext ledgerDestroy ledgerOperation ledgerOwnership ledgerRelease ledgerRollback", reason: "the provided-host record stamp, rollback grant and releasing operation", helper: true},
	"internal/managedos/providedhostname/capability.go:run":                           {keys: "", reason: "passes the reviewed provided-host record stamp without adding any"},
	"internal/managedos/providedregistration/capability.go:run":                       {keys: "", reason: "passes the reviewed provided-host record stamp without adding any"},
	"internal/managedos/providedtime/capability.go:run":                               {keys: "", reason: "passes the reviewed provided-host record stamp without adding any"},
	"internal/managedos/providedupdate/capability.go:run":                             {keys: "owner", reason: "the operation owner stamp"},
	"internal/reconciliation/lifecycle/invocation.go:RunFor":                          {keys: "", reason: "copies the capability values without making any"},
	"internal/storage/ceph/admin_credentials.go:bind":                                 {keys: "incarnation login", reason: "the login name and cluster incarnation"},
	"internal/storage/ceph/host.go:run":                                               {keys: "kept removal waivedRoot", reason: "the kept-host, removal and waived-root selectors"},
	"internal/storage/ceph/host_reading.go:sharedHosts":                               {keys: "hostsReading reading", reason: "the public cluster reading, retirement selection and bounded deadlines", helper: true},
	"internal/storage/ceph/image.go:run":                                              {keys: "egress", reason: "the matched egress route descriptor, whose credentials use files"},
	"internal/storage/ceph/kept_removal.go:keptTeardown":                              {keys: "retirement", reason: "the public cluster reading, retirement selection and bounded deadlines", helper: true},
	"internal/storage/ceph/manager_retirement.go:managerRound":                        {keys: "retirement skipped", reason: "the public cluster reading, retirement selection and bounded deadlines", helper: true},
	"internal/storage/ceph/materials.go:invokeFor":                                    {keys: "runDeadlineValue", reason: "the public cluster reading, retirement selection and bounded deadlines"},
	"internal/storage/ceph/materials.go:runFor":                                       {keys: "reading", reason: "the public cluster reading, retirement selection and bounded deadlines", helper: true},
	"internal/storage/ceph/signon.go:runLending":                                      {keys: "", reason: "passes the reviewed suspension values without adding any"},
	"internal/storage/ceph/signon_suspend.go:SuspendSignOn":                           {keys: "signOnBaseline", reason: "the recorded baseline or suspended observation selection", helper: true},
	"internal/storage/ceph/signon_suspend.go:observeSuspended":                        {keys: "signOn", reason: "the recorded baseline or suspended observation selection", helper: true},
	"internal/storage/ceph/tiebreaker_removal.go:tiebreaker":                          {keys: "retirement", reason: "the public cluster reading, retirement selection and bounded deadlines", helper: true},
	"internal/substrate/kubevirt/capability.go:machineInvocation":                     {keys: "block operation pinned registered", reason: "the operation lineage and proved host and VirtualMachine receipts"},
	"internal/substrate/kubevirt/root_reset.go:rootDisk":                              {keys: "pinned rootReset rootResetStep", reason: "the reset lineage and ownership proof"},
	"internal/substrate/kubevirt/start_power.go:StartPower":                           {keys: "startPower", reason: "the pre-start observation selector"},
	"internal/substrate/libvirt/capability.go:run":                                    {keys: "creator removalObservation", reason: "the original apply owner and the removal observation selector"},
	"internal/substrate/libvirt/capability.go:runMachine":                             {keys: "creator inspectDefinition", reason: "the original apply owner and the persistent definition selector"},
	"internal/substrate/libvirt/host_quiescence.go:Quiescent":                         {keys: "creator machines quiescence", reason: "the original apply owner and the Machines within the quiescence request"},
	"internal/substrate/libvirt/root_reset.go:rootDisk":                               {keys: "creator rootReset rootResetStep", reason: "the original apply owner and the registered removal and reset step"},
	"internal/substrate/libvirt/start_power.go:StartPower":                            {keys: "bootstrap creator startPower", reason: "the original apply owner and the power and bootstrap observation selectors"},
	"internal/substrate/vsphere/capability.go:run":                                    {keys: "block intents operation pinned registered", reason: "the operation lineage, the creation intents its apply recorded and previously proved vCenter identities"},
	"internal/substrate/vsphere/root_reset.go:rootDisk":                               {keys: "block intents operation pinned registered rootReset rootResetStep", reason: "the original apply owner and VMDK receipt, and the registered removal and reset step"},
}

func TestEveryInvocationValueHasAPublicReason(t *testing.T) {
	found := map[string]map[string]bool{}
	for _, source := range productionSources(t) {
		for _, declaration := range source.syntax.Decls {
			fn, ok := declaration.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			location := source.path + ":" + fn.Name.Name
			reaches, keys := invocationValueKeys(fn.Body)
			if reaches || reviewedInvocationValues[location].helper {
				found[location] = keys
			}
		}
	}
	for _, location := range slices.Sorted(maps.Keys(found)) {
		review, ok := reviewedInvocationValues[location]
		keys := strings.Join(slices.Sorted(maps.Keys(found[location])), " ")
		if !ok || review.reason == "" || keys != review.keys {
			t.Errorf("%s passes public value keys %q, reviewed %q", location, keys, review.keys)
		}
	}
	for location := range reviewedInvocationValues {
		if _, ok := found[location]; !ok {
			t.Errorf("%s has no public value producer", location)
		}
	}
}

func invocationValueKeys(body *ast.BlockStmt) (bool, map[string]bool) {
	aliases := valueAliases(body)
	keys := map[string]bool{}
	reaches := false
	ast.Inspect(body, func(node ast.Node) bool {
		switch item := node.(type) {
		case *ast.CompositeLit:
			switch typ := item.Type.(type) {
			case *ast.MapType:
				key, k := typ.Key.(*ast.Ident)
				value, v := typ.Value.(*ast.Ident)
				if k && v && key.Name == "string" && value.Name == "string" {
					for _, element := range item.Elts {
						if field, ok := element.(*ast.KeyValueExpr); ok {
							reviewValueKey(keys, field.Key)
						}
					}
				}
			case *ast.SelectorExpr:
				if typ.Sel.Name == "Invocation" || typ.Sel.Name == "RunRequest" {
					for _, element := range item.Elts {
						if field, ok := element.(*ast.KeyValueExpr); ok && isValueField(field.Key) {
							reaches = true
						}
					}
				}
			case *ast.Ident:
				if typ.Name == "RunRequest" {
					for _, element := range item.Elts {
						if field, ok := element.(*ast.KeyValueExpr); ok && isValueField(field.Key) {
							reaches = true
						}
					}
				}
			}
		case *ast.AssignStmt:
			for _, target := range item.Lhs {
				switch field := target.(type) {
				case *ast.SelectorExpr:
					reaches = reaches || isValueField(field.Sel)
				case *ast.IndexExpr:
					if ident, ok := field.X.(*ast.Ident); ok && aliases[ident.Name] {
						reviewValueKey(keys, field.Index)
					}
					if selector, ok := field.X.(*ast.SelectorExpr); ok && isValueField(selector.Sel) {
						reviewValueKey(keys, field.Index)
						reaches = true
					}
				}
			}
		}
		return true
	})
	return reaches, keys
}

func valueAliases(body *ast.BlockStmt) map[string]bool {
	aliases := map[string]bool{"values": true}
	type assignment struct{ target, source string }
	var assignments []assignment
	ast.Inspect(body, func(node ast.Node) bool {
		switch item := node.(type) {
		case *ast.KeyValueExpr:
			if isValueField(item.Key) {
				if name, ok := item.Value.(*ast.Ident); ok {
					aliases[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			if len(item.Lhs) != len(item.Rhs) {
				break
			}
			for i, target := range item.Lhs {
				name, ok := target.(*ast.Ident)
				if !ok {
					continue
				}
				switch value := item.Rhs[i].(type) {
				case *ast.Ident:
					assignments = append(assignments, assignment{name.Name, value.Name})
				case *ast.SelectorExpr:
					if isValueField(value.Sel) {
						aliases[name.Name] = true
					}
				}
			}
		}
		return true
	})
	for changed := true; changed; {
		changed = false
		for _, relation := range assignments {
			if aliases[relation.target] == aliases[relation.source] {
				continue
			}
			aliases[relation.target], aliases[relation.source] = true, true
			changed = true
		}
	}
	return aliases
}

func isValueField(expression ast.Expr) bool {
	name, ok := expression.(*ast.Ident)
	return ok && (name.Name == "Values" || name.Name == "MaterialValues")
}

func reviewValueKey(keys map[string]bool, expression ast.Expr) {
	switch item := expression.(type) {
	case *ast.BasicLit:
		if value, err := strconv.Unquote(item.Value); err == nil {
			keys[value] = true
		}
	case *ast.BinaryExpr:
		reviewValueKey(keys, item.X)
	case *ast.Ident:
		keys[item.Name] = true
	case *ast.CallExpr:
		if fn, ok := item.Fun.(*ast.Ident); ok {
			keys[fn.Name+"()"] = true
		}
		if fn, ok := item.Fun.(*ast.SelectorExpr); ok {
			keys[fn.Sel.Name+"()"] = true
		}
	}
}
