// Package providers binds the admitted graph to its native implementations.
// Missing capabilities remain visible to preview and prevent execution.
package providers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

func Bind(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, local services.LocalRunner, continuing bool) (map[string]engine.Driver, error) {
	if err := op.Plan.CheckLifecycle(); err != nil {
		return nil, err
	}
	if err := active.PinCredentials(op, continuing); err != nil {
		return nil, err
	}
	rt := newRuntime(active, b, op)
	rt.store = store
	recorded, err := active.Records()
	if err != nil {
		return nil, err
	}
	if err = rt.prepareTools(ctx, recorded); err != nil {
		return nil, err
	}
	rt.allocated = map[string]*api.MachineProfile{}
	for id, r := range recorded.Records {
		// When enrollment and allocation are separate, only the allocation
		// proves the hardware. Map iteration order must never select a newer
		// profile from enrollment for an already created guest.
		if r.Profile == nil || r.Creator == "" {
			continue
		}
		if id == r.Object+"/allocate" || id == r.Object && recorded.Records[id+"/allocate"].Creator == "" {
			rt.allocated[r.Object] = r.Profile
		}
	}
	if err := rt.uniqueMACs(); err != nil {
		return nil, err
	}
	rt.entries, err = delivery.Applications(b)
	if err != nil {
		return nil, err
	}
	index := rt.index
	result := map[string]engine.Driver{}
	for i, s := range op.Plan.Steps {
		o := index[s.Object]
		switch spec := o.Spec.(type) {
		case *api.AddonBindingSpec:
			d, err := rt.packageStep(s)
			if err != nil {
				return nil, err
			}
			if a := d.step.Ansible; a != nil && (a.VendorScript == "" || d.run.Binding.Addon.Name == "fdf-external-ceph") {
				if run, ok := local.(packageRunner); ok {
					result[s.ID] = &playStep{packageStep: d, runner: run}
				}
			}
			if s.Action == "adopt" || s.Action == "reconcile" {
				child, err := rt.child(s)
				if err != nil {
					return nil, err
				}
				result[s.ID] = child
			}
			if s.Action == "placeSecrets" || s.Action == "direct" || s.Action == "bootstrap" || s.Action == "k8s" {
				result[s.ID] = directStep{d}
			}
		case *api.OpenShiftClusterSpec:
			if s.Action == "join" {
				worker, err := rt.worker(s, o.Metadata.Name, result)
				if err != nil {
					return nil, err
				}
				if recorded.Records[s.ID].Creator == "" {
					worker.host.requestRootInventory(worker.node.machine.Hardware)
				}
				result[s.ID] = worker
				continue
			}
			if run, ok := local.(preparingRunner); ok && s.Action == "install" {
				if recorded.Records[s.ID].Outcome != "done" {
					for _, n := range spec.Nodes {
						id := "Machine/" + n.MachineRef
						if host, ok := result[id].(*physical); ok {
							host.requestRootInventory(index[id].Spec.(*api.MachineSpec).Hardware)
						}
					}
				}
				result[s.ID] = clusterInstall{runtime: rt, run: run, drivers: result, name: o.Metadata.Name, spec: spec}
			}
		case *api.CephClusterSpec:
			if run, ok := local.(cephRunner); ok {
				result[s.ID] = cephInstall{storage{rt, run, o.Metadata.Name}, local, nil}
			}
		case *api.CephReplicationSpec:
			if run, ok := local.(cephRunner); ok {
				result[s.ID] = replication{cephInstall{storage{rt, run, spec.ClusterRef}, local, &o}, spec}
			}
		case *api.CephSMBResourceSpec, *api.CephNFSExportSpec, *api.CephNVMeoFSubsystemSpec, *api.CephClientSpec, *api.CephObjectGatewaySpec, *api.CephObjectUserSpec, *api.CephObjectBucketSpec, *api.CephPoolSpec, *api.CephFilesystemSpec, *api.CephRBDImageSpec, *api.CephSubvolumeSpec, *api.CephPlacementPolicySpec:
			if run, ok := local.(cephRunner); ok {
				cluster := cephClusterRef(o)
				if cluster == "" {
					return nil, unverifiedCeph
				}
				result[s.ID] = cephInstall{storage{rt, run, cluster}, local, &o}
			}
		case *api.GitOpsBindingSpec:
			d, err := rt.route(s, spec)
			if err != nil {
				return nil, err
			}
			if s.Action == "activate" {
				result[s.ID] = activation{d}
			}
			if s.Action == "authorize" {
				result[s.ID] = d
			}
		case *api.GitServerSpec:
			result[s.ID] = gitServer{rt, spec}
		case *api.GitRepositorySpec:
			server := index["GitServer/"+spec.ServerRef].Spec.(*api.GitServerSpec)
			result[s.ID] = publication{gitServer{rt, server}, o.Metadata.Name, spec}
		case *api.GitOpsEngineSpec:
			result[s.ID] = engineCheck{rt, spec.Managed.AddonBindingRef}
		case *api.FleetSpec:
			result[s.ID] = fleetDeclaration{}
		case *api.NetworkSpec:
			if spec.Libvirt != nil && s.Ownership == "managed" {
				if h, ok := result["MachineProvider/"+spec.Libvirt.ProviderRef].(*hypervisor); ok && h.managed[o.Metadata.Name] != nil {
					result[s.ID] = libvirtNetwork{h, h.managed[o.Metadata.Name]}
				}
			}
			if spec.Libvirt == nil && s.Action == "declare" && s.Ownership == "external" {
				result[s.ID] = externalNetwork{}
			}
		case *api.SecretSpec:
			secret := workspace.SecretDriver{Context: active, Spec: spec, Pins: op.SecretVersions}
			if s.Action == "enroll" {
				driver, err := rt.ownerEnrollment(s, secret)
				if err != nil {
					return nil, err
				}
				result[s.ID] = driver
			} else {
				result[s.ID] = secret
			}
		case *api.MachineImageSpec:
			if spec.Artifact != "" {
				result[s.ID] = workspace.ArtifactDriver{Store: store, Name: spec.Artifact, Expected: spec.SHA256}
			} else {
				source, err := url.Parse(spec.URL)
				if err != nil || source.Scheme != "https" || source.User != nil || source.Hostname() == "" || source.Fragment != "" {
					return nil, mediaUnavailable
				}
				result[s.ID] = machineMedia{rt, spec, source}
			}
		case *api.MachineProviderSpec:
			if local != nil && spec.Libvirt != nil {
				h, err := rt.libvirt(local, o.Metadata.Name, spec.Libvirt)
				if err != nil {
					return nil, err
				}
				result[s.ID] = h
			}
			if run, ok := local.(preparingRunner); ok && spec.VSphere != nil {
				result[s.ID] = &sphereHost{runtime: rt, run: run, spec: spec.VSphere, name: o.Metadata.Name}
			}
			if local != nil && spec.KubeVirt != nil {
				host := newVirtHost(local, credentials(active, op.SecretVersions), active.Name, active.ID, o.Metadata.Name, spec, b.Objects)
				host.runtime = rt
				result[s.ID] = host
			}
		case *api.MachineSpec:
			if spec.OS.Install != nil && spec.Hardware != nil && spec.Hardware.ProviderRef != "" {
				h, ok := result["MachineProvider/"+spec.Hardware.ProviderRef].(*sphereHost)
				if !ok {
					continue
				}
				profile := index["MachineInstallProfile/"+spec.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
				if s.Action == "allocate" {
					vm, err := h.machine(o.Metadata.Name, spec.Hardware)
					if err != nil {
						return nil, err
					}
					vm.request["identity"].(object)["block"] = s.ID
					if clone := profile.VSphereClone; clone != nil {
						vm.request["template"] = clone.Template
					}
					result[s.ID] = vm
				} else if vm, ok := result[s.ID+"/allocate"].(*sphereVM); ok {
					result[s.ID] = osInstall{runtime: rt, guest: vm, run: h.run, name: o.Metadata.Name, m: spec, profile: profile}
				}
				continue
			}
			if spec.OS.Uninstalled != nil || spec.OS.ClusterInstalled != nil && spec.Hardware.ProviderRef != "" {
				if host, ok := result["MachineProvider/"+spec.Hardware.ProviderRef].(*hypervisor); ok && spec.OS.Uninstalled != nil {
					machine, err := host.machine(o.Metadata.Name, spec.Hardware)
					if err != nil {
						return nil, err
					}
					result[s.ID] = machine
				}
				if host, ok := result["MachineProvider/"+spec.Hardware.ProviderRef].(*sphereHost); ok {
					machine, err := host.machine(o.Metadata.Name, spec.Hardware)
					if err != nil {
						return nil, err
					}
					result[s.ID] = machine
				}
				if host, ok := result["MachineProvider/"+spec.Hardware.ProviderRef].(*virtHost); ok {
					d, err := host.machine(o.Metadata.Name, spec.Hardware)
					if err != nil {
						return nil, err
					}
					result[s.ID] = d
				}
				continue
			}
			if spec.OS.Provided != nil && spec.Access != nil && spec.Access.Local != nil {
				result[s.ID] = localAccess{}
			} else if spec.OS.Provided != nil && spec.Access != nil && spec.Access.SSH != nil {
				d, err := remote(active, op.SecretVersions, o.Metadata.Name, spec, b.Objects)
				if err != nil {
					return nil, err
				}
				result[s.ID] = d
			} else if h := spec.Hardware; local != nil && (s.Action == "claim" || spec.OS.Install != nil) && h != nil && h.Firmware == nil && h.HostRef != "" {
				host := index["BareMetalHost/"+h.HostRef].Spec.(*api.BareMetalHostSpec)
				if host.BMC.TLS != nil && host.BMC.TLS.Verification == "unverified" {
					continue
				}
				d := newPhysical(store, active.ID, s.Object, h, host, local, credentials(active, op.SecretVersions))
				d.active, d.hardware, d.commit = active, h, op.Commit
				if spec.OS.Install == nil {
					result[s.ID] = d
					continue
				}
				profile := index["MachineInstallProfile/"+spec.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
				if run, ok := local.(preparingRunner); ok && profile.Installer != nil {
					if recorded.Records[s.ID].Creator == "" {
						d.requestRootInventory(h)
					}
					result[s.ID] = osInstall{runtime: rt, hardware: d, run: run, name: o.Metadata.Name, m: spec, profile: profile}
				}
			}
		case *api.NTPServerSpec, *api.DNSServerSpec, *api.ProxySpec, *api.RegistrySpec, *api.ArtifactServerSpec:
			if local == nil {
				continue
			}
			d, err := services.NewManaged(local, credentials(active, op.SecretVersions), active.Name, active.ID, op.ID, o, b.Objects)
			if err != nil {
				result[s.ID] = unbound{err}
				continue
			}
			if name := d.RemoteMachine(); name != "" {
				if _, ok := result["Machine/"+name].(osInstall); !ok {
					result[s.ID] = unbound{fmt.Errorf("Machine/%s has no installation driver to host the service", name)}
					continue
				}
				rr, ok := local.(remoteRunner)
				if !ok {
					result[s.ID] = unbound{fmt.Errorf("this controller cannot run commands on the remote Machine/%s", name)}
					continue
				}
				d.Place(placement{rr, rt, name})
			}
			if continuing {
				if err = d.PinImage(s.ServiceImage); err != nil {
					return nil, err
				}
			}
			digest, err := d.Digest()
			if err != nil {
				return nil, err
			}
			if continuing && digest != s.Request {
				return nil, errors.New("pinned service request unavailable")
			}
			op.Plan.Steps[i].Request = digest
			result[s.ID] = d
		}
	}
	return result, nil
}

// A step that cannot be bound keeps its cause, so preview names it and the
// engine still refuses to act. Other steps stay bound.
type unbound struct{ cause error }

func (u unbound) Unbound() error { return u.cause }

func (u unbound) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	return engine.Observation{Note: u.cause.Error()}, u.cause
}

func (unbound) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("step has no driver")
}

// Admission proves only the declaration. No switch, address or live
// connectivity is observed, claimed or changed for an external network.
type externalNetwork struct{}

func (externalNetwork) Observe(ctx context.Context, s plan.Step, _ engine.Record) (engine.Observation, error) {
	return engine.Observation{State: "present", Identity: "declaration/" + s.ID, Verified: true, Refresh: true, Note: "External network declaration only. Connectivity is unverified."}, ctx.Err()
}

func (externalNetwork) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("external networks have no provisioning action")
}

// A provided local Machine is only an access prerequisite. It has no
// provider, creation action, remote login or claim of ownership.
type localAccess struct{}

func (localAccess) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	return engine.Observation{State: "present", Identity: s.ID, Verified: true}, ctx.Err()
}
func (localAccess) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("provided Machine has no provisioning action")
}

func credentials(active workspace.Context, pins map[string]string) services.Credentials {
	return func(cert, login string) (map[string][]byte, map[string][]byte, error) {
		k, err := active.Keyring()
		if err != nil {
			return nil, nil, err
		}
		leaf, auth := k.Pinned(pins, cert), k.Pinned(pins, login)
		if leaf.ID == "" || login != "" && auth.ID == "" {
			return nil, nil, services.PendingCredential
		}
		for _, v := range []workspace.Version{leaf, auth} {
			if v.Expired(time.Now()) {
				return nil, nil, diagnostics.ErrExpiredValue
			}
		}
		return leaf.Parts, auth.Parts, nil
	}
}

func newRuntime(active workspace.Context, b *blueprint.Admission, op *engine.Operation) *runtime {
	index := map[string]api.Object{}
	for _, o := range b.Objects {
		index[o.Identity()] = o
	}
	rt := &runtime{active: active, b: b, op: op, index: index, read: credentials(active, op.SecretVersions), steps: map[string]plan.Step{}}
	if op.Plan == nil {
		return rt
	}
	for _, s := range op.Plan.Steps {
		rt.steps[s.ID] = s
	}
	return rt
}
