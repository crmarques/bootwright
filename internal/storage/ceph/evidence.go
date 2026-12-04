package ceph

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const EvidenceVersion = "ceph-core-evidence-v1"

const DashboardPort = "8443"

var dashboardURL = regexp.MustCompile(`\Ahttps://(?:[A-Za-z0-9.-]{1,253}|\[[0-9A-Fa-f:.]{2,45}\]):8443/\z`)
var certificateDigest = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
var exportID = regexp.MustCompile(`\A[1-9][0-9]{0,18}\z`)
var resourceID = regexp.MustCompile(`\A(?:0|[1-9][0-9]{0,18})\z`)
var rbdImageID = regexp.MustCompile(`\A[0-9a-f]{1,14}\z`)
var unitDaemonName = regexp.MustCompile(`\A[a-z][a-z0-9-]*\.[A-Za-z0-9][A-Za-z0-9_.-]{0,250}\z`)
var zoneID = regexp.MustCompile(`\A[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\z`)
var subvolumeUUID = regexp.MustCompile(`\A[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\z`)

func subvolumePath(s *Subvolume, id string) string {
	group := s.Group
	if group == "" {
		group = "_nogroup"
	}
	return "/volumes/" + group + "/" + s.Name + "/" + id
}

func subvolumeResource(e Evidence, r Request) bool {
	return r.Subvolume != nil && subvolumeUUID.MatchString(e.Resource.ID) && e.Resource.Path == subvolumePath(r.Subvolume, e.Resource.ID)
}

type MonitorAddress struct {
	Address string `json:"address"`
	Host    string `json:"host"`
}

type DashboardEvidence struct {
	CertificateSHA256 string `json:"certificateSHA256"`
	Reachable         bool   `json:"reachable"`
	URL               string `json:"url"`
}

type EndpointEvidence struct {
	CertificateSHA256 string `json:"certificateSHA256"`
	Reachable         bool   `json:"reachable"`
}

type OSDEvidence struct {
	Host string `json:"host"`
	ID   int    `json:"id"`
	Path string `json:"path"`
	UUID string `json:"uuid"`
}

type PoolEvidence struct {
	Applications []string `json:"applications"`
	Autoscale    string   `json:"autoscale"`
	MaxBytes     int64    `json:"maxBytes"`
	MaxObjects   int64    `json:"maxObjects"`
	MinSize      int      `json:"minSize"`
	Name         string   `json:"name"`
	Size         int      `json:"size"`
	Type         string   `json:"type"`
}

type InventoryEvidence struct {
	Omitted int            `json:"omitted"`
	OSDs    []OSDEvidence  `json:"osds"`
	Pools   []PoolEvidence `json:"pools"`
}

type ResourceEvidence struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type UnitDaemon struct {
	Host    string `json:"host"`
	Name    string `json:"name"`
	Service string `json:"service"`
}

type Evidence struct {
	Action          string             `json:"action"`
	Client          string             `json:"client"`
	Daemons         []UnitDaemon       `json:"daemons"`
	Dashboard       DashboardEvidence  `json:"dashboard"`
	Endpoint        EndpointEvidence   `json:"endpoint"`
	Exists          bool               `json:"exists"`
	FSID            string             `json:"fsid"`
	Health          string             `json:"health"`
	Hosts           []string           `json:"hosts"`
	Incarnation     string             `json:"incarnation"`
	Inventory       *InventoryEvidence `json:"inventory,omitempty"`
	MGRActive       string             `json:"mgrActive"`
	MGRStandbys     []string           `json:"mgrStandbys"`
	MonAddrs        []MonitorAddress   `json:"monAddrs"`
	Monitors        []string           `json:"monitors"`
	OSDs            []OSDEvidence      `json:"osds"`
	Owned           bool               `json:"owned"`
	Owner           string             `json:"owner"`
	Partial         bool               `json:"partial"`
	Pool            *PoolEvidence      `json:"pool,omitempty"`
	Readiness       ReadinessEvidence  `json:"readiness"`
	Ready           bool               `json:"ready"`
	Removed         bool               `json:"removed"`
	Request         string             `json:"request"`
	Resource        ResourceEvidence   `json:"resource"`
	Specializations []string           `json:"specializations,omitempty"`
	SSO             string             `json:"sso"`
	Stretch         *StretchEvidence   `json:"stretch,omitempty"`
	Version         string             `json:"version"`
}

func evidenceFailure() error {
	return cephEvidenceUnproved.Fail("Ceph evidence does not prove the frozen ownership and resource scope", "")
}

func decodeEvidence(data []byte) (Evidence, error) {
	e, err := reconciliation.DecodeEvidence[Evidence](data, 60*1024, "Ceph")
	if err != nil {
		return e, err
	}
	fields, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, 60*1024, "Ceph members")
	expected := 25
	if _, ok := fields["specializations"]; ok {
		expected++
		if !validSpecializationsMember(fields) {
			return Evidence{}, evidenceFailure()
		}
	}
	for _, member := range []string{"pool", "inventory"} {
		if _, ok := fields[member]; ok {
			expected++
			if !validReadingMember(fields, member) {
				return Evidence{}, evidenceFailure()
			}
		}
	}
	if raw, ok := fields["stretch"]; ok {
		expected++
		stretch, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](raw, 1024, "Ceph stretch members")
		if err != nil || !closedMembers(stretch, "stage", "enabled") {
			return Evidence{}, evidenceFailure()
		}
	}
	if err != nil || len(fields) != expected {
		return Evidence{}, evidenceFailure()
	}
	required := []string{"version", "request", "action", "fsid", "owner", "owned", "exists", "ready", "removed", "partial", "health", "hosts", "monitors", "monAddrs", "mgrActive", "mgrStandbys", "osds", "resource", "client", "dashboard", "endpoint", "daemons", "sso", "incarnation", "readiness"}
	for _, key := range required {
		v, ok := fields[key]
		if !ok || string(v) == "null" {
			return Evidence{}, evidenceFailure()
		}
	}
	if canonicaljson.ProveObject(data) != nil {
		return Evidence{}, evidenceFailure()
	}
	osds, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](fields["osds"], 60*1024, "Ceph OSD members")
	if err != nil {
		return Evidence{}, evidenceFailure()
	}
	for _, osd := range osds {
		if !closedMembers(osd, "host", "path", "id", "uuid") {
			return Evidence{}, evidenceFailure()
		}
	}
	addresses, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](fields["monAddrs"], 60*1024, "Ceph monitor address members")
	if err != nil {
		return Evidence{}, evidenceFailure()
	}
	for _, address := range addresses {
		if !closedMembers(address, "host", "address") {
			return Evidence{}, evidenceFailure()
		}
	}
	daemons, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](fields["daemons"], 60*1024, "Ceph unit daemon members")
	if err != nil {
		return Evidence{}, evidenceFailure()
	}
	for _, daemon := range daemons {
		if !closedMembers(daemon, "host", "name", "service") {
			return Evidence{}, evidenceFailure()
		}
	}
	dashboard, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](fields["dashboard"], 60*1024, "Ceph dashboard members")
	if err != nil || !closedMembers(dashboard, "url", "certificateSHA256", "reachable") {
		return Evidence{}, evidenceFailure()
	}
	endpoint, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](fields["endpoint"], 60*1024, "Ceph endpoint members")
	if err != nil || !closedMembers(endpoint, "certificateSHA256", "reachable") {
		return Evidence{}, evidenceFailure()
	}
	resource, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](fields["resource"], 60*1024, "Ceph resource members")
	if err != nil || !closedMembers(resource, "id", "path") {
		return Evidence{}, evidenceFailure()
	}
	return e, nil
}

const (
	maxInventoryPools   = 128
	maxInventoryListing = 65536
	maxUnplacedOSDs     = 64
	maxPoolApplications = 4
	poolMembers         = "applications autoscale maxBytes maxObjects minSize name size type"
	inventoryMembers    = "omitted osds pools"
	unplacedOSDMembers  = "host id path uuid"
)

var poolName = regexp.MustCompile(`\A[A-Za-z0-9_.][A-Za-z0-9_.-]{0,62}\z`)
var poolApplication = regexp.MustCompile(`\A[A-Za-z0-9_.-]{1,32}\z`)
var unplacedPath = regexp.MustCompile(`\A/dev/[A-Za-z0-9][A-Za-z0-9_.:+-]{0,63}\z`)
var osdUUID = regexp.MustCompile(`\A[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\z`)

func validReadingMember(fields map[string]json.RawMessage, member string) bool {
	raw := fields[member]
	if member == "pool" {
		return closedPool(raw)
	}
	inventory, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](raw, 60*1024, "Ceph inventory members")
	if err != nil || !closedMembers(inventory, strings.Fields(inventoryMembers)...) {
		return false
	}
	pools, err := reconciliation.DecodeEvidence[[]json.RawMessage](inventory["pools"], 60*1024, "Ceph inventory pools")
	if err != nil || len(pools) > maxInventoryPools || slices.ContainsFunc(pools, func(pool json.RawMessage) bool { return !closedPool(pool) }) {
		return false
	}
	osds, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](inventory["osds"], 60*1024, "Ceph inventory OSDs")
	return err == nil && len(osds) <= maxUnplacedOSDs && !slices.ContainsFunc(osds, func(osd map[string]json.RawMessage) bool {
		return !closedMembers(osd, strings.Fields(unplacedOSDMembers)...)
	})
}

func closedPool(raw json.RawMessage) bool {
	members, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](raw, 4096, "Ceph pool members")
	return err == nil && closedMembers(members, strings.Fields(poolMembers)...)
}

func validPoolReading(p PoolEvidence) bool {
	if !poolName.MatchString(p.Name) || !slices.Contains([]string{"", "replicated", "erasure"}, p.Type) || !slices.Contains([]string{"", "on", "off", "warn"}, p.Autoscale) ||
		p.Size < 0 || p.MinSize < 0 || p.MaxBytes < 0 || p.MaxObjects < 0 || len(p.Applications) > maxPoolApplications || !strictlyAscending(p.Applications) {
		return false
	}
	return !slices.ContainsFunc(p.Applications, func(name string) bool { return !poolApplication.MatchString(name) })
}

func validReadings(e Evidence, r Request) bool {
	if e.Pool != nil && (r.Action != "pool" || r.Pool == nil || !e.Exists || e.Pool.Name != r.Pool.Name || !validPoolReading(*e.Pool)) {
		return false
	}
	if e.Inventory == nil {
		return true
	}
	inventory := e.Inventory
	if r.Action != "cluster" || inventory.Omitted < 0 || inventory.Omitted > maxInventoryListing {
		return false
	}
	names := []string{}
	for _, pool := range inventory.Pools {
		if !validPoolReading(pool) {
			return false
		}
		names = append(names, pool.Name)
	}
	if !strictlyAscending(names) {
		return false
	}
	declared, ids, uuids := dataDeviceSet(r), map[int]bool{}, map[string]bool{}
	for _, osd := range e.OSDs {
		ids[osd.ID] = true
		uuids[osd.UUID] = true
	}
	for _, osd := range inventory.OSDs {
		if !validUnplacedOSD(osd, r, declared) || ids[osd.ID] || osd.UUID != "" && uuids[osd.UUID] {
			return false
		}
		ids[osd.ID] = true
		uuids[osd.UUID] = true
	}
	return true
}

func validUnplacedOSD(osd OSDEvidence, r Request, declared map[string]bool) bool {
	switch {
	case osd.ID < 0 || osd.ID > 99999 || osd.UUID != "" && !osdUUID.MatchString(osd.UUID):
		return false
	case osd.Host == "":
		return osd.Path == ""
	case !slices.Contains(hostNames(r), osd.Host):
		return false
	}
	return osd.Path == "" || unplacedPath.MatchString(osd.Path) && !declared[osd.Host+"\x00"+osd.Path]
}

var specializationID = regexp.MustCompile(`\A[a-z][a-z0-9]*(?:-[a-z0-9]+)*\z`)

func validSpecializationsMember(fields map[string]json.RawMessage) bool {
	raw, ok := fields["specializations"]
	if !ok {
		return false
	}
	ids, err := reconciliation.DecodeEvidence[[]string](raw, 60*1024, "Ceph specializations")
	return string(raw) != "null" && err == nil && validSpecializations(ids)
}

func validSpecializations(ids []string) bool {
	if len(ids) == 0 || len(ids) > 32 || !strictlyAscending(ids) {
		return false
	}
	for _, id := range ids {
		if len(id) > 64 || !specializationID.MatchString(id) {
			return false
		}
	}
	return true
}

func closedMembers(members map[string]json.RawMessage, keys ...string) bool {
	if len(members) != len(keys) {
		return false
	}
	for _, key := range keys {
		v, ok := members[key]
		if !ok || string(v) == "null" {
			return false
		}
	}
	return true
}

func validDashboard(e Evidence, r Request) bool {
	d := e.Dashboard
	if d.URL != "" && !dashboardURL.MatchString(d.URL) || d.CertificateSHA256 != "" && !certificateDigest.MatchString(d.CertificateSHA256) {
		return false
	}
	if d.Reachable && (d.URL == "" || d.CertificateSHA256 == "") {
		return false
	}
	if r.Action != "cluster" {
		return d == DashboardEvidence{} && len(e.MonAddrs) == 0
	}
	seen := map[string]bool{}
	for _, m := range e.MonAddrs {
		address, err := netip.ParseAddr(m.Address)
		if err != nil || address.String() != m.Address || seen[m.Host] || !slices.Contains(hostNames(r), m.Host) {
			return false
		}
		seen[m.Host] = true
	}
	return true
}

func validEndpoint(e Evidence, r Request) bool {
	if r.Action == "service" && r.Service != nil && r.Service.Type == SignOnUnitType {
		digest := e.Endpoint.CertificateSHA256
		return r.Service.SignOn != nil && (digest == "" || digest == r.Service.SignOn.CertificateSHA256) && (digest != "") == e.Endpoint.Reachable
	}
	if r.Action == "service" && r.Service != nil && r.Service.Type == "mgmt-gateway" {
		digest := e.Endpoint.CertificateSHA256
		return (digest == "" || certificateDigest.MatchString(digest)) && (digest != "") == e.Endpoint.Reachable
	}
	if r.Action != "gateway" || r.Gateway == nil {
		return e.Endpoint == EndpointEvidence{}
	}
	tls, digest := len(r.Gateway.Bindings) != 0, e.Endpoint.CertificateSHA256
	if digest != "" && (!tls || !certificateDigest.MatchString(digest)) {
		return false
	}
	return !e.Endpoint.Reachable || !tls || digest != ""
}

var monmapCreated = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{6}Z$`)

func validIncarnation(value string) bool {
	return value == "" || monmapCreated.MatchString(value)
}

func validSSO(e Evidence, r Request) bool {
	return e.SSO == "" || e.SSO == "oauth2" && r.Action == "service" && r.Service != nil && r.Service.Type == SignOnUnitType
}

func sameNames(actual, want []string) bool {
	a := slices.Clone(actual)
	b := slices.Clone(want)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b) && len(slices.Compact(a)) == len(a)
}
func subsetNames(actual, want []string) bool {
	seen := map[string]bool{}
	for _, name := range actual {
		if seen[name] || !slices.Contains(want, name) {
			return false
		}
		seen[name] = true
	}
	return true
}
func hostNames(r Request) []string {
	names := []string{}
	for _, h := range r.Hosts {
		names = append(names, h.Name)
	}
	return names
}

func servicePlacement(r Request, kind string) ([]string, int) {
	for _, raw := range r.Services {
		v, err := reconciliation.DecodeEvidence[nativeService](raw, 60*1024, "Ceph native service")
		if err != nil || v.ServiceType != kind {
			continue
		}
		count := len(v.Placement.Hosts)
		if v.Placement.Count != nil {
			count = int(*v.Placement.Count)
		}
		return v.Placement.Hosts, count
	}
	return nil, 0
}

func validOSDs(e Evidence, r Request, complete bool) bool {
	expected := dataDeviceSet(r)
	ids := map[int]bool{}
	uuids := map[string]bool{}
	seen := map[string]bool{}
	for _, osd := range e.OSDs {
		key := osd.Host + "\x00" + osd.Path
		if !expected[key] || seen[key] || osd.ID < 0 || ids[osd.ID] || osd.UUID == "" || uuids[osd.UUID] {
			return false
		}
		seen[key] = true
		ids[osd.ID] = true
		uuids[osd.UUID] = true
	}
	return !complete || len(expected) > 0 && len(seen) == len(expected)
}

func unitDocuments(r Request) []unitDocument {
	var raws []json.RawMessage
	switch {
	case r.Action == "gateway" && r.Gateway != nil:
		raws = r.Gateway.Documents
	case r.Service != nil:
		raws = r.Service.Documents
	default:
		return nil
	}
	documents := []unitDocument{}
	for _, raw := range raws {
		document, err := reconciliation.DecodeEvidence[unitDocument](raw, 60*1024, "Ceph unit document")
		if err != nil || document.Arguments != nil &&
			(r.Service == nil || r.Service.Type != SignOnUnitType || !validSignOnArguments(document.Arguments)) {
			return nil
		}
		documents = append(documents, document)
	}
	return documents
}

func validDaemons(e Evidence, r Request) bool {
	if r.Action != "service" && r.Action != "gateway" {
		return len(e.Daemons) == 0
	}
	documents := unitDocuments(r)
	seen := map[string]bool{}
	for _, d := range e.Daemons {
		at := slices.IndexFunc(documents, func(s unitDocument) bool { return documentName(s) == d.Service })
		if at < 0 || !slices.Contains(documents[at].Placement.Hosts, d.Host) || !unitDaemonName.MatchString(d.Name) || seen[d.Name] {
			return false
		}
		seen[d.Name] = true
	}
	return true
}

func everyDocumentRuns(e Evidence, r Request) bool {
	documents := unitDocuments(r)
	for _, s := range documents {
		if !slices.ContainsFunc(e.Daemons, func(d UnitDaemon) bool { return d.Service == documentName(s) }) {
			return false
		}
	}
	return len(documents) != 0
}

func validateScope(e Evidence, r Request) bool { return scopeRefusal(e, r) == "" }

func scopeRefusal(e Evidence, r Request) string {
	if !subsetNames(e.Hosts, hostNames(r)) {
		return "it reports a host outside the frozen host set, or one twice"
	}
	if !validOSDs(e, r, false) {
		return "it reports an OSD outside the frozen device set, twice, or without an identity"
	}
	if !validDaemons(e, r) {
		return "it reports a daemon of no frozen service document or on a host outside that document's placement"
	}
	mons, _ := servicePlacement(r, "mon")
	mgrs, _ := servicePlacement(r, "mgr")
	active := []string{}
	if e.MGRActive != "" {
		active = append(active, e.MGRActive)
	}
	if !subsetNames(e.Monitors, mons) {
		return "it reports a monitor outside the frozen monitor placement"
	}
	if !subsetNames(append(active, e.MGRStandbys...), mgrs) {
		return "it reports a manager outside the frozen manager placement"
	}
	row, found := actions[r.Action]
	if !found {
		if e.Resource.Path != "" || e.Client != "" {
			return "it reports a resource or client for an action that has none"
		}
		return ""
	}
	if !row.scope(e, r) {
		return "the resource or client it reports is outside the frozen scope of the " + r.Action + " action"
	}
	return ""
}

func validateReady(e Evidence, r Request) bool { return readyRefusal(e, r) == "" }

func readyRefusal(e Evidence, r Request) string {
	if !sameNames(e.Hosts, hostNames(r)) {
		return "the hosts it reports are not exactly the frozen hosts"
	}
	_, monCount := servicePlacement(r, "mon")
	_, mgrCount := servicePlacement(r, "mgr")
	switch {
	case monCount <= 0 || len(e.Monitors) != monCount:
		return "it reports " + strconv.Itoa(len(e.Monitors)) + " monitors in quorum where the request froze " + strconv.Itoa(monCount)
	case mgrCount <= 0 || e.MGRActive == "" || len(e.MGRStandbys)+1 != mgrCount:
		return "its active and standby managers are not the " + strconv.Itoa(mgrCount) + " the request froze"
	case !validOSDs(e, r, true):
		return "its OSDs are not exactly the declared data devices, each with an identity"
	case !slices.Contains([]string{"HEALTH_OK", "HEALTH_WARN", "HEALTH_ERR"}, e.Health):
		return "its health state " + strconv.Quote(e.Health) + " is not one the cluster reports"
	}
	row, found := actions[r.Action]
	if !found || !row.ready(e, r) {
		return "the " + r.Action + " resource it reports is not present as the request froze it"
	}
	return ""
}

// EvaluateEvidence rejects foreign, incomplete or contradictory identity
// before deriving any lifecycle outcome. An unreachable host never proves
// absence; cluster removal must enumerate the entire frozen host scope.
func EvaluateEvidence(data []byte, r Request, digest string, removal bool) (reconciliation.EffectState, error) {
	e, err := decodeEvidence(data)
	if err != nil {
		return reconciliation.EffectUnknown, err
	}
	effect, refused := readEvidence(e, r, digest, removal)
	if refused.message != "" {
		return reconciliation.EffectUnknown, evidenceFailure()
	}
	return effect, nil
}

type evidenceRefusal struct {
	message       string
	contradictory bool
}

func refusedBy(message string) evidenceRefusal { return evidenceRefusal{message: message} }
func contradictedBy(message string) evidenceRefusal {
	return evidenceRefusal{message: message, contradictory: true}
}

func identityRefusal(e Evidence, r Request, digest string) evidenceRefusal {
	switch {
	case e.Version != EvidenceVersion:
		return contradictedBy("it is evidence version " + strconv.Quote(e.Version) + " where this build reads " + EvidenceVersion)
	case e.Request != digest || digest == "":
		return contradictedBy("it names another request than the frozen one")
	case e.Action != r.Action:
		return contradictedBy("it is evidence of the " + strconv.Quote(e.Action) + " action where the block froze " + strconv.Quote(r.Action))
	case e.Owner != r.Owner || r.Owner == "":
		return refusedBy("it names another owner than the operation that applied the block")
	case e.FSID != r.FSID || r.FSID == "":
		return refusedBy("it names FSID " + e.FSID + " where the block's owner derives " + r.FSID)
	}
	return evidenceRefusal{}
}

func shapeRefusal(e Evidence, r Request) evidenceRefusal {
	if message := scopeRefusal(e, r); message != "" {
		return refusedBy(message)
	}
	switch {
	case !validDashboard(e, r):
		return refusedBy("its dashboard or monitor addresses are outside the frozen hosts or malformed")
	case !validEndpoint(e, r):
		return refusedBy("the endpoint it reports does not match the frozen endpoint")
	case !validSSO(e, r):
		return refusedBy("it reports a single sign-on state this action has none of")
	case !validIncarnation(e.Incarnation):
		return refusedBy("its monitor map creation time is malformed")
	case !validStretchEvidence(e, r):
		return refusedBy("its stretch state does not match the frozen stretch topology")
	case !validReadings(e, r):
		return refusedBy("its pool or inventory reading is inconsistent with the frozen request")
	case !validReadiness(e):
		return refusedBy("its readiness facts are malformed")
	}
	return evidenceRefusal{}
}

func absentReading(e Evidence, r Request, removal bool) (reconciliation.EffectState, evidenceRefusal) {
	unknown := reconciliation.EffectUnknown
	if r.Action == "cluster" && (!sameNames(e.Hosts, hostNames(r)) || len(e.Monitors) != 0 || len(e.OSDs) != 0 || e.MGRActive != "" || len(e.MGRStandbys) != 0) {
		return unknown, contradictedBy("it reports the cluster absent yet lists monitors, OSDs or managers, or not every frozen host")
	}
	if e.Resource != (ResourceEvidence{}) || e.Client != "" || len(e.Daemons) != 0 || e.Endpoint != (EndpointEvidence{}) || e.SSO != "" {
		return unknown, contradictedBy("it reports the resource absent yet names a resource, client, daemon or endpoint")
	}
	if removal {
		if !e.Removed {
			return unknown, refusedBy("it reports the resource absent without reporting its removal complete")
		}
		return reconciliation.EffectCompleted, evidenceRefusal{}
	}
	return reconciliation.EffectNoEffect, evidenceRefusal{}
}

func readEvidence(e Evidence, r Request, digest string, removal bool) (reconciliation.EffectState, evidenceRefusal) {
	unknown := reconciliation.EffectUnknown
	if refused := identityRefusal(e, r, digest); refused.message != "" {
		return unknown, refused
	}
	if refused := shapeRefusal(e, r); refused.message != "" {
		return unknown, refused
	}
	if e.Ready && (!e.Owned || !e.Exists || e.Partial || e.Removed) || e.Removed && (!e.Owned || e.Exists || e.Ready || e.Partial) || e.Partial && (!e.Owned || !e.Exists || e.Ready || e.Removed) {
		return unknown, contradictedBy("its ready, partial, removed, exists and owned flags contradict one another")
	}
	// Daemon absence cannot prove cluster disk/key/authorization cleanup. No
	// image is qualified to publish such a removal proof in this version.
	if removal && r.Action == "cluster" && !e.Ready {
		return unknown, refusedBy("daemon absence cannot prove the cluster's disks, keys and authorization removed")
	}
	if !e.Exists && !e.Ready && !e.Partial {
		return absentReading(e, r, removal)
	}
	if !e.Owned {
		return unknown, refusedBy("it reports a resource no owner this block recognizes holds")
	}
	if e.Ready {
		if message := readyRefusal(e, r); message != "" {
			return unknown, refusedBy(message)
		}
		if message := gateRefusal(e, r); message != "" {
			return unknown, refusedBy(message)
		}
		if removal {
			return reconciliation.EffectNoEffect, evidenceRefusal{}
		}
		return reconciliation.EffectCompleted, evidenceRefusal{}
	}
	if e.Partial {
		return reconciliation.EffectPartial, evidenceRefusal{}
	}
	return unknown, contradictedBy("it reports the resource existing and owned, neither ready nor partial")
}

func nvmeofResource(e Evidence, r Request) bool {
	return r.NVMeOF != nil && e.Resource.ID == nvmeofSerial(r) && e.Resource.Path == ""
}
