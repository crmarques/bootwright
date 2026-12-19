package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
)

// ConsumerReceipt names the subscription consumer an installation registered.
const ConsumerReceipt = "SubscriptionConsumer"

const hostedRHSM = "subscription.rhsm.redhat.com"

var registrationUnreachable = errors.New("os.registration-unreachable")

type outputJournal interface {
	Outputs(producer, attempt string) (map[string][]byte, error)
	SaveOutputs(producer, attempt string, parts map[string][]byte) error
}

func (d osInstall) journal() outputJournal {
	if d.outputs != nil {
		return d.outputs
	}
	return d.active
}

func registrationServer(request object) string {
	if host := textField(request, "registration.satellite.hostname"); host != "" {
		return host
	}
	return hostedRHSM
}

func registeredConsumer(request, evidence object) (string, error) {
	if request["registration"] == nil {
		return "", nil
	}
	consumer := textField(evidence, "registration.consumer")
	if textField(evidence, "registration.state") != "owned" || !systemUUID.MatchString(consumer) {
		return "", installUnverified
	}
	return consumer, nil
}

func consumerReceipt(request object, consumer, basis string) []engine.Receipt {
	if consumer == "" {
		return nil
	}
	return []engine.Receipt{{Kind: ConsumerReceipt, Name: registrationServer(request), UID: consumer, Basis: basis}}
}

// recordedConsumer is the consumer this installation must unregister, or
// false when its profile never registered.
func recordedConsumer(j osJob, r engine.Record) (engine.Receipt, bool, error) {
	if j.request["registration"] == nil {
		return engine.Receipt{}, false, nil
	}
	server := registrationServer(j.request)
	for _, rc := range r.Receipts {
		if rc.Kind == ConsumerReceipt && rc.Basis == r.Identity && rc.Name == server && systemUUID.MatchString(rc.UID) {
			return rc, true, nil
		}
	}
	return engine.Receipt{}, true, installUnverified
}

func withdrawn(journal outputJournal, s plan.Step, r engine.Record) bool {
	saved, err := journal.Outputs(s.ID+"/unregistration", r.RetirementID)
	return err == nil && string(saved["owner"]) == eraseOwner(r) && len(saved["receipt"]) > 0
}

func releasedAccess(j outputJournal, s plan.Step, r engine.Record) bool {
	if r.RetirementID == "" {
		return false
	}
	saved, err := j.Outputs(s.ID+"/unregistration", r.RetirementID)
	var result struct{ Evidence struct{ AccessReleased bool } }
	return err == nil && string(saved["owner"]) == eraseOwner(r) && json.Unmarshal(saved["receipt"], &result) == nil && result.Evidence.AccessReleased
}

// unregister runs the installation's removal with its frozen request, so
// the guest worker matches the record that its install request created.
func (j osJob) unregister(ctx context.Context, run runner.LocalRunner, key trust.HostKey, consumer engine.Receipt, creator string) ([]byte, error) {
	values := maps.Clone(j.values)
	values["creator"], values["unregister"] = creator, "guest"
	values["hostKey"], values["hostKeyType"] = key.Type+" "+key.PublicKey, key.Type
	parts := map[string][]byte{}
	for _, k := range []string{"controllerUser", "controllerPassword", "controllerCA", "fleetIdentity", "artifactCertificate"} {
		if v := j.parts[k]; len(v) > 0 {
			parts[k] = v
		}
	}
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	book, err := runner.BookFor("managedos/install_destroy.yml")
	if err != nil {
		return nil, err
	}
	const prefix = "bootwright_os_install_"
	raw, err := run.Local(ctx, book, object{prefix + "request": j.request, prefix + "values": values, prefix + "material": paths, prefix + "digest": j.hash})
	if err != nil {
		var play *runner.PlayError
		if consumer.UID != "" && errors.As(err, &play) && play.Reason.Equal("registration-unreachable") {
			return nil, fmt.Errorf("%w: Machine/%s did not answer, so subscription consumer %s at %s is still registered", registrationUnreachable, textField(j.request, "identity.object"), consumer.UID, consumer.Name)
		}
		return nil, err
	}
	var result struct{ Evidence object }
	if len(raw) > 1<<20 || json.Unmarshal(raw, &result) != nil {
		return nil, retirementBlocked
	}
	e := result.Evidence
	state, left := textField(e, "registration.state"), textField(e, "registration.consumer")
	if e["request"] != j.hash || e["absent"] != true || e["postcondition"] != true {
		return nil, retirementBlocked
	}
	if values["releaseAccess"] == true {
		if e["accessReleased"] != true {
			return nil, retirementBlocked
		}
		if j.request["registration"] == nil {
			return raw, nil
		}
	}
	switch {
	case state == "unregistered" && left == consumer.UID:
	case (state == "absent" || state == "retained") && left == "":
	default:
		return nil, retirementBlocked
	}
	return raw, nil
}

// withdrawConsumer powers a stopped machine on, unregisters, and stops it
// again. A failed unregistration leaves it on for the next attempt.
func (j osJob) withdrawConsumer(ctx context.Context, run runner.LocalRunner, power func(context.Context, string) error, on bool, key trust.HostKey, consumer engine.Receipt, creator string) ([]byte, error) {
	if !on {
		if err := power(ctx, "start"); err != nil {
			return nil, err
		}
	}
	raw, err := j.unregister(ctx, run, key, consumer, creator)
	if err != nil {
		return nil, err
	}
	if err = power(ctx, "stop"); err != nil {
		return nil, err
	}
	return raw, nil
}

func (d osInstall) unregisterInstalled(ctx context.Context, s plan.Step, r engine.Record, j osJob, consumer engine.Receipt, control Control, on bool) error {
	keys, err := d.journal().Outputs(s.ID+"/installation", installAttempt(r))
	if err != nil {
		return err
	}
	key, err := trust.ParseAuthorizedKey(string(keys["ssh-publickey"]))
	if err != nil {
		return installUnverified
	}
	power := func(ctx context.Context, verb string) error {
		_, err := control.invoke(ctx, verb, false)
		return err
	}
	raw, err := j.withdrawConsumer(ctx, d.run, power, on, key, consumer, r.Creator)
	if err != nil {
		return err
	}
	return d.journal().SaveOutputs(s.ID+"/unregistration", r.RetirementID, map[string][]byte{"owner": []byte(eraseOwner(r)), "receipt": raw})
}
