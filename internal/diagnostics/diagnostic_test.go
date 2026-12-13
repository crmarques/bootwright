package diagnostics

import (
	"reflect"
	"testing"
)

func TestNewFailureWithRemediation(t *testing.T) {
	err := NewFailureWithRemediation("test.failure", "operation cannot continue", "input", "correct the input and retry")
	want := []Diagnostic{{
		Severity:    "error",
		Code:        "test.failure",
		Message:     "operation cannot continue",
		Source:      &SourceLocation{Path: "input"},
		Remediation: "correct the input and retry",
	}}
	if got := Of(err); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %#v, want %#v", got, want)
	}
}

func TestCompareOrdersDiagnosticsByEveryMember(t *testing.T) {
	base := Diagnostic{Severity: "error", Code: "test.failure", Message: "failed"}
	severity := base
	severity.Severity = "warning"
	remedy := base
	remedy.Remediation = "retry"
	cause := base
	cause.Cause = CauseRecords
	recovery := base
	recovery.Recovery = RecoveryRepeat
	certainty := base
	certainty.Certainty = CertaintyPossible
	exit := base
	exit.Exits = []Exit{{Kind: ExitRepeat, Verb: "apply", Args: []string{"--context", "synthetic"}}}
	want := []Diagnostic{base, exit, certainty, recovery, cause, remedy, severity}
	for index, left := range want {
		for _, right := range want[index+1:] {
			if Compare(left, right) >= 0 || Compare(right, left) <= 0 {
				t.Fatalf("comparison does not order %+v before %+v", left, right)
			}
		}
	}
	for offset := range want {
		permuted := append(append([]Diagnostic{}, want[offset:]...), want[:offset]...)
		Sort(permuted)
		if !reflect.DeepEqual(permuted, want) {
			t.Fatalf("sorted diagnostics differ: %+v", permuted)
		}
	}
}
