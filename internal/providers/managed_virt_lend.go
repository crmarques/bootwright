package providers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

const lendLabel = "bootwright.io/lend"
const lendRunNote = "bootwright.io/lend-run"

// One process owns every lend it makes. A marked Secret of another run is a
// crash leftover, because one operation at a time holds the context.
var lendRun = sync.OnceValue(func() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
})

func (h *virtHost) lendMark() string { return digest([]string{h.owner, h.name})[:32] }

func noRelease() {}

func (h *virtHost) lendSecret(name string) object {
	return object{"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": object{
		"name": name, "namespace": h.provider.KubeVirt.Namespace,
		"labels":      object{lendLabel: h.lendMark()},
		"annotations": object{"bootwright.io/owner": digest([]string{h.owner, h.name}), lendRunNote: lendRun()},
	}}
}

// The token is bound to a Secret that this run creates and deletes by UID
// when it returns, so the API stops accepting the token with the Secret.
func (h *virtHost) mint(ctx context.Context, c cluster, duration string) ([]byte, func(), error) {
	k := h.provider.KubeVirt
	_ = h.sweepLends(ctx, c, true)
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return nil, noRelease, err
	}
	name := "bootwright-lend-" + hex.EncodeToString(suffix)
	data, err := json.Marshal(h.lendSecret(name))
	if err != nil {
		return nil, noRelease, err
	}
	created, err := c.Command(ctx, data, "create", "-f", "-", "-o", "json")
	if err != nil {
		return nil, noRelease, err
	}
	var bound object
	if json.Unmarshal(created, &bound) != nil || uid(bound) == "" || textField(bound, "metadata.name") != name {
		return nil, noRelease, hostNotReady
	}
	id := uid(bound)
	release := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = c.deleteExact(cleanup, api.ResourceCheck{APIVersion: "v1", Kind: "Secret", Namespace: k.Namespace, Name: name}, id)
	}
	token, err := c.Command(ctx, nil, "create", "token", h.account(), "--namespace="+k.Namespace, "--duration="+duration,
		"--bound-object-kind=Secret", "--bound-object-name="+name, "--bound-object-uid="+id)
	if err != nil {
		release()
		return nil, noRelease, err
	}
	return token, release, nil
}

// A marked Secret left by a crashed run is deleted by UID, which ends the
// token bound to it. Without spareThisRun every marked Secret goes.
func (h *virtHost) sweepLends(ctx context.Context, c cluster, spareThisRun bool) error {
	k := h.provider.KubeVirt
	items, err := c.list(ctx, api.ResourceCheck{APIVersion: "v1", Kind: "Secret", Namespace: k.Namespace,
		Selector: &api.ResourceSelector{MatchLabels: map[string]string{lendLabel: h.lendMark()}}})
	if err != nil {
		return err
	}
	var failed []string
	for _, o := range items {
		notes, _ := metadata(o)["annotations"].(object)
		if spareThisRun && notes[lendRunNote] == lendRun() {
			continue
		}
		if err := c.deleteExact(ctx, resource(o), uid(o)); err != nil {
			failed = append(failed, textField(o, "metadata.name"))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("providers.lend-not-revoked: %s", strings.Join(failed, ", "))
	}
	return nil
}

// The delete carries the UID as a precondition, so a replacement of the same
// name is never removed.
func (c cluster) deleteExact(ctx context.Context, r api.ResourceCheck, id string) error {
	path, err := rawPath(r)
	if err != nil || id == "" {
		return errors.Join(err, diagnostics.ErrIdentityMismatch)
	}
	data, err := json.Marshal(object{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": object{"uid": id}})
	if err != nil {
		return err
	}
	_, err = c.Command(ctx, data, "delete", "--raw", path, "-f", "-")
	return err
}

func rawPath(r api.ResourceCheck) (string, error) {
	const rbac = "rbac.authorization.k8s.io/v1"
	var base, plural string
	switch {
	case r.APIVersion == "v1" && r.Kind == "Namespace" && r.Namespace == "":
		return "/api/v1/namespaces/" + r.Name, nil
	case r.APIVersion == "v1" && (r.Kind == "ServiceAccount" || r.Kind == "Secret"):
		base, plural = "/api/v1", strings.ToLower(r.Kind)+"s"
	case r.APIVersion == rbac && (r.Kind == "Role" || r.Kind == "RoleBinding"):
		base, plural = "/apis/"+rbac, strings.ToLower(r.Kind)+"s"
	case r.APIVersion == rbac && (r.Kind == "ClusterRole" || r.Kind == "ClusterRoleBinding") && r.Namespace == "":
		return "/apis/" + rbac + "/" + strings.ToLower(r.Kind) + "s/" + r.Name, nil
	default:
		return "", retirementBlocked
	}
	if r.Namespace == "" || !resourceSegment.MatchString(r.Name) || !resourceSegment.MatchString(r.Namespace) {
		return "", retirementBlocked
	}
	return base + "/namespaces/" + r.Namespace + "/" + plural + "/" + r.Name, nil
}

type heldGrant struct {
	ref     api.ResourceCheck
	receipt engine.Receipt
}

// The recorded receipts name the objects that the apply created. Each one
// present must still be that object, by UID, and carry the owner mark.
func (h *virtHost) recorded(ctx context.Context, c cluster, r engine.Record) ([]heldGrant, error) {
	if r.Creator == "" || r.Identity == "" || len(r.Receipts) == 0 {
		return nil, errors.New("safety.unknown-state")
	}
	mark := digest([]string{h.owner, h.name})
	var held []heldGrant
	for _, rc := range r.Receipts {
		ref, err := recordedResource(rc.Name)
		if err != nil || rc.Basis != c.id || rc.UID == "" || ref.Kind != rc.Kind || !slices.Contains([]string{"Namespace", "ServiceAccount", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding"}, rc.Kind) {
			return nil, diagnostics.ErrIdentityMismatch
		}
		live, err := c.get(ctx, ref)
		if err != nil {
			return nil, err
		}
		if live == nil {
			continue
		}
		notes, _ := metadata(live)["annotations"].(object)
		if uid(live) != rc.UID || notes["bootwright.io/owner"] != mark && !h.keptNamespace(ref) {
			return nil, diagnostics.ErrIdentityMismatch
		}
		held = append(held, heldGrant{ref, rc})
	}
	return held, nil
}

func (h *virtHost) keptNamespace(ref api.ResourceCheck) bool {
	return ref.Kind == "Namespace" && h.provider.KubeVirt.NamespaceSource == "existing"
}

// What the removal deletes: every recorded object except an existing
// namespace, which its own owner manages (PROVIDERS-37).
func (h *virtHost) removable(held []heldGrant) []heldGrant {
	return slices.DeleteFunc(slices.Clone(held), func(g heldGrant) bool { return h.keptNamespace(g.ref) })
}

// A removal is observed against the recorded objects only, so a partial
// removal resumes and a finished one reads as absent.
func (h *virtHost) retiring(ctx context.Context, c cluster, s plan.Step, r engine.Record) (engine.Observation, error) {
	held, err := h.recorded(ctx, c, r)
	if err != nil {
		return engine.Observation{}, err
	}
	if len(h.removable(held)) == 0 {
		return engine.Observation{State: "absent", Stopped: true, Pin: c.id}, nil
	}
	o, err := h.prove(ctx, s, r)
	if err != nil {
		return o, err
	}
	if i := slices.IndexFunc(held, func(g heldGrant) bool { return g.ref.Kind == "Namespace" }); i < 0 || held[i].receipt.UID != h.pin.Namespace {
		return engine.Observation{}, diagnostics.ErrIdentityMismatch
	}
	o.Pin = c.id
	return o, nil
}

func (h *virtHost) Remove(ctx context.Context, _ plan.Step, r engine.Record) error {
	k := h.provider.KubeVirt
	if k.HostClusterRef == "" {
		return retirementBlocked
	}
	c, err := h.runtime.access(ctx, k.HostClusterRef)
	if err != nil {
		return err
	}
	return h.removeFrom(ctx, c, r)
}

func (h *virtHost) removeFrom(ctx context.Context, c cluster, r engine.Record) error {
	held, err := h.recorded(ctx, c, r)
	if err != nil {
		return err
	}
	doomed := h.removable(held)
	if len(doomed) == 0 {
		return nil
	}
	if err = h.sweepLends(ctx, c, false); err != nil {
		return err
	}
	if slices.ContainsFunc(doomed, func(g heldGrant) bool { return g.ref.Kind == "Namespace" }) {
		if err = h.inUse(ctx, c); err != nil {
			return err
		}
	}
	for _, g := range slices.Backward(doomed) {
		if err = c.deleteExact(ctx, g.ref, g.receipt.UID); err != nil {
			return err
		}
	}
	after, err := h.recorded(ctx, c, r)
	if err != nil || len(h.removable(after)) > 0 {
		return errors.Join(err, errors.New("safety.unknown-state"))
	}
	return nil
}

// A virtual machine, data volume or claim that the removal does not cover
// would go with the namespace (PROVIDERS-49).
func (h *virtHost) inUse(ctx context.Context, c cluster) error {
	raw, err := c.Command(ctx, nil, "get", "virtualmachines.kubevirt.io,datavolumes.cdi.kubevirt.io,persistentvolumeclaims",
		"--namespace="+h.provider.KubeVirt.Namespace, "-o", "json")
	if err != nil {
		return err
	}
	var list struct{ Items []object }
	if json.Unmarshal(raw, &list) != nil {
		return errors.New("safety.unknown-state")
	}
	var names []string
	for _, o := range list.Items {
		names = append(names, textField(o, "kind")+"/"+textField(o, "metadata.name"))
	}
	if len(names) > 0 {
		slices.Sort(names)
		return fmt.Errorf("destroy.in-use: namespace %s still holds %s", h.provider.KubeVirt.Namespace, strings.Join(names, ", "))
	}
	return nil
}
