package cli

import (
	"context"
	"errors"
	"reflect"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
)

func (c *command) trustMachine(ctx context.Context) error {
	c.kind = string(api.Machine)
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	before, err := active.Hosts()
	if err != nil {
		return err
	}
	type target struct {
		name string
		host runner.SSH
	}
	var targets []target
	for _, o := range b.Objects {
		if !scope.Matches(o) {
			continue
		}
		host, err := providers.SSHContact(o.Metadata.Name, o.Spec.(*api.MachineSpec), b.Objects)
		if err != nil {
			return err
		}
		targets = append(targets, target{o.Metadata.Name, host})
	}
	after := before.Clone()
	var effects []map[string]any
	keys := make([]trust.HostKey, len(targets))
	err = parallel.Each(ctx, len(targets), func(ctx context.Context, i int) error {
		key, err := targets[i].host.Discover(ctx)
		keys[i] = key
		return err
	})
	if err != nil {
		return err
	}
	for i, t := range targets {
		key := keys[i]
		for _, h := range after.Hosts {
			if h.Machine != t.name && h.HostKey() == key {
				return errors.New("trust.host-key-shared")
			}
		}
		previous, _ := before.Find(t.name)
		record := trust.Record{Machine: t.name, Address: t.host.Address, Port: t.host.Port, KeyType: key.Type, PublicKey: key.PublicKey, Fingerprint: key.Fingerprint(), Source: trust.SourceEnrollment, Recorded: time.Now().UTC().Format(time.RFC3339)}
		effects = append(effects, map[string]any{"class": "trust", "object": "Machine/" + t.name, "endpoint": trust.HostToken(record.Address, record.Port), "fingerprint": record.Fingerprint, "previous": previous.HostKey().Fingerprint()})
		after.Upsert(record)
	}
	if err = after.Validate(); err != nil {
		return err
	}
	if err = c.sensitive(active.ID, head, nil, map[string]string{api.Blueprint: head}, effects, map[string]any{"commit": head}); err != nil || c.dry {
		return err
	}
	unlock, err := active.Hold()
	if err != nil {
		return err
	}
	defer unlock()
	if err = active.RequireActive(); err != nil {
		return err
	}
	current, err := active.Hosts()
	if err != nil || !reflect.DeepEqual(before, current) {
		return errors.New("host trust changed during review")
	}
	tip, err := active.Head(ctx)
	if err != nil || tip != head {
		return errors.New("blueprint changed during review")
	}
	return active.SaveHosts(after)
}
