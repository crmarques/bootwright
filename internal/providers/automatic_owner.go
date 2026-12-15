package providers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type ownerEnrollment struct {
	workspace.SecretDriver
	server            gitServer
	settings          addons.Management
	slot              workspace.TokenEnrollment
	cluster, instance string
}

func (p *runtime) ownerEnrollment(s plan.Step, secret workspace.SecretDriver) (*ownerEnrollment, error) {
	spec, ok := p.index[s.Target].Spec.(*api.GitServerSpec)
	if !ok || spec.Managed == nil || "Secret/"+spec.Managed.ManagementTokenRef != s.Object {
		return nil, grantRefused
	}
	for _, binding := range p.b.Bindings {
		if binding.BindingRef != spec.Managed.AddonBindingRef {
			continue
		}
		run := p.b.Runs[binding.ID()]
		cfg, err := addons.AutomaticManagement(run)
		if err != nil || cfg == nil || len(run.Package.Flow) == 0 {
			return nil, grantRefused
		}
		instance := binding.ID() + "/" + run.Package.Flow[len(run.Package.Flow)-1].Name
		if p.steps[instance].ID == "" {
			return nil, grantRefused
		}
		server := gitServer{p, spec}
		_, factory := server.adapter()
		if factory == nil {
			return nil, grantRefused
		}
		if _, ok := factory(gitserver.Config{}).(gitserver.BootstrapOwner); !ok {
			return nil, grantRefused
		}
		name := spec.Managed.ManagementTokenRef
		slot := workspace.TokenEnrollment{Context: p.active, Name: name, Version: p.op.SecretVersions[name], Marker: "bw-owner-" + digest([]string{p.active.ID, s.Target})[:24]}
		return &ownerEnrollment{secret, server, *cfg, slot, run.ClusterName(), instance}, nil
	}
	return nil, grantRefused
}

func (d *ownerEnrollment) TrustSource() string {
	return fmt.Sprintf("One-time privileged Toolbox enrollment of %s at %s on %s, non-admin Owner API token for %d days", d.settings.Account.Username, d.server.spec.Managed.URL, d.cluster, d.settings.Token.LifetimeDays)
}

func (d *ownerEnrollment) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	ring, err := d.Context.Keyring()
	if err != nil {
		return engine.Observation{}, err
	}
	if ring.Current(d.slot.Name).ID != "" {
		return d.SecretDriver.Observe(ctx, s, r)
	}
	state, err := d.Context.Records()
	if err != nil {
		return engine.Observation{}, err
	}
	if err = d.Context.RequireActive(); err != nil {
		return engine.Observation{}, err
	}
	if r.Identity != "" || state.Rotation != nil || state.Records[s.Target].Outcome != "" || state.Records[d.instance+"/adopt"].Outcome != "" || len(state.Retired[s.Target]) > 0 || len(state.Retired[s.ID]) > 0 {
		return engine.Observation{Note: "Repair the existing management credential. Automatic enrollment is for a fresh server only."}, grantRefused
	}
	pending, err := d.slot.Pending(ring)
	if err != nil {
		return engine.Observation{Note: err.Error()}, err
	}
	if pending != nil && r.Request != s.Request {
		return engine.Observation{}, grantRefused
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Note: "Requires approved first enrollment after the managed service is ready."}, ctx.Err()
}

func (d *ownerEnrollment) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if obs, err := d.Observe(ctx, s, r); err != nil || obs.State != "absent" {
		return grantRefused
	}
	p := d.server.runtime
	state, err := p.active.Records()
	if err != nil {
		return err
	}
	rec := state.Records[d.instance]
	step := p.steps[d.instance]
	if rec.Outcome != "done" || rec.Creator == "" || rec.Commit != p.op.Commit || rec.Request != step.Request || rec.Recipe == nil || rec.Recipe.ID != step.ID || rec.Recipe.PackageDigest != step.PackageDigest || step.PackageDigest == "" || step.Candidate == nil || step.Candidate.Edited {
		return installFirst
	}
	access, err := d.server.managedBase()
	if err != nil {
		return err
	}
	endpoint, err := url.Parse(access.base)
	if err != nil || access.base != "https://"+endpoint.Host || endpoint.Port() != "" && endpoint.Port() != "443" {
		return grantRefused
	}
	for ref, id := range access.pins {
		if ref != d.slot.Name && (id == "" || rec.Pins[ref] != id) {
			return grantRefused
		}
	}
	_, factory := d.server.adapter()
	issuer, ok := factory(gitserver.Config{URL: access.base, CA: access.reader.CA}).(gitserver.BootstrapOwner)
	if !ok {
		return grantRefused
	}
	account := gitserver.Account{Username: d.settings.Account.Username, Email: d.settings.Account.Email, DisplayName: d.settings.Account.DisplayName, Marker: d.slot.Marker}
	ring, err := p.active.Keyring()
	if err != nil {
		return err
	}
	pending, err := d.slot.Pending(ring)
	if err != nil {
		return err
	}
	var issued gitserver.IssuedOwner
	if pending != nil {
		// Only an authenticated read can complete an interrupted issuance.
		issued.UserID, _ = strconv.ParseInt(string(pending["user"]), 10, 64)
		issued.TokenID, _ = strconv.ParseInt(string(pending["id"]), 10, 64)
		issued.Token = pending["token"]
		account.Expires = string(pending["expires"])
	} else {
		c, err := p.access(ctx, d.cluster)
		if err != nil {
			return err
		}
		resources := map[string]string{}
		for _, receipt := range rec.Receipts {
			if receipt.Kind == "Kubernetes" && receipt.Basis == c.id {
				resources[receipt.Name] = receipt.UID
			}
		}
		account.Expires = time.Now().UTC().AddDate(0, 0, d.settings.Token.LifetimeDays).Format(time.DateOnly)
		install := gitserver.Installation{Command: c.Command, Resources: resources, Reserve: d.slot.Reserve}
		issued, err = issuer.Issue(ctx, install, account)
		if err != nil {
			return err
		}
		if err = d.slot.Stage(map[string][]byte{"token": issued.Token, "expires": []byte(account.Expires), "user": []byte(fmt.Sprint(issued.UserID)), "id": []byte(fmt.Sprint(issued.TokenID))}); err != nil {
			clear(issued.Token)
			return err
		}
	}
	defer clear(issued.Token)
	if issued.UserID <= 0 || issued.TokenID <= 0 || issuer.Verify(ctx, account, issued) != nil {
		return errors.New("git.invalid: confirm the staged management identity through the server API")
	}
	return d.slot.Publish()
}
