package addons

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/adler32"
	"maps"
	"reflect"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// CheckBindings validates reservations that an individual Helm render cannot see.
func CheckBindings(deps *api.Dependencies) error {
	type reservation struct {
		cluster, domain, value string
	}
	claims := map[reservation]string{}
	inputs := map[string]map[string]any{}
	targets := map[string][]string{}
	for _, plan := range deps.Bindings {
		targets[plan.BindingRef] = append(targets[plan.BindingRef], plan.TargetName)
	}
	for _, plan := range deps.Bindings {
		run := deps.Runs[plan.ID()]
		if _, err := AutomaticManagement(run); err != nil {
			return &api.ObjectProblem{Identity: "AddonBinding/" + plan.BindingRef, Field: "spec.inputs.values.management", Code: "bindings.invalid", Cause: err}
		}
		if run.Binding.Addon.Name != "global-load-balancer" || run.Binding.Inputs == nil {
			continue
		}
		name := plan.BindingRef
		problem := func(err error) error {
			return &api.ObjectProblem{Identity: "AddonBinding/" + name, Field: "spec.inputs.values", Code: "bindings.invalid", Cause: err}
		}
		// Both Helm and the generated Argo CD Application use this release name.
		if len("global-load-balancer-"+name+"-proxy") > 53 {
			return problem(errors.New("use a GLB binding name of at most 26 characters for Helm"))
		}
		values := run.Binding.Inputs.Values
		if previous, ok := inputs[name]; ok {
			if !reflect.DeepEqual(previous, values) {
				return problem(errors.New("both GLB targets must share the same settings"))
			}
			continue
		}
		inputs[name] = values
		var group struct {
			Sites map[string]struct {
				Nodes map[string]map[string]string
			}
			Networks map[string]struct {
				Bridge, CIDR string
				VirtualIPs   map[string]struct {
					Address  string
					RouterID int
				}
			}
		}
		data, err := json.Marshal(values)
		if err != nil || json.Unmarshal(data, &group) != nil {
			return problem(errors.New("invalid GLB sites or networks"))
		}
		sites := slices.Sorted(maps.Keys(group.Sites))
		slices.Sort(targets[name])
		if len(sites) != 2 || !slices.Equal(sites, targets[name]) {
			return problem(errors.New("GLB targets must match both configured sites"))
		}
		reserve := func(domain, value string) error {
			for _, site := range sites {
				key := reservation{site, domain, value}
				if other := claims[key]; other != "" {
					return problem(fmt.Errorf("%s %s already reserved by binding %s on %s", domain, value, other, site))
				}
				claims[key] = name
			}
			return nil
		}
		for _, network := range slices.Sorted(maps.Keys(group.Networks)) {
			segment := group.Networks[network]
			for _, site := range sites {
				nodes := group.Sites[site].Nodes
				for _, node := range slices.Sorted(maps.Keys(nodes)) {
					if err := reserve("address", nodes[node][network]); err != nil {
						return err
					}
				}
			}
			for _, key := range slices.Sorted(maps.Keys(segment.VirtualIPs)) {
				vip := segment.VirtualIPs[key]
				if err := reserve("address", vip.Address); err != nil {
					return err
				}
				// Match glb.plan's default VRID for this binding/network/VIP.
				id := vip.RouterID
				if id == 0 {
					id = 1 + int(adler32.Checksum([]byte(name+"/"+network+"/"+key))%255)
				}
				for _, domain := range []string{segment.Bridge, segment.CIDR} {
					if err := reserve("VRID on "+domain, fmt.Sprint(id)); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}
