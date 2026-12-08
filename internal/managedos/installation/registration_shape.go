package installation

import (
	"context"
	"slices"
	"strconv"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// removalProbeWait is a probe's wait for its marker; plans freeze it in inverse.recorded, so no digest holds it.
const removalProbeWait = 600

// RecordedShape is what the apply records decide about a registering installation's guest (specs/managed-os.md#registration-removal) and about the installer media its BMC may still hold (specs/managed-os.md#inverse).
func (Capability) RecordedShape(block reconciliation.Block, records lifecycle.RemovalRecords) (reconciliation.Recorded, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return reconciliation.Recorded{}, err
	}
	shape, err := registrationShape(request, block, records)
	media := mediaEffects(request)
	if err != nil || len(media) == 0 {
		return shape, err
	}
	if shape.Answer == "" {
		shape.Answer = reconciliation.RecordedSkip
	}
	if mediaGone(records) {
		for _, effect := range media {
			shape.Absent = append(shape.Absent, effect.Key())
		}
	}
	slices.Sort(shape.Absent)
	return shape, nil
}

func registrationShape(request Request, block reconciliation.Block, records lifecycle.RemovalRecords) (reconciliation.Recorded, error) {
	if request.Registration == nil {
		return reconciliation.Recorded{}, nil
	}
	absent := reconciliation.Recorded{Answer: reconciliation.RecordedSkip, Absent: []string{consumerEffect(request, reconciliation.RecordedGuest, 0).Key()}}
	if block.Relaxation == lifecycle.Unregistered {
		return absent, nil
	}
	marker, err := MarkerFor(request, block.RequestDigest)
	if err != nil {
		return reconciliation.Recorded{}, err
	}
	registered, err := registeredBefore(request.Identity.Context, request.Identity.Object, records.Preparations, marker)
	switch {
	case err != nil:
		return reconciliation.Recorded{}, err
	case registered:
		return reconciliation.Recorded{Answer: reconciliation.RecordedGuest}, nil
	case !request.Registration.InstallSource:
		return absent, nil
	case !request.Target.Physical && request.CloudInit == nil:
		return reconciliation.Recorded{Answer: reconciliation.RecordedProbe, WaitSeconds: removalProbeWait}, nil
	}
	return reconciliation.Recorded{Answer: reconciliation.RecordedSkip}, nil
}

func (Capability) ShapedRemoval(_ context.Context, block reconciliation.Block, recorded reconciliation.Recorded) (lifecycle.Removal, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return shapedRemoval(request, recorded.Answer, recorded.WaitSeconds, recorded.Absent, true), nil
}

func shapedRemoval(request Request, answer string, wait int, absent []string, recorded bool) lifecycle.Removal {
	if request.Registration == nil {
		answer = ""
	}
	removal := lifecycle.Removal{
		Description: shapeDescription(request, answer, wait),
		Impacts:     shapeImpacts(request, answer),
		Groups:      shapeGroups(request, answer, wait),
		ReplaySafe:  true,
		Effects:     effects(request, answer, wait, recorded),
		Reads:       true,
	}
	for index, effect := range removal.Effects {
		if slices.Contains(absent, effect.Key()) {
			removal.Effects[index].Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionAbsent}
		}
	}
	if recorded {
		media := mediaUndoings(request)
		removal.Impacts = append(removal.Impacts, lifecycle.UndoneImpacts(media, absent)...)
		for _, effect := range media {
			if effect.Effect.Disposition.Reason == reconciliation.RetainedNotRead &&
				effect.Impact != "" && !slices.Contains(absent, effect.Effect.Key()) {
				removal.Impacts = append(removal.Impacts, effect.Impact)
			}
		}
		slices.Sort(removal.Impacts)
	}
	return removal
}

func shapeDescription(request Request, answer string, wait int) string {
	machine := request.Identity.Object
	switch answer {
	case reconciliation.RecordedProbe:
		return "start " + machine + " from its installed disk to read its marker within " + strconv.Itoa(wait) + " seconds, unregister the installer's consumer when the marker proves it, and remove its installer media"
	case reconciliation.RecordedSkip:
		return "remove the installer media of " + machine + " without reading its guest, whose apply never proved its install marker"
	}
	return description(reconciliation.Destroy, request)
}

func shapeImpacts(request Request, answer string) []string {
	impacts := impacts(reconciliation.Destroy, request)
	if answer != reconciliation.RecordedSkip {
		return impacts
	}
	machine := request.Identity.Object
	return slices.DeleteFunc(impacts, func(impact string) bool {
		return slices.Contains([]string{"power-on " + machine, "power-off " + machine, "unregister-subscription " + machine}, impact)
	})
}

func shapeGroups(request Request, answer string, wait int) []reconciliation.Group {
	machines := []string{request.Identity.Object}
	steps := [][2]string{
		{"remove-published", "remove the published installer image"},
		{"verify-absence", "verify every published file is gone"},
	}
	switch answer {
	case reconciliation.RecordedSkip:
	case reconciliation.RecordedProbe:
		steps = append([][2]string{
			{"probe-guest", "start the installed disk if the machine is off and wait at most " + strconv.Itoa(wait) + " seconds for this installation's marker"},
			{"unregister-subscription", "remove the subscription consumer of the installer once the marker proves it"},
		}, steps...)
		steps = append(steps, [2]string{"power-off", "shut down the machine after its probe"})
	default:
		return groups(reconciliation.Destroy, request)
	}
	return lifecycle.StepGroups(steps, machines)
}

// consumerEffect is the consumer a registering installation leaves: removed when the guest is read, kept with its exit otherwise.
func consumerEffect(request Request, answer string, wait int) reconciliation.LocatedEffect {
	machine, registration := request.Identity.Object, request.Registration
	location := reconciliation.ExternalOf(registration.EntitlementRef)
	object := "the subscription consumer of " + machine + " on Red Hat Subscription Management"
	exit := "remove host " + machine + " from Red Hat Subscription Management with the subscription service's own tools before the next apply"
	if registration.Satellite != nil {
		object = "the subscription consumer of " + machine + " on Satellite " + registration.Satellite.Hostname
		exit = "remove host " + machine + " from Satellite " + registration.Satellite.Hostname + " with the Satellite's own tools before the next apply"
		if len(object) > maxPhrase || len(exit) > maxPhrase {
			object, exit = "the subscription consumer of "+machine+" on its Satellite", "remove host "+machine+" from its Satellite with the Satellite's own tools before the next apply"
		}
	}
	if answer == reconciliation.RecordedGuest || answer == "" {
		return reconciliation.RemovedEffect(reconciliation.EffectCredential, location, object)
	}
	effect := reconciliation.RetainedEffect(reconciliation.EffectCredential, location, object, reconciliation.RetainedUnprovedOwner)
	effect.Disposition.Exit = exit
	if answer == reconciliation.RecordedProbe {
		effect.Disposition.Exit = "this step's probe removes it when " + machine + " answers with this installation's marker within " + strconv.Itoa(wait) + " seconds"
	}
	return effect
}

const maxPhrase = 200

func removalShape(execution lifecycle.Execution, request Request) (string, int, error) {
	if request.Registration == nil {
		return "", 0, nil
	}
	if execution.Released {
		return reconciliation.RecordedSkip, 0, nil
	}
	var recorded *reconciliation.Recorded
	if execution.Block.Inverse != nil {
		recorded = execution.Block.Inverse.Recorded
	}
	if recorded == nil || !slices.Contains([]string{reconciliation.RecordedGuest, reconciliation.RecordedProbe, reconciliation.RecordedSkip}, recorded.Answer) {
		return "", 0, installRecordsMissing.Fail("the removal plan froze no registration shape for Machine/"+request.Identity.Object,
			"review its durable state with bootwright status --context "+request.Identity.Context)
	}
	return recorded.Answer, recorded.WaitSeconds, nil
}

func powersGuest(shape string) bool {
	return shape == reconciliation.RecordedGuest || shape == reconciliation.RecordedProbe
}
