package cli

import (
	"context"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/providers"
)

func (c *command) bmcInfo(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	c.kind = string(api.Machine)
	b, _, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	names := batchNames(b.Objects, scope)
	if len(names) == 0 {
		c.result = map[string]any{"machines": []providers.BMCInfo{}}
		return nil
	}
	targets := bmcTargets(b.Objects, names)
	pins, err := active.CurrentPins()
	if err != nil {
		return err
	}
	rows, err := readMachines(c, ctx, names, targets.tasks(names), func(ctx context.Context, i int) (providers.BMCInfo, error) {
		name := names[i]
		return providers.ReadBMCInfo(ctx, active, pins, name, targets[name].host, c.Local)
	})
	if len(rows) > 0 {
		c.result = map[string]any{"machines": rows}
	}
	return err
}

func (c *command) printBMCInfo(b *strings.Builder, reports []providers.BMCInfo) {
	if len(reports) == 0 {
		c.section(b, "No matching machines.")
		return
	}
	c.headline(b, "BMC info  ·  Machine identity unchecked", c.code)
	var systems, managers, drives [][]string
	for _, r := range reports {
		name := plain(r.Machine)
		systems = append(systems, []string{name, plain(r.Power), plain(r.Media), plain(r.System.State), plain(r.System.Health), plain(r.System.Rollup), plain(r.Storage)})
		if len(r.Managers) == 0 {
			managers = append(managers, []string{name, "unknown", "unknown", "unknown", "unknown", "unknown"})
		}
		for _, m := range r.Managers {
			managers = append(managers, []string{name, plain(m.Manufacturer), plain(m.Model), plain(m.Firmware), plain(m.State), plain(m.Health)})
		}
		for i, d := range r.Drives {
			drives = append(drives, []string{name, strconv.Itoa(i + 1), plain(d.Protocol), plain(d.Media), plain(d.Identity), plain(d.HotspareType), plain(d.State), plain(d.Health), plain(d.Rollup)})
		}
	}
	c.table(b, []string{"Machine", "Power", "Media", "State", "Health", "Rollup", "Storage"}, systems)
	c.section(b, "Controllers")
	c.table(b, []string{"Machine", "Vendor", "Model", "Firmware", "State", "Health"}, managers)
	if len(drives) > 0 {
		c.section(b, "Drives in reported order")
		c.table(b, []string{"Machine", "Drive", "Protocol", "Media", "Identity", "Hot spare", "State", "Health", "Rollup"}, drives)
	}
}

type bmcTarget struct {
	machine *api.MachineSpec
	host    *api.BareMetalHostSpec
}
type bmcSelection map[string]bmcTarget

func bmcTargets(objects []api.Object, names []string) bmcSelection {
	hosts := map[string]*api.BareMetalHostSpec{}
	machines := map[string]*api.MachineSpec{}
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *api.BareMetalHostSpec:
			hosts[o.Metadata.Name] = s
		case *api.MachineSpec:
			machines[o.Metadata.Name] = s
		}
	}
	targets := bmcSelection{}
	for _, name := range names {
		target := bmcTarget{machine: machines[name]}
		if target.machine != nil && target.machine.Hardware != nil {
			target.host = hosts[target.machine.Hardware.HostRef]
		}
		targets[name] = target
	}
	return targets
}

func (targets bmcSelection) tasks(names []string) []parallel.Task {
	tasks := make([]parallel.Task, len(names))
	for i, name := range names {
		if h := targets[name].host; h != nil {
			tasks[i].Exclude(providers.BMCResource(h.BMC.Address))
		}
	}
	return tasks
}
