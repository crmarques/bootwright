// Package v1alpha1 describes the public Bootwright configuration documents.
// Decode is the strict wire boundary. DecodeBlueprint also applies the
// environment's partial defaults and checks input locations and identities.
package v1alpha1

import (
	"maps"
	"reflect"
	"slices"

	"github.com/crmarques/bootwright/internal/yamlformat"
)

const APIVersion = "bootwright.io/v1alpha1"

// Blueprint is the reserved repository of operator input files.
const Blueprint = "blueprint"

type Kind string

const (
	Environment           Kind = "Environment"
	Secret                Kind = "Secret"
	BareMetalHost         Kind = "BareMetalHost"
	EgressProfile         Kind = "EgressProfile"
	MachineProvider       Kind = "MachineProvider"
	Machine               Kind = "Machine"
	Network               Kind = "Network"
	MachineNetworkConfig  Kind = "MachineNetworkConfig"
	MachineImage          Kind = "MachineImage"
	MachineInstallProfile Kind = "MachineInstallProfile"
	Entitlement           Kind = "Entitlement"
	Proxy                 Kind = "Proxy"
	DNSServer             Kind = "DNSServer"
	NTPServer             Kind = "NTPServer"
	ArtifactServer        Kind = "ArtifactServer"
	Registry              Kind = "Registry"
	LoadBalancer          Kind = "LoadBalancer"
	OIDCProvider          Kind = "OIDCProvider"
	LDAPServer            Kind = "LDAPServer"
	OpenShiftCluster      Kind = "OpenShiftCluster"
	CephCluster           Kind = "CephCluster"
	CephPlacementPolicy   Kind = "CephPlacementPolicy"
	CephPool              Kind = "CephPool"
	CephRBDImage          Kind = "CephRBDImage"
	CephClient            Kind = "CephClient"
	CephFilesystem        Kind = "CephFilesystem"
	CephSubvolume         Kind = "CephSubvolume"
	CephObjectGateway     Kind = "CephObjectGateway"
	CephObjectUser        Kind = "CephObjectUser"
	CephObjectBucket      Kind = "CephObjectBucket"
	CephNFSExport         Kind = "CephNFSExport"
	CephSMBResource       Kind = "CephSMBResource"
	CephNVMeoFSubsystem   Kind = "CephNVMeoFSubsystem"
	CephReplication       Kind = "CephReplication"
	AddonBinding          Kind = "AddonBinding"
	GitServer             Kind = "GitServer"
	GitRepository         Kind = "GitRepository"
	GitOpsEngine          Kind = "GitOpsEngine"
	GitOpsBinding         Kind = "GitOpsBinding"
	Fleet                 Kind = "Fleet"
	Addon                 Kind = "Addon"
	ReleasePath           Kind = "ReleasePath"
	AddonContent          Kind = "AddonContent"
	SessionAccessPolicy   Kind = "SessionAccessPolicy"
)

// Object is a validated envelope. Spec points to the concrete <Kind>Spec.
// A decoded view is never written back over the author's source.
type Object struct {
	APIVersion string   `json:"apiVersion"`
	Kind       Kind     `json:"kind"`
	Metadata   Metadata `json:"metadata"`
	Spec       any      `json:"spec"`
}

type Metadata struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitzero"`
}

// Identity is unique within one blueprint or its owning document collection.
func (o Object) Identity() string { return string(o.Kind) + "/" + o.Metadata.Name }

// YAML returns a new block-style document. It cannot reconstruct the source
// of a decoded object, including comments and suppressed defaults.
func (o Object) YAML() ([]byte, error) { return yamlformat.Marshal(o) }

type Location string

const (
	Input      Location = "blueprint"
	Package    Location = "package"
	Layer      Location = "layer"
	Controller Location = "controller"
)

type documentType struct {
	location Location
	spec     reflect.Type
}

var documents = map[Kind]documentType{
	Environment:           {Input, reflect.TypeFor[EnvironmentSpec]()},
	Secret:                {Input, reflect.TypeFor[SecretSpec]()},
	BareMetalHost:         {Input, reflect.TypeFor[BareMetalHostSpec]()},
	EgressProfile:         {Input, reflect.TypeFor[EgressProfileSpec]()},
	MachineProvider:       {Input, reflect.TypeFor[MachineProviderSpec]()},
	Machine:               {Input, reflect.TypeFor[MachineSpec]()},
	Network:               {Input, reflect.TypeFor[NetworkSpec]()},
	MachineNetworkConfig:  {Input, reflect.TypeFor[MachineNetworkConfigSpec]()},
	MachineImage:          {Input, reflect.TypeFor[MachineImageSpec]()},
	MachineInstallProfile: {Input, reflect.TypeFor[MachineInstallProfileSpec]()},
	Entitlement:           {Input, reflect.TypeFor[EntitlementSpec]()},
	Proxy:                 {Input, reflect.TypeFor[ProxySpec]()},
	DNSServer:             {Input, reflect.TypeFor[DNSServerSpec]()},
	NTPServer:             {Input, reflect.TypeFor[NTPServerSpec]()},
	ArtifactServer:        {Input, reflect.TypeFor[ArtifactServerSpec]()},
	Registry:              {Input, reflect.TypeFor[RegistrySpec]()},
	LoadBalancer:          {Input, reflect.TypeFor[LoadBalancerSpec]()},
	OIDCProvider:          {Input, reflect.TypeFor[OIDCProviderSpec]()},
	LDAPServer:            {Input, reflect.TypeFor[LDAPServerSpec]()},
	OpenShiftCluster:      {Input, reflect.TypeFor[OpenShiftClusterSpec]()},
	CephCluster:           {Input, reflect.TypeFor[CephClusterSpec]()},
	CephPlacementPolicy:   {Input, reflect.TypeFor[CephPlacementPolicySpec]()},
	CephPool:              {Input, reflect.TypeFor[CephPoolSpec]()},
	CephRBDImage:          {Input, reflect.TypeFor[CephRBDImageSpec]()},
	CephClient:            {Input, reflect.TypeFor[CephClientSpec]()},
	CephFilesystem:        {Input, reflect.TypeFor[CephFilesystemSpec]()},
	CephSubvolume:         {Input, reflect.TypeFor[CephSubvolumeSpec]()},
	CephObjectGateway:     {Input, reflect.TypeFor[CephObjectGatewaySpec]()},
	CephObjectUser:        {Input, reflect.TypeFor[CephObjectUserSpec]()},
	CephObjectBucket:      {Input, reflect.TypeFor[CephObjectBucketSpec]()},
	CephNFSExport:         {Input, reflect.TypeFor[CephNFSExportSpec]()},
	CephSMBResource:       {Input, reflect.TypeFor[CephSMBResourceSpec]()},
	CephNVMeoFSubsystem:   {Input, reflect.TypeFor[CephNVMeoFSubsystemSpec]()},
	CephReplication:       {Input, reflect.TypeFor[CephReplicationSpec]()},
	AddonBinding:          {Input, reflect.TypeFor[AddonBindingSpec]()},
	GitServer:             {Input, reflect.TypeFor[GitServerSpec]()},
	GitRepository:         {Input, reflect.TypeFor[GitRepositorySpec]()},
	GitOpsEngine:          {Input, reflect.TypeFor[GitOpsEngineSpec]()},
	GitOpsBinding:         {Input, reflect.TypeFor[GitOpsBindingSpec]()},
	Fleet:                 {Input, reflect.TypeFor[FleetSpec]()},
	Addon:                 {Package, reflect.TypeFor[AddonSpec]()},
	ReleasePath:           {Layer, reflect.TypeFor[ReleasePathSpec]()},
	AddonContent:          {Layer, reflect.TypeFor[AddonContentSpec]()},
	SessionAccessPolicy:   {Controller, reflect.TypeFor[SessionAccessPolicySpec]()},
}

// Kinds lists every registered kind in stable order.
func Kinds() []Kind { return slices.Sorted(maps.Keys(documents)) }

// Location returns the document's source, or the empty string for an unknown kind.
func (k Kind) Location() Location { return documents[k].location }

// MemberMachiner is implemented by the specs of the kinds that own a set of
// Machines.
type MemberMachiner interface{ MemberMachines() []string }

// HasMemberMachines reports whether the kind's spec implements MemberMachiner.
func (k Kind) HasMemberMachines() bool {
	t := documents[k].spec
	return t != nil && reflect.PointerTo(t).Implements(reflect.TypeFor[MemberMachiner]())
}

func exactlyOne(choices ...bool) bool {
	n := 0
	for _, selected := range choices {
		if selected {
			n++
		}
	}
	return n == 1
}
