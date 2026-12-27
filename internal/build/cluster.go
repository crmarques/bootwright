package build

import (
	"context"
	"embed"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// cluster is a KubernetesCluster that stands, for the work on it.
type cluster struct {
	sync.Mutex
	name  string
	login []byte // the kubeconfig
	api   *kube.Cluster
	uid   string            // of its namespace `kube-system`
	tools map[string]string // the programs for this cluster (CALLS-29)
	facts map[string]any    // set under Builder.mu
}

// input is the login of the cluster, for a call.
func (c *cluster) input() in { return in{"name": c.name, "kubeconfig": call.Private{Value: c.login}} }

// cluster gives a cluster that stands. Before each use it proves that it is the recorded one (CLUSTERS-14).
func (t *try) cluster(ctx context.Context, o *input.Object) (*cluster, error) {
	t.mu.Lock()
	c := t.clusters[o.ID()]
	if c == nil {
		c = &cluster{name: o.Name}
		t.clusters[o.ID()] = c
	}
	t.mu.Unlock()
	c.Lock()
	defer c.Unlock()
	if err := t.meet(ctx, c, o); err != nil {
		if ctx.Err() == nil {
			err = about(o.ID(), err)
		}
		return nil, err
	}
	return c, nil
}

func (t *try) meet(ctx context.Context, c *cluster, o *input.Object) (err error) {
	if c.api == nil {
		name := o.ID() + "/kubeconfig"
		if !o.Built() {
			name = keyring.Name(o.Text("spec.kubeconfigRef"))
		}
		if c.login = t.value(name).Parts["kubeconfig"]; c.login == nil {
			return fail.New("clusters.login", "The keyring has no login for the cluster.")
		}
		if c.api, err = kube.Connect(c.login); err != nil {
			return err
		}
	}
	space, err := c.api.Get(ctx, kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "kube-system"})
	uid := kube.Text(space, "metadata.uid")
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case fail.Code(kube.Refused(err)) == "clusters.login":
		return kube.Refused(err)
	case err != nil:
		return fail.New("safety.unknown", "The API of the cluster gives no answer that proves its identity: %v.", err)
	case uid == "":
		return fail.New("safety.unknown", "The API of the cluster shows no namespace `kube-system`.")
	case c.uid == uid:
		return nil
	case c.uid != "":
		return fail.New("safety.foreign", "The API of the cluster belongs to another cluster than a moment ago.")
	}
	found, err := t.service("KubernetesCluster", o).call(ctx, "read", nil)
	if err != nil {
		return err
	}
	if found.Answer != "present" && found.Answer != "partial" {
		return notPresent(found)
	}
	name, identity := "clusterID", found.Outputs["clusterID"]
	if !o.Built() {
		name, identity = "uid", uid // CLUSTERS-27
	}
	if err := t.identify(o, name, identity); err != nil {
		return err
	}
	tools, err := t.Tools(ctx, o, o.Implementation("KubernetesCluster"))
	if err != nil {
		return err
	}
	facts := maps.Clone(found.Outputs)
	maps.DeleteFunc(facts, func(name string, _ any) bool { return !slices.Contains(t.facts(o), name) })
	t.mu.Lock()
	defer t.mu.Unlock()
	c.uid, c.tools, c.facts = uid, tools, facts
	return nil
}

// identify compares the identity of a cluster with its record. The first use of a cluster that others run records it,
// and so does that of one whose install ended after its command. A look records nothing: while the operator has not
// agreed, no state holds the commit that the record would name.
func (t *try) identify(o *input.Object, name string, identity any) error {
	r, known := t.record(o.ID())
	if recorded := r.Outputs[name]; recorded != nil {
		if recorded != identity {
			e := fail.New("safety.foreign", "The API belongs to the cluster `%v`, and the record names `%v`.", identity, recorded)
			e.Next = "Correct the login. Only when the recorded cluster does not exist any more, run `bootwright forget --name " + o.ID() + "`."
			return e
		}
		return nil
	}
	if identity == nil {
		return fail.New("safety.unknown", "`read` gave no identity of the cluster.")
	}
	if !t.begun || !known && o.Built() {
		return nil
	}
	return t.change(o.ID(), func(r *store.Record) {
		if !known {
			now := time.Now().UTC()
			r.State, r.Owner, r.Started, r.Ended, r.Made = store.Done, t.mark(o.ID()), now, now, made()
			r.Built = store.Source{Commit: t.commit, Digest: definition.Digest(t.model.Input(o))}
		}
		r.Outputs[name] = identity
	})
}

//go:embed runtime
var proof embed.FS

// login proves that a machine of others can be reached as declared, with the rights of root (MACHINES-109).
func (t *try) login(ctx context.Context) (*call.Result, error) {
	files, err := call.Unpack(proof, filepath.Dir(t.Calls.Files))
	if err != nil {
		return nil, err
	}
	c := &call.Call{Unit: t.ID, Mark: t.mark(t.ID), Operation: call.Operation{Name: "read"}, Limit: 2 * time.Minute,
		Modules: []call.Module{{Folder: filepath.Join(files, "runtime"), File: "login.py"}},
		Object:  t.describe(t.Object), Hosts: map[string]call.Host{t.Object.Name: t.host(t.Object)}}
	return t.start(ctx, c, nil)
}
