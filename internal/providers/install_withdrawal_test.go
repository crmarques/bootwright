package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type withdrawnNode struct {
	name, power, media string
}

func (n *withdrawnNode) Check(context.Context, string) (MachineState, error) {
	return MachineState{Name: n.name, Power: n.power, Media: n.media}, nil
}

func (n *withdrawnNode) Change(_ context.Context, verb string, _ bool, approved MachineState) (MachineState, error) {
	if verb != "stop" || approved.Power != n.power || approved.Media != n.media {
		return MachineState{}, errors.New("changed after review")
	}
	n.power = "off"
	return MachineState{Name: n.name, Power: n.power, Media: n.media}, nil
}

func (n *withdrawnNode) ExclusiveResource() string { return "Machine/" + n.name }

type withdrawnBooks struct {
	image    bool
	booted   bool
	inserted bool
	nodes    []*withdrawnNode
	books    []string
	failed   error
}

func (b *withdrawnBooks) answer(book runner.Book, vars any) ([]byte, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(book.Path, "containercluster/"), ".yml")
	b.books = append(b.books, name)
	evidence := object{"request": "pin"}
	switch name {
	case "media_observe":
		evidence["work"], evidence["image"], evidence["inputs"], evidence["installer"], evidence["receipt"] = b.image, b.image, "", "", "none"
		evidence["booted"], evidence["inserted"] = b.booted, b.inserted
		if b.image {
			evidence["inputs"], evidence["installer"], evidence["receipt"] = "pin", "4.22.22", "read"
		}
	case "media_destroy":
		b.image = false
		evidence["absent"], evidence["postcondition"] = true, true
	case "install_destroy":
		if vars.(object)["bootwright_cluster_install_values"].(map[string]string)["observes"] != "removal" {
			return nil, errors.New("read the cluster during a removal")
		}
		for _, n := range b.nodes {
			n.media = "none"
		}
		evidence["absent"], evidence["postcondition"] = true, true
	case "install_apply":
		return nil, b.failed
	}
	return json.Marshal(object{"Evidence": evidence})
}

func (b *withdrawnBooks) Local(_ context.Context, book runner.Book, vars any) ([]byte, error) {
	return b.answer(book, vars)
}

func (b *withdrawnBooks) Prepared(_ context.Context, book runner.Book, vars any, _ func([]byte) error) ([]byte, error) {
	return b.answer(book, vars)
}

func withdrawnJob() installJob {
	return installJob{identity: "pin", media: object{}, install: object{"nodes": []object{}}, mediaValues: map[string]string{}, installValues: map[string]string{}, mediaParts: map[string][]byte{}, installParts: map[string][]byte{}}
}

func withdrawnCluster(t *testing.T) (clusterInstall, *withdrawnBooks, workspace.Context) {
	t.Helper()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	books := &withdrawnBooks{image: true, nodes: []*withdrawnNode{{name: "one", power: "on", media: "present"}, {name: "two", power: "on", media: "present"}}}
	d := clusterInstall{runtime: &runtime{active: active}, run: books, name: "west", spec: &api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{MachineRef: "one"}, {MachineRef: "two"}}}}
	d.unfinished = func(context.Context, plan.Step, engine.Record, bool) (installWithdrawal, error) {
		w := installWithdrawal{job: withdrawnJob(), run: books}
		w.job.installValues["observes"] = "removal"
		for _, n := range books.nodes {
			w.nodes = append(w.nodes, n)
		}
		return w, nil
	}
	return d, books, active
}

type interruptedInstall struct{ books *withdrawnBooks }

func (i interruptedInstall) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	if i.books.image {
		return engine.Observation{}, installUnverified
	}
	return engine.Observation{State: "absent", Stopped: true, Pin: "pin"}, nil
}

func (i interruptedInstall) Act(context.Context, plan.Step, engine.Record) error {
	i.books.image = true
	for _, n := range i.books.nodes {
		n.power, n.media = "on", "present"
	}
	return errors.New("controller lost the install worker")
}

// Proves: OPENSHIFT-15, OPENSHIFT-33, OPENSHIFT-45, OPENSHIFT-46, OPENSHIFT-S21
func TestInterruptedInstallIsRemoved(t *testing.T) {
	ctx := t.Context()
	d, books, _ := withdrawnCluster(t)
	books.image = false
	for _, n := range books.nodes {
		n.power, n.media = "off", "none"
	}
	id := "OpenShiftCluster/west"
	stopped := func(plan.Step, engine.Record) error { return nil }
	state := &engine.State{}
	apply := engine.Execution{State: state, CheckStopped: stopped, Operation: &engine.Operation{ID: "apply", Command: "apply", Scope: "all", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{{ID: id, Object: id, Action: "install", Request: "req"}}}}, Drivers: map[string]engine.Driver{id: interruptedInstall{books}}, Save: func(*engine.State) error { return nil }}
	if apply.Execute(ctx, apply.Preview(ctx, true)) == nil || state.Last == nil || state.Last.Complete {
		t.Fatal("the interrupted apply completed")
	}
	if rec := state.Records[id]; rec.Outcome != "unknown" || rec.Identity != "" || rec.ApprovedPin != "pin" || !books.image {
		t.Fatal("no interrupted install with media present", rec)
	}
	step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
	op := &engine.Operation{ID: "destroy", Command: "destroy", Scope: "cluster", Supersedes: "apply", Plan: &plan.Plan{Steps: []plan.Step{step}}}
	run := engine.Retirement{Operation: op, State: state, CheckStopped: stopped, Drivers: map[string]engine.Driver{id: d}, Save: func(*engine.State) error { return nil }}
	approved, err := run.Preview(ctx)
	if err != nil || approved[0].Decision != "remove" {
		t.Fatal(approved, err, books.books)
	}
	if err = run.Execute(ctx, approved); err != nil {
		t.Fatal(err)
	}
	if books.image || len(state.Records) != 0 || state.Retired[id][0].Outcome != "removed" || state.Last != op || !op.Complete {
		t.Fatal("removal left the image, the record or the apply", books.image, state.Records)
	}
	for _, n := range books.nodes {
		if n.power != "off" || n.media != "none" {
			t.Fatal("node left running or with media", n)
		}
	}
	if slices.Index(books.books, "install_destroy") > slices.Index(books.books, "media_destroy") || slices.Index(books.books, "install_destroy") < 0 {
		t.Fatal("deleted the image before the eject", books.books)
	}
}

// Proves: OPENSHIFT-45
func TestVerifiedInstallFinishesBeforeRemoval(t *testing.T) {
	d, books, active := withdrawnCluster(t)
	s := plan.Step{ID: "OpenShiftCluster/west", Action: "destroy", Request: "req"}
	r := engine.Record{Object: s.ID, Request: s.Request, Creator: "apply", Attempt: 1, Outcome: "retiring", ApprovedPin: "pin"}
	if err := saveVerifiedProof(active, s.ID, installAttempt(r), installProof{pin: "pin", cluster: "cluster", owner: "owner", versionUID: "version", members: "members"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(t.Context(), s, r); !errors.Is(err, finishBeforeRemoval) || len(books.books) != 0 {
		t.Fatal(err, books.books)
	}
	r.ApprovedPin = "other"
	if _, err := d.removeUnfinished(t.Context(), s, r, false); err == nil {
		t.Fatal("removed with another approved pin")
	}
}

// Proves: OPENSHIFT-15, OPENSHIFT-S22
func TestFailedInstallDeletesImage(t *testing.T) {
	for _, tc := range []struct {
		reason  string
		deletes bool
	}{{"wait-host-error", true}, {"wait-timeout", false}} {
		d, books, _ := withdrawnCluster(t)
		books.failed = &runner.PlayError{Reason: protocol.NewText(tc.reason)}
		_, err := d.installNodes(t.Context(), withdrawnJob(), func([]byte) error { return nil })
		if !errors.Is(err, books.failed) && !strings.Contains(err.Error(), tc.reason) {
			t.Fatal(tc.reason, err)
		}
		if books.image == tc.deletes || slices.Contains(books.books, "install_destroy") != tc.deletes {
			t.Fatal(tc.reason, books.books)
		}
	}
}
