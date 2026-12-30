package build

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// connect makes the links of a finished run or engine once more, because it uses something new (BUILD-21). It stands, so its
// record stays `done` all the time, and nothing of it is ever removed for this. While the record has the old `uses`, the
// next `apply` connects it again (BUILD-23). err is what stops it before that.
func (t *try) connect(ctx context.Context, err error) error {
	if err == nil {
		err = t.links(ctx)
	}
	if err == nil {
		return t.done(false)
	}
	if ctx.Err() != nil {
		return err
	}
	return errors.Join(err, t.change(t.ID, func(r *store.Record) { r.Error, r.Log = failure(reason(t.ID, err)), t.log }))
}

func (t *try) links(ctx context.Context) error {
	if t.Run != nil {
		return t.through(ctx, (*addon.Run).Connect)
	}
	if _, err := t.left(ctx); err != nil { // SAFETY-1
		return err
	}
	if err := t.engine(ctx); err != nil {
		return err
	}
	return t.stands(ctx)
}

func failure(e *fail.Error) *store.Failure {
	return &store.Failure{Code: e.Code, Message: e.Message, Detail: e.Detail}
}

// made gives a name to a try. Who used the unit before sees by it that this is another one.
func made() string { return rand.Text() }

// uses gives, for each unit that this one needs, which try it uses, and what each group is that it names (GROUPS-6). The
// caller has the lock.
func (t *try) uses() map[string]string {
	uses, must := t.Groups(t.model), t.Must()
	for _, need := range t.Needs {
		if r, known := t.records[need]; known && r.State == store.Done {
			uses[need] = r.Made
		} else if !slices.Contains(must, need) {
			uses[need] = "" // it was left out, so its next try is news (GROUPS-4)
		}
	}
	return uses
}

// used copies what a record says that its unit uses. After a try that did not end, that is nothing.
func used(r *store.Record) map[string]string {
	uses := map[string]string{}
	maps.Copy(uses, r.Uses)
	return uses
}

// Alone gives each machine that this work builds again, and the finished cluster that had it as a member. Only the tools of
// the cluster can take it back in (BUILD-21).
func (b *Builder) Alone(w *Work) map[string]string {
	alone := map[string]string{}
	for _, o := range w.source.model.Objects("KubernetesCluster", "StorageCluster") {
		if !b.done(o.ID()) {
			continue
		}
		for _, member := range plan.Members(w.source.model, o) {
			if slices.ContainsFunc(w.Units, func(u *plan.Unit) bool { return u.ID == member.ID() && u.Action != plan.Skip }) {
				alone[member.ID()] = o.ID()
			}
		}
	}
	return alone
}
