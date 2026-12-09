package operationstore

import (
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestEveryOptionalRecordMemberIsClassified(t *testing.T) {
	unused := maps.Clone(optionalRecordMembers)
	check := func(name string, shape reflect.Type) {
		walkRecordKeys(shape, "", func(path string, optional bool) {
			if !optional {
				return
			}
			key := name + path
			if optionalRecordMembers[key] == "" {
				t.Errorf("unclassified optional record member %s", key)
			}
			delete(unused, key)
		})
	}
	for _, leaf := range schemaLeaves {
		check(leaf.title, leaf.shape)
	}
	check("Log", reflect.TypeFor[LogRecord]())
	for _, key := range slices.Sorted(maps.Keys(unused)) {
		t.Errorf("classification of %s has no optional record member", key)
	}
}

// The omission semantics belong to the current formats. An omission that
// makes a decision, such as inverse.inverted or attempt.removal, must be
// reviewed as a required member when its format next changes.
var optionalRecordMembers = map[string]string{
	"Operation.closure":                  "Invalid record: the runtime closure is required.",
	"Operation.invocation":               "No journal admission attributes the registration.",
	"Operation.replaces":                 "No earlier removal replaced.",
	"Operation.stage":                    "Whole destroy or apply.",
	"Operation.stage.clusters":           "The stage is not narrowed by cluster.",
	"Operation.stage.floor":              "The stage is seeded by objects.",
	"Operation.stage.objects":            "The stage is seeded by a floor.",
	"Operation.stage.keptPower":          "No kept Machine has a frozen power requirement.",
	"Operation.deferredSourceProofs":     "No source step needs deferred proof.",
	"Operation.predecessor":              "No completed apply is extended.",
	"Operation.restores":                 "No staged destroy is restored.",
	"Operation status.rebound":           "No replacement binding was issued.",
	"Operation status.pauseCause":        "The operation did not stop at an invocation boundary.",
	"Operation.update":                   "Apply or destroy: only an update records the operation it rides and its moves.",
	"Operation.update.prior":             "The first retained update.",
	"Index.update":                       "No update member is retained.",
	"Index.summary":                      "No checked summary has been published.",
	"History summary.lingering[].kind":   "The holding has no known object kind.",
	"History summary.lingering[].object": "The holding has no known object name.",

	"Plan.preparation":                                   "No explicit preparation scope.",
	"Plan.withdraws":                                     "No custodied entry outside the frozen producers is withdrawn.",
	"Plan.blocks[].declaredStage":                        "The effective stage is the declared stage.",
	"Plan.blocks[].prerequisites":                        "No prerequisite block.",
	"Plan.blocks[].clusterOwners":                        "No cluster owner.",
	"Plan.blocks[].exclusive":                            "No exclusive resource.",
	"Plan.blocks[].throttle":                             "No throttle group.",
	"Plan.blocks[].relaxation":                           "No removal relaxation.",
	"Plan.blocks[].hosts":                                "A removal step, which carries no apply host column.",
	"Plan.blocks[].hosts[].placed":                       "The step reaches this Machine without landing on it.",
	"Plan.blocks[].inverse":                              "No inverse on this apply step.",
	"Plan.blocks[].proofWindow":                          "The step's proof does not expire.",
	"Plan.blocks[].inverse.leavesWith":                   "No step takes this effect away indirectly.",
	"Plan.blocks[].inverse.keptHosts":                    "No kept Machine on which this removal completes.",
	"Plan.blocks[].inverse.blanks":                       "No kept Machine root to blank.",
	"Plan.blocks[].inverse.covers":                       "No Machine coverage.",
	"Plan.blocks[].inverse.needs":                        "No retirement need.",
	"Plan.blocks[].inverse.survivors":                    "No effect on a provided host survives.",
	"Plan.blocks[].inverse.survivors[].removedBy":        "The effect stays on the provided host.",
	"Plan.blocks[].inverse.effects":                      "No located removal effects listed.",
	"Plan.blocks[].inverse.effects[].disposition.blocks": "No other step is named in this disposition.",
	"Plan.blocks[].inverse.effects[].disposition.reason": "No reason accompanies this disposition.",
	"Plan.blocks[].inverse.effects[].disposition.exit":   "No operator exit accompanies this disposition.",
	"Plan.blocks[].inverse.basis":                        "The removal runs rather than settling on a declaration.",
	"Plan.blocks[].inverse.recorded":                     "No applied record disposition is frozen here.",
	"Plan.blocks[].inverse.recorded.answer":              "No recorded answer.",
	"Plan.blocks[].inverse.recorded.waitSeconds":         "No recorded waiting duration.",
	"Plan.blocks[].inverse.recorded.absent":              "No effect is proved absent by this record.",
	"Plan.blocks[].inverse.hosts":                        "No Machine power need.",
	"Plan.blocks[].inverse.influence":                    "No Machines the service can change.",
	"Plan.blocks[].inverse.unread":                       "The check reads its target unless the basis is declared.",
	"Plan.blocks[].inverse.phase":                        "Ordinary removal order.",
	"Plan.blocks[].inverse.inverted":                     "Use the block dependencies as the original inverted edges.",
	"Plan.blocks[].inverse.replaySafe":                   "An inconclusive attempt cannot be automatically retried.",
	"Plan.blocks[].inverse.onKept":                       "Invalid on a removal frozen by this build: its kept-host disposition is required.",
	"Plan.blocks[].inverse.onReleased":                   "Invalid on a removal frozen by this build: its released-host disposition is required.",
	"Plan.blocks[].inverse.keptReason":                   "No reason for a kept-host refusal is recorded.",
	"Plan.blocks[].inverse.relaxed":                      "No relaxed Machine part.",

	"Attempt and resolution.removal":             "The observation was outside removal.",
	"Attempt and resolution.preparation":         "No before-state or removal preparation was published.",
	"Attempt and resolution.failure":             "No failure diagnostic.",
	"Attempt and resolution.failure.remediation": "No remedy accompanies the diagnostic.",
	"Attempt and resolution.warnings":            "No adapter advisory.",
	"Attempt and resolution.renewed":             "The attempt renewed no proof window.",
	"Attempt and resolution.warnings[].object":   "The warning names no particular object.",

	"Journal event.admitted":                        "A terminal event.",
	"Journal event.admitted.operation":              "The admission names no operation it registers or continues.",
	"Journal event.admitted.phase":                  "The command itself, not a recovered finalization.",
	"Journal event.admitted.scope.floor":            "Whole destroy or no destroy.",
	"Journal event.admitted.scope.stages":           "Every stage is selected.",
	"Journal event.admitted.scope.until":            "No add-on stop was selected.",
	"Journal event.admitted.scope.clusters":         "Every cluster is selected.",
	"Journal event.admitted.scope.machines":         "Every Machine is selected.",
	"Journal event.admitted.scope.preparation":      "No explicit preparation scope.",
	"Journal event.admitted.authorization":          "No authorization was given.",
	"Journal event.admitted.authorization[].target": "An authorization over the whole plan.",
	"Journal event.terminal":                        "An admission event.",
	"Journal event.nonce":                           "A terminal event.",
	"Journal event.admissionDigest":                 "An admission event.",
	"Journal event.previous":                        "The first journal write.",
	"Journal horizon.digest":                        "No event written yet.",
	"Journal horizon.anchors":                       "No compacted event is followed.",

	"Log.block":  "The event has no block.",
	"Log.group":  "The event has no presentation group.",
	"Log.detail": "The event carries no detail.",
}
