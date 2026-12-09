package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (s engine) authorized(name string, decided operationPlan, authorizations []string, unattended bool) error {
	if err := authorize(name, decided.verb, decided.floor(), decided.selection, decided.plan, decided.authorizationPlan(), authorizations, unattended); err != nil {
		return err
	}
	if unattended && decided.widens != nil && len(requiredTokens(decided.plan)) == 0 {
		flags := frozenRelaxationFlags(decided.plan)
		if s.command.keepGoing {
			flags = append(flags, "--keep-going")
		}
		return engineConfirmationRequired.Fail(
			"this destroy widens an unfinished staged removal and has no data-loss digest to bind its review",
			"run "+contextCommand(name, string(reconciliation.Destroy), invocationFlags(decided.floor(), decided.selection, flags)...)+" in a terminal and confirm the widened plan")
	}
	if unattended && decided.settles() {
		return engineConfirmationRequired.Fail(
			"this apply settles the staged destroy "+decided.restores+" with no step and ends its trimmed state for good, which an operator confirms",
			"review it with "+contextCommand(name, string(reconciliation.Apply), "--dry-run")+", then run "+contextCommand(name, string(reconciliation.Apply))+" in a terminal and confirm the settle")
	}
	if err := s.refuseUnattendedRelaxation(name, decided.plan, unattended); err != nil {
		return err
	}
	if err := s.refuseRollbacks(name, decided.plan, unattended); err != nil {
		return err
	}
	return s.acknowledgedReleases(name, decided)
}

// authorize compares the tokens this invocation supplied with the tokens the
// reachable apply effects or the frozen removal plan consume. A missing token refuses before
// registration, so an irreversible consequence is always acknowledged first; a
// token the plan does not consume refuses too, so a habitual authorization
// cannot pre-authorize a future destructive plan. Either refusal names the
// consuming steps by their place in the presented plan and the exact command
// that passes, which keeps the Machines the invocation names unregistered.
// An unattended invocation must bind each token to its steps' digest (Q117).
func authorize(contextName string, verb reconciliation.Verb, floor stagedFloor, selection reconciliation.Selection, plan, scoped reconciliation.Plan, authorizations []string, unattended bool) error {
	consumers := map[string][]string{}
	required := requiredTokens(scoped)
	digests := map[string]string{}
	named := make([]string, 0, len(authorizations))
	for _, supplied := range authorizations {
		token, digest, _ := strings.Cut(supplied, "=")
		named = append(named, token)
		digests[token] = digest
	}
	authorizations = named
	for index, block := range plan.Blocks {
		if len(block.Consumes) == 0 {
			continue
		}
		if _, included := scoped.Block(block.ID); !included {
			continue
		}
		for _, token := range block.Consumes {
			consumers[token] = append(consumers[token], "step "+strconv.Itoa(index+1)+" ("+block.Description+")")
		}
	}
	if len(scoped.Withdraws) != 0 {
		consumers[reconciliation.AuthorizationDataLoss] = append(consumers[reconciliation.AuthorizationDataLoss], "withdrawing "+strings.Join(scoped.Withdraws, ", ")+", whose producer this plan does not hold")
	}
	var authFlags []string
	for _, token := range required {
		if unattended {
			token += "=" + DigestPlaceholder
		}
		authFlags = append(authFlags, "--authorize", token)
	}
	selected := frozenRelaxationFlags(plan)
	passing := contextCommand(contextName, string(verb), invocationFlags(floor, selection, append(authFlags, selected...))...)
	preview := contextCommand(contextName, string(verb)+" --dry-run", invocationFlags(floor, selection, selected)...)
	supplied := slices.Compact(slices.Sorted(slices.Values(authorizations)))
	for _, token := range supplied {
		if !slices.Contains(required, token) {
			return authorizeUnneeded.Fail(
				"this plan requires no "+token+" authorization",
				"repeat "+passing+" without --authorize "+token)
		}
	}
	for _, token := range required {
		if !slices.Contains(supplied, token) {
			return authorizeMissing.Fail(
				"this plan has "+token+" consequences that are not authorized: "+strings.Join(consumers[token], ", "),
				"repeat it with the authorization: "+passing)
		}
		expected := AuthorizationDigest(scoped, token)
		switch digest := digests[token]; {
		case digest != "" && digest != expected:
			return authorizeStale.Fail(
				"--authorize "+token+"="+digest+" does not match the effects this plan freezes: its "+token+" steps are now "+strings.Join(consumers[token], ", "),
				"review them with "+preview+", then repeat "+passing)
		case digest == "" && unattended:
			return authorizeStale.Fail(
				"an unattended "+string(verb)+" must bind --authorize "+token+" to the steps it authorizes: "+strings.Join(consumers[token], ", "),
				"review them with "+preview+", then repeat "+passing)
		}
	}
	return nil
}

// invocationFlags are the flags a remedy repeats: a destroy's floor, stage, targets, until, then authorizations.
func invocationFlags(floor stagedFloor, selection reconciliation.Selection, authorizing []string) []string {
	flags := floor.flags()
	if len(selection.Stages) != 0 {
		flags = append(flags, "--stage", strings.Join(selection.Stages.Names(), ","))
	}
	if len(selection.Clusters) != 0 {
		flags = append(flags, "--clusters", strings.Join(selection.Clusters, ","))
	}
	if len(selection.Machines) != 0 {
		flags = append(flags, "--machines", strings.Join(selection.Machines, ","))
	}
	if selection.Until != "" {
		flags = append(flags, "--until", selection.Until)
	}
	return append(flags, authorizing...)
}

// AuthorizationDigest binds the consuming apply steps or the entire frozen removal.
func AuthorizationDigest(plan reconciliation.Plan, token string) string {
	sum := sha256.New()
	sum.Write([]byte("bootwright.authorization-v1\x00" + token))
	if plan.Verb == reconciliation.Apply {
		sum.Write([]byte("\x00apply"))
	} else if plan.Verb == reconciliation.Destroy {
		digest, err := plan.Digest()
		if err != nil {
			return ""
		}
		sum.Write([]byte("\x00destroy\x00" + digest))
		return hex.EncodeToString(sum.Sum(nil))[:authorizationDigestLength]
	}
	for _, block := range plan.Blocks {
		if slices.Contains(block.Consumes, token) {
			sum.Write([]byte("\x00" + block.ID + "\x00" + block.Kind + "\x00" + block.Object + "\x00" + block.Implementation +
				"\x00" + block.ContentDigest + "\x00" + block.RequestDigest))
			if block.Relaxation != "" {
				sum.Write([]byte("\x00relaxation\x00" + block.Relaxation))
			}
		}
	}
	return hex.EncodeToString(sum.Sum(nil))[:authorizationDigestLength]
}
